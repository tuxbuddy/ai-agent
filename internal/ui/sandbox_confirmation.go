package ui

import (
	"fmt"
	"strings"
	"sync"

	"github.com/tuxbuddy/tuxai-agent/internal/sandbox"

	"github.com/charmbracelet/lipgloss"
)

// SandboxConfirmationState represents the state of a sandbox confirmation dialog.
type SandboxConfirmationState int

const (
	SandboxConfirmStateNone    SandboxConfirmationState = iota
	SandboxConfirmStatePending                          // waiting for user
	SandboxConfirmStateResolved                         // user chose an action
)

// SandboxConfirmationDialog is a TUI widget for sandbox violation confirmations.
//
// Deprecated: TUI mode is being phased out in favor of PTY Shell mode.
type SandboxConfirmationDialog struct {
	Confirmation   *sandbox.Confirmation
	State          SandboxConfirmationState
	SelectedIndex  int
	ChosenAction   sandbox.UserAction
	Width          int
}

// NewSandboxConfirmationDialog creates a new sandbox confirmation dialog.
func NewSandboxConfirmationDialog() *SandboxConfirmationDialog {
	return &SandboxConfirmationDialog{
		State: SandboxConfirmStateNone,
	}
}

// Show displays a sandbox confirmation request.
func (d *SandboxConfirmationDialog) Show(confirm *sandbox.Confirmation) {
	d.Confirmation = confirm
	d.State = SandboxConfirmStatePending
	// Default to recommended action
	d.SelectedIndex = 0
	for i, a := range confirm.AvailableActions {
		if a == confirm.RecommendedAction {
			d.SelectedIndex = i
			break
		}
	}
}

// Hide hides the dialog.
func (d *SandboxConfirmationDialog) Hide() {
	d.Confirmation = nil
	d.State = SandboxConfirmStateNone
	d.SelectedIndex = 0
}

// IsActive returns true if the dialog is currently active.
func (d *SandboxConfirmationDialog) IsActive() bool {
	return d.State == SandboxConfirmStatePending
}

// SelectNext moves to the next option.
func (d *SandboxConfirmationDialog) SelectNext() {
	if d.Confirmation == nil {
		return
	}
	n := len(d.Confirmation.AvailableActions)
	if n > 0 {
		d.SelectedIndex = (d.SelectedIndex + 1) % n
	}
}

// SelectPrev moves to the previous option.
func (d *SandboxConfirmationDialog) SelectPrev() {
	if d.Confirmation == nil {
		return
	}
	n := len(d.Confirmation.AvailableActions)
	if n > 0 {
		d.SelectedIndex = (d.SelectedIndex + n - 1) % n
	}
}

// Confirm selects the current option.
func (d *SandboxConfirmationDialog) Confirm() sandbox.UserAction {
	if d.Confirmation == nil || len(d.Confirmation.AvailableActions) == 0 {
		d.State = SandboxConfirmStateResolved
		d.ChosenAction = sandbox.ActionCancel
		return sandbox.ActionCancel
	}
	d.State = SandboxConfirmStateResolved
	d.ChosenAction = d.Confirmation.AvailableActions[d.SelectedIndex]
	return d.ChosenAction
}

// Cancel cancels (selects ActionCancel).
func (d *SandboxConfirmationDialog) Cancel() sandbox.UserAction {
	d.State = SandboxConfirmStateResolved
	d.ChosenAction = sandbox.ActionCancel
	return sandbox.ActionCancel
}

// HandleKey handles keyboard input. Returns true if key was handled.
func (d *SandboxConfirmationDialog) HandleKey(key string) (handled bool, resolved bool, action sandbox.UserAction) {
	if !d.IsActive() {
		return false, false, sandbox.ActionCancel
	}

	switch key {
	case "enter", " ", "y", "Y":
		a := d.Confirm()
		return true, true, a
	case "esc", "n", "N":
		a := d.Cancel()
		return true, true, a
	case "tab", "right", "l":
		d.SelectNext()
		return true, false, sandbox.ActionCancel
	case "shift+tab", "left", "h":
		d.SelectPrev()
		return true, false, sandbox.ActionCancel
	case "1", "2", "3", "4", "5":
		idx := int(key[0]-'0') - 1
		if d.Confirmation != nil && idx >= 0 && idx < len(d.Confirmation.AvailableActions) {
			d.SelectedIndex = idx
			a := d.Confirm()
			return true, true, a
		}
		return true, false, sandbox.ActionCancel
	}

	return false, false, sandbox.ActionCancel
}

// Render renders the sandbox confirmation dialog.
func (d *SandboxConfirmationDialog) Render(width int) string {
	if !d.IsActive() || d.Confirmation == nil {
		return ""
	}
	d.Width = width
	v := d.Confirmation.Violation

	// Red border for security warning
	borderColor := lipgloss.Color("196")

	// Title
	titleStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("196")).
		Bold(true)
	title := titleStyle.Render("⚠ Sandbox Violation")

	// Violation detail
	detailStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("252"))
	typeLabel := violationTypeLabel(v.Type)
	detail := detailStyle.Render(fmt.Sprintf("[%s] %s", typeLabel, v.Detail))

	// Command
	cmdStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("245"))
	cmdLine := cmdStyle.Render(fmt.Sprintf("Command: %s", truncate(v.Command, width-20)))

	// Backend info
	backendLine := cmdStyle.Render(fmt.Sprintf("Backend: %s | Policy: %s", v.Backend, v.PolicyName))

	// Options
	optionsLine := d.renderOptions(width)

	// Build content
	var contentParts []string
	contentParts = append(contentParts, title)
	contentParts = append(contentParts, "")
	contentParts = append(contentParts, detail)
	contentParts = append(contentParts, cmdLine)
	contentParts = append(contentParts, backendLine)
	contentParts = append(contentParts, "")
	contentParts = append(contentParts, optionsLine)

	contentStyle := lipgloss.NewStyle().
		Padding(0, 1).
		Width(width - 3)

	content := lipgloss.JoinVertical(lipgloss.Left, contentParts...)

	// Add left border (red)
	bStyle := lipgloss.NewStyle().
		Foreground(borderColor)

	lines := strings.Split(contentStyle.Render(content), "\n")
	var result []string
	for _, line := range lines {
		result = append(result, bStyle.Render("▌")+line)
	}

	return strings.Join(result, "\n")
}

// renderOptions renders the action buttons.
func (d *SandboxConfirmationDialog) renderOptions(width int) string {
	if d.Confirmation == nil {
		return ""
	}

	selectedStyle := lipgloss.NewStyle().Bold(true)
	unselectedStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("245"))

	var buttons []string
	for i, action := range d.Confirmation.AvailableActions {
		label := actionLabel(action)
		shortcut := fmt.Sprintf("[%d]", i+1)

		var btn string
		if i == d.SelectedIndex {
			color := actionColor(action)
			style := selectedStyle.Foreground(lipgloss.Color(color))
			btn = style.Render(shortcut + " " + label)
		} else {
			btn = unselectedStyle.Render(shortcut + " " + label)
		}
		buttons = append(buttons, btn)
	}

	_ = width
	return strings.Join(buttons, "  ")
}

func violationTypeLabel(t sandbox.ViolationType) string {
	switch t {
	case sandbox.ViolationPolicyDenied:
		return "Policy Denied"
	case sandbox.ViolationInitFailed:
		return "Init Failed"
	case sandbox.ViolationSeccompKill:
		return "Seccomp Kill"
	default:
		return "Unknown"
	}
}

func actionLabel(a sandbox.UserAction) string {
	switch a {
	case sandbox.ActionCancel:
		return "Cancel"
	case sandbox.ActionRetryRelaxed:
		return "Retry Relaxed"
	case sandbox.ActionBypassOnce:
		return "Bypass Once"
	case sandbox.ActionAddWhitelist:
		return "Add Whitelist"
	case sandbox.ActionFallbackBackend:
		return "Fallback Backend"
	default:
		return "Unknown"
	}
}

func actionColor(a sandbox.UserAction) string {
	switch a {
	case sandbox.ActionCancel:
		return "196" // red
	case sandbox.ActionRetryRelaxed:
		return "214" // yellow
	case sandbox.ActionBypassOnce:
		return "196" // red (dangerous)
	case sandbox.ActionAddWhitelist:
		return "81" // cyan
	case sandbox.ActionFallbackBackend:
		return "81" // cyan
	default:
		return "252"
	}
}

func truncate(s string, maxLen int) string {
	if maxLen < 4 {
		maxLen = 4
	}
	runes := []rune(s)
	if len(runes) > maxLen {
		return string(runes[:maxLen-3]) + "..."
	}
	return s
}

// SandboxConfirmationRequestMsg is a bubbletea message for sandbox confirmations.
type SandboxConfirmationRequestMsg struct {
	Confirmation *sandbox.Confirmation
	ResponseChan chan<- sandboxConfirmResponse
}

// sandboxConfirmResponse is an internal response type.
type sandboxConfirmResponse struct {
	Action sandbox.UserAction
	Err    error
}

// Deprecated: SandboxConfirmBridge is part of the TUI mode which is being phased out
// in favor of PTY Shell mode. Use the PTY Shell's sandbox confirmation flow instead.
//
// SandboxConfirmBridge bridges the blocking SandboxConfirmFunc with the async TUI.
// It sends requests to the TUI via a channel and blocks until the user responds.
type SandboxConfirmBridge struct {
	mu      sync.Mutex
	sendMsg func(SandboxConfirmationRequestMsg)
}

// NewSandboxConfirmBridge creates a new bridge.
// sendMsg is a function that sends a bubbletea message to the TUI model.
//
// Deprecated: TUI mode is being phased out in favor of PTY Shell mode.
func NewSandboxConfirmBridge(sendMsg func(SandboxConfirmationRequestMsg)) *SandboxConfirmBridge {
	return &SandboxConfirmBridge{
		sendMsg: sendMsg,
	}
}

// ConfirmFunc returns a SandboxConfirmFunc suitable for use with SetSandboxConfirmFunc.
// Each call creates an independent buffered channel for the response, avoiding
// shared mutable state between concurrent sandbox violations.
//
// Deprecated: TUI mode is being phased out in favor of PTY Shell mode.
func (b *SandboxConfirmBridge) ConfirmFunc() func(*sandbox.Confirmation) (sandbox.UserAction, error) {
	return func(confirm *sandbox.Confirmation) (sandbox.UserAction, error) {
		ch := make(chan sandboxConfirmResponse, 1)

		b.mu.Lock()
		// Send message to TUI — the channel is passed inside the message
		// so the TUI's Update loop handles it serially.
		b.sendMsg(SandboxConfirmationRequestMsg{
			Confirmation: confirm,
			ResponseChan: ch,
		})
		b.mu.Unlock()

		// Block until user responds
		resp := <-ch
		return resp.Action, resp.Err
	}
}
