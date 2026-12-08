package shell

import (
	"os"
	"os/exec"
)

// POSIXAdapter is a fallback adapter for POSIX-compatible shells (sh, dash, ash).
// Since POSIX sh doesn't support readline bindings, the Go layer handles
// input interception via line buffering in raw mode.
type POSIXAdapter struct {
	Path    string
	tmpFile string
}

func (a *POSIXAdapter) ShellName() string { return "posix" }

func (a *POSIXAdapter) InjectMethod() InjectMethod { return InjectViaStdin }

func (a *POSIXAdapter) InitScript() string {
	return posixInitScript
}

func (a *POSIXAdapter) BuildCommand() (*exec.Cmd, error) {
	// For POSIX shells, use ENV variable to source an init script
	initFile, err := a.createInitFile()
	if err != nil {
		// Fallback: start without init script
		cmd := exec.Command(a.Path, "-i")
		cmd.Env = append(os.Environ(), "TERM=xterm-256color")
		return cmd, nil
	}

	cmd := exec.Command(a.Path, "-i")
	cmd.Env = append(os.Environ(),
		"TERM=xterm-256color",
		"ENV="+initFile,
	)
	return cmd, nil
}

func (a *POSIXAdapter) Cleanup() {
	if a.tmpFile != "" {
		os.Remove(a.tmpFile)
	}
}

func (a *POSIXAdapter) createInitFile() (string, error) {
	tmpFile, err := os.CreateTemp("", "ai-agent-posix-init-*.sh")
	if err != nil {
		return "", err
	}
	if _, err := tmpFile.WriteString(a.InitScript()); err != nil {
		tmpFile.Close()
		os.Remove(tmpFile.Name())
		return "", err
	}
	tmpFile.Close()
	a.tmpFile = tmpFile.Name()
	return a.tmpFile, nil
}

// posixInitScript provides limited hook support for POSIX shells.
// Key bindings are not available in POSIX sh, so the Go layer handles
// command interception via line-buffered input scanning.
const posixInitScript = `
# === Tuxai Shell Init (POSIX) ===

# Source user environment
[ -f /etc/profile ] && . /etc/profile
[ -f "$HOME/.profile" ] && . "$HOME/.profile"

# POSIX sh has limited hook support.
# preexec/precmd are handled by the Go layer scanning PTY output.
# AI command interception (: and ai-agent prefixes) is handled by Go raw mode input.
`
