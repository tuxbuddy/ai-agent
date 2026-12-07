package sandbox

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// SandboxApplyMain is the entry point for the sandbox-apply subprocess.
// It reads a SandboxPolicy from fd 3, applies Landlock + seccomp,
// then execve's the actual command.
//
// This function never returns on success (replaced by execve).
// On failure it prints to stderr and calls os.Exit.
func SandboxApplyMain() {
	// Parse --policy-fd and find "--" separator
	// Handle two invocation patterns:
	//   Pattern 1 (self-exec): os.Args = ["sandbox-apply", "--policy-fd=3", "--", "sh", "-c", "cmd"]
	//   Pattern 2 (subcommand): os.Args = ["/path/to/ai", "sandbox-apply", "--policy-fd=3", "--", "sh", "-c", "cmd"]
	policyFd := 3 // default
	var cmdArgs []string

	args := os.Args[1:] // skip argv[0]
	// If pattern 2, skip the "sandbox-apply" subcommand argument
	if len(args) > 0 && args[0] == "sandbox-apply" {
		args = args[1:]
	}
	dashFound := false
	for i, arg := range args {
		if arg == "--" {
			cmdArgs = args[i+1:]
			dashFound = true
			break
		}
		if strings.HasPrefix(arg, "--policy-fd=") {
			fmt.Sscanf(arg, "--policy-fd=%d", &policyFd)
		}
	}

	if !dashFound || len(cmdArgs) == 0 {
		fmt.Fprintf(os.Stderr, "sandbox: no command specified after '--'\n")
		os.Exit(126)
	}

	// Read policy from fd
	policyFile := os.NewFile(uintptr(policyFd), "policy-pipe")
	if policyFile == nil {
		fmt.Fprintf(os.Stderr, "sandbox: invalid policy fd %d\n", policyFd)
		os.Exit(126)
	}

	policyJSON, err := io.ReadAll(policyFile)
	policyFile.Close()
	if err != nil {
		fmt.Fprintf(os.Stderr, "sandbox: read policy: %v\n", err)
		os.Exit(126)
	}

	var policy SandboxPolicy
	if err := json.Unmarshal(policyJSON, &policy); err != nil {
		fmt.Fprintf(os.Stderr, "sandbox: parse policy: %v\n", err)
		os.Exit(126)
	}

	// Apply Landlock (only if PathRules exist and kernel supports it).
	//
	// Fail-closed (issue IK18MR): if Landlock was requested but the kernel
	// does not support it, or ApplyLandlock returns an error, the command
	// must NOT run without filesystem isolation unless the policy explicitly
	// allows unsandboxed execution.
	var applyFail sandboxApplyFailure
	if len(policy.PathRules) > 0 {
		abiVersion := DetectLandlock()
		if abiVersion <= 0 {
			applyFail.landlockUnsupported = true
			fmt.Fprintf(os.Stderr, "sandbox: landlock: not supported by kernel\n")
		} else if err := ApplyLandlock(&policy, abiVersion); err != nil {
			applyFail.landlockErr = err
			fmt.Fprintf(os.Stderr, "sandbox: landlock: %v\n", err)
		}
	}

	// Apply seccomp (after Landlock, as seccomp is more restrictive).
	// Same fail-closed policy: a seccomp failure means syscall filtering is
	// inactive, so we refuse to execve unless AllowUnsandboxed is set.
	if err := ApplySeccomp(&policy); err != nil {
		applyFail.seccompErr = err
		fmt.Fprintf(os.Stderr, "sandbox: seccomp: %v\n", err)
	}

	if applyFail.any() {
		if !policy.AllowUnsandboxed {
			fmt.Fprintf(os.Stderr,
				"sandbox: refusing to execute without protection (landlock_unsupported=%v landlock_err=%v seccomp_err=%v). Set allow_unsandboxed=true to force unsandboxed execution.\n",
				applyFail.landlockUnsupported, applyFail.landlockErr, applyFail.seccompErr)
			os.Exit(126)
		}
		fmt.Fprintf(os.Stderr, "sandbox: WARNING executing without full sandbox protection (allow_unsandboxed=true)\n")
	}

	// Find the binary
	binary, err := exec.LookPath(cmdArgs[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "sandbox: %v\n", err)
		os.Exit(127)
	}

	// execve replaces the current process
	env := FilterEnv(policy.InheritEnv)
	err = syscall.Exec(binary, cmdArgs, env)
	// If we reach here, exec failed
	fmt.Fprintf(os.Stderr, "sandbox: exec: %v\n", err)
	os.Exit(126)
}

// sandboxApplyFailure records which sandbox layers failed to apply.
type sandboxApplyFailure struct {
	landlockUnsupported bool  // Landlock was requested but the kernel lacks support
	landlockErr         error // ApplyLandlock returned an error
	seccompErr          error // ApplySeccomp returned an error
}

func (f sandboxApplyFailure) any() bool {
	return f.landlockUnsupported || f.landlockErr != nil || f.seccompErr != nil
}

// failClosedError returns a non-nil error when the sandbox failed to apply
// and the policy does not permit unsandboxed execution (fail-closed).
//
// This is the pure decision helper extracted from SandboxApplyMain so the
// fail-closed behaviour can be unit-tested without invoking real Landlock/
// seccomp syscalls (issue IK18MR).
func failClosedError(policy *SandboxPolicy, f sandboxApplyFailure) error {
	if !f.any() {
		return nil
	}
	if policy != nil && policy.AllowUnsandboxed {
		return nil
	}
	return fmt.Errorf(
		"sandbox apply failed (landlock_unsupported=%v landlock_err=%v seccomp_err=%v): refusing to execute without protection",
		f.landlockUnsupported, f.landlockErr, f.seccompErr,
	)
}
