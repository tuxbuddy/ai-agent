package shell

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// InjectMethod describes how the adapter injects init scripts into the shell.
type InjectMethod int

const (
	InjectViaRCFile  InjectMethod = iota // bash --rcfile
	InjectViaZDOTDIR                     // ZDOTDIR=<tmpdir>
	InjectViaInitCmd                     // fish --init-command
	InjectViaStdin                       // write directly to PTY stdin
)

// ShellAdapter defines the interface for shell-specific initialization and hook injection.
type ShellAdapter interface {
	// BuildCommand returns an *exec.Cmd configured to start the shell
	// with hooks injected.
	BuildCommand() (*exec.Cmd, error)

	// InitScript returns the shell-specific init script that sets up
	// OSC 777 hooks for command interception.
	InitScript() string

	// InjectMethod returns how the adapter injects the init script.
	InjectMethod() InjectMethod

	// ShellName returns the human-readable shell name (e.g., "bash", "zsh").
	ShellName() string

	// Cleanup removes any temporary files created by the adapter.
	Cleanup()
}

// NewShellAdapter creates a ShellAdapter for the given shell path.
func NewShellAdapter(shellPath string) ShellAdapter {
	switch shellType(shellPath) {
	case "bash":
		return &BashAdapter{Path: shellPath}
	case "zsh":
		return &ZshAdapter{Path: shellPath}
	case "fish":
		return &FishAdapter{Path: shellPath}
	default:
		return &POSIXAdapter{Path: shellPath}
	}
}

// shellType determines the shell type from a path.
func shellType(shellPath string) string {
	base := filepath.Base(shellPath)
	// Strip version suffixes like "bash-5.2"
	base = strings.Split(base, "-")[0]

	switch base {
	case "bash":
		return "bash"
	case "zsh":
		return "zsh"
	case "fish":
		return "fish"
	case "sh", "dash", "ash":
		return "posix"
	default:
		return "posix"
	}
}

// detectShell returns the shell path to use.
// Priority: explicit config > $SHELL > /bin/bash fallback.
func detectShell(configShell string) string {
	if configShell != "" {
		return configShell
	}
	if shell := os.Getenv("SHELL"); shell != "" {
		return shell
	}
	return "/bin/bash"
}
