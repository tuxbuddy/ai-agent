// bash_write_op_guard.go — path-layer guard for shell commands that WRITE
// to the filesystem (rm / rmdir / mv / cp / sed -i).
//
// This is the path-constraints check for write operations. It answers the
// question:
//
//	"Given a shell command like `rm /data/workspace/foo`, does the
//	target path violate either (a) the hard 'never touch this' list
//	(/etc, /boot, $HOME, ...) or (b) the workspace boundary?"
//
// Two outputs:
//
//   - writeOpDangerous: the command has at least one target under a
//     hard-deny path. This overrides EVERY allow source (even an explicit
//     user `Bash(rm:*)` allow rule and sandbox auto-allow). It maps to a
//     forced `ask` with decision path `path_dangerous_ask`.
//
//   - writeOpEscapesWorkspace: every target is safe w.r.t. the hard list,
//     but at least one resolves outside WorkspaceRoot ∪ AllowOutsideRoots.
//     This only overrides sandbox auto-allow (Step 5). An explicit user
//     allow rule still wins — the user opted in.
//
// The asymmetry is intentional:
//
//	- A read inside the working dir (or acceptEdits mode) is allowed;
//	  a non-read falls through and becomes ask in default mode.
//	- The dangerous-removal-path check runs BEFORE allow-rule evaluation;
//	  hitting it is an unconditional ask.
//
// Detection is deliberately conservative: on any parse ambiguity we
// return "dangerous" (which forces ask). The guard is a safety net, not
// an optimizer — false positives only cost the user a confirmation.

package tools

import (
	"path/filepath"
	"strings"

	"github.com/tuxbuddy/tuxai-agent/internal/permissions"
)

// writeOpCommands maps the base command name to the argument-position
// index (0-based) where path arguments *start*. Everything with position
// >= start is treated as a path candidate (after flag stripping).
//
// A value of -1 means "all non-flag args are paths" (the typical case for
// rm/rmdir).
var writeOpCommands = map[string]int{
	"rm":    -1,
	"rmdir": -1,
	"mv":    -1, // last arg is dest; all args are validated the same way
	"cp":    -1,
}

// mvCpCommands is the subset where ANY flag other than `--` signals
// "we cannot trust simple path extraction" — flags like `--target-directory=`
// and `-t DIR` silently change the destination, and we don't parse them.
// When such a flag is present we force ask.
var mvCpCommands = map[string]bool{
	"mv": true,
	"cp": true,
}

// writeOpGuardReason is the ask-reason string used by the pipeline when
// a write-op path hit a hard-deny target.
const (
	writeOpDangerousReason     = "write_op_dangerous_path"
	writeOpEscapeReason        = "write_op_escapes_workspace"
	writeOpInWorkspaceReason   = "write_op_in_workspace"
	writeOpMvCpFlagReason      = "write_op_mv_cp_flag"
	writeOpSedInPlaceReason    = "write_op_sed_in_place"
	writeOpDangerousRemovalFmt = "dangerous removal target %q"
)

// WriteOpFinding is the result of WriteOpGuardCheck for a single
// compound-command segment.
type WriteOpFinding struct {
	// Triggered reports whether the segment matched a write-op command
	// AND produced a guard finding. When false, the segment is either
	// not a write op, had no resolvable target paths, or every target
	// was inside the workspace and not on the hard-deny list.
	Triggered bool
	// Hard is true for hard-deny paths (IsDangerousAbsolutePath). These
	// must override allow rules too. Soft findings (Triggered && !Hard)
	// only override sandbox auto-allow.
	Hard bool
	// Reason is a short tag (see constants above) identifying which
	// sub-rule fired, for audit logging.
	Reason string
	// OffendingPath is the first path that triggered the finding, used
	// in the ask-message presented to the user.
	OffendingPath string
}

// WriteOpGuardContext bundles the per-command context needed by the
// guard. Passed explicitly (not a context.Context) because the checker
// constructs this from its own fields, not from the RPC ctx.
type WriteOpGuardContext struct {
	// WorkspaceRoot is the boundary; empty disables the soft
	// (escape) check. Hard checks still run.
	WorkspaceRoot string
	// AllowOutsideRoots extends the workspace for the soft check
	// (e.g., "/tmp"). Absolute paths; prefix match with segment
	// boundary.
	AllowOutsideRoots []string
}

// CheckCompoundWriteOps examines every compound segment of `command`
// and returns the first finding, preferring hard findings over soft.
// Returns a zero-value finding (Triggered=false) when no segment is a
// write op or every target is safe.
func CheckCompoundWriteOps(command string, gctx WriteOpGuardContext) WriteOpFinding {
	segments := permissions.SplitCompoundCommand(command)
	var firstSoft WriteOpFinding
	for _, seg := range segments {
		f := checkSegmentWriteOp(seg, gctx)
		if !f.Triggered {
			continue
		}
		if f.Hard {
			return f // hard > soft; short-circuit on the first hard hit
		}
		if !firstSoft.Triggered {
			firstSoft = f
		}
	}
	return firstSoft
}

// checkSegmentWriteOp runs the guard on a single compound segment.
func checkSegmentWriteOp(seg string, gctx WriteOpGuardContext) WriteOpFinding {
	// Normalize wrappers (timeout/env/…) so `timeout 10 rm /etc/x`
	// reaches the rm branch.
	normalized := permissions.NormalizeForRuleMatch(seg)
	tokens := splitTokens(normalized)
	if len(tokens) == 0 {
		return WriteOpFinding{}
	}
	base := tokens[0]

	// sed -i is a write op that doesn't fit the generic path-extractor
	// shape (the target is the last non-flag arg, not the whole tail).
	// Handle it separately so we don't have to special-case flag parsing
	// in the main path.
	if base == "sed" {
		return checkSedInPlace(tokens[1:], gctx)
	}

	if _, ok := writeOpCommands[base]; !ok {
		return WriteOpFinding{}
	}

	args := tokens[1:]

	// mv/cp with ANY flag → we can't trust path extraction; force ask.
	if mvCpCommands[base] {
		for _, a := range args {
			if a == "--" {
				break
			}
			if strings.HasPrefix(a, "-") && a != "-" {
				return WriteOpFinding{
					Triggered:     true,
					Hard:          true,
					Reason:        writeOpMvCpFlagReason,
					OffendingPath: a,
				}
			}
		}
	}

	paths := extractPathArgs(args)
	if len(paths) == 0 {
		return WriteOpFinding{}
	}

	// Pass 1: hard-deny wins unconditionally.
	for _, p := range paths {
		abs := absForGuard(p, gctx.WorkspaceRoot)
		if IsDangerousAbsolutePath(abs) {
			return WriteOpFinding{
				Triggered:     true,
				Hard:          true,
				Reason:        writeOpDangerousReason,
				OffendingPath: abs,
			}
		}
	}

	// Pass 2: workspace-scope classification (soft). We emit a soft
	// finding for EVERY write-op that reaches this point, as long as
	// WorkspaceRoot is configured, because sandbox auto-allow must NOT
	// rubber-stamp destructive writes even when they land inside the
	// workspace — destructive writes ask for confirmation on
	// `rm <repo-file>` by default.
	//
	// When WorkspaceRoot == "" the caller has opted out of the soft
	// check entirely (legacy / bootstrap path); we return no finding
	// so sandbox auto-allow can still apply. Hard findings above still
	// ran unconditionally.
	if gctx.WorkspaceRoot == "" {
		return WriteOpFinding{}
	}
	offending := paths[0]
	abs := absForGuard(offending, gctx.WorkspaceRoot)
	reason := writeOpInWorkspaceReason
	for _, p := range paths {
		pAbs := absForGuard(p, gctx.WorkspaceRoot)
		if !pathInsideAnyRoot(pAbs, gctx) {
			// At least one path escapes — prefer reporting that one,
			// it's the more alarming of the two.
			abs = pAbs
			reason = writeOpEscapeReason
			break
		}
	}
	return WriteOpFinding{
		Triggered:     true,
		Hard:          false,
		Reason:        reason,
		OffendingPath: abs,
	}
}

// checkSedInPlace returns a hard finding iff `sed -i` (or any `-i`
// variant) targets a hard-deny path or workspace-escape file. `sed`
// without `-i` is a read op and returns zero.
func checkSedInPlace(args []string, gctx WriteOpGuardContext) WriteOpFinding {
	inPlace := false
	pathArgs := make([]string, 0, len(args))
	seenDoubleDash := false
	for _, a := range args {
		if seenDoubleDash {
			pathArgs = append(pathArgs, a)
			continue
		}
		if a == "--" {
			seenDoubleDash = true
			continue
		}
		if strings.HasPrefix(a, "-i") || a == "--in-place" ||
			strings.HasPrefix(a, "--in-place=") {
			inPlace = true
			continue
		}
		if strings.HasPrefix(a, "-") {
			// Other flag — ignore (could be -e <script>; we don't
			// parse, we just need to know if -i is on).
			continue
		}
		pathArgs = append(pathArgs, a)
	}
	if !inPlace {
		return WriteOpFinding{}
	}
	// First pathArg is the script (s/foo/bar/), the rest are files.
	if len(pathArgs) < 2 {
		return WriteOpFinding{}
	}
	files := pathArgs[1:]
	// Hard pass first.
	for _, f := range files {
		abs := absForGuard(f, gctx.WorkspaceRoot)
		if IsDangerousAbsolutePath(abs) {
			return WriteOpFinding{
				Triggered:     true,
				Hard:          true,
				Reason:        writeOpSedInPlaceReason,
				OffendingPath: abs,
			}
		}
	}
	// Soft pass: sed -i always triggers soft when WorkspaceRoot is
	// configured, same as rm — sandbox auto-allow must not
	// rubber-stamp in-place edits, even inside the workspace.
	if gctx.WorkspaceRoot == "" {
		return WriteOpFinding{}
	}
	offending := files[0]
	abs := absForGuard(offending, gctx.WorkspaceRoot)
	for _, f := range files {
		pAbs := absForGuard(f, gctx.WorkspaceRoot)
		if !pathInsideAnyRoot(pAbs, gctx) {
			abs = pAbs
			break
		}
	}
	return WriteOpFinding{
		Triggered:     true,
		Hard:          false,
		Reason:        writeOpSedInPlaceReason,
		OffendingPath: abs,
	}
}

// extractPathArgs takes the args of a write-op command and returns the
// positional arguments (paths), honoring `--` end-of-options. Flags are
// dropped entirely for rm/rmdir where flags are always options, never
// path-bearing; mv/cp short-circuit earlier if any flag is present, so
// here we only see their no-flag form.
func extractPathArgs(args []string) []string {
	out := make([]string, 0, len(args))
	endOfOpts := false
	for _, a := range args {
		if endOfOpts {
			out = append(out, a)
			continue
		}
		if a == "--" {
			endOfOpts = true
			continue
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			continue
		}
		out = append(out, a)
	}
	return out
}

// absForGuard resolves `p` to an absolute, Clean'd path against
// workspace (or cwd as fallback) WITHOUT touching the filesystem —
// EvalSymlinks would require the path to exist, and rm targets
// commonly do but mv/cp destinations often don't.
//
// Symlink resolution IS performed later by path_guard.CheckWritePath
// when file-I/O handlers validate paths. The bash layer intentionally
// operates on the lexical path: if an attacker sneaks a symlink that
// points at /etc, the operation still runs from the shell which reaches
// the filesystem directly, so the lexical check is the strongest signal
// we have before exec.
func absForGuard(p, workspaceRoot string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	// Strip surrounding quotes; tokens from splitCommandParts already
	// have them stripped, but be defensive against callers that don't
	// go through normalize.
	if len(p) >= 2 {
		first, last := p[0], p[len(p)-1]
		if (first == '"' && last == '"') || (first == '\'' && last == '\'') {
			p = p[1 : len(p)-1]
		}
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	base := workspaceRoot
	if base == "" {
		// Fall back to "." — CheckWritePath handles this properly
		// downstream; here we just need a stable Clean'd string.
		base = "."
	}
	return filepath.Clean(filepath.Join(base, p))
}

// pathInsideAnyRoot is the lexical version of path_guard.insideAnyRoot
// — no EvalSymlinks, no os.Getwd. Used by the bash write-op guard which
// runs before exec and does not want to perform FS probes.
func pathInsideAnyRoot(abs string, gctx WriteOpGuardContext) bool {
	if gctx.WorkspaceRoot != "" {
		root, err := filepath.Abs(gctx.WorkspaceRoot)
		if err == nil && insideRoot(abs, filepath.Clean(root)) {
			return true
		}
	}
	for _, extra := range gctx.AllowOutsideRoots {
		if extra == "" {
			continue
		}
		ab, err := filepath.Abs(extra)
		if err != nil {
			continue
		}
		if insideRoot(abs, filepath.Clean(ab)) {
			return true
		}
	}
	return false
}

// splitTokens is a shell-ish whitespace tokenizer that respects
// single/double quotes. It is intentionally simpler than a real shell
// parser — unresolvable tokens (unbalanced quotes, $VAR, $(...) , `...`)
// are yielded verbatim. Combined with the "conservative = ask" bias of
// the guard, this means weird inputs lean toward triggering.
func splitTokens(s string) []string {
	out := make([]string, 0, 8)
	var cur []byte
	inQuote := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inQuote != 0:
			if c == inQuote {
				inQuote = 0
			} else {
				cur = append(cur, c)
			}
		case c == '\'' || c == '"':
			inQuote = c
		case c == ' ' || c == '\t':
			if len(cur) > 0 {
				out = append(out, string(cur))
				cur = cur[:0]
			}
		default:
			cur = append(cur, c)
		}
	}
	if len(cur) > 0 {
		out = append(out, string(cur))
	}
	return out
}
