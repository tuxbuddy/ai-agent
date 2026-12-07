package shell

import (
	"os"
	"os/exec"
)

// FishAdapter handles Fish shell initialization and hook injection.
// It uses --init-command to inject the init script.
type FishAdapter struct {
	Path string
}

func (a *FishAdapter) ShellName() string { return "fish" }

func (a *FishAdapter) InjectMethod() InjectMethod { return InjectViaInitCmd }

func (a *FishAdapter) InitScript() string {
	return fishInitScript
}

func (a *FishAdapter) BuildCommand() (*exec.Cmd, error) {
	cmd := exec.Command(a.Path, "--init-command", a.InitScript(), "-i")
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	return cmd, nil
}

func (a *FishAdapter) Cleanup() {
	// Fish adapter doesn't create temporary files
}

// fishInitScript is passed via --init-command. It:
// 1. Binds Enter to intercept AI commands
// 2. Sets up fish_preexec/fish_postexec hooks
const fishInitScript = `
# === Ai Shell Init (Fish) ===

function __ai_handle_line
    set -l line (commandline)
    switch "$line"
        case ':*' 'ai *' 'ai'
            printf '\033]777;tuxai-cmd;%s\007' "$line"
            commandline -r ""
            return
    end
    commandline -f execute
end
bind \r __ai_handle_line

function __ai_preexec --on-event fish_preexec
    printf '\033]777;preexec;%s\007' "$argv"
end

function __ai_precmd --on-event fish_postexec
    printf '\033]777;precmd;%d\007' "$status"
end
`
