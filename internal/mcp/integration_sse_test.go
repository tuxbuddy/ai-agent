//go:build integration
// +build integration

package mcp

import (
	"context"
	"testing"
	"time"
)

// TestSSETransport_RealServer tests SSE transport with a real MCP server
// Run with: go test -tags=integration -run TestSSETransport_RealServer
func TestSSETransport_RealServer(t *testing.T) {
	// Skip if not running integration tests
	t.Skip("Skipping integration test - run with -tags=integration")

	transport := NewSSETransport(SSETransportConfig{
		URL: "http://example.com/mcp/sse",
		Headers: map[string]string{
			"Authorization": "Bearer test-token",
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	err := transport.Connect(ctx)
	if err != nil {
		t.Fatalf("Failed to connect: %v", err)
	}
	defer transport.Close()

	t.Logf("Connected successfully, postURL: %s", transport.postURL)

	// Try to send a message
	testMessage := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"1.0.0"}}}`)

	err = transport.Send(ctx, testMessage)
	if err != nil {
		t.Fatalf("Failed to send message: %v", err)
	}

	t.Log("Message sent successfully")

	// Try to receive response
	resp, err := transport.Receive(ctx)
	if err != nil {
		t.Fatalf("Failed to receive response: %v", err)
	}

	t.Logf("Received response: %s", string(resp))
}
