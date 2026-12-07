package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPromptBasedToolsIntegration(t *testing.T) {
	// Create a mock server that simulates an OpenAI-compatible API
	// that doesn't support native tool calling
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reqBody map[string]interface{}
		json.NewDecoder(r.Body).Decode(&reqBody)

		// Verify that tools are NOT in the request (prompt-based mode)
		if _, hasTools := reqBody["tools"]; hasTools {
			t.Error("Expected no 'tools' field in request when using prompt-based tools")
		}

		// Check that system message contains tool descriptions
		messages := reqBody["messages"].([]interface{})
		systemMsg := messages[0].(map[string]interface{})
		systemContent := systemMsg["content"].(string)

		if !strings.Contains(systemContent, "get_weather") {
			t.Error("Expected system message to contain tool description")
		}

		// Simulate a response with tool call in text
		response := map[string]interface{}{
			"id":      "chatcmpl-test",
			"object":  "chat.completion",
			"created": 1234567890,
			"model":   "test-model",
			"choices": []map[string]interface{}{
				{
					"index": 0,
					"message": map[string]interface{}{
						"role": "assistant",
						"content": "I'll check the weather for you.\n\n```json\n" +
							`{"tool_calls": [{"name": "get_weather", "arguments": {"location": "San Francisco"}}]}` +
							"\n```",
					},
					"finish_reason": "stop",
				},
			},
			"usage": map[string]interface{}{
				"prompt_tokens":     100,
				"completion_tokens": 50,
				"total_tokens":      150,
			},
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()

	// Create client with prompt-based tools enabled
	client, err := NewOpenAIClient(&OpenAIConfig{
		APIKey:  "test-key",
		BaseURL: server.URL,
		Model:   "test-model",
		Config: &GenerateContentConfig{
			SystemInstruction: "You are a helpful assistant.",
			Tools: []Tool{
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
										"description": "The city name",
									},
								},
								"required": []string{"location"},
							},
						},
					},
				},
			},
		},
		CompatMode: CompatibilityMode{
			UsePromptBasedTools: true,
			PromptToolsConfig:   DefaultPromptToolsConfig(),
		},
	})
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	// Send a message
	resp, err := client.SendMessage(context.Background(), &SendMessageParams{
		Message: []Part{{Text: "What's the weather in San Francisco?"}},
	})
	if err != nil {
		t.Fatalf("SendMessage failed: %v", err)
	}

	// Verify response contains parsed tool call
	if len(resp.Candidates) == 0 {
		t.Fatal("Expected at least one candidate")
	}

	candidate := resp.Candidates[0]
	var foundToolCall bool
	for _, part := range candidate.Content.Parts {
		if part.FunctionCall != nil {
			foundToolCall = true
			if part.FunctionCall.Name != "get_weather" {
				t.Errorf("Expected tool name 'get_weather', got '%s'", part.FunctionCall.Name)
			}
			if part.FunctionCall.Args["location"] != "San Francisco" {
				t.Errorf("Expected location 'San Francisco', got '%v'", part.FunctionCall.Args["location"])
			}
		}
	}

	if !foundToolCall {
		t.Error("Expected to find a parsed tool call in response")
	}
}

func TestPromptBasedToolsStreamIntegration(t *testing.T) {
	// Create a mock server that simulates streaming response
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Fatal("Expected http.Flusher")
		}

		// Send streaming chunks
		chunks := []string{
			`{"id":"1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"I'll check "},"finish_reason":null}]}`,
			`{"id":"1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"the weather.\n\n` + "```" + `json\n"},"finish_reason":null}]}`,
			`{"id":"1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"{\"tool_calls\": [{\"name\": \"get_weather\", \"arguments\": {\"location\": \"NYC\"}}]}"},"finish_reason":null}]}`,
			`{"id":"1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"\n` + "```" + `"},"finish_reason":"stop"}]}`,
		}

		for _, chunk := range chunks {
			w.Write([]byte("data: " + chunk + "\n\n"))
			flusher.Flush()
		}
		w.Write([]byte("data: [DONE]\n\n"))
		flusher.Flush()
	}))
	defer server.Close()

	// Create client with prompt-based tools enabled
	client, err := NewOpenAIClient(&OpenAIConfig{
		APIKey:  "test-key",
		BaseURL: server.URL,
		Model:   "test-model",
		Config: &GenerateContentConfig{
			Tools: []Tool{
				{
					FunctionDeclarations: []FunctionDeclaration{
						{
							Name:        "get_weather",
							Description: "Get weather",
							Parameters:  map[string]interface{}{},
						},
					},
				},
			},
		},
		CompatMode: CompatibilityMode{
			DisableStreamOptions: true,
			UsePromptBasedTools:  true,
			PromptToolsConfig:    DefaultPromptToolsConfig(),
		},
	})
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	// Send streaming message
	eventChan, err := client.SendMessageStream(context.Background(), &SendMessageParams{
		Message: []Part{{Text: "What's the weather in NYC?"}},
	})
	if err != nil {
		t.Fatalf("SendMessageStream failed: %v", err)
	}

	// Collect events
	var foundToolCall bool
	for event := range eventChan {
		if event.Type == StreamEventError {
			t.Fatalf("Stream error: %v", event.Error)
		}
		if event.Type == StreamEventChunk && event.Chunk != nil {
			for _, candidate := range event.Chunk.Candidates {
				for _, part := range candidate.Content.Parts {
					if part.FunctionCall != nil {
						foundToolCall = true
						if part.FunctionCall.Name != "get_weather" {
							t.Errorf("Expected tool name 'get_weather', got '%s'", part.FunctionCall.Name)
						}
					}
				}
			}
		}
	}

	if !foundToolCall {
		t.Error("Expected to find a parsed tool call in stream")
	}
}

func TestPromptBasedToolsNoToolCallInResponse(t *testing.T) {
	// Test case where model responds without using tools
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		response := map[string]interface{}{
			"id":      "chatcmpl-test",
			"object":  "chat.completion",
			"created": 1234567890,
			"model":   "test-model",
			"choices": []map[string]interface{}{
				{
					"index": 0,
					"message": map[string]interface{}{
						"role":    "assistant",
						"content": "I don't need to use any tools to answer that. The answer is 42.",
					},
					"finish_reason": "stop",
				},
			},
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()

	client, err := NewOpenAIClient(&OpenAIConfig{
		APIKey:  "test-key",
		BaseURL: server.URL,
		Model:   "test-model",
		Config: &GenerateContentConfig{
			Tools: []Tool{
				{
					FunctionDeclarations: []FunctionDeclaration{
						{
							Name:        "calculator",
							Description: "Do math",
							Parameters:  map[string]interface{}{},
						},
					},
				},
			},
		},
		CompatMode: CompatibilityMode{
			UsePromptBasedTools: true,
		},
	})
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	resp, err := client.SendMessage(context.Background(), &SendMessageParams{
		Message: []Part{{Text: "What is the meaning of life?"}},
	})
	if err != nil {
		t.Fatalf("SendMessage failed: %v", err)
	}

	// Verify response is just text, no tool calls
	if len(resp.Candidates) == 0 {
		t.Fatal("Expected at least one candidate")
	}

	candidate := resp.Candidates[0]
	for _, part := range candidate.Content.Parts {
		if part.FunctionCall != nil {
			t.Error("Did not expect tool call in response")
		}
		if part.Text != "" && !strings.Contains(part.Text, "42") {
			t.Errorf("Expected text to contain '42', got '%s'", part.Text)
		}
	}
}
