package sandbox

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"

	"github.com/oekit/pkg/stringx"
)

// ViolationType classifies sandbox violation events.
type ViolationType int

const (
	// ViolationPolicyDenied - sandbox policy blocked the operation (EPERM/EACCES).
	ViolationPolicyDenied ViolationType = iota
	// ViolationInitFailed - sandbox backend failed to initialize.
	ViolationInitFailed
	// ViolationSeccompKill - seccomp terminated the process (SIGSYS).
	ViolationSeccompKill
)

// String returns the string representation.
func (v ViolationType) String() string {
	switch v {
	case ViolationPolicyDenied:
		return "policy_denied"
	case ViolationInitFailed:
		return "init_failed"
	case ViolationSeccompKill:
		return "seccomp_kill"
	default:
		return "unknown"
	}
}

// Violation describes a sandbox violation event.
type Violation struct {
	Type       ViolationType
	Command    string
	Backend    BackendType
	PolicyName string
	Detail     string
	RawError   error
	RawOutput  []byte
}

// Error implements the error interface.
func (v *Violation) Error() string {
	return fmt.Sprintf("sandbox violation (%s): %s", v.Type, v.Detail)
}

// UserAction represents the user's choice after a sandbox violation.
type UserAction int

const (
	ActionCancel          UserAction = iota // Cancel execution
	ActionRetryRelaxed                      // Retry with relaxed policy
	ActionBypassOnce                        // Bypass sandbox for this execution only
	ActionAddWhitelist                      // Add path to whitelist and retry
	ActionFallbackBackend                   // Fall back to alternative backend
)

// String returns the string representation.
func (a UserAction) String() string {
	switch a {
	case ActionCancel:
		return "cancel"
	case ActionRetryRelaxed:
		return "retry_relaxed"
	case ActionBypassOnce:
		return "bypass_once"
	case ActionAddWhitelist:
		return "add_whitelist"
	case ActionFallbackBackend:
		return "fallback_backend"
	default:
		return "unknown"
	}
}

// Confirmation is a sandbox violation confirmation request passed to the UI layer.
type Confirmation struct {
	Violation         *Violation
	AvailableActions  []UserAction
	RecommendedAction UserAction
}

// NonInteractivePolicy defines behavior in CI/CD or background mode.
type NonInteractivePolicy struct {
	OnViolation      UserAction `json:"on_violation" yaml:"on_violation"`
	AllowFallback    bool       `json:"allow_fallback" yaml:"allow_fallback"`
	AllowUnsandboxed bool       `json:"allow_unsandboxed" yaml:"allow_unsandboxed"`
}

// DefaultNonInteractivePolicy returns the safest default.
func DefaultNonInteractivePolicy() NonInteractivePolicy {
	return NonInteractivePolicy{
		OnViolation:      ActionCancel,
		AllowFallback:    true,
		AllowUnsandboxed: false,
	}
}

// ClassifySandboxError examines an execution error and determines if it's
// a sandbox violation. Returns nil if the error is not sandbox-related.
//
// The classification is conservative: only errors that are clearly sandbox-related
// are flagged. Command output containing "Permission denied" strings (e.g., from
// ls showing inaccessible files) does NOT count as a sandbox violation — only
// the error object itself and non-zero exit codes are checked.
func ClassifySandboxError(err error, output []byte, command string, backend BackendType, policyName string) *Violation {
	if err == nil {
		return nil
	}

	// Type C: seccomp SIGSYS (process killed by seccomp)
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if status, ok := exitErr.Sys().(syscall.WaitStatus); ok {
			if status.Signaled() && status.Signal() == syscall.Signal(0x1f) { // SIGSYS = 31
				return &Violation{
					Type:       ViolationSeccompKill,
					Command:    command,
					Backend:    backend,
					PolicyName: policyName,
					Detail:     "process killed by seccomp (SIGSYS)",
					RawError:   err,
					RawOutput:  output,
				}
			}
		}
	}

	outputStr := string(output)

	// Type B: sandbox initialization failure (bwrap crash, sandbox-apply errors)
	// Check this BEFORE permission errors, because sandbox init errors may also contain EPERM.
	if isSandboxInitError(outputStr, err) {
		return &Violation{
			Type:       ViolationInitFailed,
			Command:    command,
			Backend:    backend,
			PolicyName: policyName,
			Detail:     err.Error(),
			RawError:   err,
			RawOutput:  output,
		}
	}

	// Type A: filesystem EPERM / EACCES (Landlock or seccomp denied)
	// Only check the error message and stderr lines that are clearly from the
	// sandbox layer (starting with the command name or containing [Errno]).
	// We do NOT flag command stdout containing "Permission denied" — that's often
	// from the command itself (e.g., `ls` showing files the user can't read).
	if isPermissionViolation(err, outputStr, backend) {
		detail := extractViolationDetail(outputStr)
		if detail == "" {
			detail = err.Error()
		}
		return &Violation{
			Type:       ViolationPolicyDenied,
			Command:    command,
			Backend:    backend,
			PolicyName: policyName,
			Detail:     detail,
			RawError:   err,
			RawOutput:  output,
		}
	}

	return nil
}

// isPermissionViolation determines if an error is a sandbox permission violation
// rather than a normal command error that happens to mention "Permission denied".
func isPermissionViolation(err error, output string, backend BackendType) bool {
	// Check the Go error itself (this is from the OS, reliable)
	errStr := err.Error()
	if containsPermissionError(errStr) {
		return true
	}

	// For bwrap/landlock backends, stderr permission errors are likely from the sandbox
	if backend != BackendNone {
		// Check stderr output, but be more targeted: look for patterns that
		// indicate the *sandbox* denied access, not the command itself reporting
		// about files it can't read.
		lines := strings.Split(output, "\n")
		for _, line := range lines {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			// "[Errno 1] Operation not permitted" — Python/yum pattern from sandbox
			if strings.Contains(line, "[Errno 1]") || strings.Contains(line, "[Errno 13]") {
				return true
			}
			// Direct syscall failures indicating sandbox
			if strings.Contains(line, "EPERM") || strings.Contains(line, "EACCES") {
				return true
			}
		}
	}

	return false
}

// containsPermissionError checks for EPERM/EACCES indicators.
func containsPermissionError(s string) bool {
	return strings.Contains(s, "Operation not permitted") ||
		strings.Contains(s, "Permission denied") ||
		strings.Contains(s, "EPERM") ||
		strings.Contains(s, "EACCES")
}

// isSandboxInitError checks if the error indicates sandbox initialization failure.
func isSandboxInitError(output string, err error) bool {
	return strings.Contains(output, "bwrap:") ||
		strings.Contains(output, "sandbox: ") ||
		strings.Contains(err.Error(), "sandbox init") ||
		strings.Contains(err.Error(), "bwrap:") ||
		strings.Contains(err.Error(), "create ruleset")
}

// extractViolationDetail extracts meaningful detail from error output.
func extractViolationDetail(output string) string {
	lines := strings.Split(output, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if containsPermissionError(line) {
			return line
		}
	}
	if out, truncated := stringx.TruncBytes(output, 200); truncated {
		return out + "..."
	}
	return output
}

// isReadOnlyFSViolation checks if the output indicates an EROFS (Read-only file system)
// error, which occurs when bwrap --ro-bind prevents writes to a path.
func isReadOnlyFSViolation(output string) bool {
	// Check for the explicit "Read-only file system" message.
	// This appears in Python/yum as "[Errno 30] Read-only file system"
	// and in C programs as "Read-only file system" (strerror(EROFS)).
	return strings.Contains(output, "Read-only file system") ||
		strings.Contains(output, "EROFS") ||
		strings.Contains(output, "[Errno 30]")
}

// extractReadOnlyFSDetail extracts the specific line mentioning the read-only filesystem error.
func extractReadOnlyFSDetail(output string) string {
	lines := strings.Split(output, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "Read-only file system") ||
			strings.Contains(line, "EROFS") ||
			strings.Contains(line, "[Errno 30]") {
			return "Sandbox read-only mount blocked write: " + line
		}
	}
	return ""
}

// FormatViolationForLLM formats a sandbox violation for the LLM response.
// Uses [SANDBOX_DENIED] marker to prevent LLM from auto-retrying.
func FormatViolationForLLM(violation *Violation, action UserAction) string {
	switch action {
	case ActionCancel:
		return fmt.Sprintf(
			"[SANDBOX_DENIED] This operation was blocked by the security sandbox policy and the user has denied bypass.\n"+
				"Reason: %s\n"+
				"WARNING: Do NOT attempt to circumvent this restriction with alternative commands. "+
				"Inform the user why this operation cannot be completed.",
			violation.Detail,
		)
	default:
		return ""
	}
}

// BuildConfirmation creates a Confirmation request based on the violation type.
func BuildConfirmation(violation *Violation, hasFallbackBackend bool) *Confirmation {
	switch violation.Type {
	case ViolationPolicyDenied:
		actions := []UserAction{ActionRetryRelaxed, ActionBypassOnce, ActionAddWhitelist, ActionCancel}
		return &Confirmation{
			Violation:         violation,
			AvailableActions:  actions,
			RecommendedAction: ActionRetryRelaxed,
		}

	case ViolationInitFailed:
		actions := []UserAction{ActionCancel}
		if hasFallbackBackend {
			actions = []UserAction{ActionFallbackBackend, ActionBypassOnce, ActionCancel}
		} else {
			actions = []UserAction{ActionBypassOnce, ActionCancel}
		}
		return &Confirmation{
			Violation:         violation,
			AvailableActions:  actions,
			RecommendedAction: ActionCancel,
		}

	case ViolationSeccompKill:
		return &Confirmation{
			Violation:         violation,
			AvailableActions:  []UserAction{ActionCancel, ActionBypassOnce},
			RecommendedAction: ActionCancel,
		}

	default:
		return &Confirmation{
			Violation:         violation,
			AvailableActions:  []UserAction{ActionCancel},
			RecommendedAction: ActionCancel,
		}
	}
}
