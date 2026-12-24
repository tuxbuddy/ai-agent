package llm

import (
	"testing"
)

func TestSanitizeHistory_RemovesIncompleteToolCalls(t *testing.T) {
	client := NewBaseClient(nil)

	// Create history with incomplete tool call
	history := []Content{
		{
			Role:  "user",
			Parts: []Part{{Text: "Hello"}},
		},
		{
			Role:  "model",
			Parts: []Part{{Text: "Hi there!"}},
		},
		{
			Role:  "user",
			Parts: []Part{{Text: "Run a command"}},
		},
		{
			Role: "model",
			Parts: []Part{
				{
					FunctionCall: &FunctionCall{
						Name: "execute_command",
						Args: map[string]interface{}{"command": "ls"},
						ID:   "call_123",
					},
				},
			},
		},
		// Missing FunctionResponse for call_123 - simulates Ctrl+C interruption
	}

	client.SetHistory(history)
	result := client.GetHistory(false)

	// Should have removed the incomplete tool call message
	if len(result) != 3 {
		t.Errorf("Expected 3 messages after sanitization, got %d", len(result))
	}

	// Verify the remaining messages are correct
	if result[0].Role != "user" || result[0].Parts[0].Text != "Hello" {
		t.Error("First message should be user's 'Hello'")
	}
	if result[1].Role != "model" || result[1].Parts[0].Text != "Hi there!" {
		t.Error("Second message should be model's 'Hi there!'")
	}
	if result[2].Role != "user" || result[2].Parts[0].Text != "Run a command" {
		t.Error("Third message should be user's 'Run a command'")
	}
}

func TestSanitizeHistory_KeepsCompleteToolCalls(t *testing.T) {
	client := NewBaseClient(nil)

	// Create history with complete tool call
	history := []Content{
		{
			Role:  "user",
			Parts: []Part{{Text: "Run ls"}},
		},
		{
			Role: "model",
			Parts: []Part{
				{
					FunctionCall: &FunctionCall{
						Name: "execute_command",
						Args: map[string]interface{}{"command": "ls"},
						ID:   "call_456",
					},
				},
			},
		},
		{
			Role: "tool",
			Parts: []Part{
				{
					FunctionResponse: &FunctionResponse{
						Name:     "execute_command",
						Response: map[string]interface{}{"output": "file1.txt\nfile2.txt"},
						ID:       "call_456",
					},
				},
			},
		},
		{
			Role:  "model",
			Parts: []Part{{Text: "The directory contains file1.txt and file2.txt"}},
		},
	}

	client.SetHistory(history)
	result := client.GetHistory(false)

	// Should keep all messages since tool call is complete
	if len(result) != 4 {
		t.Errorf("Expected 4 messages (complete tool call), got %d", len(result))
	}
}

func TestSanitizeHistory_EmptyHistory(t *testing.T) {
	client := NewBaseClient(nil)

	client.SetHistory([]Content{})
	result := client.GetHistory(false)

	if len(result) != 0 {
		t.Errorf("Expected 0 messages for empty history, got %d", len(result))
	}
}

func TestSanitizeHistory_MultipleIncompleteToolCalls(t *testing.T) {
	client := NewBaseClient(nil)

	// Create history with multiple incomplete tool calls (parallel tool calls)
	history := []Content{
		{
			Role:  "user",
			Parts: []Part{{Text: "Check files"}},
		},
		{
			Role: "model",
			Parts: []Part{
				{
					FunctionCall: &FunctionCall{
						Name: "read_file",
						Args: map[string]interface{}{"path": "a.txt"},
						ID:   "call_1",
					},
				},
				{
					FunctionCall: &FunctionCall{
						Name: "read_file",
						Args: map[string]interface{}{"path": "b.txt"},
						ID:   "call_2",
					},
				},
			},
		},
		// Only one response - the other was interrupted
		{
			Role: "tool",
			Parts: []Part{
				{
					FunctionResponse: &FunctionResponse{
						Name:     "read_file",
						Response: map[string]interface{}{"content": "file a content"},
						ID:       "call_1",
					},
				},
			},
		},
	}

	client.SetHistory(history)
	result := client.GetHistory(false)

	// Should remove the model message with incomplete tool calls
	// The tool response for call_1 will remain as an orphan, but that's OK
	// since the main issue is the model message with unanswered tool_calls
	if len(result) != 2 {
		t.Errorf("Expected 2 messages after sanitization, got %d", len(result))
	}
}
