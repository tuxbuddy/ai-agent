package ui

import (
	"strings"
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/config"
	"github.com/tuxbuddy/tuxai-agent/internal/platform"
)

// TestWelcomeMessage_Integration tests welcome message with a real agent config
func TestWelcomeMessage_Integration(t *testing.T) {
	// Create a simple config
	cfg := config.DefaultConfig()
	cfg.ActiveProvider = config.ProviderGLM
	cfg.Providers[config.ProviderGLM] = config.LLMConfig{
		Provider:    config.ProviderGLM,
		Model:       "glm-4-flash",
		Temperature: 0.7,
	}
	cfg.MaxReActSteps = 10

	// We can't create a full SmartOpsAgent without API keys,
	// so we test the formatting functions directly

	llmInfo := formatLLMProvider(cfg)

	if llmInfo == "" {
		t.Error("Expected non-empty LLM info")
	}

	if !strings.Contains(llmInfo, "glm") {
		t.Errorf("Expected LLM info to contain 'glm', got: %s", llmInfo)
	}

	if !strings.Contains(llmInfo, "glm-4-flash") {
		t.Errorf("Expected LLM info to contain model name, got: %s", llmInfo)
	}

	t.Logf("LLM Info: %s", llmInfo)
}

// TestWelcomeMessage_Rendering tests that welcome message renders correctly
func TestWelcomeMessage_Rendering(t *testing.T) {
	// Test with nil agent - should return basic welcome
	msg := GenerateWelcomeMessage(nil)

	if msg == "" {
		t.Error("Expected non-empty message when agent is nil (basic welcome)")
	}

	if !strings.Contains(msg, platform.AgentDescription) {
		t.Errorf("Expected message to contain %q", platform.AgentDescription)
	}

	t.Log("GenerateWelcomeMessage(nil) returns basic welcome (expected)")
}

// TestWelcomeBlock_Creation tests creating a welcome block in a model
func TestWelcomeBlock_Creation(t *testing.T) {
	// Create a simple welcome block
	welcomeMsg := "Test Welcome Message"
	welcomeBlock := NewInfoBlock(1, welcomeMsg)
	
	if welcomeBlock == nil {
		t.Fatal("Expected non-nil block")
	}
	
	if welcomeBlock.Type != BlockTypeInfo {
		t.Errorf("Expected BlockTypeInfo, got %v", welcomeBlock.Type)
	}
	
	if welcomeBlock.Output != welcomeMsg {
		t.Errorf("Expected output '%s', got '%s'", welcomeMsg, welcomeBlock.Output)
	}
	
	// Test rendering
	rendered := welcomeBlock.Render(100)
	if rendered == "" {
		t.Error("Expected non-empty rendered output")
	}
	
	t.Logf("Rendered Block:\n%s", rendered)
}
