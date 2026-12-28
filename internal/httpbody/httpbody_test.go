package httpbody

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestReadLimitedAllowsExactLimit(t *testing.T) {
	body, err := ReadLimited(strings.NewReader("12345"), 5)
	if err != nil {
		t.Fatalf("ReadLimited: %v", err)
	}
	if string(body) != "12345" {
		t.Fatalf("body = %q", body)
	}
}

func TestReadLimitedRejectsOversizedBody(t *testing.T) {
	_, err := ReadLimited(strings.NewReader("123456"), 5)
	var tooLarge *TooLargeError
	if !errors.As(err, &tooLarge) || tooLarge.Limit != 5 {
		t.Fatalf("err = %v, want TooLargeError(5)", err)
	}
}

func TestReadResponseRejectsOversizedContentLengthBeforeRead(t *testing.T) {
	resp := &http.Response{
		ContentLength: 6,
		Body:          io.NopCloser(errorReader{}),
	}
	_, err := ReadResponse(resp, 5)
	var tooLarge *TooLargeError
	if !errors.As(err, &tooLarge) || tooLarge.Limit != 5 {
		t.Fatalf("err = %v, want TooLargeError(5)", err)
	}
}

func TestReadResponseRejectsDishonestChunkedBody(t *testing.T) {
	resp := &http.Response{
		ContentLength: -1,
		Body:          io.NopCloser(strings.NewReader("123456")),
	}
	_, err := ReadResponse(resp, 5)
	var tooLarge *TooLargeError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("err = %v, want TooLargeError", err)
	}
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) {
	return 0, errors.New("body must not be read when Content-Length exceeds the limit")
}
