package tools

import (
	"strings"
	"testing"
)

// Phase 2: verify that every BashPermissionChecker.Check path produces
// a well-formed decision with a non-empty reason & path. This is the
// contract the audit log relies on.
func TestBashPermissions_AuditContract(t *testing.T) {
	checker := NewBashPermissionChecker(nil, false)

	samples := []struct {
		cmd      string
		wantPath BashDecisionPath
	}{
		{"ls -la", PathReadOnlyAllow},
		{"rm -rf /tmp/foo", PathDefaultAsk},
		// eval is caught by bash_security (severe): expect security_block.
		// (If the severity classification changes in the future, this case
		//  may legitimately shift to default_ask; update accordingly.)
	}
	for _, tc := range samples {
		t.Run(tc.cmd, func(t *testing.T) {
			dec := checker.Check(tc.cmd, false)
			if dec.Path != tc.wantPath {
				t.Errorf("cmd %q: path=%s want %s", tc.cmd, dec.Path, tc.wantPath)
			}
			if dec.Reason == "" {
				t.Errorf("cmd %q: empty reason", tc.cmd)
			}
		})
	}

	// Smoke-test the helpers behind the audit log itself.
	if h := hashCommand("ls"); len(h) != 12 {
		t.Errorf("hashCommand len=%d, want 12", len(h))
	}
	if h := hashCommand(""); len(h) != 12 {
		t.Errorf("hashCommand empty len=%d, want 12", len(h))
	}
	if hashCommand("a") == hashCommand("b") {
		t.Errorf("hashCommand should differ for different inputs")
	}

	if p := previewCommand("short cmd"); p != "short cmd" {
		t.Errorf("previewCommand short: got %q", p)
	}
	long := strings.Repeat("x", 200)
	p := previewCommand(long)
	// 64 runes + the ellipsis marker we appended.
	if !strings.HasSuffix(p, "…") {
		t.Errorf("previewCommand long: expected truncation marker; got %q", p)
	}
	if n := len([]rune(p)); n != 65 {
		t.Errorf("previewCommand long: rune count=%d, want 65", n)
	}
	// Whitespace collapse.
	if p := previewCommand("foo\n\n\tbar"); p != "foo bar" {
		t.Errorf("previewCommand whitespace: got %q", p)
	}
}
