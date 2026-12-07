package llm

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

// Tests for the IK18N2 fix in processStreamResponse.
//
// Bug being guarded against:
//   - bufio.Scanner's default MaxScanTokenSize is 64KB. A single SSE
//     line longer than that (e.g. a large tool_call delta or long
//     base64 image) caused scanner.Err() to return bufio.ErrTooLong,
//     silently truncating the stream mid-response.
//
// Fix:
//   - Call scanner.Buffer(..., maxStreamLineBytes) to raise the per-line
//     ceiling to 10MB.
//   - When the limit is still exceeded, return a clearer error
//     including the actual byte ceiling, instead of a bare "error
//     reading stream: bufio.Scanner: token too long".
//
// These tests pin both invariants without spinning up a real HTTP
// server: processStreamResponse takes an io.Reader, so we feed it a
// synthetic SSE stream.

// buildSSEReader constructs an SSE stream where each "data:" payload
// is `prefix` followed by `extraBytes` worth of 'x' filler, then a
// trailing newline. Used to construct a single oversized line.
func buildSSEReader(prefix string, extraBytes int) io.Reader {
	var sb strings.Builder
	sb.WriteString("data: ")
	sb.WriteString(prefix)
	sb.WriteString(strings.Repeat("x", extraBytes))
	sb.WriteString("\n\n")
	sb.WriteString("data: [DONE]\n\n")
	return strings.NewReader(sb.String())
}

// TestProcessStream_LargeLineWithinBuffer proves the IK18N2 fix: a
// single SSE line larger than bufio's default 64KB but smaller than
// maxStreamLineBytes MUST be parsed successfully. Pre-fix this would
// fail with bufio.ErrTooLong.
func TestProcessStream_LargeLineWithinBuffer(t *testing.T) {
	// 200KB single line — comfortably above the 64KB default,
	// comfortably below the 10MB ceiling.
	payload := `{"choices":[{"delta":{"content":"hi"}}]}`
	r := buildSSEReader(payload, 200*1024)

	ch := make(chan StreamEvent, 16)
	c := &OpenAIClient{}
	resp, err := c.processStreamResponse(r, ch)
	close(ch)
	if err != nil {
		t.Fatalf("expected stream to parse, got error: %v", err)
	}
	if resp == nil {
		t.Fatal("expected non-nil response")
	}
}

// TestProcessStream_LineExceedsCeiling verifies the clear-error path:
// when a single line exceeds even maxStreamLineBytes, the returned
// error must wrap bufio.ErrTooLong AND mention the ceiling size so
// operators can act on it.
func TestProcessStream_LineExceedsCeiling(t *testing.T) {
	// Build a line just over maxStreamLineBytes.
	r := buildSSEReader("", maxStreamLineBytes+1)

	ch := make(chan StreamEvent, 16)
	c := &OpenAIClient{}
	_, err := c.processStreamResponse(r, ch)
	close(ch)
	if err == nil {
		t.Fatal("expected error for oversized line, got nil")
	}
	if !errors.Is(err, bufio.ErrTooLong) {
		t.Fatalf("expected error to wrap bufio.ErrTooLong, got: %v", err)
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("%d", maxStreamLineBytes)) {
		t.Fatalf("expected error message to mention the ceiling size %d, got: %v",
			maxStreamLineBytes, err)
	}
}

// TestProcessStream_NormalShortLines is a smoke test: existing
// well-formed short streams must continue to parse unchanged.
func TestProcessStream_NormalShortLines(t *testing.T) {
	stream := "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\" world\"}}]}\n\n" +
		"data: [DONE]\n\n"

	ch := make(chan StreamEvent, 16)
	c := &OpenAIClient{}
	resp, err := c.processStreamResponse(strings.NewReader(stream), ch)
	close(ch)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if resp == nil {
		t.Fatal("expected non-nil response")
	}
}

// TestProcessStream_MultipleLargeLines verifies the buffer is reused
// across iterations (scanner.Buffer grows once, then is reused) and
// that several consecutive large lines all parse.
func TestProcessStream_MultipleLargeLines(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 3; i++ {
		sb.WriteString("data: ")
		// 100KB per line — above the 64KB default.
		sb.WriteString(strings.Repeat("x", 100*1024))
		sb.WriteString("\n\n")
	}
	sb.WriteString("data: [DONE]\n\n")

	ch := make(chan StreamEvent, 16)
	c := &OpenAIClient{}
	_, err := c.processStreamResponse(strings.NewReader(sb.String()), ch)
	close(ch)
	if err != nil {
		t.Fatalf("expected multiple large lines to parse, got: %v", err)
	}
}
