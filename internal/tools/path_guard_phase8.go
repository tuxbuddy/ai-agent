// Phase 8 path-guard extensions (Linux-only hardening).
//
// Implements:
//   C1  TOCTOU character-class deny ($, backtick, newline, segment-leading "=")
//   C2  glob-character deny on writes (* ? [ ] { })
//   C3  Linux dangerous RC/dotfile deny on writes (.bashrc / .ssh / .gitconfig...)
//   C4  Linux dangerous-directory-segment deny on writes (.git/.ssh/.vscode...)
//   C5  isLinuxRootChild — generalized "any direct child of /" deny
//
// These checks are layered on top of the existing path_guard.go pipeline:
// CheckWritePath / CheckReadPath call into checkPhase8Common (and writes
// additionally call checkPhase8WriteOnly) before the existing dangerous-
// path / workspace-boundary checks. This keeps Phase 8 hardening composable
// with the legacy hard list (which we intentionally retain for redundancy).
//
// All "Reason" strings here are surfaced verbatim in the wrapped error so
// permission_audit.RecordDecision can match on them downstream.

package tools

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/tuxbuddy/ai-agent/internal/platform"
)

// ---------------------------------------------------------------------------
// C1  TOCTOU character classes
// ---------------------------------------------------------------------------

// checkTOCTOUChars rejects raw paths containing characters that can be
// interpreted by a downstream shell or environment expander, OR that look
// like zsh "equals expansion" (a path segment beginning with '='). The
// check operates on the ORIGINAL caller-supplied string (not Clean'd) so
// the audit trail reflects what the LLM actually wrote.
func checkTOCTOUChars(raw string) error {
	if raw == "" {
		return nil
	}
	if strings.ContainsAny(raw, "\n\r") {
		return fmt.Errorf("%w: path contains newline (reason=path_contains_newline)", ErrPathGuardDenied)
	}
	if strings.Contains(raw, "$") {
		return fmt.Errorf("%w: path contains '$' (reason=path_contains_dollar)", ErrPathGuardDenied)
	}
	if strings.Contains(raw, "`") {
		return fmt.Errorf("%w: path contains backtick (reason=path_contains_backtick)", ErrPathGuardDenied)
	}
	// zsh equals expansion: ANY path segment beginning with '=' is suspect.
	// Split on '/' to evaluate each segment independently of separator
	// normalization.
	for _, seg := range strings.Split(raw, "/") {
		if strings.HasPrefix(seg, "=") {
			return fmt.Errorf("%w: path segment starts with '=' (reason=path_equals_expansion)", ErrPathGuardDenied)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// C2  Write-only glob deny
// ---------------------------------------------------------------------------

// globMetaChars are the shell-glob metacharacters that must not appear in
// the destination of a write/create. Reads are unaffected (callers may
// legitimately pass globs to list-style tools elsewhere; the file-write
// handlers must never).
const globMetaChars = "*?[]{}"

func checkWriteNoGlob(raw string) error {
	if strings.ContainsAny(raw, globMetaChars) {
		return fmt.Errorf("%w: write path contains glob meta character (reason=write_path_contains_glob)", ErrPathGuardDenied)
	}
	return nil
}

// ---------------------------------------------------------------------------
// C3  Dangerous RC / dotfile basenames (write-only)
// ---------------------------------------------------------------------------

// linuxDangerousRCFiles is the set of filenames whose creation/overwrite
// is treated as a persistence-RCE attempt regardless of the parent
// directory. Matched by EXACT base-name equality (case-sensitive — Linux
// FS is case-sensitive and we explicitly avoid casefold to prevent
// false positives on legitimate business files like ".Bashrc").
var linuxDangerousRCFiles = map[string]struct{}{
	".bashrc":          {},
	".bash_profile":    {},
	".bash_login":      {},
	".bash_logout":     {},
	".bash_aliases":    {},
	".profile":         {},
	".zshrc":           {},
	".zprofile":        {},
	".zlogin":          {},
	".zlogout":         {},
	".zshenv":          {},
	".inputrc":         {},
	".gitconfig":       {},
	".gitmodules":      {},
	".ripgreprc":       {},
	".mcp.json":        {},
	".claude.json":     {},
	".netrc":           {},
	".pam_environment": {},
	"authorized_keys":  {},
	"authorized_keys2": {},
	"known_hosts":      {},
}

func checkDangerousRCFile(absOrRaw string) error {
	base := filepath.Base(absOrRaw)
	if _, hit := linuxDangerousRCFiles[base]; hit {
		return fmt.Errorf("%w: write to dangerous RC file %q (reason=write_dangerous_rc_file)", ErrPathGuardDenied, base)
	}
	return nil
}

// ---------------------------------------------------------------------------
// C4  Dangerous directory segments (write-only)
// ---------------------------------------------------------------------------

// linuxDangerousDirSegments are directory names that, if they appear as
// ANY path segment in a write target, indicate the LLM is trying to
// modify version-control internals, IDE config, SSH material, or
// agent-self config. Matched case-sensitively for the same reason as C3.
var linuxDangerousDirSegments = map[string]struct{}{
	".git":                       {},
	".vscode":                    {},
	".idea":                      {},
	".claude":                    {},
	"." + platform.ConfigDirName: {}, // agent's own settings dir — must not be LLM-writable
	".ssh":                       {},
}

func checkDangerousDirSegment(abs string) error {
	// Walk every '/' segment of the cleaned absolute path.
	for _, seg := range strings.Split(abs, string(filepath.Separator)) {
		if seg == "" {
			continue
		}
		if _, hit := linuxDangerousDirSegments[seg]; hit {
			return fmt.Errorf("%w: write into dangerous directory segment %q (reason=write_into_dangerous_dir)", ErrPathGuardDenied, seg)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// C5  Generalized "root direct child" deny
// ---------------------------------------------------------------------------

// isLinuxRootChild reports whether absPath is "/" itself or a direct
// child of "/" (e.g., "/etc", "/opt", "/srv", "/mnt", "/run", "/snap",
// "/home"). absPath must be filepath.Clean'd and absolute.
//
// This generalizes the legacy hard list (which enumerated only a subset
// of root children). The legacy hard list is retained as a defense-in-
// depth layer; this function additionally catches /opt /srv /mnt /run
// /snap /home /media that the legacy list missed.
func isLinuxRootChild(absPath string) bool {
	if absPath == "" {
		return false
	}
	if absPath == "/" {
		return true
	}
	// Direct child of root: filepath.Dir returns "/" for "/foo".
	return filepath.Dir(absPath) == "/"
}

// ---------------------------------------------------------------------------
// Composition helpers
// ---------------------------------------------------------------------------

// checkPhase8Common runs C1 (and C5 via the abs path) checks that apply
// to BOTH read and write paths.
//
//	raw  — caller-supplied path, before normalization
//	abs  — Clean'd absolute path produced by normalizeInputPath
//	cfg  — guard config (used to see whether abs is inside the workspace
//	       before we apply C5; writes inside workspace are fine)
//	isWrite — controls whether C5's "root child outside workspace" applies
//	          with write-tier severity
func checkPhase8Common(raw, abs string, cfg PathGuardConfig, isWrite bool) error {
	if err := checkTOCTOUChars(raw); err != nil {
		return err
	}

	// C5: deny any direct child of "/" UNLESS it lies inside the
	// workspace (or an explicit AllowOutsideRoots entry). This lets
	// users set their workspace to /tmp and still write /tmp/foo,
	// while preventing /tmp itself from being targeted.
	if isLinuxRootChild(abs) {
		// Inside-workspace exception — only matters when WorkspaceRoot
		// is configured AND abs equals/contains it. For a direct child
		// of /, equality is the only way (children of /foo always have
		// Dir != "/").
		if !insideAnyRoot(abs, cfg) {
			reason := "read_root_child"
			if isWrite {
				reason = "write_root_child"
			}
			return fmt.Errorf("%w: %q is a direct child of / (reason=%s)", ErrPathGuardDenied, abs, reason)
		}
	}
	return nil
}

// checkPhase8WriteOnly runs C2 / C3 / C4 — write-side hardening that
// must NOT apply to reads.
func checkPhase8WriteOnly(raw, abs string) error {
	if err := checkWriteNoGlob(raw); err != nil {
		return err
	}
	// C4 is more specific than C3 (a path under .ssh/ usually also has
	// authorized_keys as basename); we report C4 first because the
	// directory-segment violation is the more actionable signal.
	if err := checkDangerousDirSegment(abs); err != nil {
		return err
	}
	if err := checkDangerousRCFile(abs); err != nil {
		return err
	}
	return nil
}
