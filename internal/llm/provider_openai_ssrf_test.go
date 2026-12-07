package llm

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/net/ssrfguard"
)

// SPEC-B1 Layer 1 contract for the OpenAI-compatible provider.
//
// Goal: prove that a maliciously-configured base_url (literal cloud
// metadata IP, RFC1918, file:// scheme, malformed URL) is rejected
// BEFORE any DNS lookup or socket dial. The dialer-layer guard
// (HTTPTransport) catches the same things at connect time, but a
// pre-flight failure gives the operator a much clearer error and
// avoids leaking the request body to whatever happens to live at the
// blocked address.
//
// All cases below use SendMessage on a freshly-built client. We don't
// need a running server because the SSRF guard must short-circuit
// before any HTTP I/O is attempted.

func TestOpenAI_SSRFPreflight_BlocksMetadataIPv4(t *testing.T) {
	assertOpenAIBlocked(t, ip4URL("http", 169, 254, 169, 254, "/v1")) // AWS / GCP / Azure IMDS
}

func TestOpenAI_SSRFPreflight_BlocksAlibabaMetadata(t *testing.T) {
	assertOpenAIBlocked(t, ip4URL("http", 100, 100, 100, 200, "/v1")) // Alibaba Cloud IMDS (CGNAT)
}

func TestOpenAI_SSRFPreflight_BlocksRFC1918(t *testing.T) {
	assertOpenAIBlocked(t, ip4URL("http", 10, 0, 0, 1, "/v1"))
	assertOpenAIBlocked(t, ip4URL("http", 192, 168, 1, 1, "/v1"))
	assertOpenAIBlocked(t, ip4URL("http", 172, 16, 0, 1, "/v1"))
}

func TestOpenAI_SSRFPreflight_BlocksLinkLocalIPv6(t *testing.T) {
	assertOpenAIBlocked(t, "http://[fe80::1]/v1")
}

func TestOpenAI_SSRFPreflight_BlocksFileScheme(t *testing.T) {
	assertOpenAIBlocked(t, "file:///etc/passwd")
}

func TestOpenAI_SSRFPreflight_BlocksGopher(t *testing.T) {
	assertOpenAIBlocked(t, "gopher://example.com/_x")
}

// Streaming path goes through makeStreamingAPICall — same pre-flight
// must fire there too.
func TestOpenAI_SSRFPreflight_BlocksStream(t *testing.T) {
	c := newClient(t, ip4URL("http", 169, 254, 169, 254, "/v1"))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	ch, err := c.SendMessageStream(ctx, &SendMessageParams{
		Message: []Part{{Text: "hi"}},
	})
	if err != nil {
		// Pre-flight may fail synchronously or via the first event.
		assertSSRFErr(t, "SendMessageStream sync error", err)
		return
	}

	select {
	case ev, ok := <-ch:
		if !ok {
			t.Fatal("stream channel closed without producing an event")
		}
		if ev.Type != StreamEventError {
			t.Fatalf("expected StreamEventError, got type=%v", ev.Type)
		}
		assertSSRFErr(t, "stream event", ev.Error)
	case <-ctx.Done():
		t.Fatal("timed out waiting for blocked stream event")
	}
}

// --- helpers -------------------------------------------------------

func newClient(t *testing.T, baseURL string) *OpenAIClient {
	t.Helper()
	c, err := NewOpenAIClient(&OpenAIConfig{
		APIKey:  "test-key", // bypasses validation, value is irrelevant
		BaseURL: baseURL,
		Model:   "gpt-4-turbo",
	})
	if err != nil {
		t.Fatalf("NewOpenAIClient(%q): %v", baseURL, err)
	}
	return c
}

func assertOpenAIBlocked(t *testing.T, baseURL string) {
	t.Helper()
	c := newClient(t, baseURL)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := c.SendMessage(ctx, &SendMessageParams{
		Message: []Part{{Text: "hi"}},
	})
	if err == nil {
		t.Fatalf("SendMessage(%s) returned nil error, want SSRF block", baseURL)
	}
	assertSSRFErr(t, "SendMessage("+baseURL+")", err)
}

// assertSSRFErr verifies err wraps the canonical SSRF guard error.
// The wrapping happens at two layers (provider's "blocked by SSRF
// guard" wrapper around ssrfguard.ErrBlockedByGuard); errors.Is
// must traverse both.
func assertSSRFErr(t *testing.T, label string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: nil error, want SSRF block", label)
	}
	if !errors.Is(err, ssrfguard.ErrBlockedByGuard) {
		t.Fatalf("%s: error %q does not wrap ssrfguard.ErrBlockedByGuard", label, err)
	}
	// The pre-flight wrapper says "blocked by SSRF guard"; defend
	// against accidentally rewording it without updating callers.
	if !strings.Contains(err.Error(), "SSRF guard") {
		t.Errorf("%s: error message %q lost the 'SSRF guard' marker", label, err)
	}
}
