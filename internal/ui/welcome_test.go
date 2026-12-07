package ui

import (
	"strings"
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/platform"
)

// TestGenerateWelcomeMessage_NilAgent tests welcome message generation with nil agent
func TestGenerateWelcomeMessage_NilAgent(t *testing.T) {
	msg := GenerateWelcomeMessage(nil)

	// When agent is nil, a basic welcome message is shown
	if msg == "" {
		t.Error("Expected non-empty welcome message when agent is nil")
	}

	// Should contain platform description
	if !strings.Contains(msg, platform.AgentDescription) {
		t.Errorf("Expected welcome message to contain %q", platform.AgentDescription)
	}

	// Should contain config hint
	if !strings.Contains(msg, platform.ConfigDirName) {
		t.Errorf("Expected welcome message to contain config dir hint %q", platform.ConfigDirName)
	}
}

// TestGenerateWelcomeMessage_WithAgent tests welcome message with a configured agent
// This is more of an integration test and would require a full agent setup
func TestGenerateWelcomeMessage_WithAgent(t *testing.T) {
	// This test would require creating a full agent instance
	// For now, we just test the nil case
	// TODO: Add integration test with actual agent
	t.Skip("Skipping integration test - requires full agent setup")
}

// TestNewInfoBlock tests creation of info blocks
func TestNewInfoBlock(t *testing.T) {
	content := "Test info content"
	block := NewInfoBlock(1, content)

	if block == nil {
		t.Fatal("Expected non-nil block")
	}

	if block.ID != 1 {
		t.Errorf("Expected ID 1, got %d", block.ID)
	}

	if block.Type != BlockTypeInfo {
		t.Errorf("Expected BlockTypeInfo, got %v", block.Type)
	}

	if block.Output != content {
		t.Errorf("Expected output '%s', got '%s'", content, block.Output)
	}

	if block.Status != "completed" {
		t.Errorf("Expected status 'completed', got '%s'", block.Status)
	}
}

// TestWelcomeBlockRendering tests that info blocks render without errors
func TestWelcomeBlockRendering(t *testing.T) {
	content := "Welcome message"
	block := NewInfoBlock(1, content)

	rendered := block.Render(80)

	if rendered == "" {
		t.Error("Expected non-empty rendered output")
	}

	// Info blocks should not show status indicators
	if strings.Contains(rendered, "[OK]") || strings.Contains(rendered, "[ERR]") {
		t.Error("Info blocks should not show status indicators")
	}
}

// TestGenerateMockWelcomeMessage tests the mock welcome message generation
func TestGenerateMockWelcomeMessage(t *testing.T) {
	msg := GenerateMockWelcomeMessage()

	if msg == "" {
		t.Error("Expected non-empty mock welcome message")
	}

	// Check for key components (matching actual implementation)
	expectedContents := []string{
		platform.AgentDescription, // Header text
		"Quick Start",
		"Session",
		"Configuration",
		"hunyuan",
	}

	for _, expected := range expectedContents {
		if !strings.Contains(msg, expected) {
			t.Errorf("Expected mock welcome message to contain '%s'", expected)
		}
	}
}

// TestNewWelcomeBlock tests creation of welcome blocks
func TestNewWelcomeBlock(t *testing.T) {
	content := "Test welcome content"
	block := NewWelcomeBlock(1, content)

	if block == nil {
		t.Fatal("Expected non-nil block")
	}

	if block.ID != 1 {
		t.Errorf("Expected ID 1, got %d", block.ID)
	}

	if block.Type != BlockTypeInfo {
		t.Errorf("Expected BlockTypeInfo, got %v", block.Type)
	}

	if block.Output != content {
		t.Errorf("Expected output '%s', got '%s'", content, block.Output)
	}

	if block.Status != "completed" {
		t.Errorf("Expected status 'completed', got '%s'", block.Status)
	}
}
