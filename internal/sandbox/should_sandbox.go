package sandbox

// should_sandbox.go provides a single, decoupled decision — "should we run
// this in the sandbox?" — that does NOT depend on risk levels, permissions,
// or user confirmation state.
//
// In the legacy code, selectSandboxPolicy folded three orthogonal questions
// into one (what policy, do we need confirmation, is sandbox available). This
// file provides the first of the two replacement questions. The companion
// is tools.CheckBashPermission.
//
// Rule of thumb:
//
//	- Sandbox is ON by default for everything that could run user code.
//	- A tiny, explicit exclusion list lets specific commands bypass the sandbox
//	  when they are known to require extra host access (e.g. "sudo journalctl").
//	- There are NO graduated sandbox policies based on risk: sandbox is binary.
//
// The per-command policy selection (standard vs strict) still lives in the
// caller (tools.selectSandboxPolicy) because ai-agent's sandbox backends
// support multiple mount profiles. That is an implementation detail of
// "how to sandbox", not "whether to sandbox".

import (
	"strings"
)

// ShouldSandboxDecision carries the binary decision plus a reason string for
// audit/UI.
type ShouldSandboxDecision struct {
	UseSandbox bool
	Reason     string
}

// ShouldSandbox decides whether to wrap `command` in the sandbox.
//
// Contract:
//   - mgr == nil or disabled sandbox                     → (false, "sandbox disabled")
//   - mgr has no viable backend                          → (false, "no backend")
//   - command matches Manager.IsCommandExempt            → (false, "explicit exemption")
//   - otherwise                                          → (true,  "default: sandbox")
//
// Explicit exemptions come from Config.ExemptCommands, which is the single
// user-facing knob; everything else is sandboxed.
func ShouldSandbox(mgr *Manager, command string) ShouldSandboxDecision {
	if mgr == nil {
		return ShouldSandboxDecision{UseSandbox: false, Reason: "no sandbox manager"}
	}
	if !mgr.Enabled() {
		return ShouldSandboxDecision{UseSandbox: false, Reason: "sandbox disabled"}
	}
	if mgr.ActiveBackend() == BackendNone {
		return ShouldSandboxDecision{UseSandbox: false, Reason: "no sandbox backend available"}
	}
	if strings.TrimSpace(command) == "" {
		return ShouldSandboxDecision{UseSandbox: false, Reason: "empty command"}
	}
	if mgr.IsCommandExempt(command) {
		return ShouldSandboxDecision{UseSandbox: false, Reason: "command is explicitly exempt"}
	}
	return ShouldSandboxDecision{UseSandbox: true, Reason: "default: sandbox all commands"}
}
