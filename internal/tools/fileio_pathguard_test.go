// Security tests — file-I/O path guard.
//
// Covers: B2 (path sanitization + dangerous-path deny), B3 (workspace
// root plumbing), B4 (O_NOFOLLOW).

package tools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	appconfig "github.com/tuxbuddy/tuxai-agent/internal/config"
)

// -----------------------------------------------------------------------------
// B2 — Path sanitization + dangerous-path deny for file tools.
// -----------------------------------------------------------------------------

func TestB2_CheckWritePath_RejectsDangerousAbs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX hard-deny list; Windows covered separately")
	}
	// Use a workspace root that deliberately does NOT contain the
	// dangerous paths; the guard must reject them regardless.
	cfg := PathGuardConfig{WorkspaceRoot: t.TempDir()}

	dangerous := []string{
		"/etc/passwd",
		"/etc/shadow",
		"/root/.ssh/authorized_keys",
		"/boot/vmlinuz",
		"/usr/local/bin/evil",
		"/bin/sh",
		"/proc/self/mem",
		"/sys/kernel",
		"/",
	}
	for _, p := range dangerous {
		_, err := CheckWritePath(p, cfg)
		if err == nil {
			t.Fatalf("expected rejection for %q, got nil", p)
		}
		if !errors.Is(err, ErrPathGuardDenied) {
			t.Fatalf("expected ErrPathGuardDenied for %q, got %v", p, err)
		}
	}
}

func TestB2_CheckWritePath_RejectsPathTraversal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX-specific traversal targets")
	}
	root := t.TempDir()
	cfg := PathGuardConfig{WorkspaceRoot: root}

	// Traversal relative to the workspace root must all land in
	// dangerous or out-of-root locations and be denied.
	traversals := []string{
		"../../../etc/passwd",
		"foo/../../../../etc/passwd",
		"./../../../../etc/passwd",
	}
	for _, p := range traversals {
		_, err := CheckWritePath(p, cfg)
		if err == nil {
			t.Fatalf("expected rejection for %q, got nil", p)
		}
	}
}

func TestB2_CheckWritePath_RejectsSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink semantics differ on Windows")
	}
	root := t.TempDir()
	// Construct root/evil -> /etc
	if err := os.Symlink("/etc", filepath.Join(root, "evil")); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	cfg := PathGuardConfig{WorkspaceRoot: root}
	_, err := CheckWritePath(filepath.Join(root, "evil/passwd"), cfg)
	if err == nil {
		t.Fatal("expected symlink escape to be rejected")
	}
}

func TestB2_CheckWritePath_AcceptsInsideRoot(t *testing.T) {
	root := t.TempDir()
	cfg := PathGuardConfig{WorkspaceRoot: root}

	// Nested directory inside root — resolver must accept even though
	// intermediate dirs do not yet exist.
	target := filepath.Join(root, "a", "b", "c.txt")
	cleaned, err := CheckWritePath(target, cfg)
	if err != nil {
		t.Fatalf("unexpected rejection for %q: %v", target, err)
	}
	// CheckWritePath returns the pre-symlink-resolution cleaned abs,
	// so the tempdir path (as the test created it) is what we compare.
	if !strings.HasPrefix(cleaned, filepath.Clean(root)) {
		t.Fatalf("cleaned path %q escaped root %q", cleaned, root)
	}
}

func TestB2_FileWriteHandler_Integration(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX-specific /etc target")
	}
	// Capture mtime of /etc/passwd so we can verify it is NOT
	// modified by the rejected call.
	fi0, err := os.Stat("/etc/passwd")
	if err != nil {
		t.Skipf("/etc/passwd not readable in this env: %v", err)
	}

	root := t.TempDir()
	ctx := WithPathGuard(context.Background(), PathGuardConfig{WorkspaceRoot: root})
	_, err = fileWriteHandler(ctx, map[string]interface{}{
		"file_path": "/etc/passwd",
		"content":   "pwned",
	})
	if err == nil {
		t.Fatal("expected fileWriteHandler to reject /etc/passwd")
	}
	if !strings.Contains(err.Error(), "rejected") && !errors.Is(err, ErrPathGuardDenied) {
		t.Fatalf("expected guard rejection, got %v", err)
	}

	fi1, err := os.Stat("/etc/passwd")
	if err != nil {
		t.Fatalf("post-check stat failed: %v", err)
	}
	if !fi0.ModTime().Equal(fi1.ModTime()) || fi0.Size() != fi1.Size() {
		t.Fatalf("/etc/passwd was modified! before=%v/%d after=%v/%d",
			fi0.ModTime(), fi0.Size(), fi1.ModTime(), fi1.Size())
	}
}

func TestB2_FileReadHandler_BlocksSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink semantics differ on Windows")
	}
	root := t.TempDir()
	// root/evil -> /etc/passwd
	if err := os.Symlink("/etc/passwd", filepath.Join(root, "evil")); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	ctx := WithPathGuard(context.Background(), PathGuardConfig{WorkspaceRoot: root})
	_, err := fileReadHandler(ctx, map[string]interface{}{
		"file_path": filepath.Join(root, "evil"),
	})
	if err == nil {
		t.Fatal("expected fileReadHandler to reject symlink escape to /etc/passwd")
	}
}

func TestB2_SmartEditHandler_BlocksDangerousNewFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX-specific /etc target")
	}
	root := t.TempDir()
	ctx := WithPathGuard(context.Background(), PathGuardConfig{WorkspaceRoot: root})
	_, err := smartEditHandler(ctx, map[string]interface{}{
		"file_path":  "/etc/foo",
		"old_string": "",
		"new_string": "pwn",
	})
	if err == nil {
		t.Fatal("expected smartEditHandler to reject /etc/foo creation")
	}
}

// -----------------------------------------------------------------------------
// B3 — Workspace root plumbing.
// -----------------------------------------------------------------------------

func TestB3_WorkspaceRoot_FromEnv(t *testing.T) {
	t.Setenv("TUXAI_WORKSPACE_ROOT", "/tmp/x")

	var sec appconfig.SecurityConfig
	got := sec.ResolveWorkspaceRoot()
	if got != "/tmp/x" {
		t.Fatalf("expected /tmp/x, got %q", got)
	}
}

func TestB3_WorkspaceRoot_DefaultCwd(t *testing.T) {
	// Ensure the env override is unset so we fall through to cwd.
	t.Setenv("TUXAI_WORKSPACE_ROOT", "")

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}

	var sec appconfig.SecurityConfig
	got := sec.ResolveWorkspaceRoot()
	if got != filepath.Clean(cwd) {
		t.Fatalf("expected %q, got %q", cwd, got)
	}
}

// -----------------------------------------------------------------------------
// B4 — O_NOFOLLOW wired into file writers.
// -----------------------------------------------------------------------------

func TestB4_WriteFileRefusesToFollowSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink semantics differ on Windows")
	}
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.WriteFile(target, []byte("original"), 0o600); err != nil {
		t.Fatalf("seed target: %v", err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}

	ctx := WithPathGuard(context.Background(), PathGuardConfig{WorkspaceRoot: root})
	_, err := fileWriteHandler(ctx, map[string]interface{}{
		"file_path": link,
		"content":   "pwned",
	})
	if err == nil {
		t.Fatal("expected fileWriteHandler to refuse writing through symlink")
	}

	// target must be untouched
	got, rerr := os.ReadFile(target)
	if rerr != nil {
		t.Fatalf("read target: %v", rerr)
	}
	if string(got) != "original" {
		t.Fatalf("target was overwritten via symlink: %q", got)
	}
}

func TestB4_SmartEditRefusesToFollowSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink semantics differ on Windows")
	}
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	if err := os.WriteFile(target, []byte("before"), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}

	ctx := WithPathGuard(context.Background(), PathGuardConfig{WorkspaceRoot: root})
	// Ask smart_edit to replace content via the symlink. OldString
	// matches existing content so it's not routed to createNewFile.
	_, err := smartEditHandler(ctx, map[string]interface{}{
		"file_path":  link,
		"old_string": "before",
		"new_string": "pwned",
	})
	if err == nil {
		t.Fatal("expected smartEditHandler to refuse writing through symlink")
	}

	got, rerr := os.ReadFile(target)
	if rerr != nil {
		t.Fatalf("read target: %v", rerr)
	}
	if string(got) != "before" {
		t.Fatalf("target overwritten via symlink: %q", got)
	}
}
