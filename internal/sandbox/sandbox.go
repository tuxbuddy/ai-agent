// Package sandbox provides kernel-level sandboxing for command execution
// using Landlock LSM, bubblewrap (bwrap), and seccomp-bpf.
//
// Architecture:
//
//	L0: Soft defense (risk assessment + user confirmation) - existing
//	L1: File system isolation (Landlock or bwrap fallback)
//	L2: System call filtering (seccomp-bpf, always enabled)
package sandbox

import (
	"context"
)

// Capability defines sandbox capability flags.
type Capability uint64

const (
	CapNone Capability = 0

	// File system capabilities (Landlock / bwrap)
	CapFSRead      Capability = 1 << iota // Read files
	CapFSWrite                            // Write files
	CapFSCreate                           // Create new files
	CapFSDelete                           // Delete files
	CapFSExecute                          // Execute files
	CapFSMakeDir                          // Create directories
	CapFSRemoveDir                        // Remove directories

	// System call capabilities (seccomp)
	CapSyscallNet    // Network syscalls (socket, connect, bind ...)
	CapSyscallProc   // Process management (fork, execve, clone ...)
	CapSyscallPtrace // ptrace debugging
	CapSyscallMount  // mount/umount
	CapSyscallModule // Kernel module loading
	CapSyscallReboot // reboot/kexec
	CapSyscallSetuid // setuid/setgid

	// Isolation capabilities (bwrap-specific, ignored by Landlock)
	CapIsolateNet // Network namespace isolation
	CapIsolatePID // PID namespace isolation
	CapIsolateIPC // IPC namespace isolation
)

// PathRule defines a filesystem access rule.
type PathRule struct {
	Path      string     `json:"path"`
	Access    Capability `json:"access"`
	Recursive bool       `json:"recursive"`
}

// SandboxPolicy defines a complete sandbox policy (backend-agnostic).
type SandboxPolicy struct {
	Name        string     `json:"name"`
	PathRules   []PathRule `json:"path_rules"`
	AllowedCaps Capability `json:"allowed_caps"`
	DeniedCaps  Capability `json:"denied_caps"`
	InheritEnv  []string   `json:"inherit_env"`
	MaxProcs    int        `json:"max_procs,omitempty"`
	MaxMemoryMB int        `json:"max_memory_mb,omitempty"`

	// DenyWritePaths lists paths that must never be writable even if a PathRule
	// would otherwise allow it. Used for escape prevention (config files, skills dirs).
	DenyWritePaths []string `json:"deny_write_paths,omitempty"`

	// AllowUnsandboxed permits executing the command when a sandbox layer
	// (Landlock/seccomp) failed to apply or is unsupported. Default false
	// = fail-closed: refuse to execve without protection (issue IK18MR).
	// The manager propagates this from NonInteractivePolicy.AllowUnsandboxed.
	AllowUnsandboxed bool `json:"allow_unsandboxed,omitempty"`
}

// BackendType identifies the sandbox backend type.
type BackendType string

const (
	BackendLandlock BackendType = "landlock"
	BackendBwrap    BackendType = "bwrap"
	BackendNone     BackendType = "none" // seccomp-only / no FS isolation
)

// BackendCapabilities describes what a backend supports.
type BackendCapabilities struct {
	FSIsolation  bool
	NetIsolation bool
	PIDIsolation bool
	SeccompPass  bool // Can pass seccomp filter to child
	Details      map[string]interface{}
}

// SandboxBackend defines the file system isolation backend interface.
type SandboxBackend interface {
	Type() BackendType
	Available() bool
	Capabilities() BackendCapabilities
}

// Logger interface for sandbox logging.
type Logger interface {
	Debug(format string, args ...interface{})
	Info(format string, args ...interface{})
	Warn(format string, args ...interface{})
	Error(format string, args ...interface{})
}

// contextKey is an unexported type for context keys.
type contextKey struct{ name string }

var sandboxManagerKey = &contextKey{"sandbox-manager"}

// WithContext stores a SandboxManager in the context.
func WithContext(ctx context.Context, mgr *Manager) context.Context {
	return context.WithValue(ctx, sandboxManagerKey, mgr)
}

// FromContext retrieves the SandboxManager from context.
func FromContext(ctx context.Context) *Manager {
	mgr, _ := ctx.Value(sandboxManagerKey).(*Manager)
	return mgr
}

// defaultLogger is a no-op logger when none is provided.
type defaultLogger struct{}

func (d *defaultLogger) Debug(format string, args ...interface{}) {}
func (d *defaultLogger) Info(format string, args ...interface{})  {}
func (d *defaultLogger) Warn(format string, args ...interface{})  {}
func (d *defaultLogger) Error(format string, args ...interface{}) {}
