package mcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSSETransport_EndpointEvent(t *testing.T) {
	// Create a mock SSE server that sends an endpoint event
	sessionID := "test-session-123"
	
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			// SSE connection
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("Connection", "keep-alive")
			
			flusher, ok := w.(http.Flusher)
			if !ok {
				t.Fatal("Server does not support flushing")
				return
			}
			
			// Send endpoint event
			fmt.Fprintf(w, "event: endpoint\n")
			fmt.Fprintf(w, "data: /api/messages/?session_id=%s\n\n", sessionID)
			flusher.Flush()
			
			// Keep connection open briefly
			time.Sleep(100 * time.Millisecond)
		} else if r.Method == "POST" {
			// Message endpoint - check session ID
			if !strings.Contains(r.URL.String(), sessionID) {
				t.Errorf("Expected session ID in URL, got: %s", r.URL.String())
			}
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()
	
	// Create SSE transport
	transport := NewSSETransport(SSETransportConfig{
		URL: server.URL,
	})
	
	// Connect
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	
	err := transport.Connect(ctx)
	if err != nil {
		t.Fatalf("Failed to connect: %v", err)
	}
	defer transport.Close()
	
	// Verify postURL was set correctly
	expectedPostURL := server.URL + "/api/messages/?session_id=" + sessionID
	if transport.postURL != expectedPostURL {
		t.Errorf("Expected postURL %s, got %s", expectedPostURL, transport.postURL)
	}
}

func TestSSETransport_BaseURLParsing(t *testing.T) {
	tests := []struct {
		url         string
		expectedBase string
	}{
		{"http://example.com/mcp/sse", "http://example.com"},
		{"https://api.example.com:8080/v1/mcp/sse", "https://api.example.com:8080"},
		{"http://localhost:3000/sse", "http://localhost:3000"},
	}
	
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			transport := NewSSETransport(SSETransportConfig{
				URL: tt.url,
			})
			
			if transport.baseURL != tt.expectedBase {
				t.Errorf("Expected baseURL %s, got %s", tt.expectedBase, transport.baseURL)
			}
		})
	}
}
