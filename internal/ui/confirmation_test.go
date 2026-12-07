package ui

import (
	"testing"
)

func TestConfirmationDialog_NewAndBasicOps(t *testing.T) {
	dialog := NewConfirmationDialog()

	if dialog.IsActive() {
		t.Error("New dialog should not be active")
	}

	// Show dialog
	request := &ConfirmationRequest{
		ID:       "test-1",
		ToolName: "execute_command",
		Parameters: map[string]interface{}{
			"command": "rm -rf /tmp/test",
		},
	}

	dialog.Show(request)

	if !dialog.IsActive() {
		t.Error("Dialog should be active after Show()")
	}

	if dialog.Request != request {
		t.Error("Request should be set")
	}

	// Hide dialog
	dialog.Hide()

	if dialog.IsActive() {
		t.Error("Dialog should not be active after Hide()")
	}
}

func TestConfirmationDialog_SelectOptions(t *testing.T) {
	dialog := NewConfirmationDialog()
	dialog.Show(&ConfirmationRequest{
		ID:       "test-1",
		ToolName: "test",
	})

	// Initial selection should be 0 (Run/Yes)
	if dialog.SelectedOption != 0 {
		t.Errorf("Initial selection = %d, want 0", dialog.SelectedOption)
	}

	// The dialog has 3 options: 0=Yes, 1=No, 2=Reason
	// Select next → Reject (1)
	dialog.SelectNext()
	if dialog.SelectedOption != 1 {
		t.Errorf("After SelectNext, selection = %d, want 1", dialog.SelectedOption)
	}

	// Select next → Reason (2)
	dialog.SelectNext()
	if dialog.SelectedOption != 2 {
		t.Errorf("After second SelectNext, selection = %d, want 2", dialog.SelectedOption)
	}

	// Wrap around back to Run (0)
	dialog.SelectNext()
	if dialog.SelectedOption != 0 {
		t.Errorf("After wrap, selection = %d, want 0", dialog.SelectedOption)
	}

	// Select prev (wraps to Reason = 2)
	dialog.SelectPrev()
	if dialog.SelectedOption != 2 {
		t.Errorf("After SelectPrev, selection = %d, want 2", dialog.SelectedOption)
	}
}

func TestConfirmationDialog_Confirm(t *testing.T) {
	tests := []struct {
		name           string
		selectedOption int
		expectedState  ConfirmationState
	}{
		{"run", 0, ConfirmationStateApproved},
		{"reject", 1, ConfirmationStateDenied},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dialog := NewConfirmationDialog()
			dialog.Show(&ConfirmationRequest{ID: "test"})
			dialog.SelectedOption = tt.selectedOption

			state := dialog.Confirm()
			if state != tt.expectedState {
				t.Errorf("Confirm() = %v, want %v", state, tt.expectedState)
			}
		})
	}
}

func TestConfirmationDialog_HandleKey(t *testing.T) {
	tests := []struct {
		name          string
		key           string
		expectedState ConfirmationState
		handled       bool
	}{
		{"y key", "y", ConfirmationStateApproved, true},
		{"Y key", "Y", ConfirmationStateApproved, true},
		{"enter key", "enter", ConfirmationStateApproved, true},
		{"n key", "n", ConfirmationStateDenied, true},
		{"N key", "N", ConfirmationStateDenied, true},
		{"esc key", "esc", ConfirmationStateDenied, true},
		{"ctrl+c key", "ctrl+c", ConfirmationStatePending, false}, // ctrl+c no longer rejects, reserved for copy
		{"tab key", "tab", ConfirmationStatePending, true},
		{"right key", "right", ConfirmationStatePending, true},
		{"left key", "left", ConfirmationStatePending, true},
		{"space key", " ", ConfirmationStateApproved, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dialog := NewConfirmationDialog()
			dialog.Show(&ConfirmationRequest{ID: "test"})

			handled, state := dialog.HandleKey(tt.key)
			if handled != tt.handled {
				t.Errorf("HandleKey(%q) handled = %v, want %v", tt.key, handled, tt.handled)
			}
			if state != tt.expectedState {
				t.Errorf("HandleKey(%q) state = %v, want %v", tt.key, state, tt.expectedState)
			}
		})
	}
}

func TestConfirmationDialog_HandleKey_NotActive(t *testing.T) {
	dialog := NewConfirmationDialog()

	// Should not handle keys when not active
	handled, state := dialog.HandleKey("y")
	if handled {
		t.Error("Should not handle keys when not active")
	}
	if state != ConfirmationStateNone {
		t.Errorf("State should be None when not active, got %v", state)
	}
}

func TestConfirmationDialog_Render(t *testing.T) {
	dialog := NewConfirmationDialog()

	// Should return empty when not active
	if render := dialog.Render(80); render != "" {
		t.Error("Should return empty string when not active")
	}

	// Show dialog and render
	dialog.Show(&ConfirmationRequest{
		ID:       "test-1",
		ToolName: "execute_command",
		Parameters: map[string]interface{}{
			"command": "rm -rf /tmp/test",
		},
	})

	render := dialog.Render(80)

	// Check that key elements are present
	if render == "" {
		t.Error("Render should not be empty when active")
	}

	// For execute_command, should show the command itself
	if !containsString(render, "rm -rf /tmp/test") {
		t.Error("Render should contain command content")
	}

	// Check for buttons (Warp-style: [Y]es / [N]o / [R]eason)
	if !containsString(render, "[Y]es") {
		t.Error("Render should contain [Y]es button")
	}
	if !containsString(render, "[N]o") {
		t.Error("Render should contain [N]o button")
	}
}

func TestFormatParamValue(t *testing.T) {
	tests := []struct {
		name     string
		value    interface{}
		maxWidth int
		expected string
	}{
		{"string", "hello", 100, "hello"},
		{"long string", "this is a very long string that should be truncated", 20, "this is a very lo..."},
		{"array", []interface{}{"a", "b", "c"}, 100, "a, b, c"},
		{"number", 42, 100, "42"},
		{"multiline", "line1\nline2", 100, "line1..."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := formatParamValue(tt.value, tt.maxWidth)
			if result != tt.expected {
				t.Errorf("formatParamValue(%v, %d) = %q, want %q",
					tt.value, tt.maxWidth, result, tt.expected)
			}
		})
	}
}
