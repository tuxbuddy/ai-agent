package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/net/ssrfguard"
)

// SPEC-B1 Layer 1 contract for the MCP HTTP / SSE transports. The
// dialer-layer guard already catches private / metadata IPs at
// connect time; these tests pin the *pre-flight* path so a
// misconfigured (or attacker-supplied, in the SSE case) URL fails
// loudly with a clear "blocked by SSRF guard" message instead of a
// generic dial timeout.

// --- HTTP transport: configured URL is checked at Connect time --------

func TestHTTPTransport_SSRFPreflight_BlocksMetadataIPv4(t *testing.T) {
	assertHTTPConnectBlocked(t, ip4URL("http", 169, 254, 169, 254, "/mcp"))
}

func TestHTTPTransport_SSRFPreflight_BlocksAlibabaMetadata(t *testing.T) {
	assertHTTPConnectBlocked(t, ip4URL("http", 100, 100, 100, 200, "/mcp"))
}

func TestHTTPTransport_SSRFPreflight_BlocksRFC1918(t *testing.T) {
	assertHTTPConnectBlocked(t, ip4URL("http", 10, 20, 30, 40, "/mcp"))
}

func TestHTTPTransport_SSRFPreflight_BlocksFileScheme(t *testing.T) {
	assertHTTPConnectBlocked(t, "file:///tmp/mcp.sock")
}

// --- SSE transport: configured stream URL is checked at Connect time --

func TestSSETransport_SSRFPreflight_BlocksMetadataIPv4(t *testing.T) {
	assertSSEConnectBlocked(t, ip4URL("http", 169, 254, 169, 254, "/mcp"))
}

func TestSSETransport_SSRFPreflight_BlocksLinkLocalIPv6(t *testing.T) {
	assertSSEConnectBlocked(t, "http://[fe80::1]/mcp")
}

func TestSSETransport_SSRFPreflight_BlocksFileScheme(t *testing.T) {
	assertSSEConnectBlocked(t, "file:///etc/mcp.sock")
}

// --- SSE transport: server-supplied postURL re-checked on every Send --
//
// This is the high-risk scenario the dialer alone cannot fully guard
// against from the operator's perspective: the SSE endpoint event lets
// the server pick the URL the agent will POST to. A malicious server
// that returns a metadata URL must be refused at the transport
// boundary, NOT silently sent the next message.

func TestSSETransport_SendRejectsAttackerControlledPostURL(t *testing.T) {
	transport := NewSSETransport(SSETransportConfig{URL: "http://example.com/sse"})
	// Bypass the network handshake — we want to test Send in isolation.
	transport.connected = true
	transport.postURL = ip4URL("http", 169, 254, 169, 254, "/post")

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	err := transport.Send(ctx, []byte(`{"jsonrpc":"2.0","method":"ping"}`))
	assertSSRFErr(t, "SSETransport.Send(metadata postURL)", err)
}

func TestSSETransport_SendRejectsRFC1918PostURL(t *testing.T) {
	transport := NewSSETransport(SSETransportConfig{URL: "http://example.com/sse"})
	transport.connected = true
	transport.postURL = ip4URL("http", 10, 0, 0, 5, "/post")

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	err := transport.Send(ctx, []byte(`{}`))
	assertSSRFErr(t, "SSETransport.Send(rfc1918 postURL)", err)
}

// --- helpers ----------------------------------------------------------

func assertHTTPConnectBlocked(t *testing.T, url string) {
	t.Helper()
	transport := NewHTTPTransport(HTTPTransportConfig{URL: url})
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	err := transport.Connect(ctx)
	assertSSRFErr(t, "HTTPTransport.Connect("+url+")", err)
	if transport.IsConnected() {
		t.Errorf("HTTPTransport(%s) reports connected after a blocked Connect", url)
	}
}

func assertSSEConnectBlocked(t *testing.T, url string) {
	t.Helper()
	transport := NewSSETransport(SSETransportConfig{URL: url})
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	err := transport.Connect(ctx)
	assertSSRFErr(t, "SSETransport.Connect("+url+")", err)
}

func assertSSRFErr(t *testing.T, label string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: nil error, want SSRF block", label)
	}
	if !errors.Is(err, ssrfguard.ErrBlockedByGuard) {
		t.Fatalf("%s: error %q does not wrap ssrfguard.ErrBlockedByGuard", label, err)
	}
	if !strings.Contains(err.Error(), "SSRF guard") {
		t.Errorf("%s: error message %q lost the 'SSRF guard' marker", label, err)
	}
}
