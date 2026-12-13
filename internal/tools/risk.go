package tools

// risk.go — post Phase-4 (B-option) slim file.
//
// History: this module used to host a ~1100-line RiskLevel × Threshold
// × RuleEngine confirmation machinery. After Phase 4 that entire
// apparatus was deleted; the confirmation pipeline is now the
// 6-step flow implemented in bash_permissions.go.
//
// What remains here is the minimum ConfirmationPolicy wiring that the
// agent, UI, and shell packages plug into — nothing else. If you find
// yourself wanting to add risk levels or a threshold back, STOP and
// instead extend bash_permissions.go's BashDecision / BashDecisionPath.

import (
	"github.com/tuxbuddy/ai-agent/internal/permissions"
)

// ConfirmationPolicy drives when a tool call requires user approval.
//
// The policy is intentionally tiny: the heavy lifting is delegated to
// BashPermissionChecker for bash tools (via DecideBash), and to the
// rule engine + always-confirm/always-allow sets for the rest.
type ConfirmationPolicy struct {
	// AutoAllowIfSandboxed enables Step 5 of the 6-step pipeline:
	// commands that the sandbox will wrap are auto-allowed unless a
	// deny rule matches.
	AutoAllowIfSandboxed bool

	// SandboxDecider, when non-nil, decides whether a given bash
	// command will be sandboxed. Decoupled from the sandbox package
	// to avoid an import cycle.
	SandboxDecider func(command string) bool

	// SandboxGate, when non-nil, is the fail-closed sandbox gate (issue #2).
	// Wired by the agent (SetConfirmationHandler) from the sandbox manager;
	// DecideBash feeds it into the permission pipeline where a Refuse
	// verdict becomes BehaviorDeny with PathSandboxUnavailableDeny.
	SandboxGate func(command string) SandboxGateResult

	// AlwaysAllowTools are tools that never require confirmation.
	AlwaysAllowTools map[string]bool

	// AlwaysConfirmTools are tools that always require confirmation
	// (e.g. write_file, smart_edit — they always touch the filesystem).
	AlwaysConfirmTools map[string]bool

	// WhitelistedCommands are commands that skip confirmation. Used by
	// the in-memory `[a]lways` path as a back-compat fallback alongside
	// the persistent rule-engine write.
	WhitelistedCommands map[string]bool

	// WhitelistedPaths are paths that skip confirmation on write.
	WhitelistedPaths map[string]bool

	// SubAgentTools represent sub-agents — the tool itself skips
	// confirmation, but its nested tool calls go through this policy
	// again independently.
	SubAgentTools map[string]bool

	// RuleEngine is the user permission rules source, populated from
	// settings.json + project rules. Nil is allowed; the pipeline just
	// skips the rule steps.
	RuleEngine *permissions.RuleEngine

	// WorkspaceRoot is the workspace boundary used by the bash
	// write-op guard (rm/mv/cp/rmdir/sed -i). Destructive writes that
	// resolve outside this path (or AllowOutsideRoots) do NOT receive
	// sandbox auto-allow and fall through to ask. Hard-deny paths
	// (/etc, /boot, $HOME, ...) are checked regardless of this value.
	WorkspaceRoot string

	// AllowOutsideRoots extends WorkspaceRoot with additional absolute
	// prefixes that count as "inside" for the write-op guard
	// (e.g., "/tmp"). Matched by path-segment prefix.
	AllowOutsideRoots []string
}

// DefaultConfirmationPolicy returns the default policy used by the
// async confirmation handler.
func DefaultConfirmationPolicy() *ConfirmationPolicy {
	return &ConfirmationPolicy{
		AutoAllowIfSandboxed: true,
		AlwaysAllowTools:     map[string]bool{},
		AlwaysConfirmTools: map[string]bool{
			// write_file and smart_edit always modify files — they must
			// always ask. Read-only tools (read_file etc.) are neutral.
			"write_file": true,
			"smart_edit": true,
		},
		WhitelistedCommands: map[string]bool{},
		WhitelistedPaths:    map[string]bool{},
		SubAgentTools:       map[string]bool{},
	}
}

// NeedsConfirmationForNonBash is the policy's fast-path for tools
// whose primary content is NOT a shell command (write_file, smart_edit,
// read_file, custom/MCP tools, …). Bash tools must go through
// DecideBash instead.
//
// Decision order:
//  1. SubAgent tools: skip confirmation (their internal calls are
//     validated independently).
//  2. Rule engine: allow / deny short-circuits. Ask falls through.
//  3. AlwaysAllowTools.
//  4. AlwaysConfirmTools.
//  5. Default: do not confirm (the bash-style "default ask" only
//     applies to shell commands; non-bash tools with no matching rule
//     are trusted by default).
func (p *ConfirmationPolicy) NeedsConfirmationForNonBash(toolName, content string) bool {
	if p == nil {
		return false
	}
	if p.SubAgentTools[toolName] {
		return false
	}
	if p.RuleEngine != nil && content != "" {
		decision := p.RuleEngine.Evaluate(toolName, content)
		switch decision.Behavior {
		case permissions.BehaviorAllow:
			return false
		case permissions.BehaviorDeny:
			return true
		case permissions.BehaviorAsk:
			// Fall through to the static maps below.
		}
	}
	if p.AlwaysAllowTools[toolName] {
		return false
	}
	if p.AlwaysConfirmTools[toolName] {
		return true
	}
	return false
}

// DecideBash runs the 6-step bash permission pipeline and returns the
// full decision. Used by the confirmation handler for any tool whose
// name matches isBashToolName.
func (p *ConfirmationPolicy) DecideBash(command string) BashDecision {
	if p == nil || command == "" {
		// Defensive: no policy → default ask.
		return BashDecision{
			Behavior: permissions.BehaviorAsk,
			Reason:   "no policy configured",
			Path:     PathDefaultAsk,
		}
	}
	useSandbox := false
	if p.SandboxDecider != nil {
		useSandbox = p.SandboxDecider(command)
	}
	checker := NewBashPermissionChecker(p.RuleEngine, p.AutoAllowIfSandboxed)
	checker.WorkspaceRoot = p.WorkspaceRoot
	checker.AllowOutsideRoots = p.AllowOutsideRoots
	checker.SandboxGate = p.SandboxGate
	return checker.Check(command, useSandbox)
}

// AddSubAgentTool marks a tool as a sub-agent tool.
func (p *ConfirmationPolicy) AddSubAgentTool(toolName string) {
	if p.SubAgentTools == nil {
		p.SubAgentTools = map[string]bool{}
	}
	p.SubAgentTools[toolName] = true
}

// AddWhitelistedCommand adds a command base name to the in-memory whitelist.
func (p *ConfirmationPolicy) AddWhitelistedCommand(cmd string) {
	if p.WhitelistedCommands == nil {
		p.WhitelistedCommands = map[string]bool{}
	}
	p.WhitelistedCommands[cmd] = true
}

// AddWhitelistedPath adds a path to the in-memory whitelist.
func (p *ConfirmationPolicy) AddWhitelistedPath(path string) {
	if p.WhitelistedPaths == nil {
		p.WhitelistedPaths = map[string]bool{}
	}
	p.WhitelistedPaths[path] = true
}
