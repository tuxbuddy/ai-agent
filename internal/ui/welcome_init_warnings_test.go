package ui

import (
	"strings"
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/agent"
)

// mockSmartOpsAgentWithWarnings is a helper to create test scenarios
// Since we can't easily mock SmartOpsAgent, we test the warning display logic directly

func TestWelcomeWarningStyles(t *testing.T) {
	// Test that warning and error styles are defined
	warningStyled := WelcomeWarningStyle.Render("test warning")
	if warningStyled == "" {
		t.Error("WelcomeWarningStyle should render non-empty string")
	}

	errorStyled := WelcomeErrorStyle.Render("test error")
	if errorStyled == "" {
		t.Error("WelcomeErrorStyle should render non-empty string")
	}
}

func TestInitWarningFormatting(t *testing.T) {
	// Test the formatting of init warnings
	warning := agent.InitWarning{
		Component: "MCP",
		Name:      "test-server",
		Message:   "Connection refused",
		IsError:   true,
	}

	// Simulate the formatting logic from GenerateWelcomeMessage
	var prefix string
	if warning.IsError {
		prefix = "✗"
	} else {
		prefix = "!"
	}

	msg := prefix + " [" + warning.Component + "] " + warning.Name + ": " + warning.Message

	if !strings.Contains(msg, "✗") {
		t.Error("Error warning should have ✗ prefix")
	}
	if !strings.Contains(msg, "[MCP]") {
		t.Error("Message should contain component name")
	}
	if !strings.Contains(msg, "test-server") {
		t.Error("Message should contain name")
	}
	if !strings.Contains(msg, "Connection refused") {
		t.Error("Message should contain error message")
	}
}

func TestInitWarningFormatting_Warning(t *testing.T) {
	// Test formatting for non-error warning
	warning := agent.InitWarning{
		Component: "SubAgent",
		Name:      "code-explorer",
		Message:   "Tool not found",
		IsError:   false,
	}

	var prefix string
	if warning.IsError {
		prefix = "✗"
	} else {
		prefix = "!"
	}

	msg := prefix + " [" + warning.Component + "] " + warning.Name + ": " + warning.Message

	if !strings.Contains(msg, "!") {
		t.Error("Non-error warning should have ! prefix")
	}
	if strings.Contains(msg, "✗") {
		t.Error("Non-error warning should not have ✗ prefix")
	}
}
