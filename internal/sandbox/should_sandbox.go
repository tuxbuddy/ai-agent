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
//
// issue #2（fail closed）：自本文件引入 DecisionKind / DecideSandbox 起，
// 「沙箱不可用」不再被无声地表达为「不使用沙箱」：
//
//   - mode=enabled：沙箱是硬性要求，无可用后端时命令被拒绝（DecisionRefuse）；
//   - mode=auto（默认）：高危命令（调用方传入 highRisk=true）被拒绝，
//     低危命令允许降级执行，但决策被显式标记为 DecisionDegrade，
//     由调用方记入审计（AuditLogger.LogDegrade）；
//   - mode=disabled：用户显式关闭沙箱，维持旧行为（DecisionDisabled）；
//   - 显式豁免（ExemptCommands）在任何模式下都不会被拒绝 —— 那是用户
//     明确声明「该命令无需沙箱」的配置，与「能力缺失导致的降级」是两回事。
//
// 绕过开关 Config.AllowUnsandboxed（默认 false）把上述拒绝放宽为降级执行，
// 开启时调用方必须显著告警并记审计。Apply 层的
// NonInteractivePolicy.AllowUnsandboxed 与本开关相互独立。

import (
	"errors"
	"strings"
)

// Sandbox mode values for Config.Mode. Kept as constants so call sites stop
// hard-coding raw strings.
const (
	ModeAuto     = "auto"     // 默认：尽力而为，沙箱不可用时按 fail-closed 策略处理
	ModeEnabled  = "enabled"  // 强制：无可用后端时拒绝执行（fail closed）
	ModeDisabled = "disabled" // 显式关闭沙箱（绕过开关，非默认值）
)

// ErrSandboxUnavailable is the sentinel error returned (wrapped) when a
// command is refused because the sandbox is required but not available.
// Callers can use errors.Is(err, ErrSandboxUnavailable) to distinguish
// "refused by the sandbox gate" from a regular command failure.
//
// issue #2 验收项：错误码必须可区分「沙箱不可用被拒绝」与「命令自身失败」。
var ErrSandboxUnavailable = errors.New("sandbox unavailable")

// DecisionKind expresses the final category of a sandbox decision. It makes
// the previously implicit fail-open contract explicit and greppable:
// "capability unavailable" (degrade/refuse) is no longer conflated with
// "explicit exemption" (exempt).
type DecisionKind string

const (
	// DecisionSandbox — 有可用后端，命令将进入沙箱。
	DecisionSandbox DecisionKind = "sandbox"
	// DecisionExempt — 命中显式豁免名单（或空命令），按用户配置不经沙箱。
	// 不是能力缺失，拒绝策略不适用于该类别。
	DecisionExempt DecisionKind = "exempt"
	// DecisionDegrade — 沙箱不可用，按策略允许降级为无沙箱执行。
	// 调用方必须显式标记「本次执行未被沙箱保护」并记入审计。
	DecisionDegrade DecisionKind = "degrade"
	// DecisionRefuse — 沙箱不可用且策略要求 fail closed，命令必须拒绝执行。
	DecisionRefuse DecisionKind = "refuse"
	// DecisionDisabled — 用户显式关闭沙箱（mode=disabled），维持旧行为。
	DecisionDisabled DecisionKind = "disabled"
)

// ShouldSandboxDecision carries the binary decision plus a reason string for
// audit/UI. Kind carries the fail-closed-aware category; UseSandbox/Reason
// keep the legacy binary contract for existing callers.
type ShouldSandboxDecision struct {
	UseSandbox bool
	// Kind is the decision category (sandbox/exempt/degrade/refuse/disabled).
	// Empty only for the zero value; DecideSandbox always sets it.
	Kind DecisionKind
	// Reason is a short, stable English string suitable for logs and audit.
	Reason string
}

// Refused reports whether the decision requires the caller to refuse
// execution (fail closed). Convenience for call sites that only care about
// the refuse/not-refuse split.
func (d ShouldSandboxDecision) Refused() bool { return d.Kind == DecisionRefuse }

// ShouldSandbox decides whether to wrap `command` in the sandbox.
//
// Legacy binary contract (kept for existing callers — the fail-closed-aware
// categories are available via DecideSandbox):
//
//	mgr == nil, disabled sandbox, no viable backend, empty command or
//	explicit exemption                → (false, <matching reason>)
//	otherwise                         → (true,  "default: sandbox")
//
// Since issue #2 the "no viable backend" check uses Manager.CanWrap (live
// probe covering both the bwrap backend and the Landlock/seccomp
// sandbox-apply fallback, detects mid-session backend loss) instead of the
// startup-time ActiveBackend snapshot.
func ShouldSandbox(mgr *Manager, command string) ShouldSandboxDecision {
	dec := DecideSandbox(mgr, command, false)
	return ShouldSandboxDecision{UseSandbox: dec.UseSandbox, Kind: dec.Kind, Reason: dec.Reason}
}

// DecideSandbox is the fail-closed-aware decision used by the execution and
// permission layers.
//
// Contract (Kind → semantics):
//
//	mgr == nil                                      → highRisk: refuse / else: degrade
//	mode == disabled                                → disabled  (explicit opt-out)
//	empty command                                   → exempt    ("empty command")
//	command matches Manager.IsCommandExempt         → exempt    (explicit, not a degrade)
//	no isolation available (Manager.CanWrap false)  → enabled: refuse (or degrade when
//	                                                  Config.AllowUnsandboxed)
//	                                                  auto: highRisk → refuse (or degrade
//	                                                  when AllowUnsandboxed) / else degrade
//	otherwise                                       → sandbox   (wrap it)
//
// "No isolation available" means Manager.CanWrap() == false: no live bwrap
// backend AND no Landlock/seccomp sandbox-apply fallback. It is probed on
// every decision so a backend that dies mid-session is handled by the same
// policy (issue #2 item 3).
//
// `highRisk` is supplied by the caller (tools.IsHighRiskWithoutSandbox); the
// sandbox package stays deliberately risk-agnostic.
func DecideSandbox(mgr *Manager, command string, highRisk bool) ShouldSandboxDecision {
	if mgr == nil {
		// 没有管理器等于沙箱能力完全缺失：与「无可用后端」同一策略。
		if highRisk {
			return refuseDecision("no sandbox manager: high-risk command refuses unsandboxed execution")
		}
		return degradeDecision("no sandbox manager")
	}
	if mgr.config.Mode == ModeDisabled {
		return ShouldSandboxDecision{UseSandbox: false, Kind: DecisionDisabled, Reason: "sandbox disabled"}
	}
	if strings.TrimSpace(command) == "" {
		return ShouldSandboxDecision{UseSandbox: false, Kind: DecisionExempt, Reason: "empty command"}
	}
	if mgr.IsCommandExempt(command) {
		return ShouldSandboxDecision{UseSandbox: false, Kind: DecisionExempt, Reason: "command is explicitly exempt"}
	}
	if !mgr.CanWrap() {
		// 沙箱能力不可用（无存活后端且无 landlock/seccomp 兜底）：
		// 按 mode + AllowUnsandboxed 决定拒绝还是降级。
		if mgr.config.AllowUnsandboxed {
			return degradeDecision("no sandbox backend available (allow_unsandboxed=true: degraded execution permitted)")
		}
		if mgr.config.Mode == ModeEnabled {
			return refuseDecision("no sandbox backend available (fail closed: mode=enabled requires a sandbox)")
		}
		if highRisk {
			return refuseDecision("no sandbox backend available (fail closed: high-risk command)")
		}
		return degradeDecision("no sandbox backend available (degraded: low-risk command runs unsandboxed)")
	}
	return ShouldSandboxDecision{UseSandbox: true, Kind: DecisionSandbox, Reason: "default: sandbox all commands"}
}

// refuseDecision returns a fail-closed decision.
func refuseDecision(reason string) ShouldSandboxDecision {
	return ShouldSandboxDecision{UseSandbox: false, Kind: DecisionRefuse, Reason: reason}
}

// degradeDecision returns a degrade (unsandboxed, audited) decision.
func degradeDecision(reason string) ShouldSandboxDecision {
	return ShouldSandboxDecision{UseSandbox: false, Kind: DecisionDegrade, Reason: reason}
}
