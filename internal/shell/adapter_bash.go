package shell

import (
	"fmt"
	"os"
	"os/exec"

	"github.com/tuxbuddy/tuxai-agent/internal/platform"
)

// BashAdapter handles Bash shell initialization and hook injection.
// It uses --rcfile to inject the init script while preserving user config.
type BashAdapter struct {
	Path    string
	tmpFile string // temporary rcfile path
}

func (a *BashAdapter) ShellName() string { return "bash" }

func (a *BashAdapter) InjectMethod() InjectMethod { return InjectViaRCFile }

func (a *BashAdapter) InitScript() string {
	return buildBashInitScript()
}

func (a *BashAdapter) BuildCommand() (*exec.Cmd, error) {
	rcFile, err := a.createRCFile()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(a.Path, "--rcfile", rcFile, "-i")
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	return cmd, nil
}

func (a *BashAdapter) Cleanup() {
	if a.tmpFile != "" {
		os.Remove(a.tmpFile)
	}
}

func (a *BashAdapter) createRCFile() (string, error) {
	tmpFile, err := os.CreateTemp("", "tuxai-bash-init-*.sh")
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

// buildBashInitScript returns an rcfile for Bash that wires up the agent
// binary name (platform.BinaryName, normally "tuxai").
//
// It:
//  1. Sources user's original environment (.bashrc, /etc/profile)
//  2. Defines a shell function named after the active binary for `<bin> ask/help/...`
//     plus an "ai" compat alias when the active binary isn't already "ai"
//  3. Uses `command_not_found_handle` to catch `:ask`, `:help`, etc.
//  4. Overrides `:` builtin for `": help"` form
//  5. Sets up preexec/precmd hooks
//
// NOTE: We do NOT bind Enter (\C-m). Normal commands execute naturally through bash.
func buildBashInitScript() string {
	bin := platform.BinaryName
	aliasBlock := ""
	preexecSkip := fmt.Sprintf("%s\\ *|%s|:\\ *", bin, bin)
	if bin != "ai" {
		aliasBlock = `
# Compat alias: keep "ai" working as an invocation prefix too.
ai() {
    local cmd="ai $*"
    printf '\033]777;tuxai-cmd;%s\007' "$cmd"
}
`
		preexecSkip = fmt.Sprintf("%s\\ *|%s|ai\\ *|ai|:\\ *", bin, bin)
	}
	return fmt.Sprintf(`
# === %s Shell Init (Bash) ===

# Load user environment first
[ -f /etc/profile ] && source /etc/profile
[ -f ~/.bashrc ] && source ~/.bashrc

# --- Agent command interception ---

# 1. "%s" as a shell function: handles "%s ask ...", "%s help", etc.
%s() {
    local cmd="%s $*"
    printf '\033]777;tuxai-cmd;%%s\007' "$cmd"
}
%s
# 2. command_not_found_handle: catches ":ask", ":help" etc.
#    Bash calls this when a command is not found. We intercept anything
#    starting with ":" and forward it as an OSC 777 tuxai-cmd event.
__ai_orig_cnf_handler=$(type -t command_not_found_handle 2>/dev/null)
if [ "$__ai_orig_cnf_handler" = "function" ]; then
    eval "__ai_orig_cnf_handle() { $(declare -f command_not_found_handle | tail -n +2); }"
fi
command_not_found_handle() {
    local cmd="$1"
    shift
    case "$cmd" in
        :*)
            # Colon-prefixed command: ":ask foo", ":help" etc.
            local full_cmd="$cmd"
            if [ $# -gt 0 ]; then
                full_cmd="$cmd $*"
            fi
            printf '\033]777;tuxai-cmd;%%s\007' "$full_cmd"
            return 0
            ;;
    esac
    # Not an agent command — fall through to original handler or default error
    if type __ai_orig_cnf_handle &>/dev/null; then
        __ai_orig_cnf_handle "$cmd" "$@"
    else
        printf 'bash: %%s: command not found\n' "$cmd" >&2
        return 127
    fi
}

# 3. Override ":" builtin for ": help" form (colon with space + args)
__ai_colon_orig() { builtin : "$@"; }
:() {
    if [ $# -gt 0 ]; then
        local cmd=":$*"
        printf '\033]777;tuxai-cmd;%%s\007' "$cmd"
        return 0
    fi
    __ai_colon_orig
}

# --- preexec / precmd hooks ---
__ai_preexec() {
    case "$BASH_COMMAND" in
        %s) return ;;
    esac
    printf '\033]777;preexec;%%s\007' "$BASH_COMMAND"
}
__ai_precmd() {
    printf '\033]777;precmd;%%d\007' "$?"
}
trap '__ai_preexec' DEBUG
PROMPT_COMMAND="__ai_precmd;${PROMPT_COMMAND}"
`, platform.AgentName, bin, bin, bin, bin, bin, aliasBlock, preexecSkip)
}
