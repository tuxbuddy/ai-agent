// Package httpbody bounds reads from HTTP responses returned by external
// services so a broken or hostile peer cannot exhaust process memory.
package httpbody

import (
	"fmt"
	"io"
	"net/http"
)

const (
	// MaxResponseBytes bounds a successful non-streaming HTTP response.
	MaxResponseBytes int64 = 32 << 20
	// MaxErrorBytes bounds an HTTP error response retained for diagnostics.
	MaxErrorBytes int64 = 4 << 10
)

// TooLargeError reports that a response exceeded the configured byte limit.
type TooLargeError struct {
	Limit int64
}

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("response body exceeds limit of %d bytes", e.Limit)
}

// ReadResponse reads at most limit bytes from resp. It rejects an oversized
// Content-Length before reading and also detects chunked or dishonest bodies
// that exceed the limit while streaming.
func ReadResponse(resp *http.Response, limit int64) ([]byte, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("invalid response body limit %d", limit)
	}
	if resp.ContentLength > limit {
		return nil, &TooLargeError{Limit: limit}
	}
	return ReadLimited(resp.Body, limit)
}

// ReadLimited reads at most limit bytes from r. Reading one extra byte lets
// callers fail explicitly instead of silently accepting a truncated body.
func ReadLimited(r io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("invalid response body limit %d", limit)
	}
	body, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, &TooLargeError{Limit: limit}
	}
	return body, nil
}
