//go:build linux

// Phase 8 security-alignment spec tests for SSRF guard (SPEC D1).
//
// Verifies that the carrier-grade NAT range (RFC 6598) — which contains
// the Alibaba Cloud instance-metadata endpoint — is:
//
//   1. blocked by default,
//   2. blocked even when AllowPrivate=true (so granting RFC1918 access
//      does not implicitly leak metadata access),
//   3. allowed only when AllowCGNAT is explicitly enabled.

package ssrfguard

import (
	"errors"
	"testing"
)

// d1BlockedAddrs: under defaultCfg() these IPs MUST be rejected.
func d1BlockedAddrs() []string {
	return []string{
		ip4(100, 64, 0, 1),
		ip4(100, 100, 100, 200), // Alibaba Cloud metadata endpoint
		ip4(100, 127, 255, 254),
	}
}

// d1BoundaryAllowed: addresses just outside CGNAT — must NOT be blocked
// by the CGNAT rule. They are still subject to other classification, but
// because they are public IPv4 default cfg should allow them.
func d1BoundaryAllowed() []string {
	return []string{
		ip4(100, 63, 255, 255), // 100.63 is public (not CGNAT)
		ip4(100, 128, 0, 0),    // 100.128 is public (not CGNAT)
	}
}

func TestSSRFGuard_D1_CGNAT_BlockedByDefault(t *testing.T) {
	for _, ip := range d1BlockedAddrs() {
		t.Run(ip, func(t *testing.T) {
			if err := CheckURL("http://"+ip+"/", defaultCfg()); !errors.Is(err, ErrBlockedByGuard) {
				t.Fatalf("ip %s: expected ErrBlockedByGuard, got %v", ip, err)
			}
		})
	}
}

func TestSSRFGuard_D1_CGNAT_NotImplicitlyAllowedByPrivate(t *testing.T) {
	cfg := defaultCfg()
	cfg.AllowPrivate = true // grant RFC1918 only — CGNAT must remain blocked.
	for _, ip := range d1BlockedAddrs() {
		t.Run(ip, func(t *testing.T) {
			err := CheckURL("http://"+ip+"/", cfg)
			if !errors.Is(err, ErrBlockedByGuard) {
				t.Fatalf("ip %s under AllowPrivate=true: expected ErrBlockedByGuard, got %v", ip, err)
			}
		})
	}
}

func TestSSRFGuard_D1_CGNAT_AllowedWhenExplicit(t *testing.T) {
	cfg := defaultCfg()
	cfg.AllowCGNAT = true
	for _, ip := range d1BlockedAddrs() {
		t.Run(ip, func(t *testing.T) {
			if err := CheckURL("http://"+ip+"/", cfg); err != nil {
				t.Fatalf("ip %s under AllowCGNAT=true: expected nil, got %v", ip, err)
			}
		})
	}
}

func TestSSRFGuard_D1_CGNAT_BoundaryRanges(t *testing.T) {
	// AllowPrivate=true: only the CGNAT rule should still block CGNAT IPs
	// (covered above). Here we verify that addresses just outside CGNAT
	// are NOT mis-classified — under default cfg they should be treated
	// as public and allowed.
	for _, ip := range d1BoundaryAllowed() {
		t.Run(ip, func(t *testing.T) {
			if err := CheckURL("http://"+ip+"/", defaultCfg()); err != nil {
				t.Fatalf("boundary ip %s: expected nil, got %v", ip, err)
			}
		})
	}
}
