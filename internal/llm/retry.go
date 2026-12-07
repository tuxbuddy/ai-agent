package llm

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"time"

	"github.com/tuxbuddy/tuxai-agent/pkg/logger"
)

// Package-level logger for LLM module
var log *logger.Logger

func init() {
	log = logger.Default().WithModule("llm")
}

// SetLogger sets the package-level logger for the LLM module
func SetLogger(l *logger.Logger) {
	if l != nil {
		log = l.WithModule("llm")
	}
}

// RetryWithBackoff retries a function with exponential backoff and jitter
func RetryWithBackoff[T any](
	ctx context.Context,
	fn func() (T, error),
	options *RetryOptions,
) (T, error) {
	var zero T

	if options == nil {
		options = DefaultRetryOptions()
	}

	if options.MaxAttempts <= 0 {
		return zero, fmt.Errorf("maxAttempts must be a positive number")
	}

	// Check if context is already cancelled
	if ctx != nil {
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		default:
		}
	}

	var lastError error
	currentDelay := time.Duration(options.InitialDelayMs) * time.Millisecond
	maxDelay := time.Duration(options.MaxDelayMs) * time.Millisecond

	// fallbackBudget bounds how many times a persistent 429 may trigger a
	// provider fallback (OnPersistent429). Without it, the historical
	// `attempt = 0` reset could loop forever if the fallback provider also
	// kept returning 429 (IK0XP5). A budget of 1 means: the fallback may be
	// attempted at most once; a 429-ing fallback provider then terminates
	// within MaxAttempts like any other provider.
	fallbackBudget := 1

	for attempt := 0; attempt < options.MaxAttempts; attempt++ {
		// Check context before each attempt
		if ctx != nil {
			select {
			case <-ctx.Done():
				return zero, ctx.Err()
			default:
			}
		}

		// Execute the function
		result, err := fn()
		if err == nil {
			return result, nil
		}

		lastError = err

		// Check if we should retry this error
		if options.ShouldRetry != nil && !options.ShouldRetry(err) {
			return zero, err
		}

		// Final attempt: before giving up, try a one-shot provider fallback
		// for persistent 429s. This block MUST run before the loop's natural
		// exit, otherwise OnPersistent429 is dead code (IK0XP5: the previous
		// `if attempt >= MaxAttempts-1 { break }` above the 429 handler made
		// the fallback unreachable). The bounded fallbackBudget prevents the
		// unbounded `attempt = 0` reset that could spin forever.
		if attempt >= options.MaxAttempts-1 {
			if apiErr, ok := err.(*APIError); ok && apiErr.StatusCode == 429 &&
				options.OnPersistent429 != nil && fallbackBudget > 0 {
				fallbackErr := options.OnPersistent429(options.AuthType, err)
				if fallbackErr == nil {
					// Switched to a fallback provider; restart the attempt
					// counter so the new provider gets its own MaxAttempts,
					// but do NOT refill the budget.
					fallbackBudget--
					attempt = -1 // post-increment in `for` makes the next attempt 0
					currentDelay = time.Duration(options.InitialDelayMs) * time.Millisecond
					continue
				}
				// Fallback declined (non-nil error): surface the original 429
				// as lastError and fall through to the break below.
			}
			break
		}

		// Calculate delay with exponential backoff and jitter
		jitter := float64(currentDelay) * 0.3 * (rand.Float64()*2 - 1)
		delayWithJitter := time.Duration(math.Max(0, float64(currentDelay)+jitter))

		// Log retry attempt
		logRetryAttempt(attempt+1, err, delayWithJitter)

		// Wait before retrying
		if err := delay(ctx, delayWithJitter); err != nil {
			return zero, err
		}

		// Update delay for next iteration (exponential backoff)
		currentDelay = time.Duration(math.Min(float64(currentDelay*2), float64(maxDelay)))
	}

	if lastError != nil {
		return zero, fmt.Errorf("retry attempts exhausted after %d attempts: %w", options.MaxAttempts, lastError)
	}

	return zero, fmt.Errorf("retry attempts exhausted")
}

// delay implements a cancellable delay
func delay(ctx context.Context, duration time.Duration) error {
	if ctx == nil {
		time.Sleep(duration)
		return nil
	}

	timer := time.NewTimer(duration)
	defer timer.Stop()

	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// logRetryAttempt logs information about a retry attempt
func logRetryAttempt(attempt int, err error, delay time.Duration) {
	if apiErr, ok := err.(*APIError); ok {
		if apiErr.StatusCode == 429 {
			log.Warn("Attempt %d failed with status 429 (rate limit). Retrying after %v...", attempt, delay)
		} else if apiErr.StatusCode >= 500 && apiErr.StatusCode < 600 {
			log.Warn("Attempt %d failed with status %d (server error). Retrying after %v...", attempt, apiErr.StatusCode, delay)
		} else {
			log.Warn("Attempt %d failed with status %d. Retrying after %v...", attempt, apiErr.StatusCode, delay)
		}
	} else {
		log.Warn("Attempt %d failed: %v. Retrying after %v...", attempt, err, delay)
	}
}

// RetryableError wraps an error to indicate it should be retried
type RetryableError struct {
	Err        error
	RetryAfter time.Duration
}

// ContentRetryOptions holds options for retrying on invalid content
type ContentRetryOptions struct {
	MaxAttempts    int
	InitialDelayMs int
}

// DefaultContentRetryOptions returns default content retry options
func DefaultContentRetryOptions() *ContentRetryOptions {
	return &ContentRetryOptions{
		MaxAttempts:    2, // 1 initial + 1 retry
		InitialDelayMs: 500,
	}
}

// RetryOnInvalidContent retries a streaming operation if content is invalid
func RetryOnInvalidContent[T any](
	ctx context.Context,
	fn func(attempt int) (T, error),
	validator func(T) error,
	options *ContentRetryOptions,
) (T, error) {
	var zero T

	if options == nil {
		options = DefaultContentRetryOptions()
	}

	for attempt := 0; attempt < options.MaxAttempts; attempt++ {
		// Check context
		if ctx != nil {
			select {
			case <-ctx.Done():
				return zero, ctx.Err()
			default:
			}
		}

		result, err := fn(attempt)
		if err != nil {
			return zero, err
		}

		// Validate the result
		if validationErr := validator(result); validationErr != nil {
			// If this is not the last attempt, retry with delay
			if attempt < options.MaxAttempts-1 {
				delayDuration := time.Duration(options.InitialDelayMs*(attempt+1)) * time.Millisecond
				log.Warn("Content validation failed (attempt %d): %v. Retrying after %v...",
					attempt+1, validationErr, delayDuration)

				if err := delay(ctx, delayDuration); err != nil {
					return zero, err
				}
				continue
			}
			// Last attempt failed
			return zero, fmt.Errorf("content validation failed after %d attempts: %w", options.MaxAttempts, validationErr)
		}

		// Success
		return result, nil
	}

	return zero, fmt.Errorf("content retry attempts exhausted")
}

// BackoffStrategy defines different backoff strategies
type BackoffStrategy string

const (
	BackoffExponential BackoffStrategy = "exponential"
	BackoffLinear      BackoffStrategy = "linear"
	BackoffConstant    BackoffStrategy = "constant"
)
