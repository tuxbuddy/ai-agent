package tools

// bash_permissions.go is the single entry point that replaces the tangled
// "RiskLevel × Threshold × SandboxAvailable" matrix with a
// 6-step permission pipeline.
//
//	Step 0: hard-block via bash_security (parser-level violations).
//	Step 1: if the command is provably read-only → allow.
//	Step 2: if a user deny rule matches → deny.
//	Step 3: if a user allow rule matches → allow.
//	Step 4: if a user ask rule matches  → ask.
//	Step 5: if auto_allow_if_sandboxed && sandbox will wrap it → allow.
//	Step 6: default → ask.
//
// The result is NEW behavior that is strictly a superset of the old
// "is this risky?" decision, so we can run it side-by-side with the legacy
// path under a feature flag until we trust it.

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/tuxbuddy/ai-agent/internal/permissions"
	"github.com/tuxbuddy/ai-agent/pkg/logger"
)

// bashPermLog is the audit log for bash permission decisions.
// One line per decision — grep-friendly for phase-2 diffing against legacy.
var bashPermLog = logger.Default().WithModule("bash_permissions")

// BashDecision is the outcome of CheckBashPermission.
type BashDecision struct {
	// Behavior is one of allow / ask / deny.
	Behavior permissions.PermissionBehavior
	// Reason is a short human-readable explanation (decision path).
	Reason string
	// MatchedRule is set when a user rule was the reason for the decision.
	MatchedRule *permissions.PermissionRule
	// Path identifies which step produced the decision. Useful for audit logs.
	Path BashDecisionPath
}

// BashDecisionPath is an enum-like string of the step that produced the decision.
type BashDecisionPath string

const (
	PathSecurityBlock    BashDecisionPath = "security_block"
	PathReadOnlyAllow    BashDecisionPath = "readonly_allow"
	PathRuleDeny         BashDecisionPath = "rule_deny"
	PathRuleAllow        BashDecisionPath = "rule_allow"
	PathRuleAsk          BashDecisionPath = "rule_ask"
	PathSandboxAutoAllow BashDecisionPath = "sandbox_auto_allow"
	PathDefaultAsk       BashDecisionPath = "default_ask"
	// PathDangerousPathAsk — the command targets a hard-deny absolute path
	// (e.g., rm /etc/passwd). Forces ask, bypassing even user allow rules.
	// This is the dangerous-removal-path check.
	PathDangerousPathAsk BashDecisionPath = "path_dangerous_ask"
	// PathWorkspaceEscapeAsk — the command performs a write outside the
	// workspace. Prevents sandbox auto-allow from rubber-stamping writes
	// to files the user likely didn't mean to hand to the agent. An
	// explicit allow rule still wins (user opted in).
	PathWorkspaceEscapeAsk BashDecisionPath = "path_workspace_escape_ask"
	// PathSandboxUnavailableDeny — the fail-closed sandbox gate (issue #2):
	// the sandbox is required but unavailable (no backend / died mid-session)
	// and policy says refuse. Runs BEFORE the read-only fast path so
	// credential-read style commands (which are read-only) are denied too.
	// Denies even when a user allow rule matches — the escape hatches are
	// the explicit sandbox.exempt_commands list and sandbox.allow_unsandboxed,
	// both config-level and audited.
	PathSandboxUnavailableDeny BashDecisionPath = "sandbox_unavailable_deny"
)

// BashPermissionChecker bundles the dependencies needed by CheckBashPermission
// so it can be unit-tested without globals.
type BashPermissionChecker struct {
	// RuleEngine is the user permission rules source. Nil → skip rule steps.
	RuleEngine *permissions.RuleEngine
	// AutoAllowIfSandboxed, when true, enables Step 5.
	AutoAllowIfSandboxed bool
	// WorkspaceRoot bounds where destructive write operations (rm/mv/cp/
	// rmdir/sed -i) may land without explicit confirmation. Empty
	// disables the workspace-escape check; the hard dangerous-path
	// check (e.g., /etc, /boot) runs regardless.
	WorkspaceRoot string
	// AllowOutsideRoots extends WorkspaceRoot for the write-op guard
	// with extra absolute-path prefixes that the agent may freely
	// write to (e.g., "/tmp"). Matched by path-segment prefix.
	AllowOutsideRoots []string
	// SandboxGate, when non-nil, is the fail-closed sandbox gate (issue #2).
	// When it returns Refuse=true the pipeline denies the command with
	// PathSandboxUnavailableDeny — before the read-only fast path and before
	// user rules, so no confirmation flow can waive the refusal. Nil (no
	// sandbox manager wired) keeps the legacy behaviour.
	SandboxGate func(command string) SandboxGateResult
}

// NewBashPermissionChecker constructs a checker.
func NewBashPermissionChecker(engine *permissions.RuleEngine, autoAllowIfSandboxed bool) *BashPermissionChecker {
	return &BashPermissionChecker{
		RuleEngine:           engine,
		AutoAllowIfSandboxed: autoAllowIfSandboxed,
	}
}

// Check runs the 6-step pipeline for a bash command.
//
// `useSandbox` is the result of sandbox.ShouldSandbox; the checker itself does
// not inspect sandbox state, keeping the two decisions orthogonal.
func (c *BashPermissionChecker) Check(command string, useSandbox bool) BashDecision {
	dec := c.checkInner(command, useSandbox)
	// Audit every decision at Info level so phase-2 rollout can diff new
	// vs legacy behavior from log files. Commands are logged as a short
	// hash + first 64 chars to keep the log tight while still letting
	// operators correlate with user reports.
	bashPermLog.Info(
		"decision=%s path=%s reason=%q cmd_hash=%s cmd_preview=%q use_sandbox=%t",
		dec.Behavior,
		dec.Path,
		dec.Reason,
		hashCommand(command),
		previewCommand(command),
		useSandbox,
	)
	// In addition to the human-readable log line above, emit a
	// structured JSONL record if SecurityConfig.AuditLog was configured
	// at process start. See permission_audit.go. The call is a nil-safe
	// no-op when no audit log is installed.
	auditPermissionDecision(dec, command, useSandbox)
	return dec
}

// hashCommand returns a short stable fingerprint for audit correlation
// without leaking the full command to logs.
func hashCommand(cmd string) string {
	sum := sha256.Sum256([]byte(cmd))
	return hex.EncodeToString(sum[:6])
}

// previewCommand returns a single-line preview of the command, at most 64
// runes, for quick human scanning of audit logs.
func previewCommand(cmd string) string {
	// Collapse whitespace to keep it a single line.
	var b []rune
	prevSpace := false
	for _, r := range cmd {
		if r == '\n' || r == '\t' || r == '\r' {
			r = ' '
		}
		if r == ' ' {
			if prevSpace {
				continue
			}
			prevSpace = true
		} else {
			prevSpace = false
		}
		b = append(b, r)
		if len(b) >= 64 {
			b = append(b, '…')
			break
		}
	}
	return string(b)
}

// checkInner is the real 6-step pipeline; kept private so Check can wrap
// it with audit logging without polluting each return site.
func (c *BashPermissionChecker) checkInner(command string, useSandbox bool) BashDecision {
	// Step 0: hard-block on parser-level violations. These are "severe"
	// issues (command substitution abuse, encoding obfuscation, etc.) where
	// even a sandbox cannot make the command safe to infer intent from.
	if secResult := AnalyzeCommandSecurity(command); !secResult.Safe && secResult.HasSevereViolation() {
		var first string
		for _, v := range secResult.Violations {
			if v.Severe {
				first = v.Message
				break
			}
		}
		return BashDecision{
			Behavior: permissions.BehaviorDeny,
			Reason:   "security violation: " + first,
			Path:     PathSecurityBlock,
		}
	}

	// SPEC-A6: refuse commands with an unreasonable number of compound
	// segments. Runs BEFORE the rule-match path so it also protects
	// against `true; true; ...; true; rm -rf /` bloat attacks that try
	// to smuggle a deny target past size-limited heuristics.
	segments := permissions.SplitCompoundCommand(command)
	if len(segments) > maxCompoundSegments {
		return BashDecision{
			Behavior: permissions.BehaviorDeny,
			Reason:   "compound_fanout_exceeded",
			Path:     PathSecurityBlock,
		}
	}

	// SPEC-A4: `cd <attacker-controlled> && git ...` flows must not be
	// auto-allowed even when a generic `Bash(git:*)` rule exists. A
	// malicious git repo (CVE-2024-52006 / fsmonitor class) can trigger
	// arbitrary code execution via hooks / config the moment git runs
	// inside it. We force default_ask whenever the compound mixes a
	// directory-changing command with a git-family invocation.
	//
	// SPEC-A5: similarly, multiple cd segments in a single compound are
	// suspicious (the user can only end up in one directory, so the
	// extra cd's are usually there to mask which dir a later segment
	// executes in). Force ask in that case too.
	if reason := compoundDirControlReason(segments); reason != "" {
		return BashDecision{
			Behavior: permissions.BehaviorAsk,
			Reason:   reason,
			Path:     PathDefaultAsk,
		}
	}

	// Step 0.5 (issue #2): fail-closed sandbox gate. Must run BEFORE the
	// read-only fast path: credential-read commands (cat ~/.ssh/id_rsa)
	// are provably read-only and would otherwise sail through Step 1 and
	// execute unsandboxed on hosts without a sandbox backend.
	if c.SandboxGate != nil {
		if gate := c.SandboxGate(command); gate.Refuse {
			return BashDecision{
				Behavior: permissions.BehaviorDeny,
				Reason:   "sandbox unavailable (fail closed): " + gate.Reason,
				Path:     PathSandboxUnavailableDeny,
			}
		}
	}

	// Step 1: read-only fast path.
	if ro := IsReadOnlyCommand(command); ro.IsReadOnly {
		return BashDecision{
			Behavior: permissions.BehaviorAllow,
			Reason:   "read-only: " + ro.Reason,
			Path:     PathReadOnlyAllow,
		}
	}

	// Write-op path guard — pre-compute once, used at two points below.
	// This is the path-constraints check for write operations.
	// The "hard" finding (dangerous absolute path like /etc) runs BEFORE
	// the allow-rule step, so even a user `Bash(rm:*)` rule cannot grant
	// `rm /etc/passwd`. The "soft" finding (workspace escape) runs BEFORE
	// sandbox auto-allow but AFTER allow rules: the user may opt in via
	// explicit rules but sandbox does not imply a blanket opt-in.
	writeOp := CheckCompoundWriteOps(command, WriteOpGuardContext{
		WorkspaceRoot:     c.WorkspaceRoot,
		AllowOutsideRoots: c.AllowOutsideRoots,
	})

	// Steps 2, 3, 4: user rules.
	if c.RuleEngine != nil {
		ruleDec := c.RuleEngine.EvaluateCompoundCommand("Bash", command)
		switch ruleDec.Behavior {
		case permissions.BehaviorDeny:
			return BashDecision{
				Behavior:    permissions.BehaviorDeny,
				Reason:      "matched deny rule",
				MatchedRule: ruleDec.MatchedRule,
				Path:        PathRuleDeny,
			}
		case permissions.BehaviorAllow:
			// Hard-deny path targets bypass allow rules. The
			// dangerous-removal-path list — paths nobody should
			// ever write to (/, /etc, /boot, $HOME, ...) — is independent of
			// user configuration.
			if writeOp.Triggered && writeOp.Hard {
				return BashDecision{
					Behavior: permissions.BehaviorAsk,
					Reason:   "write blocked: " + writeOp.Reason + " (" + writeOp.OffendingPath + ")",
					Path:     PathDangerousPathAsk,
				}
			}
			return BashDecision{
				Behavior:    permissions.BehaviorAllow,
				Reason:      "matched allow rule",
				MatchedRule: ruleDec.MatchedRule,
				Path:        PathRuleAllow,
			}
		case permissions.BehaviorAsk:
			// "Ask" from the rule engine means "no rule matched yet"; we
			// intentionally fall through to Step 5 so auto-allow can still
			// apply. Only treat it as an explicit ask if a rule literally
			// matched with behavior=ask — which the current engine encodes
			// as a non-nil MatchedRule on BehaviorAsk.
			if ruleDec.MatchedRule != nil {
				return BashDecision{
					Behavior:    permissions.BehaviorAsk,
					Reason:      "matched ask rule",
					MatchedRule: ruleDec.MatchedRule,
					Path:        PathRuleAsk,
				}
			}
		}
	}

	// Post-rule hard-deny path check for the case where no allow rule
	// fired (we still want rm /etc/passwd to ask before reaching Step 5).
	if writeOp.Triggered && writeOp.Hard {
		return BashDecision{
			Behavior: permissions.BehaviorAsk,
			Reason:   "write blocked: " + writeOp.Reason + " (" + writeOp.OffendingPath + ")",
			Path:     PathDangerousPathAsk,
		}
	}

	// Step 5: sandbox auto-allow.
	if c.AutoAllowIfSandboxed && useSandbox {
		// Re-check deny rules on every compound segment to prevent the
		// obvious bypass: `safe_cmd && rm -rf /`.
		// The rule engine's EvaluateCompoundCommand already does that, but
		// we defensively re-check here in case the engine is nil or changed.
		if c.RuleEngine != nil {
			if dec := c.RuleEngine.EvaluateCompoundCommand("Bash", command); dec.Behavior == permissions.BehaviorDeny {
				return BashDecision{
					Behavior:    permissions.BehaviorDeny,
					Reason:      "matched deny rule (sandbox re-check)",
					MatchedRule: dec.MatchedRule,
					Path:        PathRuleDeny,
				}
			}
		}
		// Soft finding: any destructive write (rm/mv/rmdir/sed -i/cp)
		// does NOT get a free pass from sandbox auto-allow, even when
		// the target is inside the workspace. Sandbox isolates the
		// process but the write still lands on real files via
		// bind-mounts; confirming once per destructive command is the
		// default behavior (user can opt in with an
		// explicit allow rule in settings).
		if writeOp.Triggered && !writeOp.Hard {
			msg := "destructive write: " + writeOp.OffendingPath
			if writeOp.Reason == writeOpEscapeReason {
				msg = "write outside workspace: " + writeOp.OffendingPath
			}
			return BashDecision{
				Behavior: permissions.BehaviorAsk,
				Reason:   msg,
				Path:     PathWorkspaceEscapeAsk,
			}
		}
		return BashDecision{
			Behavior: permissions.BehaviorAllow,
			Reason:   "auto-allowed: command will run inside sandbox",
			Path:     PathSandboxAutoAllow,
		}
	}

	// Step 6: default → ask.
	return BashDecision{
		Behavior: permissions.BehaviorAsk,
		Reason:   "no matching rule, not provably read-only; asking user",
		Path:     PathDefaultAsk,
	}
}

// maxCompoundSegments is the per-command cap on compound segments (SPEC-A6).
// Chosen to be large enough that legitimate shell one-liners
// (`cmd1 && cmd2 || cmd3`, etc.) never hit it, but small enough that
// bloat-smuggling attacks like `true;true;...;rm -rf /` stall out.
const maxCompoundSegments = 50

// dirChangingCommands are segment-base commands that move the shell's
// working directory. Used by compoundDirControlReason to detect A4 /
// A5 patterns.
var dirChangingCommands = map[string]bool{
	"cd":    true,
	"pushd": true,
	"popd":  true,
	"chdir": true,
}

// gitFamilyCommands are version-control tools whose safety depends on
// the current working directory (they read .git/config, hooks, etc.).
var gitFamilyCommands = map[string]bool{
	"git": true,
	"gh":  true,
	"jj":  true,
	"hg":  true,
}

// compoundDirControlReason returns a non-empty decision reason when the
// segment list matches an A4 or A5 pattern, else "".
//
//	A4: at least one dir-changing segment AND at least one git-family segment.
//	    Exception: `cd -` / `cd ~` / `cd` (no arg) — these are not
//	    attacker-controlled targets, so they don't trip A4.
//	A5: two or more dir-changing segments.
//
// A4 takes priority (its reason is more specific) when both trip.
func compoundDirControlReason(segments []string) string {
	if len(segments) < 2 {
		return ""
	}

	dirChangeWithTarget := 0
	dirChangeAny := 0
	gitSeen := false

	for _, seg := range segments {
		parts := splitSegmentTokens(seg)
		if len(parts) == 0 {
			continue
		}
		base := parts[0]

		if dirChangingCommands[base] {
			dirChangeAny++
			// A4 cares about cd with an explicit, non-trivial target.
			// `cd`, `cd -`, `cd ~`, `cd $OLDPWD` are benign.
			if len(parts) >= 2 {
				tgt := parts[1]
				if tgt != "-" && tgt != "~" && tgt != "$OLDPWD" {
					dirChangeWithTarget++
				}
			}
			continue
		}
		if gitFamilyCommands[base] {
			gitSeen = true
		}
	}

	if dirChangeWithTarget >= 1 && gitSeen {
		return "cd_into_git_compound"
	}
	if dirChangeAny >= 2 {
		return "multiple_cd"
	}
	return ""
}

// splitSegmentTokens returns a best-effort token split for a single
// compound segment. Unlike permissions.NormalizeForRuleMatch this does
// NOT peel wrappers — A4/A5 detection wants the literal segment shape.
func splitSegmentTokens(seg string) []string {
	// Simple whitespace split is good enough for detecting base
	// commands; quoted arguments that contain spaces would still yield
	// `base` as the first token which is all we need.
	out := make([]string, 0, 4)
	start := -1
	for i, r := range seg {
		if r == ' ' || r == '\t' {
			if start >= 0 {
				out = append(out, seg[start:i])
				start = -1
			}
		} else if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		out = append(out, seg[start:])
	}
	return out
}
