package mcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestSSETransport_ReceiveNoGoroutineLeakOnCancel verifies that cancelling the
// Receive context unblocks the internal read goroutine instead of leaving it
// blocked on reader.ReadString (issue IK0XOW).
func TestSSETransport_ReceiveNoGoroutineLeakOnCancel(t *testing.T) {
	sessionID := "leak-test-session"

	// Server sends the endpoint event (so Connect succeeds) then holds the
	// connection open without sending any further data, forcing Receive to
	// block inside reader.ReadString.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Fatalf("server does not support flushing")
		}

		fmt.Fprintf(w, "event: endpoint\n")
		fmt.Fprintf(w, "data: /api/messages/?session_id=%s\n\n", sessionID)
		flusher.Flush()

		// Keep the connection open so Receive blocks on the next ReadString.
		// Block long enough that the test never sees a server-side close.
		<-r.Context().Done()
	}))
	defer server.Close()

	transport := NewSSETransport(SSETransportConfig{URL: server.URL})

	connectCtx, cancelConnect := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelConnect()
	if err := transport.Connect(connectCtx); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer transport.Close()

	// Sanity check that the postURL was populated by the endpoint event.
	if !strings.Contains(transport.postURL, sessionID) {
		t.Fatalf("postURL not set after endpoint event: %s", transport.postURL)
	}

	runtime.GC()
	before := runtime.NumGoroutine()

	recvCtx, cancelRecv := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := transport.Receive(recvCtx)
		done <- err
	}()

	// Give Receive time to enter the blocked ReadString goroutine.
	time.Sleep(150 * time.Millisecond)

	// Cancel the context: the fix must close the body so the blocked read
	// goroutine can exit, instead of leaking.
	cancelRecv()

	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("expected Receive to return an error after ctx cancel, got nil")
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("Receive did not return after ctx cancel")
	}

	// Allow the read goroutine to finish unwinding after the body close.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if runtime.NumGoroutine() <= before {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	if got := runtime.NumGoroutine(); got > before {
		t.Fatalf("goroutine leak: before=%d after=%d", before, got)
	}
}
