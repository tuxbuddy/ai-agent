package sandbox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// Process represents a sandboxed child process.
type Process struct {
	cmd     *exec.Cmd
	policy  *SandboxPolicy
	manager *Manager
	// policyPipeRead is the parent's read end of the policy pipe passed to the
	// sandbox-apply child via ExtraFiles. The child receives a dup'd copy at
	// Start time, so the parent must close its own reference once the child has
	// been started to avoid leaking a file descriptor per execution (issue
	// IK0XP1). Closed via closePolicyPipe().
	policyPipeRead *os.File
}

// NewProcess creates a new sandboxed process.
func (m *Manager) NewProcess(
	ctx context.Context,
	policy *SandboxPolicy,
	name string,
	args ...string,
) *Process {
	cmd := exec.CommandContext(ctx, name, args...)

	// Filter environment variables
	cmd.Env = FilterEnv(policy.InheritEnv)

	// Run in new process group for clean kill
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true,
	}

	// Apply runtime whitelist paths
	if whitelistPaths := m.GetRuntimeWhitelist(); len(whitelistPaths) > 0 {
		for _, p := range whitelistPaths {
			policy.PathRules = append(policy.PathRules, PathRule{
				Path:      p,
				Access:    CapFSRead,
				Recursive: true,
			})
		}
	}

	// Apply escape prevention deny-write paths
	if m.escapePrevention != nil {
		denyPaths := m.escapePrevention.AllDenyWritePaths()
		if len(denyPaths) > 0 {
			policy.DenyWritePaths = append(policy.DenyWritePaths, denyPaths...)
		}
	}

	return &Process{
		cmd:     cmd,
		policy:  policy,
		manager: m,
	}
}

// SetDir sets the working directory.
func (p *Process) SetDir(dir string) {
	p.cmd.Dir = dir
}

// SetStdin sets the stdin reader.
func (p *Process) SetStdin(r io.Reader) {
	p.cmd.Stdin = r
}

// SetStdout sets the stdout writer.
func (p *Process) SetStdout(w io.Writer) {
	p.cmd.Stdout = w
}

// SetStderr sets the stderr writer.
func (p *Process) SetStderr(w io.Writer) {
	p.cmd.Stderr = w
}

// Command returns the original command string.
func (p *Process) Command() string {
	return strings.Join(p.cmd.Args, " ")
}

// Backend returns the backend type used.
func (p *Process) Backend() BackendType {
	return p.manager.ActiveBackend()
}

// PolicyName returns the policy name.
func (p *Process) PolicyName() string {
	return p.policy.Name
}

// CombinedOutput executes the command in the sandbox and returns combined output.
// Routes to the appropriate backend automatically.
//
// Fail closed (issue #2): when the backend was lost mid-session, or when no
// isolation is available at all (and the sandbox was not explicitly disabled
// by configuration), the command is REJECTED with a *SandboxUnavailableError
// instead of silently executing without protection.
func (p *Process) CombinedOutput() ([]byte, error) {
	backend := p.manager.backend

	// Mid-session backend loss (issue #2 item 3): a backend was selected at
	// initialisation but is no longer functional right now (e.g. the bwrap
	// binary was removed while the agent runs). Refuse to execute — the
	// caller surfaces the same fail-closed policy as a missing backend.
	if backend != nil && !backend.Available() {
		p.manager.AuditLog().Log(AuditEvent{
			Type:    AuditEventViolation,
			Backend: backend.Type(),
			Command: p.Command(),
			Result:  "denied",
			Detail:  "fail_closed: sandbox backend lost mid-session (Available()=false)",
		})
		return nil, &SandboxUnavailableError{
			Reason:  "sandbox backend lost mid-session",
			Command: p.Command(),
		}
	}

	switch {
	case backend != nil && backend.Type() == BackendLandlock:
		return p.execWithSandboxApply()
	case backend != nil && backend.Type() == BackendBwrap:
		return p.execWithBwrap()
	default:
		if p.manager.seccompOK {
			return p.execWithSeccompOnly()
		}
		if p.manager.config != nil && p.manager.config.Mode == "disabled" {
			// Explicit opt-out: the documented contract (mode="disabled")
			// executes directly; bypasses are audited by the caller's gate.
			return p.cmd.CombinedOutput()
		}
		// Fail closed (issue #2): no isolation available at all — refuse to
		// execute rather than silently downgrading to unsandboxed exec.
		p.manager.AuditLog().Log(AuditEvent{
			Type:    AuditEventViolation,
			Backend: BackendNone,
			Command: p.Command(),
			Result:  "denied",
			Detail:  "fail_closed: no sandbox backend available",
		})
		return nil, &SandboxUnavailableError{
			Reason:  "no sandbox backend available",
			Command: p.Command(),
		}
	}
}

// CombinedOutputString is a convenience method that returns output as string.
func (p *Process) CombinedOutputString() (string, error) {
	output, err := p.CombinedOutput()
	return string(output), err
}

// Start starts the sandboxed process without waiting.
func (p *Process) Start() error {
	backend := p.manager.backend

	switch {
	case backend != nil && backend.Type() == BackendBwrap:
		bwrapBackend := backend.(*BwrapBackend)
		if err := bwrapBackend.WrapCommand(p.cmd, p.policy); err != nil {
			return fmt.Errorf("bwrap wrap: %w", err)
		}
		return p.cmd.Start()
	default:
		// For Landlock + seccomp-only modes, need sandbox-apply
		if err := p.prepareSandboxApply(); err != nil {
			return err
		}
		if err := p.cmd.Start(); err != nil {
			// Setup succeeded but Start failed: make sure the policy pipe is
			// not leaked when the child never inherits it.
			p.closePolicyPipe()
			return err
		}
		// The child has inherited a dup'd copy of the policy pipe via
		// ExtraFiles; the parent no longer needs its read end. Closing it here
		// prevents a per-execution FD leak (issue IK0XP1).
		p.closePolicyPipe()
		return nil
	}
}

// Wait waits for the process to finish.
func (p *Process) Wait() error {
	return p.cmd.Wait()
}

// execWithSandboxApply uses the self-exec sandbox-apply pattern for Landlock + seccomp.
//
// Fail closed (issue #2): when sandbox-apply setup fails in the parent, the
// command is rejected unless NonInteractivePolicy.AllowUnsandboxed (the
// explicit opt-out switch) permits unsandboxed execution — in which case the
// fallback is audited as a BYPASS instead of being silent.
func (p *Process) execWithSandboxApply() ([]byte, error) {
	allowUnsandboxed := p.manager.config != nil && p.manager.config.NonInteractive.AllowUnsandboxed
	if err := p.prepareSandboxApply(); err != nil {
		if allowUnsandboxed {
			p.manager.logger.Warn("sandbox: sandbox-apply setup failed: %v, executing directly (allow_unsandboxed=true)", err)
			p.manager.AuditLog().Log(AuditEvent{
				Type:    AuditEventBypass,
				Backend: p.manager.ActiveBackend(),
				Command: p.Command(),
				Result:  "bypassed",
				Detail:  fmt.Sprintf("sandbox-apply setup failed, explicit unsandboxed fallback: %v", err),
			})
			return p.cmd.CombinedOutput()
		}
		p.manager.AuditLog().Log(AuditEvent{
			Type:    AuditEventViolation,
			Backend: p.manager.ActiveBackend(),
			Command: p.Command(),
			Result:  "denied",
			Detail:  fmt.Sprintf("fail_closed: sandbox-apply setup failed: %v", err),
		})
		return nil, &SandboxUnavailableError{
			Reason:  fmt.Sprintf("sandbox-apply setup failed: %v", err),
			Command: p.Command(),
		}
	}
	// The child inherits a dup'd copy of the policy pipe via ExtraFiles inside
	// CombinedOutput (which calls Start). Close the parent's read end once the
	// command has run to avoid leaking a descriptor per execution (issue IK0XP1).
	defer p.closePolicyPipe()
	return p.cmd.CombinedOutput()
}

// prepareSandboxApply sets up the self-exec sandbox-apply pattern.
func (p *Process) prepareSandboxApply() error {
	// Propagate the non-interactive unsandboxed-fallback flag so the
	// sandbox-apply child applies the correct fail-closed policy
	// (issue IK18MR). Copy the policy to avoid mutating the caller's.
	policy := *p.policy
	if p.manager.config != nil {
		policy.AllowUnsandboxed = p.manager.config.NonInteractive.AllowUnsandboxed
	}
	policyJSON, err := json.Marshal(&policy)
	if err != nil {
		return fmt.Errorf("marshal policy: %w", err)
	}

	pr, pw, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("create policy pipe: %w", err)
	}

	selfExe, err := os.Executable()
	if err != nil {
		pr.Close()
		pw.Close()
		return fmt.Errorf("get executable: %w", err)
	}

	// Preserve the working directory
	dir := p.cmd.Dir
	originalArgs := p.cmd.Args

	// Build sandbox-apply command
	p.cmd.Path = selfExe
	p.cmd.Args = append([]string{"sandbox-apply", "--policy-fd=3", "--"}, originalArgs...)
	p.cmd.ExtraFiles = append(p.cmd.ExtraFiles, pr)
	// Remember the parent's read end so it can be closed once the child has
	// inherited a dup'd copy via ExtraFiles at Start time. Failing to close it
	// leaks one FD per sandbox execution (issue IK0XP1).
	p.policyPipeRead = pr
	if dir != "" {
		p.cmd.Dir = dir
	}

	// Write policy to pipe asynchronously
	go func() {
		pw.Write(policyJSON)
		pw.Close()
	}()

	return nil
}

// closePolicyPipe closes the parent's copy of the policy pipe read end, if any.
// It is safe to call after the child process has been started (the child holds
// its own dup'd descriptor) and is a no-op when no sandbox-apply pipe was set
// up (e.g. bwrap backend or setup failure).
func (p *Process) closePolicyPipe() {
	if p.policyPipeRead != nil {
		p.policyPipeRead.Close()
		p.policyPipeRead = nil
	}
}

// execWithBwrap wraps the command with bwrap.
func (p *Process) execWithBwrap() ([]byte, error) {
	bwrapBackend := p.manager.backend.(*BwrapBackend)

	if err := bwrapBackend.WrapCommand(p.cmd, p.policy); err != nil {
		return nil, fmt.Errorf("bwrap wrap: %w", err)
	}

	return p.cmd.CombinedOutput()
}

// execWithSeccompOnly uses sandbox-apply but skips Landlock (no PathRules).
func (p *Process) execWithSeccompOnly() ([]byte, error) {
	seccompPolicy := &SandboxPolicy{
		Name:        p.policy.Name + "-seccomp-only",
		PathRules:   nil, // Empty → sandbox-apply will skip Landlock
		AllowedCaps: p.policy.AllowedCaps,
		InheritEnv:  p.policy.InheritEnv,
	}

	// Temporarily swap policy
	origPolicy := p.policy
	p.policy = seccompPolicy
	defer func() { p.policy = origPolicy }()

	return p.execWithSandboxApply()
}

// FilterEnv filters environment variables, keeping only whitelisted ones.
func FilterEnv(allowed []string) []string {
	if len(allowed) == 0 {
		allowed = []string{
			"PATH", "HOME", "USER", "LANG", "LC_ALL",
			"TERM", "SHELL", "TMPDIR", "TZ",
		}
	}
	allowSet := make(map[string]bool, len(allowed))
	for _, k := range allowed {
		allowSet[k] = true
	}

	var result []string
	for _, env := range os.Environ() {
		parts := strings.SplitN(env, "=", 2)
		if len(parts) == 2 && allowSet[parts[0]] {
			result = append(result, env)
		}
	}
	return result
}
