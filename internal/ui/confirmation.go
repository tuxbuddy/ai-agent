package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// ConfirmationState represents the state of a confirmation dialog
type ConfirmationState int

const (
	// ConfirmationStateNone - no confirmation dialog active
	ConfirmationStateNone ConfirmationState = iota
	// ConfirmationStatePending - waiting for user input
	ConfirmationStatePending
	// ConfirmationStateApproved - user approved the action
	ConfirmationStateApproved
	// ConfirmationStateApprovedAlways - user approved and wants to whitelist
	ConfirmationStateApprovedAlways
	// ConfirmationStateDenied - user denied the action
	ConfirmationStateDenied
	// ConfirmationStateDeniedWithReason - user denied and wants to provide reason
	ConfirmationStateDeniedWithReason
	// ConfirmationStateInputtingReason - user is typing rejection reason
	ConfirmationStateInputtingReason
)

// ConfirmationRequest represents a request for user confirmation
//
// Post Phase-4 (B-option): the old `Assessment tools.RiskAssessment` field
// has been removed along with the RiskAssessor machinery. The dialog now
// renders the command itself and relies on the 6-step permission pipeline's
// BashDecision (carried by the caller's own request type) for any
// decision-path explanation — this UI type is intentionally presentation-
// only, so we don't depend on the tools package here anymore.
type ConfirmationRequest struct {
	// ID uniquely identifies this request
	ID string
	// ToolName is the name of the tool being executed
	ToolName string
	// Parameters are the tool parameters
	Parameters map[string]interface{}
	// StepNumber is the current step in the agent execution
	StepNumber int
}

// ConfirmationDialog represents the UI state for a confirmation dialog
// Redesigned as Warp-style inline bottom panel
type ConfirmationDialog struct {
	// Request is the current confirmation request
	Request *ConfirmationRequest
	// State is the current state of the dialog
	State ConfirmationState
	// SelectedOption is the currently highlighted option (0=Run, 1=Reject, 2=RejectWithReason)
	SelectedOption int
	// Width is the dialog width
	Width int
	// RejectReason is the user-provided reason for rejection
	RejectReason string
	// RejectReasonInput is the current input buffer when typing reason
	RejectReasonInput string
}

// NewConfirmationDialog creates a new confirmation dialog
func NewConfirmationDialog() *ConfirmationDialog {
	return &ConfirmationDialog{
		State:          ConfirmationStateNone,
		SelectedOption: 0,
	}
}

// Show displays a confirmation request
func (d *ConfirmationDialog) Show(request *ConfirmationRequest) {
	d.Request = request
	d.State = ConfirmationStatePending
	d.SelectedOption = 0
	d.RejectReason = ""
	d.RejectReasonInput = ""
}

// Hide hides the confirmation dialog
func (d *ConfirmationDialog) Hide() {
	d.Request = nil
	d.State = ConfirmationStateNone
	d.SelectedOption = 0
	d.RejectReason = ""
	d.RejectReasonInput = ""
}

// IsActive returns true if the dialog is currently active
func (d *ConfirmationDialog) IsActive() bool {
	return d.State == ConfirmationStatePending || d.State == ConfirmationStateInputtingReason
}

// IsInputtingReason returns true if user is currently typing rejection reason
func (d *ConfirmationDialog) IsInputtingReason() bool {
	return d.State == ConfirmationStateInputtingReason
}

// SelectNext moves to the next option (3 options: Run, Reject, RejectWithReason)
func (d *ConfirmationDialog) SelectNext() {
	if d.State == ConfirmationStateInputtingReason {
		return // Don't change selection while typing
	}
	d.SelectedOption = (d.SelectedOption + 1) % 3
}

// SelectPrev moves to the previous option
func (d *ConfirmationDialog) SelectPrev() {
	if d.State == ConfirmationStateInputtingReason {
		return // Don't change selection while typing
	}
	d.SelectedOption = (d.SelectedOption + 2) % 3 // +2 is same as -1 mod 3
}

// Confirm confirms with the currently selected option
func (d *ConfirmationDialog) Confirm() ConfirmationState {
	switch d.SelectedOption {
	case 0:
		d.State = ConfirmationStateApproved
	case 1:
		d.State = ConfirmationStateDenied
	case 2:
		// Switch to reason input mode
		d.State = ConfirmationStateInputtingReason
		d.RejectReasonInput = ""
	}
	return d.State
}

// ConfirmRejectReason confirms the rejection with the provided reason
func (d *ConfirmationDialog) ConfirmRejectReason() ConfirmationState {
	d.RejectReason = d.RejectReasonInput
	d.State = ConfirmationStateDeniedWithReason
	return d.State
}

// CancelRejectReason cancels reason input and returns to option selection
func (d *ConfirmationDialog) CancelRejectReason() {
	d.State = ConfirmationStatePending
	d.RejectReasonInput = ""
}

// AppendReasonChar appends a character to the rejection reason input
func (d *ConfirmationDialog) AppendReasonChar(char rune) {
	d.RejectReasonInput += string(char)
}

// DeleteReasonChar deletes the last character from rejection reason input
func (d *ConfirmationDialog) DeleteReasonChar() {
	if len(d.RejectReasonInput) > 0 {
		// Handle UTF-8 correctly
		runes := []rune(d.RejectReasonInput)
		d.RejectReasonInput = string(runes[:len(runes)-1])
	}
}

// GetRejectReason returns the rejection reason
func (d *ConfirmationDialog) GetRejectReason() string {
	return d.RejectReason
}

// Deny denies the request
func (d *ConfirmationDialog) Deny() {
	d.State = ConfirmationStateDenied
}

// HandleKey handles keyboard input for the dialog
// Returns true if the key was handled
func (d *ConfirmationDialog) HandleKey(key string) (handled bool, state ConfirmationState) {
	if !d.IsActive() {
		return false, ConfirmationStateNone
	}

	// Handle reason input mode separately
	if d.State == ConfirmationStateInputtingReason {
		return d.handleReasonInputKey(key)
	}

	switch key {
	case "y", "Y", "enter":
		// Confirm current selection
		return true, d.Confirm()
	case "n", "N", "esc":
		d.State = ConfirmationStateDenied
		return true, d.State
	case "r", "R":
		// Quick shortcut to reject with reason
		d.State = ConfirmationStateInputtingReason
		d.RejectReasonInput = ""
		return true, ConfirmationStateInputtingReason
	case "tab", "right", "l":
		d.SelectNext()
		return true, ConfirmationStatePending
	case "shift+tab", "left", "h":
		d.SelectPrev()
		return true, ConfirmationStatePending
	case " ":
		return true, d.Confirm()
	}

	return false, ConfirmationStatePending
}

// HandleKeyWithRunes handles keyboard input for the dialog, supporting Unicode characters
// This method should be used when you have access to the original tea.KeyMsg
func (d *ConfirmationDialog) HandleKeyWithRunes(key string, runes []rune) (handled bool, state ConfirmationState) {
	if !d.IsActive() {
		return false, ConfirmationStateNone
	}

	// Handle reason input mode separately
	if d.State == ConfirmationStateInputtingReason {
		return d.handleReasonInputKeyWithRunes(key, runes)
	}

	// For non-input mode, delegate to regular HandleKey
	return d.HandleKey(key)
}

// handleReasonInputKey handles keyboard input when typing rejection reason
func (d *ConfirmationDialog) handleReasonInputKey(key string) (handled bool, state ConfirmationState) {
	switch key {
	case "enter":
		// Confirm with reason
		if d.RejectReasonInput != "" {
			return true, d.ConfirmRejectReason()
		}
		// Empty reason, just deny without reason
		d.State = ConfirmationStateDenied
		return true, d.State
	case "esc":
		// Cancel reason input, return to selection
		d.CancelRejectReason()
		return true, ConfirmationStatePending
	case "backspace", "ctrl+h":
		d.DeleteReasonChar()
		return true, ConfirmationStateInputtingReason
	default:
		// Check if it's a printable character (single rune)
		if len(key) == 1 {
			d.AppendReasonChar(rune(key[0]))
			return true, ConfirmationStateInputtingReason
		}
	}
	return true, ConfirmationStateInputtingReason
}

// handleReasonInputKeyWithRunes handles keyboard input with Unicode support
func (d *ConfirmationDialog) handleReasonInputKeyWithRunes(key string, runes []rune) (handled bool, state ConfirmationState) {
	switch key {
	case "enter":
		// Confirm with reason
		if d.RejectReasonInput != "" {
			return true, d.ConfirmRejectReason()
		}
		// Empty reason, just deny without reason
		d.State = ConfirmationStateDenied
		return true, d.State
	case "esc":
		// Cancel reason input, return to selection
		d.CancelRejectReason()
		return true, ConfirmationStatePending
	case "backspace", "ctrl+h":
		d.DeleteReasonChar()
		return true, ConfirmationStateInputtingReason
	default:
		// Handle Unicode characters via Runes (supports Chinese and other non-ASCII)
		if len(runes) > 0 {
			for _, r := range runes {
				d.AppendReasonChar(r)
			}
			return true, ConfirmationStateInputtingReason
		}
		// Fallback: Check if it's a printable character (single rune)
		if len(key) == 1 {
			d.AppendReasonChar(rune(key[0]))
			return true, ConfirmationStateInputtingReason
		}
	}
	return true, ConfirmationStateInputtingReason
}

// Render renders the confirmation dialog as Warp-style inline bottom panel
func (d *ConfirmationDialog) Render(width int) string {
	if !d.IsActive() || d.Request == nil {
		return ""
	}

	d.Width = width

	// Panel with cyan left border (Warp style)
	borderColor := lipgloss.Color("81") // Cyan/blue

	// Header line with prompt and buttons
	headerLine := d.renderHeaderLine(width)

	// Command content area
	commandContent := d.renderCommandContent()

	// Build content parts
	var contentParts []string
	contentParts = append(contentParts, headerLine)
	contentParts = append(contentParts, "")
	contentParts = append(contentParts, commandContent)

	// If inputting reason, show input field
	if d.State == ConfirmationStateInputtingReason {
		contentParts = append(contentParts, "")
		contentParts = append(contentParts, d.renderReasonInput())
	}

	// Build the panel - no background color
	contentStyle := lipgloss.NewStyle().
		Padding(0, 1).
		Width(width - 3) // Account for border

	content := lipgloss.JoinVertical(lipgloss.Left, contentParts...)

	// Add left border
	borderStyle := lipgloss.NewStyle().
		Foreground(borderColor)

	lines := strings.Split(contentStyle.Render(content), "\n")
	var result []string
	for _, line := range lines {
		result = append(result, borderStyle.Render("▌")+line)
	}

	return strings.Join(result, "\n")
}

// getMainContent returns the main content line showing tool and parameters
func (d *ConfirmationDialog) getMainContent() string {
	toolStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("39")).
		Bold(true)

	paramStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("252"))

	// Format: "Tool: tool_name param1=value1 param2=value2"
	var parts []string
	parts = append(parts, toolStyle.Render(d.Request.ToolName))

	// Add key parameters inline
	for key, value := range d.Request.Parameters {
		valStr := formatParamValue(value, 50)
		parts = append(parts, paramStyle.Render(fmt.Sprintf("%s=%s", key, valStr)))
	}

	return strings.Join(parts, " ")
}

// renderHeaderLine renders the header with prompt text and action buttons
func (d *ConfirmationDialog) renderHeaderLine(width int) string {
	// If inputting reason, show different prompt
	if d.State == ConfirmationStateInputtingReason {
		promptStyle := lipgloss.NewStyle().
			Foreground(lipgloss.Color("252"))
		return promptStyle.Render("Tell AI why you're rejecting (Enter to confirm, Esc to cancel):")
	}

	// Prompt text style (white)
	promptStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("252"))

	// Button styles - no background, just foreground color
	// Run button - cyan when selected, dim when not
	runBtnSelectedStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("81")).
		Bold(true)
	runBtnUnselectedStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("245"))

	// Reject button - red when selected, dim when not
	rejectBtnSelectedStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("196")).
		Bold(true)
	rejectBtnUnselectedStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("245"))

	// Reject with reason button - yellow when selected, dim when not
	reasonBtnSelectedStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("214")).
		Bold(true)
	reasonBtnUnselectedStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("245"))

	// Build prompt text
	promptText := promptStyle.Render("OK if I run this?")

	// Build buttons based on selection
	// Use consistent labels: selected option is highlighted with bold, unselected is dim
	var runBtn, rejectBtn, reasonBtn string
	switch d.SelectedOption {
	case 0: // Run selected
		runBtn = runBtnSelectedStyle.Render("[Y]es")
		rejectBtn = rejectBtnUnselectedStyle.Render("[N]o")
		reasonBtn = reasonBtnUnselectedStyle.Render("[R]eason")
	case 1: // Reject selected
		runBtn = runBtnUnselectedStyle.Render("[Y]es")
		rejectBtn = rejectBtnSelectedStyle.Render("[N]o")
		reasonBtn = reasonBtnUnselectedStyle.Render("[R]eason")
	case 2: // Reject with reason selected
		runBtn = runBtnUnselectedStyle.Render("[Y]es")
		rejectBtn = rejectBtnUnselectedStyle.Render("[N]o")
		reasonBtn = reasonBtnSelectedStyle.Render("[R]eason")
	}

	// Calculate spacing (removed Tab:switch hint)
	buttonsStr := runBtn + "  " + rejectBtn + "  " + reasonBtn
	promptLen := lipgloss.Width(promptText)
	buttonsLen := lipgloss.Width(buttonsStr)
	availableWidth := width - 6 // Account for border and padding

	spacing := availableWidth - promptLen - buttonsLen
	if spacing < 1 {
		spacing = 1
	}

	return promptText + strings.Repeat(" ", spacing) + buttonsStr
}

// renderReasonInput renders the rejection reason input field
func (d *ConfirmationDialog) renderReasonInput() string {
	inputStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("214"))

	labelStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("245"))

	cursorStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("81")).
		Bold(true)

	label := labelStyle.Render("Reason: ")
	input := inputStyle.Render(d.RejectReasonInput)
	cursor := cursorStyle.Render("▋")

	return label + input + cursor
}

// renderCommandContent renders the command/tool content area
func (d *ConfirmationDialog) renderCommandContent() string {
	// Command style (white, monospace-like)
	cmdStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("252"))

	// Get the command or tool info to display
	var content string
	if cmd, ok := d.Request.Parameters["command"].(string); ok {
		// For execute_command tool, show the command
		content = cmd
	} else {
		// For other tools, show tool name and key parameters
		content = d.getMainContent()
	}

	return cmdStyle.Render(content)
}

// formatParamValue formats a parameter value for display
func formatParamValue(value interface{}, maxWidth int) string {
	var str string
	switch v := value.(type) {
	case string:
		str = v
	case []interface{}:
		var parts []string
		for _, item := range v {
			parts = append(parts, fmt.Sprintf("%v", item))
		}
		str = strings.Join(parts, ", ")
	default:
		str = fmt.Sprintf("%v", v)
	}

	// Truncate if too long
	if len(str) > maxWidth {
		str = str[:maxWidth-3] + "..."
	}

	// Handle multiline - show first line only
	if idx := strings.Index(str, "\n"); idx != -1 {
		str = str[:idx] + "..."
	}

	return str
}

// ConfirmationRequestMsg is sent when a tool needs confirmation
type ConfirmationRequestMsg struct {
	Request *ConfirmationRequest
}

// ConfirmationResponseMsg is sent when user responds to confirmation
type ConfirmationResponseMsg struct {
	RequestID string
	State     ConfirmationState
}
