package agent

import (
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/llm"
)

func TestSetHistoryNilAgent(t *testing.T) {
	// Test that SetHistory doesn't panic with nil executor
	agent := &SmartOpsAgent{
		executor: nil,
	}

	// Should not panic
	agent.SetHistory([]llm.Content{
		{Role: "user", Parts: []llm.Part{{Text: "test"}}},
	})
}

func TestGetRawHistoryNilExecutor(t *testing.T) {
	agent := &SmartOpsAgent{
		executor: nil,
	}

	// Should return nil without panic
	history := agent.GetRawHistory()
	if history != nil {
		t.Errorf("Expected nil history for nil executor, got %v", history)
	}
}

func TestClearHistoryNilExecutor(t *testing.T) {
	agent := &SmartOpsAgent{
		executor: nil,
	}

	// Should not panic
	agent.ClearHistory()
}
