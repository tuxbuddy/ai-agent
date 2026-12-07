package llm

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Tests for the IK0XP5 fix in RetryWithBackoff.
//
// Bug being guarded against:
//   - The historical control flow put a `if attempt >= MaxAttempts-1 { break }`
//     *above* the 429 handler, which made the OnPersistent429 fallback
//     unreachable dead code: a persistent 429 hit the break first and
//     the fallback never ran.
//   - The historical fallback also did `attempt = 0` to restart the loop
//     without any bound. If the fallback provider *also* returned 429,
//     the same code path fired again, and again, forever — an infinite
//     retry loop.
//
// The fix:
//   - Move the OnPersistent429 fallback to the START of the final-attempt
//     block, before the `break`, so it actually executes.
//   - Introduce `fallbackBudget` (currently 1) so the fallback can fire
//     at most once; a 429-ing fallback provider then terminates within
//     MaxAttempts like any other provider.
//
// These tests pin both invariants.

// new429Options builds a RetryOptions tuned for fast tests: tiny delays
// and a ShouldRetry that only retries 429s. The caller supplies the
// OnPersistent429 hook (or nil).
func new429Options(onPersistent429 func(string, error) error) *RetryOptions {
	return &RetryOptions{
		MaxAttempts:     3,
		InitialDelayMs:  1,
		MaxDelayMs:      2,
		ShouldRetry:     DefaultShouldRetry,
		OnPersistent429: onPersistent429,
		AuthType:        "test",
	}
}

func err429() error {
	return &APIError{StatusCode: 429, Message: "rate limit"}
}

// TestRetry_Persistent429_FallbackInvoked proves the IK0XP5 dead-code
// fix: when the last attempt fails with a 429 and OnPersistent429 is
// configured, the hook MUST be invoked. (Pre-fix it was unreachable.)
func TestRetry_Persistent429_FallbackInvoked(t *testing.T) {
	var fallbackCalls int32
	hook := func(authType string, err error) error {
		atomic.AddInt32(&fallbackCalls, 1)
		// Decline the fallback so the loop terminates here.
		return errors.New("no fallback configured")
	}

	opts := new429Options(hook)
	_, err := RetryWithBackoff[struct{}](context.Background(),
		func() (struct{}, error) { return struct{}{}, err429() },
		opts,
	)

	if err == nil {
		t.Fatal("expected error from exhausted retries, got nil")
	}
	if got := atomic.LoadInt32(&fallbackCalls); got != 1 {
		t.Fatalf("OnPersistent429 invoked %d times, want exactly 1 (dead-code regression)", got)
	}
	if !strings.Contains(err.Error(), "429") && !errors.Is(err, err429()) {
		// The wrapper adds context; just make sure the underlying 429
		// is still surfaced (either via message or error chain).
		if !strings.Contains(err.Error(), "rate limit") {
			t.Fatalf("expected error to surface the original 429, got: %v", err)
		}
	}
}

// TestRetry_FallbackBudget_PreventsInfiniteLoop is the core IK0XP5
// regression test: a fallback provider that *also* returns 429 must
// NOT cause RetryWithBackoff to spin forever. The fallbackBudget
// ensures the second 429-ing provider terminates within its own
// MaxAttempts.
//
// We assert boundedness two ways:
//  1. The fn invocation count must be finite (and small).
//  2. The fallback hook must be invoked at most once.
func TestRetry_FallbackBudget_PreventsInfiniteLoop(t *testing.T) {
	var fnCalls int32
	var fallbackCalls int32

	// fn always returns 429, simulating a primary AND a fallback
	// provider that are both rate-limited.
	fn := func() (struct{}, error) {
		atomic.AddInt32(&fnCalls, 1)
		return struct{}{}, err429()
	}

	// Hook "succeeds" (returns nil) the first time, causing the loop
	// to restart with a fresh attempt counter. Pre-fix this would
	// loop forever; post-fix the budget prevents a second restart.
	hook := func(authType string, err error) error {
		atomic.AddInt32(&fallbackCalls, 1)
		return nil // pretend we switched providers; fn still 429s though
	}

	opts := new429Options(hook)

	done := make(chan struct{})
	var err error
	go func() {
		defer close(done)
		_, err = RetryWithBackoff[struct{}](context.Background(), fn, opts)
	}()

	select {
	case <-done:
		// good — terminated.
	case <-time.After(5 * time.Second):
		t.Fatalf("RetryWithBackoff did not terminate within 5s; fnCalls=%d fallbackCalls=%d (infinite loop regression, IK0XP5)",
			atomic.LoadInt32(&fnCalls), atomic.LoadInt32(&fallbackCalls))
	}

	if got := atomic.LoadInt32(&fallbackCalls); got != 1 {
		t.Fatalf("fallback invoked %d times, want exactly 1 (fallbackBudget not enforced)", got)
	}

	// With MaxAttempts=3 and one budgeted restart, fnCalls should be
	// exactly 2*MaxAttempts = 6 (3 attempts on primary + 3 on fallback).
	// Allow a little slack in case ShouldRetry short-circuits, but it
	// must be small and bounded.
	if got := atomic.LoadInt32(&fnCalls); got > 2*int32(opts.MaxAttempts) {
		t.Fatalf("fn invoked %d times, want <= 2*MaxAttempts=%d (unbounded retry regression)",
			got, 2*opts.MaxAttempts)
	}
	if err == nil {
		t.Fatal("expected error from exhausted retries, got nil")
	}
}

// TestRetry_FallbackSuccess_Recovers verifies that a working fallback
// is honored: when OnPersistent429 returns nil and the next fn call
// succeeds, RetryWithBackoff returns the successful result instead of
// surfacing the prior 429.
func TestRetry_FallbackSuccess_Recovers(t *testing.T) {
	var fallbackCalls int32
	var fnCalls int32

	// First MaxAttempts calls return 429; after the fallback fires,
	// fn starts succeeding. We track calls to switch behavior.
	fn := func() (string, error) {
		n := atomic.AddInt32(&fnCalls, 1)
		if n <= int32(3) { // primary provider: always 429 during first batch
			return "", err429()
		}
		// fallback provider: succeed
		return "ok-from-fallback", nil
	}

	hook := func(authType string, err error) error {
		atomic.AddInt32(&fallbackCalls, 1)
		return nil // switch to fallback provider
	}

	opts := new429Options(hook)
	result, err := RetryWithBackoff(context.Background(), fn, opts)
	if err != nil {
		t.Fatalf("expected successful fallback, got error: %v", err)
	}
	if result != "ok-from-fallback" {
		t.Fatalf("unexpected result: %q", result)
	}
	if got := atomic.LoadInt32(&fallbackCalls); got != 1 {
		t.Fatalf("fallback invoked %d times, want 1", got)
	}
}

// TestRetry_FallbackDeclined_SurfacesOriginal429 verifies that when
// OnPersistent429 returns a non-nil error (declines to switch), the
// caller sees the original 429 wrapped in the exhausted-retries error
// rather than the fallback's decline error.
func TestRetry_FallbackDeclined_SurfacesOriginal429(t *testing.T) {
	declineErr := errors.New("no fallback provider available")
	hook := func(authType string, err error) error {
		return declineErr
	}

	opts := new429Options(hook)
	_, err := RetryWithBackoff[struct{}](context.Background(),
		func() (struct{}, error) { return struct{}{}, err429() },
		opts,
	)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	// The exhaustion wrapper should reference the original 429, not
	// the declineErr. The 429 was the lastError recorded before the
	// fallback was attempted.
	if !strings.Contains(err.Error(), "rate limit") {
		t.Fatalf("expected error to surface original 429 ('rate limit'), got: %v", err)
	}
}

// TestRetry_FallbackNotConfigured_TerminatesNormally verifies that
// without an OnPersistent429 hook, a persistent 429 terminates within
// MaxAttempts (no infinite loop, no surprise fallback).
func TestRetry_FallbackNotConfigured_TerminatesNormally(t *testing.T) {
	var fnCalls int32
	opts := new429Options(nil) // no fallback hook
	_, err := RetryWithBackoff[struct{}](context.Background(),
		func() (struct{}, error) {
			atomic.AddInt32(&fnCalls, 1)
			return struct{}{}, err429()
		},
		opts,
	)
	if err == nil {
		t.Fatal("expected error from exhausted retries, got nil")
	}
	if got := atomic.LoadInt32(&fnCalls); got != int32(opts.MaxAttempts) {
		t.Fatalf("fn invoked %d times, want %d (no fallback should mean exactly MaxAttempts)",
			got, opts.MaxAttempts)
	}
}

// TestRetry_Non429Error_DoesNotInvokeFallback verifies the fallback
// is 429-specific: a 500 error on the final attempt must NOT trigger
// OnPersistent429.
func TestRetry_Non429Error_DoesNotInvokeFallback(t *testing.T) {
	var fallbackCalls int32
	hook := func(authType string, err error) error {
		atomic.AddInt32(&fallbackCalls, 1)
		return errors.New("should not be called")
	}
	opts := new429Options(hook)

	serverErr := &APIError{StatusCode: 500, Message: "internal server error"}
	_, err := RetryWithBackoff[struct{}](context.Background(),
		func() (struct{}, error) { return struct{}{}, serverErr },
		opts,
	)
	if err == nil {
		t.Fatal("expected error from exhausted retries, got nil")
	}
	if got := atomic.LoadInt32(&fallbackCalls); got != 0 {
		t.Fatalf("OnPersistent429 invoked %d times for a 500 error, want 0", got)
	}
}
