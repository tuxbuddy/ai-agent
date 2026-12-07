package mcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// TestSSETransport_ReconnectRetriesThenSucceeds verifies that Reconnect
// retries with exponential backoff and eventually connects once the
// server becomes available (issue IJZQ9B).
func TestSSETransport_ReconnectRetriesThenSucceeds(t *testing.T) {
	var attempts int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&attempts, 1)
		if n < 3 {
			// First two attempts fail.
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
			return
		}
		writeSSEEndpoint(w, "session-reconnect")
	}))
	defer server.Close()

	transport := NewSSETransport(SSETransportConfig{
		URL:                  server.URL,
		MaxReconnectInterval: 50 * time.Millisecond,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := transport.Reconnect(ctx); err != nil {
		t.Fatalf("Reconnect failed: %v", err)
	}
	defer transport.Close()

	if got := atomic.LoadInt32(&attempts); got < 3 {
		t.Fatalf("expected >=3 server attempts, got %d", got)
	}
	if !transport.IsConnected() {
		t.Fatalf("expected connected after reconnect")
	}
}

// TestSSETransport_ReconnectStopsOnContextCancel verifies Reconnect
// gives up (without spinning forever) when ctx is cancelled.
func TestSSETransport_ReconnectStopsOnContextCancel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	transport := NewSSETransport(SSETransportConfig{
		URL:                  server.URL,
		MaxReconnectInterval: 200 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(context.Background())
	// Cancel shortly after Reconnect starts so it should bail out during
	// a backoff wait rather than run until the test timeout.
	go func() {
		time.Sleep(120 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	err := transport.Reconnect(ctx)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatalf("expected Reconnect to return ctx error, got nil")
	}
	// Should return well before this guard timeout.
	if elapsed > 2*time.Second {
		t.Fatalf("Reconnect took too long to honour cancellation: %s", elapsed)
	}
}

// TestSSETransport_HeartbeatTriggersReconnectOnStaleStream verifies the
// keep-alive watcher detects a stale stream (no data for 2x interval)
// and automatically reconnects (issue IJZQ9B).
func TestSSETransport_HeartbeatTriggersReconnectOnStaleStream(t *testing.T) {
	var conns int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&conns, 1)
		writeSSEEndpoint(w, "session-hb")
		// Hold the connection open without sending further data so the
		// stream goes stale from the client's perspective.
		<-r.Context().Done()
	}))
	defer server.Close()

	transport := NewSSETransport(SSETransportConfig{
		URL:               server.URL,
		HeartbeatInterval: 40 * time.Millisecond, // stale threshold 80ms
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := transport.Connect(ctx); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer transport.Close()

	// Wait long enough for at least one heartbeat-driven reconnect.
	deadline := time.Now().Add(800 * time.Millisecond)
	for time.Now().Before(deadline) {
		if atomic.LoadInt32(&conns) >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	if got := atomic.LoadInt32(&conns); got < 2 {
		t.Fatalf("expected heartbeat to trigger reconnect (>=2 conns), got %d", got)
	}
}

// writeSSEEndpoint sends the MCP SSE 'endpoint' event and flushes, so
// the client's waitForEndpoint can complete.
func writeSSEEndpoint(w http.ResponseWriter, sessionID string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, ok := w.(http.Flusher)
	if !ok {
		return
	}
	fmt.Fprintf(w, "event: endpoint\n")
	fmt.Fprintf(w, "data: /api/messages/?session_id=%s\n\n", sessionID)
	flusher.Flush()
}
