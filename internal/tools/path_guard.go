// Package tools — path guard for file-I/O handlers (SPEC-B2 / B3).
//
// Goals:
//   - Normalize caller-supplied file paths (expand "~", resolve against
//     WorkspaceRoot, Clean, make absolute).
//   - Reject paths that escape the configured workspace (via string
//     traversal OR via symlink) unless explicitly allow-listed.
//   - Reject a hard list of "never-writable" absolute paths that no config
//     can re-enable (/, /etc, /boot, ...).
//
// The guard is intentionally conservative: on ambiguity we deny. Callers
// must translate the returned error into a tool-level "permission denied"
// response; the guard itself never prints to stdout/stderr.
package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ErrPathGuardDenied is returned by CheckReadPath / CheckWritePath when a
// path fails the guard. Callers can errors.Is() against it to distinguish
// security rejections from transient I/O errors.
var ErrPathGuardDenied = errors.New("path guard denied")

// PathGuardConfig governs path-guard behavior. Construct via
// config.BuildPathGuardConfig (B3) or populate directly in tests.
type PathGuardConfig struct {
	// WorkspaceRoot is the mandatory boundary: writes must resolve
	// inside WorkspaceRoot (after symlink resolution) unless covered
	// by AllowOutsideRoots. An empty WorkspaceRoot disables the root
	// check — tests and legacy callers MAY use this, but production
	// config plumbing (B3) always fills it.
	WorkspaceRoot string

	// AllowOutsideRoots is a list of absolute path prefixes that are
	// treated as "inside" even though they are outside WorkspaceRoot
	// (e.g., "/tmp"). Each entry is Clean+Abs'd before comparison.
	AllowOutsideRoots []string

	// DenyAbsolutePaths is an extra deny list appended to the built-in
	// dangerous list. Matched by path-prefix (after filepath.Clean).
	DenyAbsolutePaths []string

	// AllowReadOutside relaxes the workspace boundary for *reads* only.
	// Writes are always bounded. Default false.
	AllowReadOutside bool
}

// dangerousAbsolutePaths is the hard deny list. Configuration cannot
// widen these — they represent paths that no reasonable workspace agent
// should ever write to. Matches are exact OR ancestor (with path-segment
// boundary) to avoid false positives like "/etcher/foo".
// dangerousAbsolutePathsLinux 是 Linux 的 POSIX 硬禁清单。
var dangerousAbsolutePathsLinux = []string{
	"/",
	"/bin",
	"/boot",
	"/dev",
	"/etc",
	"/lib",
	"/lib32",
	"/lib64",
	"/libx32",
	"/proc",
	"/root",
	"/sbin",
	"/sys",
	"/usr",
	"/var",
}

// dangerousAbsolutePathsDarwin 是 darwin 的硬禁清单。语义与 Linux 一致
// （/boot /root 等即使不存在也保持词法拒绝，防止跨平台行为分叉），仅两处差异：
//   - 不列 /var：darwin 的每用户临时区在 /var/folders（解析后
//     /private/var/folders），列入会把 t.TempDir() 工作区整体误伤；
//   - 追加 darwin 特有系统区：/System、/Library、/private/etc、/private/var/root。
var dangerousAbsolutePathsDarwin = []string{
	"/",
	"/bin",
	"/boot",
	"/dev",
	"/etc",
	"/lib",
	"/lib32",
	"/lib64",
	"/libx32",
	"/Library",
	"/proc",
	"/private/etc",
	"/private/var/root",
	"/root",
	"/sbin",
	"/sys",
	"/System",
	"/usr",
}

// dangerousAbsolutePaths 按 GOOS 选择硬禁清单。
var dangerousAbsolutePaths = func() []string {
	if runtime.GOOS == "darwin" {
		return dangerousAbsolutePathsDarwin
	}
	return dangerousAbsolutePathsLinux
}()

// windowsDangerousPrefixes are hard-denied on Windows. Case-insensitive
// prefix match.
var windowsDangerousPrefixes = []string{
	`C:\`,
	`C:\Windows`,
	`C:\Program Files`,
	`C:\Program Files (x86)`,
	`C:\ProgramData`,
}

// IsDangerousAbsolutePath reports whether abs falls in the hard deny list.
// abs must already be absolute + filepath.Clean'd. It returns true for:
//   - exact match of a dangerous root (e.g., "/" or "/etc")
//   - any descendant of a dangerous root (e.g., "/etc/passwd", "/boot/x")
//   - on non-Windows: a path that equals $HOME exactly (but not its
//     descendants — those are covered by the workspace boundary)
//   - on Windows: any path under a well-known system prefix
func IsDangerousAbsolutePath(abs string) bool {
	if abs == "" {
		return false
	}

	if runtime.GOOS == "windows" {
		lower := strings.ToLower(abs)
		// Exact C:\ (drive root) — dangerous.
		if lower == `c:\` {
			return true
		}
		for _, p := range windowsDangerousPrefixes {
			pl := strings.ToLower(p)
			if lower == pl || strings.HasPrefix(lower, pl+`\`) {
				return true
			}
		}
		return false
	}

	// POSIX hard list.
	for _, root := range dangerousAbsolutePaths {
		if abs == root {
			return true
		}
		// Special-case "/" to avoid matching every absolute path via
		// the prefix check below (HasPrefix(abs, "/") is always true).
		if root == "/" {
			continue
		}
		if strings.HasPrefix(abs, root+"/") {
			return true
		}
	}

	// $HOME exact match (dir itself). Sub-paths of $HOME are NOT
	// rejected here — they are the common case for agents; workspace
	// root enforcement handles the rest.
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cleanHome := filepath.Clean(home)
		if abs == cleanHome {
			return true
		}
	}

	return false
}

// normalizeInputPath performs the pre-guard rewrite:
//   - expand a leading "~" to $HOME
//   - if relative, resolve against WorkspaceRoot (or Getwd as fallback)
//   - filepath.Clean
//
// It does NOT resolve symlinks — that is done later, after we have an
// absolute path to check against the workspace.
func normalizeInputPath(p string, cfg PathGuardConfig) (string, error) {
	if p == "" {
		return "", fmt.Errorf("%w: empty path", ErrPathGuardDenied)
	}

	// Expand leading ~ (~/foo or just ~).
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", fmt.Errorf("%w: cannot expand ~: %v", ErrPathGuardDenied, err)
		}
		if p == "~" {
			p = home
		} else {
			p = filepath.Join(home, p[2:])
		}
	}

	// Make absolute.
	if !filepath.IsAbs(p) {
		base := cfg.WorkspaceRoot
		if base == "" {
			cwd, err := os.Getwd()
			if err != nil {
				return "", fmt.Errorf("%w: cannot determine cwd: %v", ErrPathGuardDenied, err)
			}
			base = cwd
		}
		p = filepath.Join(base, p)
	}

	return filepath.Clean(p), nil
}

// resolveAgainstSymlinks returns the fully symlink-resolved absolute
// path if it (or its parent directory) exists. If the final component
// does not yet exist (common for writes — the file is about to be
// created), it resolves the deepest existing ancestor and appends the
// remaining components verbatim. The returned path is what we compare
// against workspace/deny boundaries.
func resolveAgainstSymlinks(abs string) (string, error) {
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(resolved), nil
	}

	// Walk up until we find an existing ancestor.
	dir := abs
	var tail []string
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			// Reached filesystem root without finding an existing
			// component; fall back to the original (already Clean'd)
			// path — the deny checks below still apply lexically.
			return abs, nil
		}
		if _, err := os.Lstat(parent); err == nil {
			resolvedParent, err := filepath.EvalSymlinks(parent)
			if err != nil {
				// Parent exists but EvalSymlinks failed — conservative
				// fallback to the lexical path.
				return abs, nil
			}
			// Prepend in reverse: tail currently holds children
			// popped while walking up.
			tail = append([]string{filepath.Base(dir)}, tail...)
			return filepath.Clean(filepath.Join(append([]string{resolvedParent}, tail...)...)), nil
		}
		tail = append([]string{filepath.Base(dir)}, tail...)
		dir = parent
	}
}

// insideRoot reports whether child is equal to root or lies below it,
// using path-segment boundaries. Both arguments must be Clean'd
// absolute paths.
func insideRoot(child, root string) bool {
	if root == "" {
		return false
	}
	if child == root {
		return true
	}
	sep := string(filepath.Separator)
	if !strings.HasSuffix(root, sep) {
		root = root + sep
	}
	return strings.HasPrefix(child, root)
}

// insideAnyRoot reports whether resolved falls under WorkspaceRoot or
// any AllowOutsideRoots entry. All inputs are Clean'd absolute paths.
func insideAnyRoot(resolved string, cfg PathGuardConfig) bool {
	if cfg.WorkspaceRoot != "" {
		wsRoot, err := filepath.Abs(cfg.WorkspaceRoot)
		if err == nil {
			// Also EvalSymlinks the root so symlinked workspaces
			// (common: /var/folders on macOS resolves to /private/...)
			// match correctly after the child is resolved.
			if rr, err2 := filepath.EvalSymlinks(wsRoot); err2 == nil {
				wsRoot = rr
			}
			if insideRoot(resolved, filepath.Clean(wsRoot)) {
				return true
			}
		}
	}
	for _, extra := range cfg.AllowOutsideRoots {
		if extra == "" {
			continue
		}
		ab, err := filepath.Abs(extra)
		if err != nil {
			continue
		}
		if rr, err2 := filepath.EvalSymlinks(ab); err2 == nil {
			ab = rr
		}
		if insideRoot(resolved, filepath.Clean(ab)) {
			return true
		}
	}
	return false
}

// matchesConfigDeny checks cfg.DenyAbsolutePaths (prefix match).
func matchesConfigDeny(abs string, cfg PathGuardConfig) (string, bool) {
	for _, p := range cfg.DenyAbsolutePaths {
		if p == "" {
			continue
		}
		ab, err := filepath.Abs(p)
		if err != nil {
			continue
		}
		ab = filepath.Clean(ab)
		if insideRoot(abs, ab) {
			return p, true
		}
	}
	return "", false
}

// CheckWritePath validates a path requested for write/create. Returns
// the cleaned absolute path on success (pre-symlink-resolution — callers
// pair this with OpenOutputFileSecure / O_NOFOLLOW so a symlink at the
// final component still fails open). Behavior:
//
//  1. Normalize input (expand ~, Abs, Clean).
//  2. Resolve symlinks (best-effort: use deepest existing ancestor if
//     the target does not yet exist) — used for the boundary check.
//  3. Hard deny IsDangerousAbsolutePath on both resolved AND raw abs
//     (a symlink pointing away from /etc cannot mask a literal /etc
//     request, and vice versa).
//  4. Apply cfg.DenyAbsolutePaths prefix list against resolved.
//  5. Require resolved to fall under WorkspaceRoot ∪ AllowOutsideRoots
//     (if WorkspaceRoot is configured). If WorkspaceRoot is empty,
//     skip the boundary check (legacy / test-only).
func CheckWritePath(p string, cfg PathGuardConfig) (string, error) {
	// Phase 8 / SPEC C1: TOCTOU character-class check on the RAW input,
	// before normalization. Done first so a malicious "$"-laced path
	// fails before we touch the filesystem at all.
	raw := p
	abs, err := normalizeInputPath(p, cfg)
	if err != nil {
		return "", err
	}

	// Phase 8 / SPEC C1+C5: common pre-checks (apply to reads too).
	if err := checkPhase8Common(raw, abs, cfg, true); err != nil {
		return "", err
	}
	// Phase 8 / SPEC C2+C3+C4: write-only hardening.
	if err := checkPhase8WriteOnly(raw, abs); err != nil {
		return "", err
	}

	resolved, err := resolveAgainstSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("%w: resolve: %v", ErrPathGuardDenied, err)
	}

	if IsDangerousAbsolutePath(resolved) {
		return "", fmt.Errorf("%w: dangerous path %q", ErrPathGuardDenied, resolved)
	}
	if IsDangerousAbsolutePath(abs) {
		// Double-check the pre-symlink path too, so that a symlink
		// pointing away from /etc can't mask a literal /etc request.
		return "", fmt.Errorf("%w: dangerous path %q", ErrPathGuardDenied, abs)
	}

	if hit, ok := matchesConfigDeny(resolved, cfg); ok {
		return "", fmt.Errorf("%w: %q matches deny prefix %q", ErrPathGuardDenied, resolved, hit)
	}

	if cfg.WorkspaceRoot != "" && !insideAnyRoot(resolved, cfg) {
		return "", fmt.Errorf("%w: %q escapes workspace root %q", ErrPathGuardDenied, resolved, cfg.WorkspaceRoot)
	}

	// Return the pre-resolution cleaned-abs. Callers use O_NOFOLLOW so
	// that a symlink at the final component fails the open — without
	// this, EvalSymlinks would silently substitute the target and the
	// write would follow the symlink.
	return abs, nil
}

// CheckReadPath validates a path requested for read. Identical to
// CheckWritePath EXCEPT:
//
//   - The hard dangerous-path list does NOT apply (reading /etc/passwd
//     may be legitimate for some agents; the decision is gated by the
//     permission layer, not this guard).
//   - cfg.AllowReadOutside, when true, bypasses the workspace boundary.
//
// cfg.DenyAbsolutePaths is still enforced.
func CheckReadPath(p string, cfg PathGuardConfig) (string, error) {
	// Phase 8 / SPEC C1: TOCTOU character-class check on the RAW input.
	raw := p
	abs, err := normalizeInputPath(p, cfg)
	if err != nil {
		return "", err
	}

	// Phase 8 / SPEC C1+C5: common pre-checks (writes also call this).
	if err := checkPhase8Common(raw, abs, cfg, false); err != nil {
		return "", err
	}

	resolved, err := resolveAgainstSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("%w: resolve: %v", ErrPathGuardDenied, err)
	}

	if hit, ok := matchesConfigDeny(resolved, cfg); ok {
		return "", fmt.Errorf("%w: %q matches deny prefix %q", ErrPathGuardDenied, resolved, hit)
	}

	if !cfg.AllowReadOutside && cfg.WorkspaceRoot != "" && !insideAnyRoot(resolved, cfg) {
		return "", fmt.Errorf("%w: %q escapes workspace root %q", ErrPathGuardDenied, resolved, cfg.WorkspaceRoot)
	}

	// Return pre-resolution abs (same rationale as CheckWritePath).
	return abs, nil
}

// -----------------------------------------------------------------------------
// Context plumbing — lets agent callers attach a PathGuardConfig to the ctx
// they pass into ToolHandler. Handlers retrieve it via PathGuardFromContext
// and fall back to an effective "deny hard list only" config when absent
// (so tests and legacy callers see a useful default).
// -----------------------------------------------------------------------------

type pathGuardKey struct{}

// WithPathGuard returns a new context carrying cfg.
func WithPathGuard(ctx context.Context, cfg PathGuardConfig) context.Context {
	return context.WithValue(ctx, pathGuardKey{}, cfg)
}

// PathGuardFromContext extracts the PathGuardConfig previously installed
// with WithPathGuard. When no config is present, (zero, false) is
// returned; callers should still run CheckReadPath/CheckWritePath with
// the zero value — that at least enforces the hard deny list.
func PathGuardFromContext(ctx context.Context) (PathGuardConfig, bool) {
	if ctx == nil {
		return PathGuardConfig{}, false
	}
	v, ok := ctx.Value(pathGuardKey{}).(PathGuardConfig)
	return v, ok
}

// effectivePathGuard returns the configured guard or a safe default. The
// default has an empty WorkspaceRoot (boundary check skipped) but still
// enforces the hard dangerous-path list — that is the single most
// important guarantee and must never be silently bypassed.
func effectivePathGuard(ctx context.Context) PathGuardConfig {
	cfg, _ := PathGuardFromContext(ctx)
	return cfg
}
