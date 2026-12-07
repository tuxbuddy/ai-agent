package shell

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/tuxbuddy/tuxai-agent/internal/platform"
)

// ZshAdapter handles Zsh shell initialization and hook injection.
// It uses ZDOTDIR redirection to inject the init script.
type ZshAdapter struct {
	Path   string
	tmpDir string // temporary ZDOTDIR
}

func (a *ZshAdapter) ShellName() string { return "zsh" }

func (a *ZshAdapter) InjectMethod() InjectMethod { return InjectViaZDOTDIR }

func (a *ZshAdapter) InitScript() string {
	return buildZshInitScript()
}

func (a *ZshAdapter) BuildCommand() (*exec.Cmd, error) {
	tmpDir, err := a.createZDOTDIR()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(a.Path, "-i")

	// Preserve original ZDOTDIR so user's config can be loaded
	origZDOTDIR := os.Getenv("ZDOTDIR")
	cmd.Env = append(os.Environ(),
		"TERM=xterm-256color",
		"__AI_ORIGINAL_ZDOTDIR="+origZDOTDIR,
		"ZDOTDIR="+tmpDir,
	)
	return cmd, nil
}

func (a *ZshAdapter) Cleanup() {
	if a.tmpDir != "" {
		os.RemoveAll(a.tmpDir)
	}
}

func (a *ZshAdapter) createZDOTDIR() (string, error) {
	tmpDir, err := os.MkdirTemp("", "ai-zsh-zdotdir-*")
	if err != nil {
		return "", err
	}

	// Write .zshrc in the temporary ZDOTDIR
	zshrcPath := filepath.Join(tmpDir, ".zshrc")
	if err := os.WriteFile(zshrcPath, []byte(a.InitScript()), 0644); err != nil {
		os.RemoveAll(tmpDir)
		return "", err
	}

	a.tmpDir = tmpDir
	return tmpDir, nil
}

// buildZshInitScript builds the .zshrc used inside the temporary ZDOTDIR. It:
//  1. Sources the user's original .zshrc
//  2. Overrides accept-line widget to intercept "<bin> ..." and ":..." lines
//  3. Sets up preexec/precmd hooks via add-zsh-hook
//
// The intercepted prefix follows the active agent binary (platform.BinaryName,
// normally "ai"); "ai" is also accepted as a compat alias when the active
// binary differs, for consistency with adapter_bash.go.
func buildZshInitScript() string {
	bin := platform.BinaryName
	acceptCase := fmt.Sprintf(`:*|%s\ *|%s`, bin, bin)
	if bin != "ai" {
		acceptCase = fmt.Sprintf(`:*|%s\ *|%s|ai\ *|ai`, bin, bin)
	}
	return fmt.Sprintf(`
# === %s Shell Init (Zsh) ===

# Load user's original configuration
if [[ -n "$__AI_ORIGINAL_ZDOTDIR" && -f "$__AI_ORIGINAL_ZDOTDIR/.zshrc" ]]; then
    ZDOTDIR="$__AI_ORIGINAL_ZDOTDIR"
    source "$__AI_ORIGINAL_ZDOTDIR/.zshrc"
elif [[ -f "$HOME/.zshrc" ]]; then
    source "$HOME/.zshrc"
fi

# --- Agent command interception via zle widget ---
__ai_accept_line() {
    local line="$BUFFER"
    case "$line" in
        %s)
            printf '\033]777;tuxai-cmd;%%s\007' "$line"
            BUFFER=""
            CURSOR=0
            zle reset-prompt
            return
            ;;
    esac
    zle .accept-line
}
zle -N accept-line __ai_accept_line

# --- preexec / precmd hooks ---
# Zsh has native support for these
__ai_preexec() {
    printf '\033]777;preexec;%%s\007' "$1"
}
__ai_precmd() {
    printf '\033]777;precmd;%%d\007' "$?"
}

# Use add-zsh-hook to avoid overwriting user hooks
autoload -Uz add-zsh-hook
add-zsh-hook preexec __ai_preexec
add-zsh-hook precmd __ai_precmd
`, platform.AgentName, acceptCase)
}
