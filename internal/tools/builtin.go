package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/oekit/concurrency/async"

	"github.com/tuxbuddy/ai-agent/internal/platform"
	"github.com/tuxbuddy/ai-agent/internal/sandbox"
)

// Bash-command timeout configuration (Phase 6).
//
// Baseline model:
//
//	default timeout = 120s (2 minutes)
//	max timeout     = 600s (10 minutes)
//
// with the public API in *seconds* (the LLM tool parameter is already
// seconds; switching units would break existing prompts).
// Env overrides use the suffix _SEC:
//
//	AI_BASH_DEFAULT_TIMEOUT_SEC — override built-in default (still clamped
//	                               to [1, effective-max])
//	AI_BASH_MAX_TIMEOUT_SEC     — override built-in hard cap (minimum is
//	                               always at least the effective default,
//	                               i.e. max(default, max))
//
// Rationale for raising the hard cap from 300s → 600s:
//
//	typical long-running-but-legit commands (go test ./... in large repos,
//	npm install on cold cache, pip install heavy deps, docker build) regularly
//	run 5-10 minutes. The previous 300s cap forced the LLM into a retry loop
//	where every retry also timed out. 600s covers the vast majority of cases
//	without removing the upper bound entirely.
const (
	defaultBashTimeoutSec = 120
	maxBashTimeoutSec     = 600
)

// getBashDefaultTimeoutSec returns the active default timeout, allowing env
// override. Invalid/zero values fall back to the compile-time default.
func getBashDefaultTimeoutSec() int {
	if v := platform.GetenvCompat("BASH_DEFAULT_TIMEOUT_SEC"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return defaultBashTimeoutSec
}

// getBashMaxTimeoutSec returns the active hard cap. It is always at least the
// effective default (i.e. `max(default, max)`) so
// that a mis-configured cap can never silently shorten the default.
func getBashMaxTimeoutSec() int {
	max := maxBashTimeoutSec
	if v := platform.GetenvCompat("BASH_MAX_TIMEOUT_SEC"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			max = n
		}
	}
	if def := getBashDefaultTimeoutSec(); max < def {
		max = def
	}
	return max
}

// ContextKey is a type for context keys in this package
type ContextKey string

// Context keys for passing information to tool handlers
const (
	// ContextKeyWorkDir is the key for the current working directory
	ContextKeyWorkDir ContextKey = "work_dir"
)

// FileReadParams defines parameters for file reading
type FileReadParams struct {
	FilePath string `json:"file_path"`
}

// FileWriteParams defines parameters for file writing
type FileWriteParams struct {
	FilePath string `json:"file_path"`
	Content  string `json:"content"`
}

// CommandExecParams defines parameters for command execution
type CommandExecParams struct {
	Command string `json:"command"`
	WorkDir string `json:"work_dir,omitempty"`
	Timeout int    `json:"timeout,omitempty"` // Timeout in seconds; defaults to the value returned by getBashDefaultTimeoutSec() (built-in 120s, env-overridable)
}

// FileReadTool creates a tool for reading file content
func FileReadTool() *Tool {
	return &Tool{
		Name:        "read_file",
		Description: "Reads the content of a file at the specified path. Returns the file content as a string.",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"file_path": map[string]interface{}{
					"type":        "string",
					"description": "The path to the file to read.",
				},
			},
			"required": []string{"file_path"},
		},
		Handler: fileReadHandler,
	}
}

// FileWriteTool creates a tool for writing file content
func FileWriteTool() *Tool {
	return &Tool{
		Name:        "write_file",
		Description: "Writes content to a file at the specified path. Creates the file if it doesn't exist, overwrites it if it does.",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"file_path": map[string]interface{}{
					"type":        "string",
					"description": "The path to the file to write.",
				},
				"content": map[string]interface{}{
					"type":        "string",
					"description": "The content to write to the file.",
				},
			},
			"required": []string{"file_path", "content"},
		},
		Handler: fileWriteHandler,
	}
}

// CommandExecTool creates a tool for executing shell commands
func CommandExecTool() *Tool {
	return &Tool{
		Name: "execute_command",
		Description: `Executes a shell command and returns its output.

IMPORTANT: Pass the COMPLETE command as a single string in the "command" parameter.
Examples:
  - {"command": "ls -la"}
  - {"command": "git status"}
  - {"command": "cat /etc/hosts"}

Do NOT split the command and arguments. The command string will be parsed automatically.
Commands have a 120-second timeout by default (configurable up to 600 seconds). Use only for non-interactive commands.`,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"command": map[string]interface{}{
					"type":        "string",
					"description": "The complete command to execute (e.g., 'ls -la', 'git status'). Include all arguments in this string.",
				},
				"work_dir": map[string]interface{}{
					"type":        "string",
					"description": "Optional. Working directory for command execution.",
				},
				"timeout": map[string]interface{}{
					"type":        "integer",
					"description": "Optional. Command timeout in seconds (default: 120, max: 600). Values above the cap are silently clamped.",
				},
			},
			"required": []string{"command"},
		},
		Handler: commandExecHandler,
	}
}

func commandExecHandler(ctx context.Context, params map[string]interface{}) (string, error) {
	var p CommandExecParams
	data, err := json.Marshal(params)
	if err != nil {
		return "", fmt.Errorf("failed to marshal params: %w", err)
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return "", fmt.Errorf("failed to parse params: %w", err)
	}

	// Resolve timeout via the bash-timeout configuration (Phase 6). Callers
	// may omit `timeout` (→ effective default), supply a positive value
	// (→ clamped to the effective cap), or supply 0/negative (→ default).
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = getBashDefaultTimeoutSec()
	}
	if max := getBashMaxTimeoutSec(); timeout > max {
		timeout = max
	}

	if strings.TrimSpace(p.Command) == "" {
		return "", fmt.Errorf("empty command")
	}

	// Determine working directory
	workDir := p.WorkDir
	if workDir == "" {
		if ctxWorkDir, ok := ctx.Value(ContextKeyWorkDir).(string); ok && ctxWorkDir != "" {
			workDir = ctxWorkDir
		}
	}

	// Check if user has explicitly approved this command via L0 confirmation.
	//
	// Invariant (Phase-4 B): even when the user has approved a command we
	// still execute it INSIDE the sandbox whenever one is available. The
	// L0-approved flag used to grant a full sandbox-bypass for "High/Critical"
	// commands, but with the RiskLevel concept removed that escape hatch is
	// no longer safe — a user clicking "approve" on "rm -rf ~" shouldn't also
	// implicitly disable every mount/seccomp restriction. Approval still
	// matters because it lets the command proceed past the confirmation gate;
	// execution hardening is the sandbox's job, not the UI's.
	//
	// We keep WithUserApproval in context because downstream handlers
	// (non-execute_command tools, audit log) still read it for attribution.
	_ = UserApprovalFromContext(ctx)

	// Fail-closed sandbox availability gate (issue #2).
	//
	// 安全评审要求：沙箱不可用时不得无声降级为无沙箱执行。CheckSandboxGate
	// 合成高危分类（特权提升/系统路径写/凭证读取/外联）与 mode 感知的
	// sandbox.DecideSandbox 决策：
	//
	//   - Refuse=true → 这里是最后一道防线：即使权限管线已经放行、用户已经
	//     批准，也不执行。错误包装 sandbox.ErrSandboxUnavailable 哨兵，
	//     可与普通命令失败区分（验收：错误码可区分）。同时写 REFUSE 审计。
	//   - DecisionSandbox → 有可用后端，命令按 Phase-5 模型决定是否包裹。
	//   - DecisionDegrade / DecisionExempt → 无沙箱执行，但分别写入
	//     DEGRADE / BYPASS 审计事件（验收：降级执行在审计日志中可检索）。
	//
	// 决策每次执行前实时计算（Manager.CanWrap 探测存活后端 +
	// landlock/seccomp 兜底），会话中途后端失效（例如 bwrap 被卸载）
	// 按同一策略处理。
	sandboxMgr := sandbox.FromContext(ctx)
	gate := CheckSandboxGate(sandboxMgr, p.Command)
	if gate.Refuse {
		if sandboxMgr != nil {
			sandboxMgr.AuditLog().LogRefuse(p.Command, "fail closed: "+gate.Reason)
		}
		bashPermLog.Warn("sandbox gate refused execution: cmd_hash=%s cmd_preview=%q reason=%q",
			hashCommand(p.Command), previewCommand(p.Command), gate.Reason)
		return "", fmt.Errorf("%w: %s", sandbox.ErrSandboxUnavailable, sandboxUnavailableErrorDetail(gate))
	}

	// Sandbox wrap (Phase 5 — readonly-only sandbox).
	//
	// Background: Phase 1-4 wrapped *every* command in bwrap, which caused
	// legitimate write commands (pip install, npm install, go build, ...) to
	// trip EPERM inside the sandbox and surface a confusing 4-option
	// "Sandbox Violation" menu to users. The model adopted here is different:
	// the sandbox only wraps commands that are *expected* not to
	// write/network — i.e. read-only commands. Writes run directly, gated by
	// the [y/n/a] permission prompt layer + OS-level user permissions.
	//
	// We follow the same model here:
	//   - read-only command → run inside sandbox (defence-in-depth against
	//     a misclassified command actually writing something, or against a
	//     command reading/exfiltrating via network)
	//   - anything else     → run directly via execDirect. The permission
	//     pipeline (DecideBash) already asked the user about it upfront.
	//
	// False-positive (readonly validator calls a writer "read-only"):
	//   the sandbox will EPERM the write, producing a clean [SANDBOX_DENIED]
	//   surface that the LLM can react to (e.g. switch to --user install).
	// False-negative (readonly validator refuses a truly read-only command):
	//   the command runs without sandbox. No harm done — it was read-only.
	if sandboxMgr != nil && gate.Kind == sandbox.DecisionSandbox &&
		shouldWrapInSandbox(p.Command) {
		// Sandbox path still uses context-based timeout for compatibility
		execCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
		defer cancel()
		return execWithSandbox(execCtx, sandboxMgr, p.Command, workDir, timeout)
	}

	// Unsandboxed execution audit (issue #2): 降级与显式豁免都必须可检索。
	switch gate.Kind {
	case sandbox.DecisionDegrade:
		// 本应受沙箱保护（或 allow_unsandboxed 放行的高危命令）却无保护执行。
		if sandboxMgr != nil {
			sandboxMgr.AuditLog().LogDegrade(p.Command, "unsandboxed execution: "+gate.DecisionReason)
		}
		bashPermLog.Warn("degraded execution WITHOUT sandbox: cmd_hash=%s cmd_preview=%q reason=%q",
			hashCommand(p.Command), previewCommand(p.Command), gate.DecisionReason)
	case sandbox.DecisionExempt:
		// 用户配置声明无需沙箱的命令：每次执行记 BYPASS，保持审计连续性。
		if sandboxMgr != nil {
			sandboxMgr.AuditLog().LogBypass(p.Command, "exempt_commands: "+gate.DecisionReason)
		}
	}

	// Direct execution (write commands, degraded low-risk commands, or
	// sandbox disabled by config).
	// Hardened with process-group isolation, output watchdog, env filtering.
	return execDirect(ctx, p.Command, workDir, timeout)
}

// execDirect executes a command with shell execution hardening:
//   - Process group isolation (Setpgid) for clean tree-kill on timeout
//   - Output size watchdog to prevent runaway output from filling memory
//   - Secure environment variable filtering
//   - extglob disabled via SecureShellExecutor
func execDirect(ctx context.Context, command, workDir string, timeout int) (string, error) {
	// Build a hardened command with extglob disabled
	executor := NewSecureShellExecutor("bash")
	hardenedCmd := executor.BuildCommand(command)
	defer executor.Cleanup() // remove the temp file holding the user command (IK4RN2)

	// Create a new timeout context specifically for this execution.
	// We use a raw exec.Command (not CommandContext) so we can control
	// the kill behavior ourselves — killing the entire process GROUP
	// instead of just the leader process.
	execCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	cmd := exec.Command("bash", "-c", hardenedCmd)
	if workDir != "" {
		cmd.Dir = workDir
	}

	// Run in new process group for clean tree-kill
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true,
	}

	// Sanitize environment
	cmd.Env = SecureEnv(os.Environ())

	// Use output watchdog to cap output size
	var outputBuf bytes.Buffer
	watchdog := NewOutputWatchdog(&outputBuf,
		WithMaxOutputSize(DefaultMaxOutputSize),
	)
	cmd.Stdout = watchdog
	cmd.Stderr = watchdog

	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("failed to start command: %w", err)
	}

	// Monitor context deadline in background — kill process GROUP on timeout
	doneCh := make(chan struct{})
	async.GoSafe(func() {
		select {
		case <-execCtx.Done():
			// Context expired (timeout or cancellation): kill entire process group
			if cmd.Process != nil {
				killProcessGroupByPID(cmd.Process.Pid, syscall.SIGKILL)
			}
		case <-doneCh:
			// Command finished normally
		}
	})

	// Wait for completion
	waitErr := cmd.Wait()
	close(doneCh)

	output := outputBuf.String()

	// Append truncation notice if output was capped
	if truncInfo := watchdog.TruncateInfo(); truncInfo != "" {
		output += truncInfo
	}

	if waitErr != nil {
		if execCtx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("command timeout after %d seconds\nOutput: %s", timeout, output)
		}
		if ctx.Err() != nil {
			return "", fmt.Errorf("command cancelled\nOutput: %s", output)
		}
		return "", fmt.Errorf("command failed: %w\nOutput: %s", waitErr, output)
	}
	return output, nil
}

// killProcessGroupByPID kills the entire process group for the given PID.
// Falls back to killing just the process if PGID lookup fails.
func killProcessGroupByPID(pid int, sig syscall.Signal) {
	if pid <= 0 {
		return
	}
	pgid, err := syscall.Getpgid(pid)
	if err == nil && pgid > 0 {
		syscall.Kill(-pgid, sig)
		return
	}
	syscall.Kill(pid, sig)
}

// execWithSandbox executes a command inside the sandbox.
func execWithSandbox(ctx context.Context, mgr *sandbox.Manager, command, workDir string, timeout int) (string, error) {
	// Select policy based on risk assessment
	policy := selectSandboxPolicy(mgr, command, workDir)
	audit := mgr.AuditLog()

	// Audit: log policy selection
	audit.Log(sandbox.AuditEvent{
		Type:    sandbox.AuditEventPolicy,
		Backend: mgr.ActiveBackend(),
		Policy:  policy.Name,
		Command: command,
		WorkDir: workDir,
		Result:  "selected",
	})

	// Execute in sandbox
	proc := mgr.NewProcess(ctx, policy, "sh", "-c", command)
	if workDir != "" {
		proc.SetDir(workDir)
	}

	output, err := proc.CombinedOutput()

	if err == nil {
		// Audit: successful execution
		audit.LogExec(mgr.ActiveBackend(), policy.Name, command, workDir, "success", "")
		return string(output), nil
	}

	// Check if this is a sandbox violation
	violation := sandbox.ClassifySandboxError(err, output, command, proc.Backend(), proc.PolicyName())
	if violation == nil {
		// Not a sandbox error — command itself failed
		audit.LogExec(mgr.ActiveBackend(), policy.Name, command, workDir, "error", err.Error())
		if ctx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("command timeout after %d seconds\nOutput: %s", timeout, string(output))
		}
		return "", fmt.Errorf("command failed: %w\nOutput: %s", err, string(output))
	}

	// Audit: sandbox violation
	audit.LogViolation(mgr.ActiveBackend(), policy.Name, command, workDir, violation.Detail)

	// Sandbox violation detected — check if we have a confirmation callback
	confirmFunc := SandboxConfirmFuncFromContext(ctx)
	if confirmFunc == nil {
		// Non-interactive mode: use configured default action
		cfg := mgr.GetConfig()
		if cfg != nil && cfg.NonInteractive.OnViolation == sandbox.ActionRetryRelaxed {
			audit.LogUserAction(command, "auto_retry_relaxed", "non-interactive")
			relaxed := sandbox.RelaxPolicy(policy)
			proc2 := mgr.NewProcess(ctx, relaxed, "sh", "-c", command)
			if workDir != "" {
				proc2.SetDir(workDir)
			}
			return proc2.CombinedOutputString()
		}
		audit.LogUserAction(command, "auto_denied", "non-interactive")
		return "", fmt.Errorf("[SANDBOX_DENIED] %s (non-interactive, auto-denied)", violation.Detail)
	}

	// Interactive mode: request user confirmation
	confirm := sandbox.BuildConfirmation(violation, mgr.HasFallbackBackend())
	action, confirmErr := confirmFunc(confirm)
	if confirmErr != nil {
		audit.LogUserAction(command, "confirm_error", confirmErr.Error())
		return "", fmt.Errorf("sandbox confirmation failed: %w", confirmErr)
	}

	// Audit: user action
	audit.LogUserAction(command, action.String(), violation.Detail)

	switch action {
	case sandbox.ActionCancel:
		return sandbox.FormatViolationForLLM(violation, sandbox.ActionCancel), nil

	case sandbox.ActionRetryRelaxed:
		relaxedPolicy := sandbox.RelaxPolicy(policy)
		proc2 := mgr.NewProcess(ctx, relaxedPolicy, "sh", "-c", command)
		if workDir != "" {
			proc2.SetDir(workDir)
		}
		return proc2.CombinedOutputString()

	case sandbox.ActionBypassOnce:
		// Bypass requires double confirmation (extreme risk)
		reconfirm := &sandbox.Confirmation{
			Violation:         violation,
			AvailableActions:  []sandbox.UserAction{sandbox.ActionCancel, sandbox.ActionBypassOnce},
			RecommendedAction: sandbox.ActionCancel,
		}
		action2, err2 := confirmFunc(reconfirm)
		if err2 != nil || action2 != sandbox.ActionBypassOnce {
			return sandbox.FormatViolationForLLM(violation, sandbox.ActionCancel), nil
		}
		// Execute without sandbox
		return execDirect(ctx, command, workDir, timeout)

	case sandbox.ActionAddWhitelist:
		mgr.AddRuntimeWhitelist(violation.Detail)
		proc3 := mgr.NewProcess(ctx, policy, "sh", "-c", command)
		if workDir != "" {
			proc3.SetDir(workDir)
		}
		return proc3.CombinedOutputString()

	case sandbox.ActionFallbackBackend:
		// Re-run the command under the alternative backend (issue #12). The
		// action is only offered when HasFallbackBackend() is true, so a nil
		// fallback here is unexpected; treat it as a cancellation to keep
		// confirmation-menu semantics and execution behavior consistent.
		fallback := mgr.FallbackBackend()
		if fallback == nil {
			audit.LogUserAction(command, "fallback_unavailable", violation.Detail)
			return sandbox.FormatViolationForLLM(violation, sandbox.ActionCancel), nil
		}
		procFB := mgr.NewProcess(ctx, policy, "sh", "-c", command)
		procFB.SetBackend(fallback)
		if workDir != "" {
			procFB.SetDir(workDir)
		}
		outputFB, errFB := procFB.CombinedOutputString()
		if errFB != nil {
			audit.LogExec(fallback.Type(), policy.Name, command, workDir, "error", errFB.Error())
			if ctx.Err() == context.DeadlineExceeded {
				return "", fmt.Errorf("command timeout after %d seconds\nOutput: %s", timeout, outputFB)
			}
			return "", fmt.Errorf("command failed under fallback backend %s: %w\nOutput: %s", fallback.Type(), errFB, outputFB)
		}
		audit.LogExec(fallback.Type(), policy.Name, command, workDir, "success", "")
		return outputFB, nil

	default:
		return "", fmt.Errorf("unknown sandbox action: %d", action)
	}
}

// selectSandboxPolicy chooses a sandbox policy based on lightweight command
// security analysis.
//
// Post Phase-4 (B-option): the RiskLevel/RiskAssessor machinery was deleted,
// so policy selection now uses the same signals the 6-step permission pipeline
// uses — AnalyzeCommandSecurity (severe parser-level findings) and
// IsReadOnlyCommand (positive safety evidence). The mapping is intentionally
// simple:
//
//	tool-policy override       → honoured verbatim
//	severe security violation  → strict (read-only FS, no net)
//	known read-only command    → standard (read-only is enough)
//	everything else            → standard (the default sandbox box)
//
// This is coarser than the old 5-level risk ladder on purpose: commands that
// the old assessor would have called "High" but that the security analyzer
// doesn't flag as severe (`rm -rf /tmp/foo`, `curl …`) now all run under the
// standard policy, which is still a meaningful confinement (writable only
// under workDir, networking allowed, no /etc or /root writes). True escape
// attempts — command substitution, IFS injection, LD_PRELOAD, Unicode
// obfuscation — are still classified severe by AnalyzeCommandSecurity and
// fall through to strict.
func selectSandboxPolicy(mgr *sandbox.Manager, command, workDir string) *sandbox.SandboxPolicy {
	if workDir == "" {
		// Use configured sandbox work directory, falls back to cwd
		workDir = mgr.GetWorkDir()
	}

	cfg := mgr.GetConfig()

	// Check tool-specific policy override first — an explicit admin choice
	// always wins over auto-detection.
	if cfg != nil && cfg.ToolPolicies != nil {
		if policyName, ok := cfg.ToolPolicies["execute_command"]; ok {
			return policyByName(policyName, workDir, cfg)
		}
	}

	// Severe security finding → lock it down hard.
	if sec := AnalyzeCommandSecurity(command); sec != nil && !sec.Safe && sec.HasSevereViolation() {
		return sandbox.PolicyStrict([]string{workDir})
	}

	// Everything else — including confirmed read-only commands and
	// ordinary mutating commands — runs under the standard policy.
	return sandbox.PolicyStandard(workDir, extraReadPaths(cfg))
}

// policyByName returns a policy by its config name.
func policyByName(name, workDir string, cfg *sandbox.Config) *sandbox.SandboxPolicy {
	switch name {
	case "strict":
		return sandbox.PolicyStrict([]string{workDir})
	case "permissive":
		return sandbox.PolicyPermissive()
	default:
		return sandbox.PolicyStandard(workDir, extraReadPaths(cfg))
	}
}

// extraReadPaths returns additional read paths from config.
func extraReadPaths(cfg *sandbox.Config) []string {
	if cfg == nil {
		return nil
	}
	return cfg.ExtraReadPaths
}

// shouldWrapInSandbox decides whether a command should be wrapped by the
// bwrap sandbox. Per Phase-5 the sandbox is reserved for *read-only*
// commands.
//
// Override hook: setting env AI_SANDBOX_WRAP_ALL=1 restores the pre-Phase-5
// behaviour of wrapping every command. Intended for debugging /
// regression-testing the old path only; not documented for end users.
func shouldWrapInSandbox(command string) bool {
	if platform.GetenvCompat("SANDBOX_WRAP_ALL") == "1" {
		return true
	}
	return IsReadOnlyCommand(command).IsReadOnly
}

// SandboxConfirmFunc is a callback to request user confirmation for sandbox violations.
type SandboxConfirmFunc func(*sandbox.Confirmation) (sandbox.UserAction, error)

var sandboxConfirmKey = &struct{ name string }{"sandbox-confirm-func"}

// WithSandboxConfirmFunc stores a sandbox confirmation callback in context.
func WithSandboxConfirmFunc(ctx context.Context, fn SandboxConfirmFunc) context.Context {
	return context.WithValue(ctx, sandboxConfirmKey, fn)
}

// SandboxConfirmFuncFromContext retrieves the sandbox confirmation callback.
func SandboxConfirmFuncFromContext(ctx context.Context) SandboxConfirmFunc {
	fn, _ := ctx.Value(sandboxConfirmKey).(SandboxConfirmFunc)
	return fn
}

// UserApprovalInfo carries information about a user's L0 confirmation decision.
//
// Post Phase-4 (B-option): the old RiskLevel field was removed along with
// the rest of the RiskAssessor machinery. "Approved" is now the only
// signal — true iff the user explicitly accepted the tool call at the
// confirmation prompt. Downstream handlers still read this for audit
// attribution, but sandbox policy is chosen independently (see
// selectSandboxPolicy) and approval no longer grants sandbox bypass.
type UserApprovalInfo struct {
	Approved bool
}

var userApprovalKey = &struct{ name string }{"user-approval-info"}

// WithUserApproval stores user approval info in context.
func WithUserApproval(ctx context.Context, info *UserApprovalInfo) context.Context {
	return context.WithValue(ctx, userApprovalKey, info)
}

// UserApprovalFromContext retrieves user approval info from context.
func UserApprovalFromContext(ctx context.Context) *UserApprovalInfo {
	info, _ := ctx.Value(userApprovalKey).(*UserApprovalInfo)
	return info
}

// fileReadHandler also gets sandbox support for read operations.
func fileReadHandler(ctx context.Context, params map[string]interface{}) (string, error) {
	var p FileReadParams
	data, err := json.Marshal(params)
	if err != nil {
		return "", fmt.Errorf("failed to marshal params: %w", err)
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return "", fmt.Errorf("failed to parse params: %w", err)
	}

	// SPEC-B2: path guard — normalize, reject symlink escape and
	// configured deny prefixes. Uses the PathGuardConfig installed on
	// ctx via WithPathGuard (see agent layer / B3). When absent, the
	// zero-value config still rejects empty paths.
	resolved, err := CheckReadPath(p.FilePath, effectivePathGuard(ctx))
	if err != nil {
		return "", fmt.Errorf("file_read rejected: %w", err)
	}

	// For file reads, we use direct Go file I/O (no exec) so sandbox is less relevant.
	// Landlock can't protect in-process reads without sandbox-apply.
	// We still benefit from the soft defense (risk assessment + confirmation).
	content, err := os.ReadFile(resolved)
	if err != nil {
		return "", fmt.Errorf("failed to read file: %w", err)
	}

	return string(content), nil
}

// fileWriteHandler also gets sandbox support for write operations.
func fileWriteHandler(ctx context.Context, params map[string]interface{}) (string, error) {
	var p FileWriteParams
	data, err := json.Marshal(params)
	if err != nil {
		return "", fmt.Errorf("failed to marshal params: %w", err)
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return "", fmt.Errorf("failed to parse params: %w", err)
	}

	// SPEC-B2: path guard — enforces hard deny list + workspace root +
	// symlink escape. Must run before any filesystem mutation, whether
	// we end up going through the sandbox or writing directly.
	pgCfg := effectivePathGuard(ctx)
	resolved, err := CheckWritePath(p.FilePath, pgCfg)
	if err != nil {
		return "", fmt.Errorf("file_write rejected: %w", err)
	}

	// Check if sandbox is available and can isolate file writes
	sandboxMgr := sandbox.FromContext(ctx)
	if sandboxMgr != nil && sandboxMgr.Enabled() && sandboxMgr.ActiveBackend() != sandbox.BackendNone {
		// SPEC-B2: pin sandbox read scope to the workspace root when
		// one is configured, instead of filepath.Dir(resolved) which
		// silently widens access to whatever parent the target lives
		// in (e.g. /tmp or /etc).
		workDir := pgCfg.WorkspaceRoot
		if workDir == "" {
			workDir = filepath.Dir(resolved)
		}
		policy := sandbox.PolicyWriteFile(resolved, workDir)

		execCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()

		proc := sandboxMgr.NewProcess(execCtx, policy, "tee", resolved)
		proc.SetStdin(strings.NewReader(p.Content))
		_, err := proc.CombinedOutput()
		if err != nil {
			// If sandbox write fails, check if it's a violation
			violation := sandbox.ClassifySandboxError(err, nil, "tee "+resolved, proc.Backend(), proc.PolicyName())
			if violation != nil {
				return "", fmt.Errorf("sandbox blocked file write: %s", violation.Detail)
			}
			return "", fmt.Errorf("failed to write file (sandboxed): %w", err)
		}
		return fmt.Sprintf("Successfully wrote %d bytes to %s", len(p.Content), resolved), nil
	}

	// SPEC-B4: direct write path goes through OpenOutputFileSecure so
	// symlinks at the final component are refused (O_NOFOLLOW). We
	// truncate-write semantics here (the legacy path used os.WriteFile),
	// so clear the file after opening.
	if err := secureOverwrite(resolved, []byte(p.Content)); err != nil {
		return "", fmt.Errorf("failed to write file: %w", err)
	}

	return fmt.Sprintf("Successfully wrote %d bytes to %s", len(p.Content), resolved), nil
}

// secureOverwrite writes data to path with O_NOFOLLOW + O_TRUNC semantics.
// It preserves the "refuse to follow symlinks at the final component"
// property of OpenOutputFileSecure while giving callers a WriteFile-like
// truncating write (vs. the append-only behavior of the raw helper).
func secureOverwrite(path string, data []byte) error {
	// Remove any pre-existing regular file so a fresh O_CREAT|O_EXCL-ish
	// flow isn't necessary — but do NOT remove through a symlink.
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refuse to overwrite symlink: %s", path)
		}
	}
	// O_WRONLY|O_CREATE|O_TRUNC|O_NOFOLLOW mirrors WriteFile semantics
	// but refuses symlinks at the final component.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	if _, werr := f.Write(data); werr != nil {
		_ = f.Close()
		return werr
	}
	return f.Close()
}

// RegisterBuiltinTools registers core builtin tools to a registry.
func RegisterBuiltinTools(registry *Registry) {
	registry.Register(FileReadTool())
	registry.Register(FileWriteTool())
	registry.Register(CommandExecTool())
}
