package llm

import (
	"testing"
)

func TestToolsToPrompt(t *testing.T) {
	tools := []Tool{
		{
			FunctionDeclarations: []FunctionDeclaration{
				{
					Name:        "get_weather",
					Description: "Get the current weather for a location",
					Parameters: map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"location": map[string]interface{}{
								"type":        "string",
								"description": "The city and state",
							},
						},
						"required": []string{"location"},
					},
				},
				{
					Name:        "search",
					Description: "Search for information",
					Parameters: map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"query": map[string]interface{}{
								"type":        "string",
								"description": "The search query",
							},
						},
						"required": []string{"query"},
					},
				},
			},
		},
	}

	prompt := ToolsToPrompt(tools, nil)

	// Check that the prompt contains expected content
	if prompt == "" {
		t.Error("Expected non-empty prompt")
	}

	// Check for tool names
	if !containsString(prompt, "get_weather") {
		t.Error("Expected prompt to contain 'get_weather'")
	}
	if !containsString(prompt, "search") {
		t.Error("Expected prompt to contain 'search'")
	}

	// Check for descriptions
	if !containsString(prompt, "Get the current weather") {
		t.Error("Expected prompt to contain tool description")
	}

	// Check for JSON format instructions
	if !containsString(prompt, "tool_calls") {
		t.Error("Expected prompt to contain 'tool_calls' format")
	}
}

func TestToolsToPromptEmpty(t *testing.T) {
	prompt := ToolsToPrompt(nil, nil)
	if prompt != "" {
		t.Error("Expected empty prompt for nil tools")
	}

	prompt = ToolsToPrompt([]Tool{}, nil)
	if prompt != "" {
		t.Error("Expected empty prompt for empty tools")
	}
}

func TestParsePromptToolCalls(t *testing.T) {
	tests := []struct {
		name          string
		input         string
		expectCalls   int
		expectText    string
		expectError   bool
		strictParsing bool
	}{
		{
			name: "single tool call in code block",
			input: `I'll help you with that.

` + "```json\n" + `{
  "tool_calls": [
    {
      "name": "get_weather",
      "arguments": {
        "location": "San Francisco, CA"
      }
    }
  ]
}
` + "```",
			expectCalls: 1,
			expectText:  "I'll help you with that.",
			expectError: false,
		},
		{
			name: "multiple tool calls",
			input: "```json\n" + `{
  "tool_calls": [
    {
      "name": "get_weather",
      "arguments": {"location": "NYC"}
    },
    {
      "name": "search",
      "arguments": {"query": "restaurants"}
    }
  ]
}` + "\n```",
			expectCalls: 2,
			expectText:  "",
			expectError: false,
		},
		{
			name:        "no tool calls",
			input:       "This is just a regular response without any tool calls.",
			expectCalls: 0,
			expectText:  "This is just a regular response without any tool calls.",
			expectError: false,
		},
		{
			name:        "raw JSON without code block",
			input:       `Here's the result: {"tool_calls": [{"name": "test", "arguments": {}}]}`,
			expectCalls: 1,
			expectText:  "Here's the result:",
			expectError: false,
		},
		{
			name:          "malformed JSON with strict parsing",
			input:         "```json\n{\"tool_calls\": [invalid]}\n```",
			expectCalls:   0,
			expectText:    "```json\n{\"tool_calls\": [invalid]}\n```",
			expectError:   true,
			strictParsing: true,
		},
		{
			name:          "malformed JSON without strict parsing",
			input:         "```json\n{\"tool_calls\": [invalid]}\n```",
			expectCalls:   0,
			expectText:    "```json\n{\"tool_calls\": [invalid]}\n```",
			expectError:   false,
			strictParsing: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := &PromptToolsConfig{
				StrictParsing: tt.strictParsing,
			}

			calls, text, err := ParsePromptToolCalls(tt.input, config)

			if tt.expectError {
				if err == nil {
					t.Error("Expected error but got none")
				}
				return
			}

			if err != nil && !tt.expectError {
				t.Errorf("Unexpected error: %v", err)
				return
			}

			if len(calls) != tt.expectCalls {
				t.Errorf("Expected %d calls, got %d", tt.expectCalls, len(calls))
			}

			if tt.expectText != "" && !containsString(text, tt.expectText) {
				t.Errorf("Expected text to contain '%s', got '%s'", tt.expectText, text)
			}
		})
	}
}

func TestParsePromptToolCallsArguments(t *testing.T) {
	input := "```json\n" + `{
  "tool_calls": [
    {
      "name": "get_weather",
      "arguments": {
        "location": "San Francisco",
        "unit": "celsius"
      }
    }
  ]
}` + "\n```"

	calls, _, err := ParsePromptToolCalls(input, nil)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	if len(calls) != 1 {
		t.Fatalf("Expected 1 call, got %d", len(calls))
	}

	call := calls[0]
	if call.Name != "get_weather" {
		t.Errorf("Expected name 'get_weather', got '%s'", call.Name)
	}

	if call.Args["location"] != "San Francisco" {
		t.Errorf("Expected location 'San Francisco', got '%v'", call.Args["location"])
	}

	if call.Args["unit"] != "celsius" {
		t.Errorf("Expected unit 'celsius', got '%v'", call.Args["unit"])
	}

	if call.ID == "" {
		t.Error("Expected non-empty ID")
	}
}

func TestBuildToolResultMessage(t *testing.T) {
	results := []FunctionResponse{
		{
			Name: "get_weather",
			Response: map[string]interface{}{
				"temperature": 72,
			},
		},
		{
			Name: "search",
			Response: map[string]interface{}{
				"results": []string{"result1", "result2"},
			},
		},
	}

	message := BuildToolResultMessage(results)

	if !containsString(message, "Tool Results") {
		t.Error("Expected message to contain 'Tool Results' header")
	}
	if !containsString(message, "get_weather") {
		t.Error("Expected message to contain 'get_weather'")
	}
	if !containsString(message, "search") {
		t.Error("Expected message to contain 'search'")
	}
	if !containsString(message, "72") {
		t.Error("Expected message to contain temperature value")
	}
}

func containsString(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > 0 && containsSubstring(s, substr))
}

func containsSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
