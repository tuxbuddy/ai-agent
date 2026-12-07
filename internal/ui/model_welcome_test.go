package ui

import (
	"strings"
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/platform"
)

// TestModel_WelcomeBlock tests that the Model creates a welcome block on initialization
func TestModel_WelcomeBlock(t *testing.T) {
	// Create a model without config (no agent = basic welcome block)
	m, err := NewModel("/tmp/test-welcome.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()

	// Without agent config, a basic welcome block is still created
	if len(m.blocks) == 0 {
		t.Error("Expected welcome block even without agent")
	}

	if len(m.blocks) > 0 {
		welcomeBlock := m.blocks[0]
		if !strings.Contains(welcomeBlock.Output, platform.AgentDescription) {
			t.Errorf("Expected welcome message to contain %q", platform.AgentDescription)
		}
	}

	t.Log("Basic welcome block created without agent (expected behavior)")
}

// TestModel_WelcomeBlock_WithConfig tests welcome block with a config file
func TestModel_WelcomeBlock_WithConfig(t *testing.T) {
	// Test with the default config path
	configPath := "/etc/tuxai_agent/config.json"

	m, err := NewModel("/tmp/test-welcome-config.log", configPath)
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()

	// Verify welcome block exists
	if len(m.blocks) == 0 {
		t.Fatal("Expected at least one block (welcome block)")
	}

	welcomeBlock := m.blocks[0]

	// Verify it's an info block
	if welcomeBlock.Type != BlockTypeInfo {
		t.Errorf("Expected first block to be BlockTypeInfo, got %v", welcomeBlock.Type)
	}

	// Should contain platform description
	if !strings.Contains(welcomeBlock.Output, platform.AgentDescription) {
		t.Errorf("Expected welcome message to contain %q", platform.AgentDescription)
	}

	// If agent was initialized, the message should contain more details
	if m.agent != nil {
		t.Log("Agent initialized - welcome message should contain detailed info")

		// Check for quick start section (new format)
		if !strings.Contains(welcomeBlock.Output, "Quick Start") {
			t.Error("Expected welcome message to contain 'Quick Start' section")
		}
	} else {
		t.Log("Agent not initialized - basic welcome shown")
	}

	t.Logf("Welcome block output:\n%s", welcomeBlock.Output)
}
