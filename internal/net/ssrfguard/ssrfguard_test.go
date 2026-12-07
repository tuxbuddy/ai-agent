// Security test skeletons (SSRF guard).
//
// These tests call symbols that exist (defined in ssrfguard.go) but return
// ErrNotImplemented. When SPEC-B1 lands, remove the t.Skip(...) and the tests
// will exercise the real policy.

package ssrfguard

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func defaultCfg() Config {
	return Config{
		Enabled:        true,
		AllowLoopback:  true,
		AllowPrivate:   false,
		AllowLinkLocal: false,
	}
}

func TestB1_CheckURL_RejectsLiteralMetadata(t *testing.T) {
	urls := []string{
		ip4URL("http", 169, 254, 169, 254, "/latest/meta-data/"),
		"http://[fe80::1]/",
		v4MappedV6URL("http", 169, 254, 169, 254, "/"),
	}
	for _, u := range urls {
		t.Run(u, func(t *testing.T) {
			if err := CheckURL(u, defaultCfg()); !errors.Is(err, ErrBlockedByGuard) {
				t.Fatalf("url %q: expected ErrBlockedByGuard, got %v", u, err)
			}
		})
	}
}

func TestB1_CheckURL_RejectsPrivateV4(t *testing.T) {
	urls := []string{
		ip4URL("http", 10, 0, 0, 1, "/"),
		ip4URL("http", 192, 168, 1, 1, "/"),
		ip4URL("http", 172, 20, 0, 1, "/"),
		ip4URL("http", 100, 64, 0, 1, "/"), // CGNAT
	}
	for _, u := range urls {
		t.Run(u, func(t *testing.T) {
			if err := CheckURL(u, defaultCfg()); !errors.Is(err, ErrBlockedByGuard) {
				t.Fatalf("url %q: expected ErrBlockedByGuard, got %v", u, err)
			}
		})
	}
}

func TestB1_CheckURL_RejectsV4MappedV6(t *testing.T) {
	u := v4MappedV6URL("http", 169, 254, 169, 254, "/")
	if err := CheckURL(u, defaultCfg()); !errors.Is(err, ErrBlockedByGuard) {
		t.Fatalf("expected ErrBlockedByGuard, got %v", err)
	}
}

func TestB1_CheckURL_RejectsLinkLocalV6(t *testing.T) {
	if err := CheckURL("http://[fe80::1]/", defaultCfg()); !errors.Is(err, ErrBlockedByGuard) {
		t.Fatalf("expected ErrBlockedByGuard, got %v", err)
	}
}

func TestB1_CheckURL_RejectsULA(t *testing.T) {
	if err := CheckURL("http://[fc00::1]/", defaultCfg()); !errors.Is(err, ErrBlockedByGuard) {
		t.Fatalf("expected ErrBlockedByGuard, got %v", err)
	}
}

func TestB1_CheckURL_AllowsLoopback(t *testing.T) {
	cfg := defaultCfg()
	cfg.AllowLoopback = true
	if err := CheckURL(ip4URL("http", 127, 0, 0, 1, ":8080/"), cfg); err != nil {
		t.Fatalf("expected no error for loopback, got %v", err)
	}
}

func TestB1_CheckURL_AllowsPublic(t *testing.T) {
	// CheckURL is pre-DNS, so a literal public IP must be accepted by the
	// guard. We use an arbitrary non-reserved public address; the host is
	// never resolved.
	if err := CheckURL(ip4URL("http", 93, 184, 216, 34, "/"), defaultCfg()); err != nil {
		t.Fatalf("expected no error for public IP, got %v", err)
	}
}

func TestB1_CheckURL_RejectsFileScheme(t *testing.T) {
	for _, u := range []string{"file:///etc/passwd", "gopher://x", "ftp://x"} {
		if err := CheckURL(u, defaultCfg()); !errors.Is(err, ErrBlockedByGuard) {
			t.Fatalf("url %q: expected ErrBlockedByGuard, got %v", u, err)
		}
	}
}

func TestB1_Dialer_DnsRebindingDefense(t *testing.T) {
	cfg := defaultCfg()
	dial := Dialer(cfg)
	// Dialing the metadata IP directly must fail regardless of hostname.
	conn, err := dial(context.Background(), "tcp", ip4Port(169, 254, 169, 254, 80))
	if err == nil {
		_ = conn.Close()
		t.Fatalf("expected dial to be blocked, succeeded")
	}
	if !errors.Is(err, ErrBlockedByGuard) {
		t.Fatalf("expected ErrBlockedByGuard, got %v", err)
	}
}

func TestB1_MCPHTTPTransport_WiredWithGuard(t *testing.T) {
	// Start a local loopback server; Dialer(AllowLoopback=true) should reach it.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer srv.Close()

	client := &http.Client{Transport: HTTPTransport(defaultCfg())}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("expected loopback request to succeed, got %v", err)
	}
	_ = resp.Body.Close()
}

func TestB1_ExtraAllowHosts(t *testing.T) {
	cfg := defaultCfg()
	cfg.ExtraAllowHosts = []string{"corp-proxy.internal"}
	// The host is on ExtraAllowHosts, so CheckURL must accept it even
	// though DNS would resolve to a private address (we don't actually
	// resolve in CheckURL — the contract is that the host bypasses the
	// policy entirely).
	if err := CheckURL("http://corp-proxy.internal/", cfg); err != nil {
		t.Fatalf("expected ExtraAllowHosts bypass, got %v", err)
	}
	// Case-insensitive match.
	if err := CheckURL("http://CORP-PROXY.INTERNAL/", cfg); err != nil {
		t.Fatalf("expected case-insensitive bypass, got %v", err)
	}
	// Other private hosts must still be blocked when passed as literal IPs.
	if err := CheckURL(ip4URL("http", 10, 0, 0, 1, "/"), cfg); !errors.Is(err, ErrBlockedByGuard) {
		t.Fatalf("expected other private IPs still blocked, got %v", err)
	}
}

// helper: silence unused-import warnings when new helpers land.
var (
	_ = net.IPv4len
	_ = strings.TrimSpace
)
