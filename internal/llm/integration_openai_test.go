package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/config"
)

// loadTestConfig loads config from /etc/ai_agent/config.json
func loadTestConfig() (*config.AgentConfig, error) {
	configPath := "/etc/ai_agent/config.json"
	return config.LoadConfig(configPath)
}

// TestOpenAIIntegrationFullFlow tests the complete AI flow including tool calls
// This simulates what happens when a user sends a request in the UI
func TestOpenAIIntegrationFullFlow(t *testing.T) {
	cfg, err := loadTestConfig()
	if err != nil {
		t.Skipf("Skipping integration test: failed to load config: %v", err)
	}

	llmConfig, err := cfg.GetActiveConfig()
	if err != nil {
		t.Skipf("Skipping integration test: no active provider configured: %v", err)
	}

	if llmConfig.APIKey == "" && !llmConfig.SkipAPIKeyValidation {
		t.Skip("Skipping integration test: no API key configured")
	}

	t.Logf("Using provider: %s, model: %s, base_url: %s",
		llmConfig.Provider, llmConfig.Model, llmConfig.BaseURL)

	// Create OpenAI client
	client, err := NewOpenAIClient(&OpenAIConfig{
		APIKey:  llmConfig.APIKey,
		BaseURL: llmConfig.BaseURL,
		Model:   llmConfig.Model,
		Config: &GenerateContentConfig{
			Temperature:       llmConfig.Temperature,
			MaxTokens:         llmConfig.MaxTokens,
			SystemInstruction: "You are a helpful assistant. When asked about weather, you MUST use the get_weather tool.",
			Tools: []Tool{
				{
					FunctionDeclarations: []FunctionDeclaration{
						{
							Name:        "get_weather",
							Description: "Get the current weather for a specified location",
							Parameters: map[string]interface{}{
								"type": "object",
								"properties": map[string]interface{}{
									"location": map[string]interface{}{
										"type":        "string",
										"description": "The city name, e.g., 'Beijing', 'Shanghai'",
									},
								},
								"required": []string{"location"},
							},
						},
						{
							Name:        "execute_command",
							Description: "Execute a shell command and return the output",
							Parameters: map[string]interface{}{
								"type": "object",
								"properties": map[string]interface{}{
									"command": map[string]interface{}{
										"type":        "string",
										"description": "The shell command to execute",
									},
								},
								"required": []string{"command"},
							},
						},
					},
				},
			},
		},
		CompatMode: CompatibilityMode{
			DisableStreamOptions:   true,
			EnableReasoningContent: llmConfig.EnableReasoningContent,
		},
	})
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// ========== Step 1: Send initial user message ==========
	t.Log("========== Step 1: Sending initial user message ==========")
	userMessage := "Get the git version on this machine?"
	t.Logf("User: %s", userMessage)

	response, err := client.SendMessage(ctx, &SendMessageParams{
		Message: []Part{{Text: userMessage}},
	})
	if err != nil {
		t.Fatalf("SendMessage failed: %v", err)
	}

	// Log the response
	logResponse(t, "Step 1 Response", response)

	// Check if we got tool calls
	var toolCalls []*FunctionCall
	var responseText string
	if len(response.Candidates) > 0 {
		for _, part := range response.Candidates[0].Content.Parts {
			if part.FunctionCall != nil {
				toolCalls = append(toolCalls, part.FunctionCall)
			}
			if part.Text != "" {
				responseText = part.Text
			}
		}
	}

	// ========== Step 2: Execute tool and send result back ==========
	if len(toolCalls) > 0 {
		t.Log("========== Step 2: Processing tool calls ==========")
		for i, tc := range toolCalls {
			t.Logf("Tool Call %d: name=%s, id=%s, args=%v", i+1, tc.Name, tc.ID, tc.Args)
		}

		// Simulate tool execution results
		toolResults := make([]Part, 0, len(toolCalls))
		for _, tc := range toolCalls {
			var result string
			switch tc.Name {
			case "get_weather":
				location := ""
				if loc, ok := tc.Args["location"].(string); ok {
					location = loc
				}
				result = fmt.Sprintf(`{"location": "%s", "temperature": 25, "condition": "sunny", "humidity": 60}`, location)
			case "execute_command":
				result = `{"output": "command executed successfully", "exit_code": 0}`
			default:
				result = fmt.Sprintf(`{"error": "unknown tool: %s"}`, tc.Name)
			}

			t.Logf("Tool Result for %s: %s", tc.Name, result)

			toolResults = append(toolResults, Part{
				FunctionResponse: &FunctionResponse{
					Name: tc.Name,
					Response: map[string]interface{}{
						"result": result,
					},
					ID: tc.ID,
				},
			})
		}

		// Send tool results back to LLM
		t.Log("========== Step 3: Sending tool results back to LLM ==========")
		response2, err := client.SendMessage(ctx, &SendMessageParams{
			Message: toolResults,
		})
		if err != nil {
			t.Fatalf("SendMessage (tool results) failed: %v", err)
		}

		logResponse(t, "Step 3 Response (after tool results)", response2)

		// Check for additional tool calls (multi-turn tool calling)
		if len(response2.Candidates) > 0 {
			for _, part := range response2.Candidates[0].Content.Parts {
				if part.Text != "" {
					t.Logf("Final Assistant Response: %s", part.Text)
				}
			}
		}
	} else {
		t.Logf("No tool calls in response. Text response: %s", responseText)
	}

	// ========== Log conversation history ==========
	t.Log("========== Conversation History ==========")
	history := client.GetHistory(false)
	for i, content := range history {
		t.Logf("History[%d] Role=%s:", i, content.Role)
		for j, part := range content.Parts {
			if part.Text != "" {
				t.Logf("  Part[%d] Text: %s", j, truncate(part.Text, 100))
			}
			if part.FunctionCall != nil {
				t.Logf("  Part[%d] FunctionCall: %s(%v)", j, part.FunctionCall.Name, part.FunctionCall.Args)
			}
			if part.FunctionResponse != nil {
				t.Logf("  Part[%d] FunctionResponse: %s -> %v", j, part.FunctionResponse.Name, part.FunctionResponse.Response)
			}
		}
	}
}

// TestOpenAIIntegrationStreamWithTools tests streaming with tool calls
func TestOpenAIIntegrationStreamWithTools(t *testing.T) {
	cfg, err := loadTestConfig()
	if err != nil {
		t.Skipf("Skipping integration test: failed to load config: %v", err)
	}

	llmConfig, err := cfg.GetActiveConfig()
	if err != nil {
		t.Skipf("Skipping integration test: no active provider configured: %v", err)
	}

	if llmConfig.APIKey == "" && !llmConfig.SkipAPIKeyValidation {
		t.Skip("Skipping integration test: no API key configured")
	}

	t.Logf("Using provider: %s, model: %s", llmConfig.Provider, llmConfig.Model)

	// Create client
	client, err := NewOpenAIClient(&OpenAIConfig{
		APIKey:  llmConfig.APIKey,
		BaseURL: llmConfig.BaseURL,
		Model:   llmConfig.Model,
		Config: &GenerateContentConfig{
			Temperature:       llmConfig.Temperature,
			MaxTokens:         llmConfig.MaxTokens,
			SystemInstruction: "You are a helpful assistant. Use the provided tools when appropriate.",
			Tools: []Tool{
				{
					FunctionDeclarations: []FunctionDeclaration{
						{
							Name:        "get_current_time",
							Description: "Get the current time in a specified timezone",
							Parameters: map[string]interface{}{
								"type": "object",
								"properties": map[string]interface{}{
									"timezone": map[string]interface{}{
										"type":        "string",
										"description": "The timezone, e.g., 'Asia/Shanghai', 'UTC'",
									},
								},
								"required": []string{"timezone"},
							},
						},
					},
				},
			},
		},
		CompatMode: CompatibilityMode{
			DisableStreamOptions:   true,
			EnableReasoningContent: llmConfig.EnableReasoningContent,
		},
	})
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// ========== Step 1: Stream initial message ==========
	t.Log("========== Step 1: Streaming initial message ==========")
	userMessage := "What time is it in Shanghai?"
	t.Logf("User: %s", userMessage)

	eventChan, err := client.SendMessageStream(ctx, &SendMessageParams{
		Message: []Part{{Text: userMessage}},
	})
	if err != nil {
		t.Fatalf("SendMessageStream failed: %v", err)
	}

	var textBuilder strings.Builder
	var streamToolCalls []*FunctionCall
	seenToolCallIDs := make(map[string]bool)

	t.Log("Streaming response:")
	for event := range eventChan {
		switch event.Type {
		case StreamEventChunk:
			if event.Chunk != nil && len(event.Chunk.Candidates) > 0 {
				for _, part := range event.Chunk.Candidates[0].Content.Parts {
					if part.Text != "" {
						textBuilder.WriteString(part.Text)
						fmt.Print(part.Text) // Print streaming text
					}
					if part.Thought != "" {
						t.Logf("[Thinking] %s", truncate(part.Thought, 200))
					}
					if part.FunctionCall != nil {
						toolID := part.FunctionCall.ID
						if toolID == "" {
							toolID = part.FunctionCall.Name
						}
						if !seenToolCallIDs[toolID] {
							seenToolCallIDs[toolID] = true
							streamToolCalls = append(streamToolCalls, part.FunctionCall)
							t.Logf("\n[Tool Call] %s(%v)", part.FunctionCall.Name, part.FunctionCall.Args)
						}
					}
				}
			}
		case StreamEventError:
			t.Fatalf("Stream error: %v", event.Error)
		case StreamEventDone:
			t.Log("\n[Stream Done]")
		case StreamEventRetry:
			t.Log("[Stream Retry]")
		}
	}

	fmt.Println() // newline after streaming

	// ========== Step 2: Handle tool calls if any ==========
	if len(streamToolCalls) > 0 {
		t.Log("========== Step 2: Processing tool calls from stream ==========")

		toolResults := make([]Part, 0, len(streamToolCalls))
		for _, tc := range streamToolCalls {
			t.Logf("Tool Call: name=%s, id=%s, args=%v", tc.Name, tc.ID, tc.Args)

			var result string
			switch tc.Name {
			case "get_current_time":
				tz := "UTC"
				if timezone, ok := tc.Args["timezone"].(string); ok {
					tz = timezone
				}
				result = fmt.Sprintf(`{"timezone": "%s", "time": "2024-01-15 14:30:00"}`, tz)
			default:
				result = fmt.Sprintf(`{"error": "unknown tool: %s"}`, tc.Name)
			}

			t.Logf("Tool Result: %s", result)

			toolResults = append(toolResults, Part{
				FunctionResponse: &FunctionResponse{
					Name: tc.Name,
					Response: map[string]interface{}{
						"result": result,
					},
					ID: tc.ID,
				},
			})
		}

		// Stream tool results back
		t.Log("========== Step 3: Streaming tool results back ==========")
		eventChan2, err := client.SendMessageStream(ctx, &SendMessageParams{
			Message: toolResults,
		})
		if err != nil {
			t.Fatalf("SendMessageStream (tool results) failed: %v", err)
		}

		t.Log("Final response:")
		for event := range eventChan2 {
			switch event.Type {
			case StreamEventChunk:
				if event.Chunk != nil && len(event.Chunk.Candidates) > 0 {
					for _, part := range event.Chunk.Candidates[0].Content.Parts {
						if part.Text != "" {
							fmt.Print(part.Text)
						}
					}
				}
			case StreamEventError:
				t.Fatalf("Stream error: %v", event.Error)
			case StreamEventDone:
				t.Log("\n[Stream Done]")
			}
		}
		fmt.Println()
	} else {
		t.Logf("No tool calls. Text response: %s", textBuilder.String())
	}
}

// TestOpenAIIntegrationMultiToolCalls tests multiple tool calls in one response
func TestOpenAIIntegrationMultiToolCalls(t *testing.T) {
	cfg, err := loadTestConfig()
	if err != nil {
		t.Skipf("Skipping integration test: failed to load config: %v", err)
	}

	llmConfig, err := cfg.GetActiveConfig()
	if err != nil {
		t.Skipf("Skipping integration test: no active provider configured: %v", err)
	}

	if llmConfig.APIKey == "" && !llmConfig.SkipAPIKeyValidation {
		t.Skip("Skipping integration test: no API key configured")
	}

	t.Logf("Using provider: %s, model: %s", llmConfig.Provider, llmConfig.Model)

	client, err := NewOpenAIClient(&OpenAIConfig{
		APIKey:  llmConfig.APIKey,
		BaseURL: llmConfig.BaseURL,
		Model:   llmConfig.Model,
		Config: &GenerateContentConfig{
			Temperature:       llmConfig.Temperature,
			MaxTokens:         llmConfig.MaxTokens,
			SystemInstruction: "You are a helpful assistant. When asked to compare weather in multiple cities, call get_weather for EACH city in parallel.",
			Tools: []Tool{
				{
					FunctionDeclarations: []FunctionDeclaration{
						{
							Name:        "get_weather",
							Description: "Get the current weather for a specified location",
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
			DisableStreamOptions:   true,
			EnableReasoningContent: llmConfig.EnableReasoningContent,
		},
	})
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// Ask for weather in multiple cities to trigger parallel tool calls
	userMessage := "Compare the weather in Beijing, Shanghai, and Guangzhou"
	t.Logf("User: %s", userMessage)

	response, err := client.SendMessage(ctx, &SendMessageParams{
		Message: []Part{{Text: userMessage}},
	})
	if err != nil {
		t.Fatalf("SendMessage failed: %v", err)
	}

	logResponse(t, "Response", response)

	// Collect tool calls
	var toolCalls []*FunctionCall
	if len(response.Candidates) > 0 {
		for _, part := range response.Candidates[0].Content.Parts {
			if part.FunctionCall != nil {
				toolCalls = append(toolCalls, part.FunctionCall)
			}
		}
	}

	t.Logf("Got %d tool calls", len(toolCalls))

	if len(toolCalls) > 0 {
		// Send all tool results back
		toolResults := make([]Part, 0, len(toolCalls))
		for _, tc := range toolCalls {
			location := ""
			if loc, ok := tc.Args["location"].(string); ok {
				location = loc
			}

			// Simulate different weather for each city
			var temp int
			switch {
			case strings.Contains(strings.ToLower(location), "beijing"):
				temp = 5
			case strings.Contains(strings.ToLower(location), "shanghai"):
				temp = 12
			case strings.Contains(strings.ToLower(location), "guangzhou"):
				temp = 22
			default:
				temp = 15
			}

			result := fmt.Sprintf(`{"location": "%s", "temperature": %d, "condition": "cloudy"}`, location, temp)
			t.Logf("Tool Result for %s: %s", tc.Name, result)

			toolResults = append(toolResults, Part{
				FunctionResponse: &FunctionResponse{
					Name: tc.Name,
					Response: map[string]interface{}{
						"result": result,
					},
					ID: tc.ID,
				},
			})
		}

		response2, err := client.SendMessage(ctx, &SendMessageParams{
			Message: toolResults,
		})
		if err != nil {
			t.Fatalf("SendMessage (tool results) failed: %v", err)
		}

		logResponse(t, "Final Response", response2)
	}
}

// Helper functions

func logResponse(t *testing.T, label string, response *GenerateContentResponse) {
	t.Logf("===== %s =====", label)
	if response.UsageMetadata != nil {
		t.Logf("Usage: prompt=%d, completion=%d, total=%d",
			response.UsageMetadata.PromptTokenCount,
			response.UsageMetadata.CandidatesTokenCount,
			response.UsageMetadata.TotalTokenCount)
	}

	if len(response.Candidates) > 0 {
		candidate := response.Candidates[0]
		t.Logf("FinishReason: %s", candidate.FinishReason)
		for i, part := range candidate.Content.Parts {
			if part.Text != "" {
				t.Logf("Part[%d] Text: %s", i, truncate(part.Text, 500))
			}
			if part.Thought != "" {
				t.Logf("Part[%d] Thought: %s", i, truncate(part.Thought, 200))
			}
			if part.FunctionCall != nil {
				argsJSON, _ := json.Marshal(part.FunctionCall.Args)
				t.Logf("Part[%d] FunctionCall: name=%s, id=%s, args=%s",
					i, part.FunctionCall.Name, part.FunctionCall.ID, string(argsJSON))
			}
			if part.FunctionResponse != nil {
				t.Logf("Part[%d] FunctionResponse: name=%s, id=%s",
					i, part.FunctionResponse.Name, part.FunctionResponse.ID)
			}
		}
	}
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// TestHunyuanDebugToolCall is a debug test for hunyuan model tool calling issues
// Run with: go test -v -run TestHunyuanDebugToolCall ./internal/llm/ -timeout 120s
func TestHunyuanDebugToolCall(t *testing.T) {
	cfg, err := loadTestConfig()
	if err != nil {
		t.Skipf("Skipping: failed to load config: %v", err)
	}

	llmConfig, err := cfg.GetActiveConfig()
	if err != nil {
		t.Skipf("Skipping: no active provider configured: %v", err)
	}

	t.Logf("=== Config Info ===")
	t.Logf("Provider: %s", llmConfig.Provider)
	t.Logf("Model: %s", llmConfig.Model)
	t.Logf("BaseURL: %s", llmConfig.BaseURL)
	t.Logf("SupportToolCall: %v", llmConfig.SupportToolCall)

	// Define a simple tool for testing
	tools := []Tool{
		{
			FunctionDeclarations: []FunctionDeclaration{
				{
					Name:        "execute_command",
					Description: "Execute a shell command and return the output",
					Parameters: map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"command": map[string]interface{}{
								"type":        "string",
								"description": "The shell command to execute",
							},
						},
						"required": []string{"command"},
					},
				},
			},
		},
	}

	// Log the tools being sent
	toolsJSON, _ := json.MarshalIndent(tools, "", "  ")
	t.Logf("=== Tools Definition ===\n%s", string(toolsJSON))

	client, err := NewOpenAIClient(&OpenAIConfig{
		APIKey:  llmConfig.APIKey,
		BaseURL: llmConfig.BaseURL,
		Model:   llmConfig.Model,
		Config: &GenerateContentConfig{
			Temperature:       llmConfig.Temperature,
			MaxTokens:         llmConfig.MaxTokens,
			SystemInstruction: "You are a helpful assistant. When asked to run a command, you MUST use the execute_command tool.",
			Tools:             tools,
		},
		CompatMode: CompatibilityMode{
			DisableStreamOptions:   true,
			EnableReasoningContent: llmConfig.EnableReasoningContent,
		},
	})
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// Test 1: Non-streaming request
	t.Log("\n=== Test 1: Non-streaming request ===")
	userMessage := "Please run the command 'ls -la' to list files"
	t.Logf("User message: %s", userMessage)

	response, err := client.SendMessage(ctx, &SendMessageParams{
		Message: []Part{{Text: userMessage}},
	})
	if err != nil {
		t.Fatalf("SendMessage failed: %v", err)
	}

	t.Log("=== Response Analysis ===")
	if response.UsageMetadata != nil {
		t.Logf("Tokens: prompt=%d, completion=%d, total=%d",
			response.UsageMetadata.PromptTokenCount,
			response.UsageMetadata.CandidatesTokenCount,
			response.UsageMetadata.TotalTokenCount)
	}

	if len(response.Candidates) == 0 {
		t.Fatal("No candidates in response")
	}

	candidate := response.Candidates[0]
	t.Logf("FinishReason: %s", candidate.FinishReason)
	t.Logf("Number of parts: %d", len(candidate.Content.Parts))

	var foundToolCall bool
	var nonStreamToolCallID string
	for i, part := range candidate.Content.Parts {
		t.Logf("Part[%d]:", i)
		if part.Text != "" {
			t.Logf("  Text: %s", truncate(part.Text, 200))
		}
		if part.Thought != "" {
			t.Logf("  Thought: %s", truncate(part.Thought, 200))
		}
		if part.FunctionCall != nil {
			foundToolCall = true
			nonStreamToolCallID = part.FunctionCall.ID
			t.Logf("  FunctionCall:")
			t.Logf("    Name: '%s'", part.FunctionCall.Name)
			t.Logf("    ID: '%s'", part.FunctionCall.ID)
			argsJSON, _ := json.Marshal(part.FunctionCall.Args)
			t.Logf("    Args: %s", string(argsJSON))

			// Check if name is empty
			if part.FunctionCall.Name == "" {
				t.Error("  ERROR: FunctionCall.Name is EMPTY!")
			}
			// Check if ID is empty
			if part.FunctionCall.ID == "" {
				t.Error("  ERROR: FunctionCall.ID is EMPTY!")
			}
		}
	}

	if !foundToolCall {
		t.Log("WARNING: No tool call found in response")
	}

	// Test 2: Streaming request
	t.Log("\n=== Test 2: Streaming request ===")
	client.ClearHistory()

	eventChan, err := client.SendMessageStream(ctx, &SendMessageParams{
		Message: []Part{{Text: userMessage}},
	})
	if err != nil {
		t.Fatalf("SendMessageStream failed: %v", err)
	}

	var streamToolCalls []*FunctionCall
	seenIDs := make(map[string]bool)

	t.Log("Processing stream events...")
	for event := range eventChan {
		switch event.Type {
		case StreamEventChunk:
			if event.Chunk != nil && len(event.Chunk.Candidates) > 0 {
				for _, part := range event.Chunk.Candidates[0].Content.Parts {
					if part.Text != "" {
						t.Logf("  [Text chunk]: %s", truncate(part.Text, 100))
					}
					if part.Thought != "" {
						t.Logf("  [Thought chunk]: %s", truncate(part.Thought, 100))
					}
					if part.FunctionCall != nil {
						toolID := part.FunctionCall.ID
						if toolID == "" {
							toolID = part.FunctionCall.Name
						}
						if !seenIDs[toolID] {
							seenIDs[toolID] = true
							streamToolCalls = append(streamToolCalls, part.FunctionCall)
							t.Logf("  [Tool Call]: name='%s', id='%s', args=%v",
								part.FunctionCall.Name, part.FunctionCall.ID, part.FunctionCall.Args)

							if part.FunctionCall.Name == "" {
								t.Error("  ERROR: Stream FunctionCall.Name is EMPTY!")
							}
							if part.FunctionCall.ID == "" {
								t.Error("  WARNING: Stream FunctionCall.ID is EMPTY! This may cause issues when sending tool results.")
							}
						}
					}
				}
			}
		case StreamEventError:
			t.Fatalf("Stream error: %v", event.Error)
		case StreamEventDone:
			t.Log("  [Stream Done]")
		}
	}

	t.Logf("Total stream tool calls: %d", len(streamToolCalls))
	for i, tc := range streamToolCalls {
		t.Logf("  StreamToolCall[%d]: name='%s', id='%s'", i, tc.Name, tc.ID)
	}

	// Summary
	t.Log("\n=== Summary ===")
	t.Logf("Non-streaming found tool call: %v", foundToolCall)
	t.Logf("Non-streaming tool call ID: '%s'", nonStreamToolCallID)
	t.Logf("Streaming found tool calls: %d", len(streamToolCalls))
	if len(streamToolCalls) > 0 {
		t.Logf("Streaming tool call ID: '%s'", streamToolCalls[0].ID)
		if streamToolCalls[0].ID == "" && nonStreamToolCallID != "" {
			t.Log("\n*** ISSUE DETECTED ***")
			t.Log("Non-streaming has tool call ID but streaming does not!")
			t.Log("This is likely causing the 'tool not found' error when sending tool results back.")
		}
	}

	// Test 3: Full round-trip with tool result (using non-streaming to get proper ID)
	if foundToolCall && nonStreamToolCallID != "" {
		t.Log("\n=== Test 3: Full round-trip with tool result ===")

		// Get the tool call from non-streaming response
		var toolCall *FunctionCall
		for _, part := range candidate.Content.Parts {
			if part.FunctionCall != nil {
				toolCall = part.FunctionCall
				break
			}
		}

		if toolCall != nil {
			// Debug: Check history before sending tool result
			t.Log("=== History before sending tool result ===")
			history := client.GetHistory(false)
			for i, content := range history {
				t.Logf("History[%d] Role=%s, Parts=%d", i, content.Role, len(content.Parts))
				for j, part := range content.Parts {
					if part.Text != "" {
						t.Logf("  Part[%d] Text: %s", j, truncate(part.Text, 50))
					}
					if part.FunctionCall != nil {
						t.Logf("  Part[%d] FunctionCall: name='%s', id='%s'", j, part.FunctionCall.Name, part.FunctionCall.ID)
					}
					if part.FunctionResponse != nil {
						t.Logf("  Part[%d] FunctionResponse: name='%s', id='%s'", j, part.FunctionResponse.Name, part.FunctionResponse.ID)
					}
				}
			}

			// Simulate tool execution
			toolResult := Part{
				FunctionResponse: &FunctionResponse{
					Name: toolCall.Name,
					Response: map[string]interface{}{
						"result": "total 123\ndrwxr-xr-x 5 root root 4096 Dec 26 12:00 .\ndrwxr-xr-x 3 root root 4096 Dec 26 11:00 ..",
					},
					ID: toolCall.ID,
				},
			}

			t.Logf("Sending tool result: name=%s, id=%s", toolCall.Name, toolCall.ID)

			response2, err := client.SendMessage(ctx, &SendMessageParams{
				Message: []Part{toolResult},
			})
			if err != nil {
				t.Fatalf("SendMessage (tool result) failed: %v", err)
			}

			t.Log("Tool result response received successfully!")
			if len(response2.Candidates) > 0 {
				for _, part := range response2.Candidates[0].Content.Parts {
					if part.Text != "" {
						t.Logf("Final response: %s", truncate(part.Text, 300))
					}
				}
			}
		}
	}
}
