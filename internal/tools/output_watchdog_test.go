package tools

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// ============================================================
// 1. Basic OutputWatchdog Tests
// ============================================================

func TestOutputWatchdog_NormalWrite(t *testing.T) {
	var buf bytes.Buffer
	w := NewOutputWatchdog(&buf)

	n, err := w.Write([]byte("hello"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n != 5 {
		t.Errorf("expected 5 bytes written, got %d", n)
	}
	if buf.String() != "hello" {
		t.Errorf("expected 'hello', got %q", buf.String())
	}
}

func TestOutputWatchdog_BytesWritten(t *testing.T) {
	var buf bytes.Buffer
	w := NewOutputWatchdog(&buf)

	w.Write([]byte("hello"))
	w.Write([]byte(" world"))

	if w.BytesWritten() != 11 {
		t.Errorf("expected 11 bytes written, got %d", w.BytesWritten())
	}
}

func TestOutputWatchdog_ExceedsLimit(t *testing.T) {
	var buf bytes.Buffer
	w := NewOutputWatchdog(&buf,
		WithMaxOutputSize(10),
		WithWarnOutputSize(5),
	)

	// Write 5 bytes (under limit)
	_, err := w.Write([]byte("12345"))
	if err != nil {
		t.Fatalf("unexpected error at 5 bytes: %v", err)
	}
	if w.Exceeded() {
		t.Error("should not be exceeded at 5 bytes")
	}

	// Write 6 more bytes (exceeds 10 byte limit)
	_, err = w.Write([]byte("678901"))
	if err == nil {
		t.Error("expected error when exceeding limit")
	}

	var limitErr *OutputLimitExceededError
	if !isOutputLimitError(err) {
		t.Errorf("expected OutputLimitExceededError, got %T: %v", err, err)
	}
	_ = limitErr

	if !w.Exceeded() {
		t.Error("should be exceeded after limit")
	}
}

func TestOutputWatchdog_DropsAfterExceed(t *testing.T) {
	var buf bytes.Buffer
	w := NewOutputWatchdog(&buf,
		WithMaxOutputSize(5),
	)

	// Write exactly 5 bytes
	w.Write([]byte("12345"))

	// This write exceeds the limit
	w.Write([]byte("X"))

	// Subsequent writes should be silently dropped (no error, no block)
	n, err := w.Write([]byte("more data"))
	if n != 9 {
		t.Errorf("dropped write should return full length, got %d", n)
	}
	if err != nil {
		t.Errorf("dropped write should not error, got: %v", err)
	}
}

func TestOutputWatchdog_WarningCallback(t *testing.T) {
	var buf bytes.Buffer
	var warned atomic.Bool
	var warnBytes atomic.Int64

	w := NewOutputWatchdog(&buf,
		WithMaxOutputSize(100),
		WithWarnOutputSize(10),
		WithWarningCallback(func(written int64) {
			warned.Store(true)
			warnBytes.Store(written)
		}),
	)

	// Write 5 bytes (under warning)
	w.Write([]byte("12345"))
	if warned.Load() {
		t.Error("should not warn at 5 bytes")
	}

	// Write 6 more bytes (crosses 10 byte warning threshold)
	w.Write([]byte("678901"))
	if !warned.Load() {
		t.Error("should warn after crossing threshold")
	}
	if warnBytes.Load() != 11 {
		t.Errorf("warning should report 11 bytes, got %d", warnBytes.Load())
	}
}

func TestOutputWatchdog_ExceedCallback(t *testing.T) {
	var buf bytes.Buffer
	var exceeded atomic.Bool

	w := NewOutputWatchdog(&buf,
		WithMaxOutputSize(5),
		WithExceedCallback(func(written int64) {
			exceeded.Store(true)
		}),
	)

	w.Write([]byte("12345"))
	if exceeded.Load() {
		t.Error("should not be exceeded at exactly limit")
	}

	w.Write([]byte("X"))
	if !exceeded.Load() {
		t.Error("exceed callback should fire")
	}
}

func TestOutputWatchdog_WarningOnlyOnce(t *testing.T) {
	var buf bytes.Buffer
	var callCount atomic.Int32

	w := NewOutputWatchdog(&buf,
		WithMaxOutputSize(100),
		WithWarnOutputSize(5),
		WithWarningCallback(func(written int64) {
			callCount.Add(1)
		}),
	)

	w.Write([]byte("12345"))
	w.Write([]byte("67890"))
	w.Write([]byte("more"))

	if callCount.Load() != 1 {
		t.Errorf("warning callback should fire exactly once, fired %d times",
			callCount.Load())
	}
}

func TestOutputWatchdog_TruncateInfo(t *testing.T) {
	var buf bytes.Buffer
	w := NewOutputWatchdog(&buf, WithMaxOutputSize(5))

	// No truncation yet
	if info := w.TruncateInfo(); info != "" {
		t.Errorf("expected empty truncate info, got %q", info)
	}

	// Trigger truncation
	w.Write([]byte("123456"))

	info := w.TruncateInfo()
	if info == "" {
		t.Error("expected non-empty truncate info")
	}
	if !strings.Contains(info, "TRUNCATED") {
		t.Errorf("truncate info should contain 'TRUNCATED', got: %q", info)
	}
}

func TestOutputWatchdog_DefaultLimits(t *testing.T) {
	var buf bytes.Buffer
	w := NewOutputWatchdog(&buf)

	if w.maxSize != DefaultMaxOutputSize {
		t.Errorf("expected default max size %d, got %d", DefaultMaxOutputSize, w.maxSize)
	}
	if w.warnSize != DefaultWarnOutputSize {
		t.Errorf("expected default warn size %d, got %d", DefaultWarnOutputSize, w.warnSize)
	}
}

// ============================================================
// 2. OutputLimitExceededError Tests
// ============================================================

func TestOutputLimitExceededError(t *testing.T) {
	err := &OutputLimitExceededError{Limit: 1000, Written: 1500}
	msg := err.Error()

	if !strings.Contains(msg, "1500") {
		t.Errorf("error should mention written bytes, got: %s", msg)
	}
	if !strings.Contains(msg, "1000") {
		t.Errorf("error should mention limit, got: %s", msg)
	}
}

// ============================================================
// 3. Concurrent Write Tests
// ============================================================

func TestOutputWatchdog_ConcurrentWrites(t *testing.T) {
	var buf bytes.Buffer
	w := NewOutputWatchdog(&buf,
		WithMaxOutputSize(10000),
		WithWarnOutputSize(5000),
	)

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			data := fmt.Sprintf("data_%d ", n)
			w.Write([]byte(data))
		}(i)
	}
	wg.Wait()

	if w.BytesWritten() == 0 {
		t.Error("should have written some bytes")
	}
}

func TestOutputWatchdog_ConcurrentExceed(t *testing.T) {
	var buf bytes.Buffer
	var exceedCount atomic.Int32

	w := NewOutputWatchdog(&buf,
		WithMaxOutputSize(100),
		WithExceedCallback(func(written int64) {
			exceedCount.Add(1)
		}),
	)

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.Write([]byte("1234567890"))
		}()
	}
	wg.Wait()

	// Exceed callback should fire exactly once
	if exceedCount.Load() != 1 {
		t.Errorf("exceed callback should fire exactly once, got %d", exceedCount.Load())
	}
}

// ============================================================
// 4. Integration: Output Watchdog in execDirect
// ============================================================

func TestExecDirect_LargeOutputHandled(t *testing.T) {
	ctx := context.Background()

	// Generate some output (should be well under the 10MB limit)
	output, err := execDirect(ctx, "seq 1 1000", "", 30)
	if err != nil {
		t.Fatalf("command failed: %v", err)
	}

	// Should contain all numbers
	if !strings.Contains(output, "1000") {
		t.Error("output should contain '1000'")
	}
	if !strings.Contains(output, "1") {
		t.Error("output should contain '1'")
	}
}

func TestExecDirect_StderrAndStdoutCombined(t *testing.T) {
	ctx := context.Background()
	output, err := execDirect(ctx, "echo STDOUT; echo STDERR >&2", "", 10)
	if err != nil {
		t.Fatalf("command failed: %v", err)
	}

	if !strings.Contains(output, "STDOUT") {
		t.Error("should capture stdout")
	}
	if !strings.Contains(output, "STDERR") {
		t.Error("should capture stderr through watchdog")
	}
}

// ============================================================
// 5. Edge Cases
// ============================================================

func TestOutputWatchdog_ZeroMaxSize(t *testing.T) {
	var buf bytes.Buffer
	w := NewOutputWatchdog(&buf, WithMaxOutputSize(0))

	// Any write should exceed
	_, err := w.Write([]byte("a"))
	if err == nil {
		t.Error("expected error with 0 max size")
	}
}

func TestOutputWatchdog_ExactlyAtLimit(t *testing.T) {
	var buf bytes.Buffer
	w := NewOutputWatchdog(&buf, WithMaxOutputSize(5))

	// Write exactly 5 bytes
	_, err := w.Write([]byte("12345"))
	if err != nil {
		t.Errorf("writing exactly at limit should not error, got: %v", err)
	}
	if w.Exceeded() {
		t.Error("should not be exceeded at exactly the limit")
	}
}

func TestOutputWatchdog_EmptyWrite(t *testing.T) {
	var buf bytes.Buffer
	w := NewOutputWatchdog(&buf)

	n, err := w.Write([]byte{})
	if err != nil {
		t.Errorf("empty write should not error: %v", err)
	}
	if n != 0 {
		t.Errorf("empty write should return 0, got %d", n)
	}
	if w.BytesWritten() != 0 {
		t.Errorf("bytes written should be 0 after empty write, got %d", w.BytesWritten())
	}
}

func TestOutputWatchdog_DisabledWarning(t *testing.T) {
	var buf bytes.Buffer
	var warned atomic.Bool

	w := NewOutputWatchdog(&buf,
		WithMaxOutputSize(100),
		WithWarnOutputSize(0), // disabled
		WithWarningCallback(func(written int64) {
			warned.Store(true)
		}),
	)

	w.Write([]byte("lots of data here that is long"))
	// Warning should not fire since warnSize is 0
	if warned.Load() {
		t.Error("warning should not fire when warnSize is 0")
	}
}

// helper: checks if error is OutputLimitExceededError
func isOutputLimitError(err error) bool {
	if err == nil {
		return false
	}
	_, ok := err.(*OutputLimitExceededError)
	return ok
}
