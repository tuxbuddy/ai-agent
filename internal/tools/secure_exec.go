package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// SecureShellExecutor builds hardened shell commands with security measures.
// It applies multiple layers of protection:
//   - Environment snapshot restoration (optional)
//   - extglob/extended_glob disable to prevent malicious filename expansion
//   - User command executed via a temp-file source (avoids eval double-parse)
//   - Working directory tracking via pwd -P
type SecureShellExecutor struct {
	// ShellType is the detected shell type: "bash", "zsh", "fish", "posix"
	ShellType string

	// SnapshotPath is the optional path to an environment snapshot file.
	// If set, the snapshot is sourced before executing the user command.
	SnapshotPath string

	// CWDTrackingFile is a temporary file path used to track working
	// directory changes after command execution. If empty, cwd tracking
	// is disabled.
	CWDTrackingFile string

	// WorkDir is the working directory for command execution.
	WorkDir string

	// cmdFile holds the path of the temp file written by BuildCommand to
	// hold the user command. Cleanup() removes it. Empty until BuildCommand
	// is called (or if temp-file creation failed and the eval fallback was
	// used).
	cmdFile string
}

// NewSecureShellExecutor creates a new SecureShellExecutor with the given shell type.
func NewSecureShellExecutor(shellType string) *SecureShellExecutor {
	return &SecureShellExecutor{
		ShellType: shellType,
	}
}

// Cleanup removes the temp file created by BuildCommand to hold the user
// command. It is safe to call multiple times and when no temp file was
// created. Callers of BuildCommand should defer this.
func (s *SecureShellExecutor) Cleanup() {
	if s.cmdFile != "" {
		_ = os.Remove(s.cmdFile)
		s.cmdFile = ""
	}
}

// BuildCommand wraps a user command with security hardening measures:
//  1. Source environment snapshot (optional)
//  2. Disable extglob / extended_glob (security: prevent malicious filename attacks)
//  3. Execute user command by writing it to a temp file and sourcing it
//     (avoids eval double-parse injection risk, IK4RN2)
//  4. Track working directory changes via pwd -P (optional)
func (s *SecureShellExecutor) BuildCommand(userCommand string) string {
	var parts []string

	// 1. Restore environment snapshot
	if s.SnapshotPath != "" {
		parts = append(parts, fmt.Sprintf("source %s 2>/dev/null || true",
			ShellQuote(s.SnapshotPath)))
	}

	// 2. Disable extglob (security measure)
	//    extglob allows patterns like ?(pattern), *(pattern), etc. in filename
	//    expansion. Malicious filenames could trigger unexpected behavior.
	disableCmd := DisableExtglob(s.ShellType)
	if disableCmd != "" {
		parts = append(parts, disableCmd)
	}

	// 3. Execute user command.
	//
	// Previously this used `eval ShellQuote(userCommand)`, which performs a
	// double parse: bash -c parses the compound (the single-quoted string is
	// treated as a literal), then eval re-parses it as a shell command. If
	// ShellQuote had any edge-case bug, eval could be exploited to break out
	// of the quoting (IK4RN2).
	//
	// We now write the user command to a temp file and `source` it. Sourcing
	// executes the file contents in the current shell (so aliases and sourced
	// env from the snapshot still apply) without the double-parse risk. The
	// temp file is created with O_NOFOLLOW (SafeCreateTemp) and 0600 perms.
	cmdPart := s.buildUserCommandPart(userCommand)
	parts = append(parts, cmdPart)

	// 4. Track working directory changes
	if s.CWDTrackingFile != "" {
		parts = append(parts, fmt.Sprintf("pwd -P >| %s 2>/dev/null",
			ShellQuote(s.CWDTrackingFile)))
	}

	return strings.Join(parts, " && ")
}

// buildUserCommandPart returns the shell fragment that executes the user
// command. It prefers the temp-file+source path (no eval); if temp-file
// creation fails it falls back to eval ShellQuote so execution is not
// silently broken.
func (s *SecureShellExecutor) buildUserCommandPart(userCommand string) string {
	f, err := SafeCreateTemp("", "tuxai-cmd-*.sh")
	if err != nil {
		// Fallback: eval with ShellQuote. This is the pre-fix behavior and
		// is still safe as long as ShellQuote is correct, but we prefer the
		// temp-file path to eliminate the double-parse entirely.
		return fmt.Sprintf("eval %s", ShellQuote(userCommand))
	}
	if _, err := f.WriteString(userCommand); err != nil {
		f.Close()
		os.Remove(f.Name())
		return fmt.Sprintf("eval %s", ShellQuote(userCommand))
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return fmt.Sprintf("eval %s", ShellQuote(userCommand))
	}
	// Restrict permissions (SafeCreateTemp already uses 0600 via CreateTemp,
	// but be explicit for defense in depth).
	_ = os.Chmod(f.Name(), 0600)
	s.cmdFile = f.Name()
	return fmt.Sprintf("source %s", ShellQuote(f.Name()))
}

// DisableExtglob returns the shell-specific command to disable extended globbing.
// This prevents malicious filename patterns like ?(cmd), *(cmd), etc.
func DisableExtglob(shellType string) string {
	switch shellType {
	case "bash":
		return "shopt -u extglob 2>/dev/null || true"
	case "zsh":
		return "setopt NO_EXTENDED_GLOB 2>/dev/null || true"
	default:
		// fish and POSIX shells don't have extglob
		return ""
	}
}

// ShellQuote safely quotes a string for use in shell commands.
// It wraps the string in single quotes and escapes any embedded single quotes.
func ShellQuote(s string) string {
	// Replace each ' with '\'' (end quote, escaped quote, start quote)
	escaped := strings.ReplaceAll(s, "'", "'\\''")
	return "'" + escaped + "'"
}

// OpenOutputFileSecure opens a file for output with O_NOFOLLOW to prevent
// symlink attacks. An attacker could create a symlink from the output file
// to a sensitive location (e.g., /etc/passwd); O_NOFOLLOW causes the open
// to fail if the path is a symlink.
func OpenOutputFileSecure(path string) (*os.File, error) {
	return os.OpenFile(path,
		os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW, 0600)
}

// IsSymlink checks if a path is a symbolic link.
func IsSymlink(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeSymlink != 0
}

// SafeCreateTemp creates a temporary file in the given directory (or os.TempDir)
// with O_NOFOLLOW protection. The caller is responsible for removing the file.
func SafeCreateTemp(dir, pattern string) (*os.File, error) {
	if dir == "" {
		dir = os.TempDir()
	}

	// Ensure the temp directory itself is not a symlink
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve temp dir: %w", err)
	}

	return os.CreateTemp(realDir, pattern)
}

// secureEnvInheritedOnlyDangerousVars lists variables that are dangerous to
// *inherit* from the parent shell but are legitimate to set inline in some
// idioms (e.g. `IFS= read -r line`). These are filtered by SecureEnv from
// the inherited environment but intentionally NOT blocked inline by the
// command security analyzer.
//
// Members here are ADDED on top of dangerousEnvVarNames when building the
// SecureEnv filter set.
var secureEnvInheritedOnlyDangerousVars = []string{
	"CDPATH",     // can cause cd to go to unexpected directories
	"GLOBIGNORE", // can affect glob behavior
	"IFS",        // internal field separator manipulation
}

// safeDefaultPath is the controlled PATH SecureEnv resets to when the caller
// supplied a PATH. Completely dropping PATH would leave the child unable to
// locate even basic utilities, so we reset to a minimal trusted search path
// instead of filtering (per IK0XP6 maintainer guidance).
const safeDefaultPath = "/usr/local/bin:/usr/bin:/bin"

// SecureEnv returns a sanitized set of environment variables for command
// execution. It sets security-relevant variables to safe values.
//
// The dangerous-variable set is derived from the single source of truth
// `dangerousEnvVarNames` (bash_security.go) plus `secureEnvInheritedOnlyDangerousVars`,
// so the inline command analyzer and this inherited-env filter never drift
// out of sync (IK0XP6). PATH is special-cased: rather than being dropped
// (which would break command lookup), it is reset to safeDefaultPath.
func SecureEnv(baseEnv []string) []string {
	result := make([]string, 0, len(baseEnv)+3)

	// Build the inherited-env danger set from the shared source of truth.
	// dangerousEnvVarNames covers loader/dyld/search-path/auto-exec/BROWSER
	// vars; secureEnvInheritedOnlyDangerousVars adds CDPATH/GLOBIGNORE/IFS
	// which are only filtered when inherited (legitimate inline otherwise).
	inheritedDangerous := make(map[string]bool, len(dangerousEnvVarNames)+len(secureEnvInheritedOnlyDangerousVars))
	for _, name := range dangerousEnvVarNames {
		inheritedDangerous[name] = true
	}
	for _, name := range secureEnvInheritedOnlyDangerousVars {
		inheritedDangerous[name] = true
	}

	pathSeen := false
	for _, env := range baseEnv {
		key := env
		if idx := strings.IndexByte(env, '='); idx >= 0 {
			key = env[:idx]
		}

		// PATH is reset to a controlled default rather than dropped, so
		// that the child can still locate standard utilities. We emit the
		// safe value once, after processing the rest of the environment.
		if key == "PATH" {
			pathSeen = true
			continue
		}

		// Skip dangerous vars (shared list + inherited-only list).
		if inheritedDangerous[key] {
			continue
		}
		// Skip BASH_FUNC_ prefix (shellshock function exports)
		if strings.HasPrefix(key, "BASH_FUNC_") {
			continue
		}

		result = append(result, env)
	}

	// Reset PATH to a controlled safe default. If the caller did not supply
	// a PATH at all we still inject one so the child has a usable search path.
	result = append(result, "PATH="+safeDefaultPath)
	_ = pathSeen

	// Set GIT_EDITOR=true to prevent git from opening an editor
	result = append(result, "GIT_EDITOR=true")

	return result
}
