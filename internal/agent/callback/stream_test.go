package callback

import (
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/agent/executor"
	"github.com/tuxbuddy/tuxai-agent/internal/tools"
)

func TestToToolStreamEvent(t *testing.T) {
	event := executor.StreamEvent{
		Type:       executor.StreamEventThought,
		StepNumber: 1,
		Content:    "test content",
	}

	metadata := map[string]interface{}{"key": "value"}
	result := ToToolStreamEvent(event, metadata)

	if result.Type != "thought" {
		t.Errorf("expected type 'thought', got '%s'", result.Type)
	}

	if result.StepNumber != 1 {
		t.Errorf("expected step 1, got %d", result.StepNumber)
	}

	if result.Content != "test content" {
		t.Errorf("expected content 'test content', got '%s'", result.Content)
	}

	if result.Metadata["key"] != "value" {
		t.Errorf("expected metadata key 'value', got '%v'", result.Metadata["key"])
	}
}

func TestWrapToolStreamCallback_Nil(t *testing.T) {
	result := WrapToolStreamCallback(nil, nil)
	if result != nil {
		t.Error("expected nil callback")
	}
}

func TestWrapToolStreamCallback(t *testing.T) {
	var received tools.ToolStreamEvent
	toolCallback := func(event tools.ToolStreamEvent) error {
		received = event
		return nil
	}

	wrapped := WrapToolStreamCallback(toolCallback, map[string]interface{}{"test": true})

	err := wrapped(executor.StreamEvent{
		Type:    executor.StreamEventComplete,
		Content: "done",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if received.Type != "complete" {
		t.Errorf("expected type 'complete', got '%s'", received.Type)
	}

	if received.Metadata["test"] != true {
		t.Error("expected metadata to be passed")
	}
}
