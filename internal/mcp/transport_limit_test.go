package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tuxbuddy/ai-agent/internal/httpbody"
)

func TestHTTPTransportSendAndWaitReadsBoundedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, "ok")
	}))
	defer server.Close()

	transport := NewHTTPTransport(HTTPTransportConfig{URL: server.URL})
	ctx := context.Background()
	if err := transport.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = transport.Close() }()

	body, err := transport.SendAndWait(ctx, []byte(`{}`), time.Second)
	if err != nil {
		t.Fatalf("SendAndWait: %v", err)
	}
	if string(body) != "ok" {
		t.Fatalf("body = %q, want ok", body)
	}
}

func TestHTTPTransportRejectsOversizedSuccessResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, strings.Repeat("x", MaxMessageBytes+1))
	}))
	defer server.Close()

	transport := NewHTTPTransport(HTTPTransportConfig{URL: server.URL})
	ctx := context.Background()
	if err := transport.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = transport.Close() }()

	_, err := transport.SendAndWait(ctx, []byte(`{}`), 5*time.Second)
	assertTooLarge(t, err, MaxMessageBytes)
}

func TestHTTPTransportRejectsOversizedErrorResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = fmt.Fprint(w, strings.Repeat("e", int(httpbody.MaxErrorBytes+1)))
	}))
	defer server.Close()

	transport := NewHTTPTransport(HTTPTransportConfig{URL: server.URL})
	ctx := context.Background()
	if err := transport.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = transport.Close() }()

	if err := transport.Send(ctx, []byte(`{}`)); err == nil {
		t.Fatal("Send succeeded, want oversized error response rejected")
	} else {
		assertTooLarge(t, err, httpbody.MaxErrorBytes)
	}

	_, err := transport.SendAndWait(ctx, []byte(`{}`), time.Second)
	assertTooLarge(t, err, httpbody.MaxErrorBytes)
}

func TestSSETransportRejectsOversizedErrorResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "event: endpoint\ndata: /messages\n\n")
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-r.Context().Done()
		case http.MethodPost:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = fmt.Fprint(w, strings.Repeat("e", int(httpbody.MaxErrorBytes+1)))
		}
	}))
	defer server.Close()

	transport := NewSSETransport(SSETransportConfig{URL: server.URL, HeartbeatInterval: time.Hour})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := transport.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = transport.Close() }()

	err := transport.Send(ctx, []byte(`{}`))
	assertTooLarge(t, err, httpbody.MaxErrorBytes)
}

func assertTooLarge(t *testing.T, err error, limit int64) {
	t.Helper()
	if err == nil {
		t.Fatal("nil error, want oversized response rejection")
	}
	var tooLarge *httpbody.TooLargeError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("error = %v, want *httpbody.TooLargeError", err)
	}
	if tooLarge.Limit != limit {
		t.Fatalf("limit = %d, want %d", tooLarge.Limit, limit)
	}
}
