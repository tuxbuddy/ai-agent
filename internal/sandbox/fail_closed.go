package sandbox

// fail_closed.go implements the rejection policy enforced when the sandbox
// layer is unavailable (issue #2, P0 security requirement).
//
// Security invariant: 沙箱能力不可用时必须拒绝高危命令执行 (fail closed),
// 而不是降级到无沙箱执行 (fail open).
//
// Before this file existed, every "sandbox unavailable" outcome silently
// downgraded to unsandboxed execution:
//
//   - ShouldSandbox returned UseSandbox=false and callers ran the command
//     directly;
//   - Process.CombinedOutput logged a warning and exec'd without isolation;
//   - execWithSandboxApply fell back to direct execution when sandbox-apply
//     setup failed.
//
// The policy now is:
//
//   - sandbox fully available                    → normal execution paths
//   - capability unavailable + high-risk command → REJECTED with an error
//     that wraps ErrSandboxUnavailable and carries the [SANDBOX_UNAVAILABLE]
//     marker (distinguishable from ordinary command failures)
//   - capability unavailable + explicit exemption
//     (Config.ExemptCommands)                    → allowed, audited as BYPASS
//   - capability unavailable + explicit opt-out
//     (Config.Mode=="disabled" or
//      Config.AllowUnsandboxedExec)              → allowed, audited as BYPASS
//   - capability unavailable + low-risk command  → degraded execution allowed,
//     audited as DEGRADED so it is retrievable from the audit log
//
// The classification of "high-risk" is a caller concern (the tools layer owns
// the command analyzers); this package only owns availability + policy.

import (
	"errors"
	"fmt"
)

// ErrSandboxUnavailable is the sentinel error wrapped by every rejection
// produced by the fail-closed gate. Callers distinguish "sandbox unavailable"
// from ordinary command failures via errors.Is(err, ErrSandboxUnavailable).
var ErrSandboxUnavailable = errors.New("sandbox unavailable")

// SandboxUnavailableMarker is the stable, greppable prefix embedded in every
// user-facing rejection message. It lets the LLM layer and log tooling tell
// "the sandbox refused to run this" apart from "the command itself failed"
// ([SANDBOX_DENIED] covers in-sandbox policy violations; this marker covers
// the sandbox being unavailable in the first place).
const SandboxUnavailableMarker = "[SANDBOX_UNAVAILABLE]"

// SandboxUnavailableError is returned when the fail-closed gate rejects a
// command because no sandbox backend is available.
type SandboxUnavailableError struct {
	// Reason explains why the sandbox is unavailable (e.g. "no backend").
	Reason string
	// Command is the rejected command line.
	Command string
}

// Error implements the error interface. The message always starts with
// SandboxUnavailableMarker so downstream surfaces can detect the condition
// without type assertions.
func (e *SandboxUnavailableError) Error() string {
	return fmt.Sprintf("%s 沙箱不可用(%s)，已拒绝执行: %s — 按安全策略 fail closed；如确需无沙箱执行，请配置 sandbox.allow_unsandboxed_exec=true（并承担安全风险）",
		SandboxUnavailableMarker, e.Reason, e.Command)
}

// Unwrap makes errors.Is(err, ErrSandboxUnavailable) work.
func (e *SandboxUnavailableError) Unwrap() error { return ErrSandboxUnavailable }

// ExecutionRisk is the coarse risk class the fail-closed gate acts on.
// The caller (tools layer) derives it from the command-security analyzers.
type ExecutionRisk int

const (
	// RiskLow marks commands with provable side-effect-free behaviour
	// (read-only validators passed, no severe security findings). These may
	// degrade to unsandboxed execution when the sandbox is unavailable, but
	// every such execution is audited.
	RiskLow ExecutionRisk = iota
	// RiskHigh marks privileged, credential-touching, exfiltration-capable,
	// or system-path-mutating commands. These are REJECTED when the sandbox
	// is unavailable.
	RiskHigh
)

// String returns the audit-friendly name of the risk class.
func (r ExecutionRisk) String() string {
	switch r {
	case RiskHigh:
		return "high"
	default:
		return "low"
	}
}

// IsSandboxAvailable reports whether a viable sandbox layer exists right
// now. It re-probes the backend on every call so that mid-session loss
// (e.g. bwrap uninstalled while the agent runs) is detected.
func IsSandboxAvailable(mgr *Manager) bool {
	return mgr != nil && mgr.Enabled() && mgr.ActiveBackend() != BackendNone && mgr.IsBackendAvailable()
}

// unsandboxedAllowance describes why unsandboxed execution is (or is not)
// permitted for a command.
type unsandboxedAllowance struct {
	allowed bool
	// explicit is true when permission comes from an explicit user choice
	// (exempt list, mode=disabled, allow_unsandboxed_exec) rather than the
	// low-risk degrade path. Explicit allowances are audited as BYPASS,
	// degradations as DEGRADED.
	explicit bool
	// reason is the audit/UI text.
	reason string
}

// evaluateUnsandboxed is the pure decision core of the fail-closed gate
// (kept side-effect free so it is unit-testable without an audit logger).
func evaluateUnsandboxed(mgr *Manager, command string, risk ExecutionRisk, exempt bool) unsandboxedAllowance {
	cfg := mgr.GetConfig()
	if cfg != nil {
		if cfg.Mode == "disabled" {
			// Explicit global opt-out: the user configured sandbox off.
			// This is the documented "allow unsandboxed" switch; execution
			// is permitted but must remain auditable.
			return unsandboxedAllowance{allowed: true, explicit: true,
				reason: "sandbox disabled by configuration (explicit opt-out)"}
		}
		if cfg.AllowUnsandboxedExec {
			return unsandboxedAllowance{allowed: true, explicit: true,
				reason: "allow_unsandboxed_exec=true (explicit opt-out)"}
		}
	}
	if exempt {
		return unsandboxedAllowance{allowed: true, explicit: true,
			reason: "command is explicitly exempt (Config.ExemptCommands)"}
	}
	if risk == RiskHigh {
		return unsandboxedAllowance{allowed: false,
			reason: "high-risk command (privileged/credential/exfiltration/system-write)"}
	}
	return unsandboxedAllowance{allowed: true, explicit: false,
		reason: "low-risk read-only command; degraded to unsandboxed execution"}
}

// GuardUnsandboxedExecution is the fail-closed gate consulted immediately
// before a command is allowed to execute OUTSIDE the sandbox.
//
// Contract (mgr == nil is treated as "sandbox unavailable"):
//
//	sandbox fully available                → nil (normal execution)
//	unavailable + explicit exemption/opt-out → nil; audited as BYPASS
//	unavailable + RiskHigh                 → *SandboxUnavailableError;
//	                                         audited as denied VIOLATION
//	unavailable + RiskLow                  → nil; audited as DEGRADED
//
// The gate never blocks execution when the sandbox is fully available —
// callers use it as a cheap pre-execution re-check (IsSandboxAvailable
// re-probes the backend on every call, closing the "backend died
// mid-session" gap).
func GuardUnsandboxedExecution(mgr *Manager, command string, risk ExecutionRisk, exempt bool) error {
	if IsSandboxAvailable(mgr) {
		return nil
	}

	// Why is the sandbox unavailable? Used in rejection/bypass messages.
	reason := "no sandbox manager"
	if mgr != nil {
		if !mgr.Enabled() {
			reason = "sandbox disabled or no capability detected"
		} else if mgr.ActiveBackend() == BackendNone {
			reason = "no sandbox backend available"
		} else {
			reason = "sandbox backend lost mid-session (Available()=false)"
		}
	}

	allowance := unsandboxedAllowance{allowed: false, reason: "sandbox unavailable"}
	if mgr != nil {
		allowance = evaluateUnsandboxed(mgr, command, risk, exempt)
	} else if risk == RiskLow {
		// No manager at all (tool invoked without sandbox wiring): low-risk
		// commands may degrade; high-risk must fail closed.
		allowance = unsandboxedAllowance{allowed: true, explicit: false,
			reason: "no sandbox manager; low-risk read-only command degraded"}
	}

	audit := &AuditLogger{enabled: false}
	if mgr != nil {
		audit = mgr.AuditLog()
	}

	if !allowance.allowed {
		audit.Log(AuditEvent{
			Type:    AuditEventViolation,
			Backend: mgrBackendType(mgr),
			Command: command,
			Result:  "denied",
			Detail:  fmt.Sprintf("fail_closed: sandbox unavailable (%s); risk=%s; %s", reason, risk, allowance.reason),
		})
		if mgr != nil {
			mgr.logger.Error("sandbox: 拒绝执行高危命令（沙箱不可用: %s）: %s", reason, command)
		}
		return &SandboxUnavailableError{Reason: reason, Command: command}
	}

	// Allowed without protection: bypass (explicit) or degrade (low-risk).
	kind := AuditEventBypass
	if !allowance.explicit {
		kind = AuditEventExec // a degraded execution is still an execution
	}
	audit.Log(AuditEvent{
		Type:    kind,
		Backend: mgrBackendType(mgr),
		Command: command,
		Result:  unsandboxedResult(kind),
		Detail:  fmt.Sprintf("unsandboxed execution permitted (%s); risk=%s; %s", reason, risk, allowance.reason),
	})
	if mgr != nil {
		mgr.logger.Warn("sandbox: 无沙箱执行 (%s, risk=%s): %s — %s", reason, risk, command, allowance.reason)
	}
	return nil
}

// mgrBackendType returns the backend type for audit records, tolerating nil.
func mgrBackendType(mgr *Manager) BackendType {
	if mgr == nil {
		return BackendNone
	}
	return mgr.ActiveBackend()
}

// unsandboxedResult maps the audit event kind to the result string stored in
// the audit log. Result strings are stable so that degraded / bypassed
// unsandboxed executions are retrievable with a plain grep:
//
//	grep 'result=degraded_unsandboxed' sandbox-audit.log
//	grep 'result=bypassed'             sandbox-audit.log
func unsandboxedResult(kind AuditEventType) string {
	if kind == AuditEventBypass {
		return "bypassed"
	}
	return "degraded_unsandboxed"
}
