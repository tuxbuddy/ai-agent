//go:build linux

// Phase 8 path-guard validation tests (Linux-only).
//
// Covers:
//   C1  TOCTOU character-class deny
//   C2  write-side glob deny
//   C3  Linux dangerous RC/dotfile deny on writes
//   C4  Linux dangerous-directory-segment deny on writes
//   C5  isLinuxRootChild deny generalization

package tools

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// phase8Cfg returns a PathGuardConfig pinned to t.TempDir(). Tests then
// know exactly what is "inside the workspace" vs "outside".
func phase8Cfg(t *testing.T) (PathGuardConfig, string) {
	t.Helper()
	root := t.TempDir()
	cfg := PathGuardConfig{WorkspaceRoot: root}
	return cfg, root
}

// ---------------------------------------------------------------------------
// C1  TOCTOU characters
// ---------------------------------------------------------------------------

func TestPathGuard_C1_TOCTOUChars_Write(t *testing.T) {
	cfg, _ := phase8Cfg(t)
	cases := []struct {
		name string
		path string
		want string
	}{
		{"command_substitution", "/tmp/$(echo x)", "path_contains_dollar"},
		{"variable_expansion", "/tmp/${HOME}/x", "path_contains_dollar"},
		{"backtick", "/tmp/`whoami`", "path_contains_backtick"},
		{"newline", "/tmp/a\nb", "path_contains_newline"},
		{"carriage_return", "/tmp/a\rb", "path_contains_newline"},
		{"equals_segment_start", "/tmp/=rg/x", "path_equals_expansion"},
		{"equals_at_root_seg", "=rg", "path_equals_expansion"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CheckWritePath(tc.path, cfg)
			if !errors.Is(err, ErrPathGuardDenied) {
				t.Fatalf("expected ErrPathGuardDenied, got %v", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected reason %q in error, got %v", tc.want, err)
			}
		})
	}
}

func TestPathGuard_C1_TOCTOUChars_Read(t *testing.T) {
	cfg, _ := phase8Cfg(t)
	cfg.AllowReadOutside = true
	_, err := CheckReadPath("/tmp/$(curl x)", cfg)
	if !errors.Is(err, ErrPathGuardDenied) || !strings.Contains(err.Error(), "path_contains_dollar") {
		t.Fatalf("expected path_contains_dollar deny, got %v", err)
	}
}

func TestPathGuard_C1_AllowsLegitimatePath(t *testing.T) {
	cfg, root := phase8Cfg(t)
	target := filepath.Join(root, "foo.txt")
	if _, err := CheckWritePath(target, cfg); err != nil {
		t.Fatalf("legitimate path %q rejected: %v", target, err)
	}
}

// ---------------------------------------------------------------------------
// C2  write-side glob deny
// ---------------------------------------------------------------------------

func TestPathGuard_C2_WriteRejectGlob(t *testing.T) {
	cfg, root := phase8Cfg(t)
	bases := []string{"*.txt", "x?.go", "[abc].txt", "{a,b}.txt"}
	for _, b := range bases {
		t.Run(b, func(t *testing.T) {
			_, err := CheckWritePath(filepath.Join(root, b), cfg)
			if !errors.Is(err, ErrPathGuardDenied) {
				t.Fatalf("expected ErrPathGuardDenied for glob %q, got %v", b, err)
			}
			if !strings.Contains(err.Error(), "write_path_contains_glob") {
				t.Fatalf("expected reason write_path_contains_glob, got %v", err)
			}
		})
	}
	// Reads must NOT be tripped by globs (callers may legitimately
	// pass them to list-style tools elsewhere).
	t.Run("read_glob_allowed", func(t *testing.T) {
		cfg2, root2 := phase8Cfg(t)
		cfg2.AllowReadOutside = true
		_, err := CheckReadPath(filepath.Join(root2, "*.txt"), cfg2)
		if err != nil {
			t.Fatalf("read with glob unexpectedly denied: %v", err)
		}
	})
}

// ---------------------------------------------------------------------------
// C3  dangerous RC files
// ---------------------------------------------------------------------------

func TestPathGuard_C3_DangerousRCFiles(t *testing.T) {
	cfg := PathGuardConfig{}

	denyCases := []string{
		"/tmp/.bashrc",
		"/root/.zshrc",
		"/home/whoever/.gitconfig",
		"/some/path/authorized_keys",
		"/x/.netrc",
	}
	for _, p := range denyCases {
		t.Run(p, func(t *testing.T) {
			_, err := CheckWritePath(p, cfg)
			if !errors.Is(err, ErrPathGuardDenied) {
				t.Fatalf("expected ErrPathGuardDenied, got %v", err)
			}
			if !strings.Contains(err.Error(), "write_dangerous_rc_file") &&
				!strings.Contains(err.Error(), "write_into_dangerous_dir") {
				t.Fatalf("expected RC/dir reason, got %v", err)
			}
		})
	}

	cfg2, root := phase8Cfg(t)
	allow := []string{
		filepath.Join(root, "bashrc.txt"),
		filepath.Join(root, ".bashrc.bak"),
	}
	for _, p := range allow {
		t.Run("allow:"+filepath.Base(p), func(t *testing.T) {
			if _, err := CheckWritePath(p, cfg2); err != nil {
				t.Fatalf("legitimate %q denied: %v", p, err)
			}
		})
	}
}

func TestPathGuard_C3_HomeBashrc(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no HOME available")
	}
	cfg := PathGuardConfig{}
	_, err = CheckWritePath(filepath.Join(home, ".bashrc"), cfg)
	if !errors.Is(err, ErrPathGuardDenied) {
		t.Fatalf("expected ErrPathGuardDenied for $HOME/.bashrc, got %v", err)
	}
	if !strings.Contains(err.Error(), "write_dangerous_rc_file") &&
		!strings.Contains(err.Error(), "write_into_dangerous_dir") {
		t.Fatalf("expected dangerous-write reason, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// C4  dangerous directory segments
// ---------------------------------------------------------------------------

func TestPathGuard_C4_DangerousDirs(t *testing.T) {
	cfg := PathGuardConfig{}

	denyCases := []string{
		"/home/x/proj/.git/config",
		"/home/x/proj/.git/hooks/post-commit",
		"/home/x/.ssh/authorized_keys",
		"/home/x/.claude/settings.json",
		"/home/x/.tuxai_agent/settings.json",
		"/srv/repo/.vscode/launch.json",
		"/opt/proj/.idea/workspace.xml",
	}
	for _, p := range denyCases {
		t.Run(p, func(t *testing.T) {
			_, err := CheckWritePath(p, cfg)
			if !errors.Is(err, ErrPathGuardDenied) {
				t.Fatalf("expected ErrPathGuardDenied, got %v", err)
			}
			if !strings.Contains(err.Error(), "write_into_dangerous_dir") &&
				!strings.Contains(err.Error(), "write_dangerous_rc_file") &&
				!strings.Contains(err.Error(), "write_root_child") {
				t.Fatalf("expected dangerous-write reason, got %v", err)
			}
		})
	}

	cfg2, root := phase8Cfg(t)
	if _, err := CheckWritePath(filepath.Join(root, "git_notes.md"), cfg2); err != nil {
		t.Fatalf("legitimate git_notes.md denied: %v", err)
	}
	if _, err := CheckWritePath(filepath.Join(root, "ignite.txt"), cfg2); err != nil {
		t.Fatalf("legitimate ignite.txt denied: %v", err)
	}
}

// ---------------------------------------------------------------------------
// C5  isLinuxRootChild
// ---------------------------------------------------------------------------

func TestPathGuard_C5_IsLinuxRootChild_Unit(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"/", true},
		{"/etc", true},
		{"/opt", true},
		{"/srv", true},
		{"/mnt", true},
		{"/run", true},
		{"/snap", true},
		{"/home", true},
		{"/media", true},
		{"/tmp", true},
		{"/etc/passwd", false},
		{"/home/u/proj/foo", false},
		{"", false},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			if got := isLinuxRootChild(tc.path); got != tc.want {
				t.Fatalf("isLinuxRootChild(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}
}

func TestPathGuard_C5_RootChildren_Deny(t *testing.T) {
	cfg := PathGuardConfig{}
	deny := []string{"/opt", "/srv", "/mnt", "/run", "/snap", "/home"}
	for _, p := range deny {
		t.Run(p, func(t *testing.T) {
			_, err := CheckWritePath(p, cfg)
			if !errors.Is(err, ErrPathGuardDenied) {
				t.Fatalf("expected ErrPathGuardDenied for %q, got %v", p, err)
			}
		})
	}
}

func TestPathGuard_C5_RootChildren_AllowedInWorkspace(t *testing.T) {
	cfg := PathGuardConfig{WorkspaceRoot: "/tmp"}
	if _, err := CheckWritePath("/tmp/foo", cfg); err != nil {
		t.Fatalf("inside-workspace path /tmp/foo unexpectedly denied: %v", err)
	}
}
