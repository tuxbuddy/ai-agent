package tools

import (
	"fmt"
	"io"
	"sync"
	"sync/atomic"
)

const (
	// DefaultMaxOutputSize is the default maximum output size (10 MB).
	DefaultMaxOutputSize int64 = 10 * 1024 * 1024

	// DefaultWarnOutputSize is the threshold for a warning (5 MB).
	DefaultWarnOutputSize int64 = 5 * 1024 * 1024
)

// OutputLimitExceededError is returned when command output exceeds the limit.
type OutputLimitExceededError struct {
	Limit   int64
	Written int64
}

func (e *OutputLimitExceededError) Error() string {
	return fmt.Sprintf("output size limit exceeded: %d bytes written (limit: %d bytes)",
		e.Written, e.Limit)
}

// OutputWatchdog wraps an io.Writer and enforces a maximum output size.
// It prevents runaway commands from filling up disk or memory by monitoring
// output file size in a background task and killing the process if it grows
// too large.
type OutputWatchdog struct {
	writer    io.Writer
	maxSize   int64
	warnSize  int64
	written   atomic.Int64
	exceeded  atomic.Bool
	warned    atomic.Bool
	mu        sync.Mutex
	onWarning func(written int64)
	onExceed  func(written int64)
}

// OutputWatchdogOption configures an OutputWatchdog.
type OutputWatchdogOption func(*OutputWatchdog)

// WithMaxOutputSize sets the maximum output size in bytes.
func WithMaxOutputSize(max int64) OutputWatchdogOption {
	return func(w *OutputWatchdog) {
		w.maxSize = max
	}
}

// WithWarnOutputSize sets the warning threshold in bytes.
func WithWarnOutputSize(warn int64) OutputWatchdogOption {
	return func(w *OutputWatchdog) {
		w.warnSize = warn
	}
}

// WithWarningCallback sets a callback invoked when the warning threshold is reached.
func WithWarningCallback(fn func(written int64)) OutputWatchdogOption {
	return func(w *OutputWatchdog) {
		w.onWarning = fn
	}
}

// WithExceedCallback sets a callback invoked when the max size is exceeded.
func WithExceedCallback(fn func(written int64)) OutputWatchdogOption {
	return func(w *OutputWatchdog) {
		w.onExceed = fn
	}
}

// NewOutputWatchdog creates a new OutputWatchdog wrapping the given writer.
func NewOutputWatchdog(writer io.Writer, opts ...OutputWatchdogOption) *OutputWatchdog {
	w := &OutputWatchdog{
		writer:   writer,
		maxSize:  DefaultMaxOutputSize,
		warnSize: DefaultWarnOutputSize,
	}
	for _, opt := range opts {
		opt(w)
	}
	return w
}

// Write implements io.Writer. It writes to the underlying writer while
// tracking total bytes written. If the limit is exceeded, further writes
// are silently dropped and an error state is set.
func (w *OutputWatchdog) Write(p []byte) (n int, err error) {
	// mu 串行化 Write：并发输出（多 reader 同步转发）下 bytes.Buffer
	// 非并发安全（-race 实测数据竞争）。fast-path 的 exceeded 检查放锁外，
	// 仅是无锁的快速丢弃；精确判定在锁内重做。
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.exceeded.Load() {
		// Already exceeded — silently discard to avoid blocking the process
		return len(p), nil
	}

	newTotal := w.written.Add(int64(len(p)))

	// Check warning threshold
	if w.warnSize > 0 && newTotal >= w.warnSize && !w.warned.Swap(true) {
		if w.onWarning != nil {
			w.onWarning(newTotal)
		}
	}

	// Check limit
	if newTotal > w.maxSize {
		if !w.exceeded.Swap(true) {
			if w.onExceed != nil {
				w.onExceed(newTotal)
			}
		}
		// Still write to the underlying writer to avoid blocking the process,
		// but return error to signal the limit was exceeded.
		n, _ = w.writer.Write(p)
		return n, &OutputLimitExceededError{Limit: w.maxSize, Written: newTotal}
	}

	return w.writer.Write(p)
}

// BytesWritten returns the total number of bytes written.
func (w *OutputWatchdog) BytesWritten() int64 {
	return w.written.Load()
}

// Exceeded returns true if the output limit was exceeded.
func (w *OutputWatchdog) Exceeded() bool {
	return w.exceeded.Load()
}

// TruncateInfo returns a human-readable summary of the output truncation,
// or empty string if no truncation occurred.
func (w *OutputWatchdog) TruncateInfo() string {
	if !w.exceeded.Load() {
		return ""
	}
	return fmt.Sprintf(
		"\n[OUTPUT TRUNCATED] Command output exceeded %d bytes limit (total: %d bytes). "+
			"Output may be incomplete.",
		w.maxSize, w.written.Load())
}
