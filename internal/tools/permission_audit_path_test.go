package tools

// permission_audit_path_test.go — branch coverage for expandAuditPath.
//
// The main permission_audit_test.go exercises the happy path (absolute
// tempdir path). This file covers the two remaining branches:
//   * leading "~/…" home expansion,
//   * relative-path resolution via filepath.Abs.
//
// Corner cases (no $HOME, unreadable root) are intentionally skipped —
// they exercise OS-level quirks, not our own logic.

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestExpandAuditPath_HomeExpansion(t *testing.T) {
	// On Windows os.UserHomeDir may return paths with backslashes; skip
	// there since the audit path feature is only used on Linux/Darwin
	// in practice (operators run the agent on Unix).
	if runtime.GOOS == "windows" {
		t.Skip("home expansion semantics differ on Windows")
	}

	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no HOME resolvable: %v", err)
	}

	got, err := expandAuditPath("~/logs/audit.jsonl")
	if err != nil {
		t.Fatalf("expandAuditPath: %v", err)
	}
	want := filepath.Join(home, "logs", "audit.jsonl")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestExpandAuditPath_RelativeIsResolved(t *testing.T) {
	// Chdir into a tempdir so the relative path resolves deterministically.
	tmp := t.TempDir()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}

	got, err := expandAuditPath("audit.jsonl")
	if err != nil {
		t.Fatalf("expandAuditPath: %v", err)
	}
	// Must be absolute and live under tmp. EvalSymlinks so macOS /private
	// prefix doesn't trip the test.
	if !filepath.IsAbs(got) {
		t.Errorf("result not absolute: %q", got)
	}
	realTmp, _ := filepath.EvalSymlinks(tmp)
	realGot, _ := filepath.EvalSymlinks(filepath.Dir(got))
	if realGot != realTmp {
		t.Errorf("got dir %q, want under %q", realGot, realTmp)
	}
	if !strings.HasSuffix(got, "audit.jsonl") {
		t.Errorf("missing basename: %q", got)
	}
}

func TestExpandAuditPath_TildeWithoutSlashIsTreatedAsLiteral(t *testing.T) {
	// "~tempfile" (no leading slash after ~) is NOT a home expansion
	// in the narrow semantics documented in permission_audit.go. It
	// should be resolved as-is (relative path) through filepath.Abs.
	tmp := t.TempDir()
	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	_ = os.Chdir(tmp)

	got, err := expandAuditPath("~weirdname")
	if err != nil {
		t.Fatalf("expandAuditPath: %v", err)
	}
	if !filepath.IsAbs(got) {
		t.Errorf("expected absolute path, got %q", got)
	}
	if !strings.Contains(got, "~weirdname") {
		t.Errorf("literal ~ should be preserved in basename; got %q", got)
	}
}

func TestExpandAuditPath_AbsolutePassthrough(t *testing.T) {
	got, err := expandAuditPath("/var/log/ai-agent/audit.jsonl")
	if err != nil {
		t.Fatalf("expandAuditPath: %v", err)
	}
	// Note: Clean may normalize duplicate slashes etc.; compare against Clean.
	want := filepath.Clean("/var/log/ai-agent/audit.jsonl")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
