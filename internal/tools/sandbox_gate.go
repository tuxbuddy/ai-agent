package tools

// sandbox_gate.go — the fail-closed sandbox gate (issue #2).
//
// 安全评审要求：沙箱能力不可用时必须拒绝高危命令执行，而不是降级到
// 无沙箱执行。本文件提供两件事：
//
//  1. IsHighRiskWithoutSandbox — 轻量高危命令分类器，覆盖 issue #2 点名的
//     四类风险（特权提升 / 任意写系统路径 / 凭证读取 / 外联）。它只在
//     「沙箱不可用」时才参与决策（有后端时命令照常进沙箱，不受影响），
//     因此偏保守的匹配是可接受的：误报的代价是一次可解释的拒绝，漏报
//     的代价是无保护执行。
//  2. CheckSandboxGate — 把分类结果与 sandbox.DecideSandbox 的
//     fail-closed 策略合成为单一闸门判定，供两个强制执行点共用：
//
//     - 权限管线（bash_permissions.go）：拒绝以 BehaviorDeny +
//       PathSandboxUnavailableDeny 呈现，模型无需打扰用户即被拒绝；
//     - 执行层（builtin.go commandExecHandler）：最后一道防线，返回
//       可用 errors.Is(err, sandbox.ErrSandboxUnavailable) 识别的错误，
//       保证即使用户已批准也不会无保护执行。
//
// 逃生通道（均为显式配置，默认关闭/为空）：
//   - sandbox.exempt_commands：声明某命令无需沙箱（豁免优先于拒绝）；
//   - sandbox.allow_unsandboxed: true：把拒绝放宽为降级执行并记审计；
//   - sandbox.mode: disabled：整体关闭沙箱（既有行为）。

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/tuxbuddy/ai-agent/internal/permissions"
	"github.com/tuxbuddy/ai-agent/internal/platform"
	"github.com/tuxbuddy/ai-agent/internal/sandbox"
)

// High-risk categories reported by IsHighRiskWithoutSandbox. Exported so
// tests, audit records, and refusal messages share one vocabulary.
const (
	HighRiskPrivilegeEscalation = "privilege_escalation" // sudo / su / doas / pkexec
	HighRiskSystemPathWrite     = "system_path_write"    // 危险系统路径写操作（/etc、/boot、$HOME 等）
	HighRiskCredentialAccess    = "credential_access"    // 凭证文件访问（~/.ssh、.env、~/.aws 等）
	HighRiskNetworkEgress       = "network_egress"       // 外联客户端（curl/wget/ssh/scp/nc 等）
)

// highRiskPrivilegeCommands are base commands that escalate privileges.
// 匹配的是复合段的首个有效命令（经安全包装剥离），因此 `echo sudo`
// 不会命中，而 `sudo rm ...`、`doas cat ...` 会命中。
var highRiskPrivilegeCommands = map[string]bool{
	"sudo":   true,
	"su":     true,
	"doas":   true,
	"pkexec": true,
}

// highRiskNetworkCommands are base commands that open outbound network
// connections — the primary exfiltration channel once the sandbox's
// network isolation is gone. git 家族刻意不在列：push/fetch 走用户
// 权限规则 + 确认流程，不在沙箱闸门里一刀切。
var highRiskNetworkCommands = map[string]bool{
	"curl":   true,
	"wget":   true,
	"nc":     true,
	"ncat":   true,
	"netcat": true,
	"socat":  true,
	"ssh":    true,
	"scp":    true,
	"sftp":   true,
	"ftp":    true,
	"telnet": true,
	"rsync":  true,
}

// devTcpPattern catches bash's built-in /dev/tcp and /dev/udp pseudo-device
// network access, which needs no external binary. Reuses the same signal as
// bash_security.go's exfiltration check.
var devTcpPattern = regexp.MustCompile(`/dev/(tcp|udp)/`)

// credentialPathMarkers are substrings that indicate the command touches a
// credential-bearing file (SSH keys, cloud credentials, .env secrets, ...).
// 匹配是「整条命令字符串」级别且刻意保守：`echo 'rm ~/.ssh/x'` 这类
// 纯展示命令也会被拦，但换号侧是 `cat x > ~/.ssh/authorized_keys`
// （经重定向写凭证文件）这类真实攻击一定被拦住。
//
// 注：".env" 需要 dot 前缀，因此 venv/environ/enhance 等词不会误命中；
// ".pem" 同理只匹配带扩展名的证书/私钥文件。
var credentialPathMarkers = []string{
	"/.ssh/",
	"/.aws",
	"/.gnupg",
	"/.kube/config",
	"/.netrc",
	"/.git-credentials",
	"/.docker/config.json",
	"/.config/gcloud",
	"/.config/gh/hosts.yml",
	"/.npmrc",
	"/.pypirc",
	"id_rsa",
	"id_ed25519",
	"id_ecdsa",
	"authorized_keys",
	"credentials.json",
	".htpasswd",
	".pem",
	".env",
}

// SandboxGateResult is the verdict of the fail-closed sandbox gate.
type SandboxGateResult struct {
	// Refuse is true when the command must NOT be executed (fail closed).
	Refuse bool
	// Reason is a machine-friendly explanation (stable English strings),
	// non-empty when Refuse is true.
	Reason string
	// Kind carries the full sandbox decision category so the execution
	// layer can distinguish degrade (audit + run unsandboxed) / exempt
	// (audit bypass + run unsandboxed) / sandbox (wrap) / disabled.
	Kind sandbox.DecisionKind
	// DecisionReason is the raw ShouldSandboxDecision.Reason from
	// sandbox.DecideSandbox (for audit records).
	DecisionReason string
}

// IsHighRiskWithoutSandbox reports whether `command` falls into one of the
// four high-risk categories from issue #2 when it would run without sandbox
// protection. Returns the first matching category (priority: privilege >
// system write > credential > network) or "" when the command is not
// high-risk.
func IsHighRiskWithoutSandbox(command string) (bool, string) {
	// Category 1+2: base-command classification per compound segment.
	for _, seg := range permissions.SplitCompoundCommand(command) {
		base := segmentBaseCommand(seg)
		if base == "" {
			continue
		}
		if highRiskPrivilegeCommands[base] {
			return true, HighRiskPrivilegeEscalation
		}
		if highRiskNetworkCommands[base] {
			return true, HighRiskNetworkEgress
		}
	}

	// bash 内建 /dev/tcp、/dev/udp 外联（无需外部二进制）。
	if devTcpPattern.MatchString(command) {
		return true, HighRiskNetworkEgress
	}

	// Category 3: 危险系统路径写操作。复用 write-op guard 的 hard
	// 清单（/, /etc, /boot, $HOME, ...），与权限管线的
	// path_dangerous_ask 判定保持同一口径。空 context 只关闭软性
	// workspace 检查，hard 检查不受影响。
	if writeOp := CheckCompoundWriteOps(command, WriteOpGuardContext{}); writeOp.Triggered && writeOp.Hard {
		return true, HighRiskSystemPathWrite
	}

	// Category 4: 凭证文件访问。子串级匹配，见 credentialPathMarkers 注释。
	lowered := strings.ToLower(command)
	for _, marker := range credentialPathMarkers {
		if strings.Contains(lowered, marker) {
			return true, HighRiskCredentialAccess
		}
	}

	return false, ""
}

// segmentBaseCommand extracts the effective base command of a single
// compound segment: safe wrappers / env assignments are peeled via
// permissions.NormalizeForRuleMatch, then the first token is taken.
// `sudo` 等特权提升命令不是 safe wrapper，不会被剥掉——这正好让
// `sudo curl` 停在特权提升类别上。
func segmentBaseCommand(seg string) string {
	normalized := permissions.NormalizeForRuleMatch(seg)
	parts := splitSegmentTokens(normalized)
	if len(parts) == 0 {
		return ""
	}
	return parts[0]
}

// CheckSandboxGate is the single fail-closed gate shared by the permission
// pipeline and the execution layer. It classifies the command, asks the
// sandbox manager for the mode-aware decision, and maps DecisionRefuse to
// a refusal verdict.
//
// mgr may be nil (no sandbox manager at all): that is treated as "sandbox
// unavailable" with default (auto) semantics — high-risk refused, low-risk
// degrade.
func CheckSandboxGate(mgr *sandbox.Manager, command string) SandboxGateResult {
	highRisk, category := IsHighRiskWithoutSandbox(command)
	dec := sandbox.DecideSandbox(mgr, command, highRisk)

	result := SandboxGateResult{
		Kind:           dec.Kind,
		DecisionReason: dec.Reason,
	}
	if !dec.Refused() {
		return result
	}

	reason := "sandbox_unavailable"
	if category != "" {
		reason += " high_risk=" + category
	}
	result.Refuse = true
	result.Reason = reason + ": " + dec.Reason
	return result
}

// sandboxUnavailableErrorDetail renders the operator-facing hint appended to
// refusal errors. Enumerates every escape hatch so the LLM / user can act.
// issue #5：同时追加平台能力清单里确实缺失的沙箱能力标记
// （[UNSUPPORTED:<capability>]），让模型与用户看到能力边界——
// 例如 darwin 上是「平台没有沙箱机制」而非「环境未装 bwrap」。
func sandboxUnavailableErrorDetail(gate SandboxGateResult) string {
	detail := fmt.Sprintf(
		"[SANDBOX_UNAVAILABLE] refused to execute without sandbox protection (fail closed): %s. "+
			"Fix: install bubblewrap, set sandbox.allow_unsandboxed=true (audited), "+
			"or add this command to sandbox.exempt_commands.",
		gate.Reason)
	for _, name := range []string{
		platform.CapSandboxBwrap, platform.CapSandboxLandlock,
		platform.CapSandboxSeccomp, platform.CapFSBoundary,
	} {
		if marker := platform.FormatUnsupported(name); marker != "" {
			detail += " " + marker
		}
	}
	return detail
}
