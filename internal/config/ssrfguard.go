// SSRF guard configuration bridge.
//
// Translates SecurityConfig.SSRFGuard (JSON / env) into a runtime
// ssrfguard.Config value, and provides a single entry point for
// outbound HTTP clients (MCP HTTP / MCP SSE / OpenAI provider) to
// obtain a guarded *http.Transport.

package config

import (
	"net/http"

	"strings"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/net/ssrfguard"
	"github.com/tuxbuddy/tuxai-agent/internal/platform"
)

// BuildSSRFGuardConfig translates SecurityConfig.SSRFGuard (+env overrides)
// into an ssrfguard.Config. Missing / nil configuration resolves to the
// secure-by-default profile.
//
// Environment overrides (take precedence over JSON):
//
//	TUXAI_SSRFGUARD_DISABLE=1          -> Enabled=false (opt-out, not recommended)
//	TUXAI_SSRFGUARD_ALLOW_LOOPBACK=0   -> AllowLoopback=false
//	TUXAI_SSRFGUARD_ALLOW_PRIVATE=1    -> AllowPrivate=true
//	TUXAI_SSRFGUARD_ALLOW_CGNAT=1      -> AllowCGNAT=true (Phase 8 / SPEC D1)
//	TUXAI_SSRFGUARD_ALLOW_LINK_LOCAL=1 -> AllowLinkLocal=true
//	TUXAI_SSRFGUARD_ALLOW_HOSTS=a,b,c  -> appended to ExtraAllowHosts
func BuildSSRFGuardConfig(sec *SecurityConfig) ssrfguard.Config {
	out := ssrfguard.Config{
		Enabled:       true,
		AllowLoopback: true,
	}
	if sec != nil && sec.SSRFGuard != nil {
		out.Enabled = sec.SSRFGuard.ResolveEnabled()
		out.AllowLoopback = sec.SSRFGuard.ResolveAllowLoopback()
		out.AllowPrivate = sec.SSRFGuard.AllowPrivate
		out.AllowCGNAT = sec.SSRFGuard.AllowCGNAT
		out.AllowLinkLocal = sec.SSRFGuard.AllowLinkLocal
		out.ExtraAllowHosts = append([]string(nil), sec.SSRFGuard.ExtraAllowHosts...)
	}

	// Env overrides.
	if v := platform.GetenvCompat("SSRFGUARD_DISABLE"); v == "1" || strings.EqualFold(v, "true") {
		out.Enabled = false
	}
	if v := platform.GetenvCompat("SSRFGUARD_ALLOW_LOOPBACK"); v != "" {
		out.AllowLoopback = !(v == "0" || strings.EqualFold(v, "false"))
	}
	if v := platform.GetenvCompat("SSRFGUARD_ALLOW_PRIVATE"); v == "1" || strings.EqualFold(v, "true") {
		out.AllowPrivate = true
	}
	if v := platform.GetenvCompat("SSRFGUARD_ALLOW_CGNAT"); v == "1" || strings.EqualFold(v, "true") {
		out.AllowCGNAT = true
	}
	if v := platform.GetenvCompat("SSRFGUARD_ALLOW_LINK_LOCAL"); v == "1" || strings.EqualFold(v, "true") {
		out.AllowLinkLocal = true
	}
	if v := platform.GetenvCompat("SSRFGUARD_ALLOW_HOSTS"); v != "" {
		for _, h := range strings.Split(v, ",") {
			h = strings.TrimSpace(h)
			if h != "" {
				out.ExtraAllowHosts = append(out.ExtraAllowHosts, h)
			}
		}
	}

	return out
}

// globalSSRFConfig caches the most recently resolved SSRF config so that
// transports constructed at various points in the app all use the same
// policy. LoadConfig (or test setup) sets it; GuardedHTTPTransport reads it.
//
// We intentionally keep this process-global and unsynchronized: it is
// written at most once during startup and read-only afterwards. Race
// detector callers should set it via SetGlobalSSRFConfig before spawning
// any goroutine that might dial.
var globalSSRFConfig = ssrfguard.Config{
	Enabled:       true,
	AllowLoopback: true,
}

// SetGlobalSSRFConfig installs cfg as the process-wide SSRF policy.
// Called by LoadConfig after parsing settings.
func SetGlobalSSRFConfig(cfg ssrfguard.Config) {
	globalSSRFConfig = cfg
}

// GlobalSSRFConfig returns the current process-wide SSRF policy. Callers
// in MCP / LLM transports use this to construct their *http.Transport.
func GlobalSSRFConfig() ssrfguard.Config {
	return globalSSRFConfig
}

// GuardedHTTPTransport returns an *http.Transport preconfigured with the
// process-wide SSRF guard. Callers should prefer this over constructing
// a bare &http.Transport{} directly.
func GuardedHTTPTransport() *http.Transport {
	return ssrfguard.HTTPTransport(GlobalSSRFConfig())
}

// GuardedHTTPClient builds a client with the given timeout and the
// process-wide SSRF guard. A timeout of 0 means "no client-level
// timeout" (used for streaming MCP transports).
func GuardedHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Transport: GuardedHTTPTransport(),
		Timeout:   timeout,
	}
}

// CheckOutboundURL runs the ssrfguard pre-flight against the
// process-wide policy. It is the SPEC-B1 Layer-1 defense intended
// for callers about to open an HTTP request (LLM provider, MCP
// HTTP / SSE transports): rejecting `file://`, literal RFC1918 /
// link-local / metadata IPs, and bad URL strings BEFORE any DNS
// lookup or socket dial happens.
//
// The dialer-layer guard installed by GuardedHTTPClient still runs
// for every connect (defends against DNS rebinding); CheckOutboundURL
// is the cheap pre-flight that closes the gap between "URL parsed
// from config / LLM output" and "DNS lookup starts". Returns nil
// when the URL is acceptable (or when the guard is disabled),
// otherwise an error wrapping ssrfguard.ErrBlockedByGuard.
func CheckOutboundURL(rawURL string) error {
	return ssrfguard.CheckURL(rawURL, GlobalSSRFConfig())
}
