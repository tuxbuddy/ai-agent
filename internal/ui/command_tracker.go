package ui

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// CommandState represents the state of a command execution
type CommandState int

const (
	CommandStateNone    CommandState = iota // No command running (initial state)
	CommandStatePending                     // Command sent, waiting for preexec signal
	CommandStateRunning                     // Command is executing (preexec received)
	CommandStateDone                        // Command finished (precmd received)
)

// CommandTracker tracks command execution lifecycle using shell hooks
type CommandTracker struct {
	// Current state
	state CommandState

	// Current command info
	currentCommand string
	startTime      time.Time

	// Exit code of last command
	lastExitCode int

	// Patterns for detecting hook signals
	preexecPattern *regexp.Regexp
	precmdPattern  *regexp.Regexp

	// Patterns for stripping hook signals (includes trailing newlines)
	preexecStripPattern *regexp.Regexp
	precmdStripPattern  *regexp.Regexp

	// Pattern for stripping OSC title sequences (set window/icon title)
	// These are \x1b]0;...\x07, \x1b]1;...\x07, \x1b]2;...\x07
	oscTitlePattern *regexp.Regexp

	// Interactive mode detection
	interactiveThreshold time.Duration // If command runs longer than this, consider it interactive

	// Statistics
	totalCommands int
}

// NewCommandTracker creates a new command tracker
func NewCommandTracker() *CommandTracker {
	return &CommandTracker{
		state:                CommandStateNone,
		preexecPattern:       regexp.MustCompile(`\x1b\]777;preexec;([^\x07]*)\x07`),
		precmdPattern:        regexp.MustCompile(`\x1b\]777;precmd;([^\x07]*)\x07`),
		preexecStripPattern:  regexp.MustCompile(`\x1b\]777;preexec;[^\x07]*\x07[\r\n]*`),
		precmdStripPattern:   regexp.MustCompile(`\x1b\]777;precmd;[^\x07]*\x07[\r\n]*`),
		oscTitlePattern:      regexp.MustCompile(`\x1b\][012];[^\x07]*\x07`),
		interactiveThreshold: 500 * time.Millisecond,
		totalCommands:        0,
	}
}

// ScanOutput scans PTY output for hook signals
// Returns true if state changed
func (t *CommandTracker) ScanOutput(output string) bool {
	stateChanged := false

	// Check for preexec signal (command started)
	if matches := t.preexecPattern.FindStringSubmatch(output); len(matches) > 1 {
		command := matches[1]
		// If command is already running, ignore PROMPT_COMMAND subcommands
		// These are internal hook commands triggered by DEBUG trap when PROMPT_COMMAND runs
		// (e.g., printf for setting window title, __smart_shell_precmd)
		if t.state == CommandStateRunning {
			// Only internal hooks should be ignored - don't trigger a new command start
			// The real command output is still being processed
			if !isPromptCommandSubcommand(command) {
				// This is a real nested command (rare), allow it
				t.onCommandStart(command)
				stateChanged = true
			}
			// else: ignore PROMPT_COMMAND subcommands during command execution
		} else {
			t.onCommandStart(command)
			stateChanged = true
		}
	}

	// Check for precmd signal (command finished)
	if matches := t.precmdPattern.FindStringSubmatch(output); len(matches) > 1 {
		exitCode := 0
		if _, err := fmt.Sscanf(matches[1], "%d", &exitCode); err != nil {
			exitCode = 0
		}
		t.onCommandEnd(exitCode)
		stateChanged = true
	}

	return stateChanged
}

// onCommandStart handles command start event
func (t *CommandTracker) onCommandStart(command string) {
	t.state = CommandStateRunning
	t.currentCommand = command
	t.startTime = time.Now()
	t.totalCommands++
}

// onCommandEnd handles command end event
func (t *CommandTracker) onCommandEnd(exitCode int) {
	t.state = CommandStateDone
	t.lastExitCode = exitCode
}

// IsRunning returns true if a command is currently running (preexec received but no precmd yet)
func (t *CommandTracker) IsRunning() bool {
	return t.state == CommandStateRunning
}

// IsPending returns true if a command was sent but preexec not yet received
func (t *CommandTracker) IsPending() bool {
	return t.state == CommandStatePending
}

// IsDone returns true if command finished (precmd received)
func (t *CommandTracker) IsDone() bool {
	return t.state == CommandStateDone
}

// MarkPending marks that a command was sent, waiting for preexec
func (t *CommandTracker) MarkPending() {
	t.state = CommandStatePending
}

// IsInteractive returns true if current command appears to be interactive
// (running for longer than threshold)
func (t *CommandTracker) IsInteractive() bool {
	if t.state != CommandStateRunning {
		return false
	}
	return time.Since(t.startTime) > t.interactiveThreshold
}

// GetCurrentCommand returns the currently running command
func (t *CommandTracker) GetCurrentCommand() string {
	return t.currentCommand
}

// GetRunningDuration returns how long the current command has been running
func (t *CommandTracker) GetRunningDuration() time.Duration {
	if t.state != CommandStateRunning {
		return 0
	}
	return time.Since(t.startTime)
}

// GetLastExitCode returns the exit code of the last finished command
func (t *CommandTracker) GetLastExitCode() int {
	return t.lastExitCode
}

// Reset resets the tracker state
func (t *CommandTracker) Reset() {
	t.state = CommandStateNone
	t.currentCommand = ""
	t.lastExitCode = 0
}

// StripHookSignals removes hook signals from output for display
// Also removes any trailing newlines that immediately follow the hook signals
func (t *CommandTracker) StripHookSignals(output string) string {
	output = t.preexecStripPattern.ReplaceAllString(output, "")
	output = t.precmdStripPattern.ReplaceAllString(output, "")
	return output
}

// StripAllControlSignals removes all control signals from PTY output for display
// This includes:
// - preexec/precmd hook signals (\x1b]777;preexec;...\a and \x1b]777;precmd;...\a)
// - OSC title sequences (\x1b]0;...\a)
// - Content after precmd (shell prompt)
//
// Note: We do NOT filter command echo here. The command echo is kept as-is,
// and UI layer prepends "$ " to make it look like "$ command".
func (t *CommandTracker) StripAllControlSignals(output string) string {
	// First, check if precmd exists - everything after precmd is shell prompt
	precmdLoc := t.precmdPattern.FindStringIndex(output)
	if precmdLoc != nil {
		// Keep only content before precmd signal
		output = output[:precmdLoc[0]]
	}

	// Strip all preexec signals (including internal hooks like __smart_shell_*)
	output = t.preexecStripPattern.ReplaceAllString(output, "")

	// Strip any remaining precmd signals
	output = t.precmdStripPattern.ReplaceAllString(output, "")

	// Strip OSC title sequences (set window/icon title like \x1b]0;user@host\x07)
	output = t.oscTitlePattern.ReplaceAllString(output, "")

	return output
}

// ExtractCommandOutput extracts the actual command output from PTY output
// based on preexec/precmd signal boundaries.
// If commandAlreadyRunning is true, we don't look for preexec as output boundary
// because any preexec in the output is from PROMPT_COMMAND, not the user's command.
func (t *CommandTracker) ExtractCommandOutput(rawOutput string, commandAlreadyRunning bool) (output string, hasPreexec bool, hasPrecmd bool) {
	output = rawOutput

	// First, find precmd position to know the boundary of current command
	precmdLoc := t.precmdPattern.FindStringIndex(output)
	precmdPos := len(output) // Default to end if no precmd found
	if precmdLoc != nil {
		hasPrecmd = true
		precmdPos = precmdLoc[0]
	}

	// Find the FIRST preexec signal BEFORE precmd that is NOT an internal hook command
	// Internal hooks to ignore: __smart_shell_preexec, __smart_shell_precmd
	// These are triggered by DEBUG trap when PROMPT_COMMAND runs
	//
	// IMPORTANT: Only look for preexec if command is NOT already running.
	// If command is already running, any preexec in this output is from PROMPT_COMMAND
	// (e.g., printf, __smart_shell_precmd), not from the user's command.
	if !commandAlreadyRunning {
		allPreexecLocs := t.preexecPattern.FindAllStringIndex(output, -1)
		allPreexecMatches := t.preexecPattern.FindAllString(output, -1)

		for i, loc := range allPreexecLocs {
			// Only consider preexec signals BEFORE precmd
			if loc[0] >= precmdPos {
				break
			}
			match := allPreexecMatches[i]
			// Check if this is an internal hook signal
			// We check if the command STARTS WITH our hook function names
			// This avoids false positives when user's command contains "__smart_shell_" as argument
			if isInternalHookSignal(match) {
				// Skip internal hook signals - they should not be used as boundaries
				continue
			}
			// Found a real preexec signal before precmd
			hasPreexec = true
			endOfPreexec := loc[0] + len(match)
			// Discard command echo and preexec signal itself
			output = output[endOfPreexec:]
			// Adjust precmdPos since we truncated the beginning
			precmdPos -= endOfPreexec
			break
		}
	}

	// Strip internal hook signals
	// Need to recalculate precmdPos after stripping
	output = t.preexecStripPattern.ReplaceAllString(output, "")

	// Find precmd signal again after stripping (position may have changed)
	precmdLoc = t.precmdPattern.FindStringIndex(output)
	if precmdLoc != nil {
		// Keep only content before precmd signal
		output = output[:precmdLoc[0]]
	}

	// Strip any remaining precmd signals
	output = t.precmdStripPattern.ReplaceAllString(output, "")

	// Strip OSC title sequences (set window/icon title like \x1b]0;user@host\x07)
	// These are emitted by user's PROMPT_COMMAND but are not actual command output
	output = t.oscTitlePattern.ReplaceAllString(output, "")

	return output, hasPreexec, hasPrecmd
}

// isInternalHookSignal checks if a preexec signal is from our internal hook functions
// Signal format: \x1b]777;preexec;COMMAND\x07
// We check if COMMAND starts with our hook function names (not just contains)
func isInternalHookSignal(signal string) bool {
	// Extract command from signal: \x1b]777;preexec;COMMAND\x07
	// The command starts after "preexec;" and ends before \x07
	const prefix = "preexec;"
	idx := strings.Index(signal, prefix)
	if idx == -1 {
		return false
	}
	cmd := signal[idx+len(prefix):]
	// Remove trailing \x07 or \a
	if len(cmd) > 0 && (cmd[len(cmd)-1] == '\x07' || cmd[len(cmd)-1] == '\a') {
		cmd = cmd[:len(cmd)-1]
	}

	// Check if command STARTS WITH our internal hook function names
	// This is more precise than checking "contains"
	return strings.HasPrefix(cmd, "__smart_shell_")
}

// isPromptCommandSubcommand checks if a command is a subcommand triggered by PROMPT_COMMAND
// These are commands like "printf" for setting window title, or "__smart_shell_precmd"
// that run between preexec and precmd of the user's actual command.
// When detected during an already-running command, they should be ignored to avoid
// interfering with the user command's output processing.
func isPromptCommandSubcommand(command string) bool {
	// Internal hook functions
	if strings.HasPrefix(command, "__smart_shell_") {
		return true
	}
	// printf is commonly used in PROMPT_COMMAND to set window title
	// e.g., printf "\033]0;%s@%s\007" "${USER}" "${HOSTNAME}"
	if strings.HasPrefix(command, "printf ") {
		return true
	}
	return false
}

// GetInteractiveMode determines the interactive mode based on command characteristics
// NOTE: This function NO LONGER uses static command lists (hardcoded fullScreenCommands/replCommands)
// to avoid the bug where running a non-existent command (e.g., "htop" not installed) would
// incorrectly enter fullscreen/REPL mode instead of showing "command not found".
//
// Interactive mode detection is now fully dynamic:
// - Full-screen mode: detected via ANSI alternate screen sequences in ScanOutput()
// - REPL mode: detected when command runs longer than interactiveThreshold
func (t *CommandTracker) GetInteractiveMode(detector *InteractiveCommandDetector) InteractiveMode {
	if t.state != CommandStateRunning {
		return InteractiveModeNone
	}

	// Check if full-screen mode was detected from ANSI sequences
	// This is the ONLY way to detect full-screen mode now (no static command list)
	if detector.GetDetectedMode() == InteractiveModeFullScreen {
		return InteractiveModeFullScreen
	}

	// If command has been running for a while, it's likely interactive (REPL mode)
	// This handles REPLs like python, node, mysql, etc.
	// The threshold ensures we don't enter REPL mode for commands that fail quickly
	if t.IsInteractive() {
		return InteractiveModeREPL
	}

	return InteractiveModeNone
}

// ShellHooksScript generates bash shell initialization script for hooks
func ShellHooksScript() string {
	return `
# Smart Shell Command Tracking Hooks
__smart_shell_preexec() {
    printf '\x1b]777;preexec;%s\x07' "$BASH_COMMAND"
}
__smart_shell_precmd() {
    printf '\x1b]777;precmd;%s\x07' "$?"
}

# Install hooks - use trap for preexec
trap '__smart_shell_preexec' DEBUG

# Append precmd to PROMPT_COMMAND (preserve existing commands)
# Check if our hook is already installed to avoid duplicates
if [[ "$PROMPT_COMMAND" != *"__smart_shell_precmd"* ]]; then
    PROMPT_COMMAND="${PROMPT_COMMAND:+$PROMPT_COMMAND;}__smart_shell_precmd"
fi
`
}
