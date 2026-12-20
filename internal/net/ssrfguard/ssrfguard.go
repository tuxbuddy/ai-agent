// Package ssrfguard provides SSRF defenses for outbound HTTP calls.
//
// Implements standard SSRF guard semantics (block private/loopback/link-local
// ranges and cloud metadata endpoints) for outbound HTTP.
//
// 规则内核委托 oekit/pkg/urlguard（URL 字面量 + 拨号层双关，含 DNS
// rebinding/TOCTOU 端点复核）；本包只保留产品配置形态 Config、主机白名单
// 豁免与既有哨兵 ErrBlockedByGuard 的错误映射。
//
// The guard operates at two layers:
//  1. CheckURL — a cheap pre-flight check that rejects bad schemes and
//     literal private IPs in URLs without touching DNS.
//  2. Dialer   — DNS-aware enforcement applied inside http.Transport's
//     DialContext. This defeats DNS-rebinding: even if the hostname
//     looked public in CheckURL, the resolved address is re-checked at
//     connect time.
package ssrfguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/oekit/pkg/urlguard"
)

// Config controls which address classes the guard allows.
//
// The zero value is "disabled" (Enabled=false) so unconfigured callers
// do not accidentally drop all traffic. Use DefaultConfig() for the
// recommended secure-by-default settings.
type Config struct {
	// Enabled gates the entire guard. When false, Dialer behaves like
	// a plain net.Dialer and CheckURL always returns nil.
	Enabled bool

	// AllowLoopback permits 127.0.0.0/8 and ::1. Required for local MCP
	// servers (http://127.0.0.1:xxxx). Default: true.
	AllowLoopback bool

	// AllowPrivate permits RFC1918 (10/8, 172.16/12, 192.168/16) and
	// IPv6 ULA (fc00::/7). Default: false.
	//
	// Note: CGNAT (100.64/10) is governed by AllowCGNAT, NOT AllowPrivate.
	// This is a deliberate split (Phase 8 / SPEC D1) so an operator can
	// permit RFC1918 corporate intranet access without simultaneously
	// opening up the Alibaba Cloud metadata endpoint at 100.100.100.200.
	AllowPrivate bool

	// AllowCGNAT permits 100.64.0.0/10 (RFC 6598 carrier-grade NAT).
	// Critical to leave OFF on cloud hosts because this range contains
	// the Alibaba Cloud instance-metadata service at 100.100.100.200.
	// Default: false. (Phase 8 / SPEC D1)
	AllowCGNAT bool

	// AllowLinkLocal permits 169.254.0.0/16 and fe80::/10. This is the
	// range containing cloud-metadata services (AWS / GCP / Azure IMDS),
	// so leaving this false is critical for SSRF defense. Default: false.
	AllowLinkLocal bool

	// ExtraAllowHosts is a whitelist of host names (case-insensitive,
	// exact match) that bypass the guard entirely. Intended for
	// enterprise proxies on a private network that the operator has
	// explicitly decided to trust.
	ExtraAllowHosts []string
}

// DefaultConfig returns the recommended secure-by-default configuration:
// loopback on, everything else off, guard enabled.
func DefaultConfig() Config {
	return Config{
		Enabled:        true,
		AllowLoopback:  true,
		AllowPrivate:   false,
		AllowLinkLocal: false,
	}
}

// ErrBlockedByGuard is returned when a URL / address is rejected by the
// SSRF policy. Callers may use errors.Is to distinguish from transient
// network failures.
var ErrBlockedByGuard = errors.New("ssrfguard: blocked by SSRF policy")

// buildGuard 将 Config 映射为 urlguard.Guard：地址类别豁免全部折算为
// 允许网段 / 域名（WithAllowCIDRs / WithAllowDomains），保留 CGNAT 与
// RFC1918 分开授权的语义。
func (cfg Config) buildGuard() (*urlguard.Guard, error) {
	var opts []urlguard.GuardOption
	var cidrs []string
	if cfg.AllowLoopback {
		cidrs = append(cidrs, "127.0.0.0/8", "::1/128")
		opts = append(opts, urlguard.WithAllowDomains("localhost"))
	}
	// upstream WithAllowPrivate 是粗粒度豁免（整组内置网段含 CGNAT 一起
	// 放行，pkg#236 收敛口径）——与 phase8 契约「AllowPrivate 只放 RFC1918、
	// CGNAT 由 AllowCGNAT 单独授权」冲突。改用显式 RFC1918 允许网段表达
	// 同一语义（WithAllowCIDRs 与内置判定同层，拨号面同享）。
	if cfg.AllowPrivate {
		cidrs = append(cidrs,
			"10.0.0.0/8",
			"172.16.0.0/12",
			"192.168.0.0/16",
		)
	}
	if cfg.AllowCGNAT {
		cidrs = append(cidrs, "100.64.0.0/10")
	}
	if cfg.AllowLinkLocal {
		cidrs = append(cidrs, "169.254.0.0/16", "fe80::/10")
	}
	if len(cidrs) > 0 {
		opts = append(opts, urlguard.WithAllowCIDRs(cidrs...))
	}
	return urlguard.New(opts...)
}

// wrapBlocked 统一把 urlguard 拒绝错误映射到本包哨兵（双 %w 保留原链）。
func wrapBlocked(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrBlockedByGuard) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrBlockedByGuard, err)
}

func isHostInAllowList(host string, list []string) bool {
	if len(list) == 0 {
		return false
	}
	h := strings.ToLower(strings.TrimSpace(host))
	for _, entry := range list {
		if strings.EqualFold(strings.TrimSpace(entry), h) {
			return true
		}
	}
	return false
}

// CheckURL performs a pre-flight check on the given URL string. It
// rejects:
//   - non-http(s) schemes (file://, gopher://, ftp://, …)
//   - literal private/link-local/loopback IP addresses (per cfg)
//   - URLs where parsing fails
//
// It does NOT resolve DNS. DNS-level enforcement is performed in Dialer
// for defense against DNS rebinding.
func CheckURL(raw string, cfg Config) error {
	if !cfg.Enabled {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%w: invalid URL: %v", ErrBlockedByGuard, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("%w: scheme %q is not allowed", ErrBlockedByGuard, u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("%w: empty host", ErrBlockedByGuard)
	}
	// Explicit host whitelist wins over everything else.
	if isHostInAllowList(host, cfg.ExtraAllowHosts) {
		return nil
	}
	guard, err := cfg.buildGuard()
	if err != nil {
		return wrapBlocked(err)
	}
	return wrapBlocked(guard.CheckURL(raw))
}

// Dialer returns a DialContext function suitable for http.Transport.
// It resolves the target host, re-checks every returned address against
// the policy, and only dials if all checks pass. This is the primary
// defense against DNS rebinding.
func Dialer(cfg Config) func(ctx context.Context, network, addr string) (net.Conn, error) {
	base := &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	if !cfg.Enabled {
		return base.DialContext
	}
	guard, gerr := cfg.buildGuard()
	var guarded urlguard.DialFunc
	if gerr == nil {
		guarded = guard.DialFunc(base.DialContext)
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if gerr != nil {
			return nil, wrapBlocked(gerr)
		}
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid addr %q: %v", ErrBlockedByGuard, addr, err)
		}
		// Host-level whitelist bypass (operator explicitly trusts this host).
		if isHostInAllowList(host, cfg.ExtraAllowHosts) {
			return base.DialContext(ctx, network, addr)
		}
		conn, err := guarded(ctx, network, addr)
		if err != nil {
			return nil, wrapBlocked(err)
		}
		return conn, nil
	}
}

// HTTPTransport returns a pre-configured *http.Transport wired with
// Dialer(cfg). Callers should use this instead of constructing a bare
// http.Transport when making outbound requests.
func HTTPTransport(cfg Config) *http.Transport {
	return &http.Transport{
		DialContext:           Dialer(cfg),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

// WrapHTTPClient replaces an existing *http.Client's Transport with one
// that enforces cfg, while preserving the client's Timeout and other
// settings. Returns the same client pointer for convenient chaining.
//
// If client is nil a new one is allocated. If client.Transport is
// non-nil, the caller's transport is wrapped: Dialer(cfg) is injected
// as DialContext on a best-effort basis (requires *http.Transport).
func WrapHTTPClient(client *http.Client, cfg Config) *http.Client {
	if client == nil {
		client = &http.Client{}
	}
	if existing, ok := client.Transport.(*http.Transport); ok && existing != nil {
		// Preserve user's TLS config, proxy settings, etc.; only replace
		// DialContext.
		cloned := existing.Clone()
		cloned.DialContext = Dialer(cfg)
		client.Transport = cloned
		return client
	}
	client.Transport = HTTPTransport(cfg)
	return client
}
