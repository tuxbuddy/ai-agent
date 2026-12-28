package llm

import (
	"context"
	"fmt"
	"strings"
)

// LLMExecutor defines the minimal interface for LLM execution.
// This is implemented by llm.ToolExecutor and used by ReActExecutor and SubAgent.
type LLMExecutor interface {
	// SendMessage sends a message to the LLM and returns the response.
	// Returns text response and any tool calls requested by the LLM.
	SendMessage(ctx context.Context, message string) (*LLMResponse, error)

	// SendMessageStream sends a message to the LLM with streaming support.
	// The callback is called for each chunk of text received.
	// Returns the complete response after streaming is done.
	SendMessageStream(ctx context.Context, message string, callback LLMStreamCallback) (*LLMResponse, error)

	// SendToolResults sends tool execution results back to the LLM.
	SendToolResults(ctx context.Context, results []ToolResult) (*LLMResponse, error)

	// SendToolResultsStream sends tool execution results back to the LLM with streaming support.
	SendToolResultsStream(ctx context.Context, results []ToolResult, callback LLMStreamCallback) (*LLMResponse, error)

	// ClearHistory clears the conversation history
	ClearHistory()

	// GetHistory returns the conversation history
	GetHistory(curated bool) []Content

	// GetClient returns the underlying LLM client (for availability check)
	GetClient() Client
}

// LLMStreamCallback is called for each chunk during LLM streaming.
// chunk contains the incremental text content.
type LLMStreamCallback func(chunk string) error

// LLMResponse represents the response from an LLM call.
type LLMResponse struct {
	Text      string     // Text content of the response
	ToolCalls []ToolCall // Tool calls requested by the LLM (if any)
}

// HasToolCalls returns true if the response contains tool calls.
func (r *LLMResponse) HasToolCalls() bool {
	return len(r.ToolCalls) > 0
}

// ToolRegistry is an interface for tool registration and execution.
// This allows the llm package to work with tools without importing the tools package.
type ToolRegistry interface {
	// Execute executes a tool call and returns the result
	Execute(ctx context.Context, call ToolCall) ToolExecutionResult
	// List returns all registered tools
	List() []ToolInfo
}

// ToolCall represents a request to call a tool
type ToolCall struct {
	ID         string
	Name       string
	Parameters map[string]interface{}
}

// ToolResult represents the result of a tool execution to send back to LLM.
type ToolResult struct {
	ToolCallID string
	Name       string
	Content    string
	Error      string
}

// ToolExecutionResult represents the result of a tool execution
type ToolExecutionResult struct {
	ToolCallID string
	Content    string
	Error      string
}

// ToolInfo provides basic tool information
type ToolInfo struct {
	Name        string
	Description string
	Parameters  map[string]interface{}
}

// ToolExecutorConfig holds configuration for ToolExecutor
type ToolExecutorConfig struct {
	// MaxObservationLength is the maximum length of observation content (default: 4000)
	MaxObservationLength int
}

// DefaultToolExecutorConfig returns default configuration
func DefaultToolExecutorConfig() *ToolExecutorConfig {
	return &ToolExecutorConfig{
		MaxObservationLength: 4000,
	}
}

// ToolExecutor wraps an LLM client for single-turn message handling.
// It sends messages to the LLM and returns responses with tool calls.
// The caller (e.g., ReActExecutor) is responsible for the tool execution loop.
type ToolExecutor struct {
	client       Client
	registry     ToolRegistry
	systemPrompt string
	config       *ToolExecutorConfig
}

// NewToolExecutor creates a new ToolExecutor
func NewToolExecutor(client Client, registry ToolRegistry, systemPrompt string, cfg *ToolExecutorConfig) *ToolExecutor {
	if cfg == nil {
		cfg = DefaultToolExecutorConfig()
	}
	if cfg.MaxObservationLength <= 0 {
		cfg.MaxObservationLength = 4000
	}

	// Set tools on the client
	if registry != nil {
		client.SetTools(convertRegistryToLLMTools(registry))
	}

	return &ToolExecutor{
		client:       client,
		registry:     registry,
		systemPrompt: systemPrompt,
		config:       cfg,
	}
}

// SetSystemPrompt updates the system prompt used for LLM requests.
// This is useful when skills or other dynamic content changes.
func (e *ToolExecutor) SetSystemPrompt(prompt string) {
	e.systemPrompt = prompt
}

// GetSystemPrompt returns the current system prompt.
func (e *ToolExecutor) GetSystemPrompt() string {
	return e.systemPrompt
}

// SendMessage sends a message to the LLM and returns the response.
// It does NOT automatically execute tool calls - that's the caller's responsibility.
func (e *ToolExecutor) SendMessage(ctx context.Context, message string) (*LLMResponse, error) {
	parts := []Part{{Text: message}}

	params := &SendMessageParams{
		Message: parts,
		Config: &GenerateContentConfig{
			SystemInstruction: e.systemPrompt,
			Tools:             convertRegistryToLLMTools(e.registry),
		},
	}

	return e.sendAndParse(ctx, params)
}

// SendToolResults sends tool execution results back to the LLM.
func (e *ToolExecutor) SendToolResults(ctx context.Context, results []ToolResult) (*LLMResponse, error) {
	parts := make([]Part, 0, len(results))
	for _, result := range results {
		responseData := map[string]interface{}{
			"result": result.Content,
		}
		if result.Error != "" {
			responseData["error"] = result.Error
		}

		parts = append(parts, Part{
			FunctionResponse: &FunctionResponse{
				Name:     result.Name,
				Response: responseData,
				ID:       result.ToolCallID,
			},
		})
	}

	params := &SendMessageParams{
		Message: parts,
		Config: &GenerateContentConfig{
			SystemInstruction: e.systemPrompt,
			Tools:             convertRegistryToLLMTools(e.registry),
		},
	}

	return e.sendAndParse(ctx, params)
}

// sendAndParse sends a message to the LLM and parses the response.
func (e *ToolExecutor) sendAndParse(ctx context.Context, params *SendMessageParams) (*LLMResponse, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Log the request
	userMessage := e.extractMessageText(params.Message)
	toolNames := e.extractToolNames(params.Config)
	log.Info("LLM request: message=%d chars, tools=%d", len(userMessage), len(toolNames))
	logTextPayload("Request message", userMessage)

	// Send message to LLM
	response, err := e.client.SendMessage(ctx, params)
	if err != nil {
		log.Error("LLM call error: %v", err)
		return nil, fmt.Errorf("LLM error: %w", err)
	}

	if len(response.Candidates) == 0 {
		err := fmt.Errorf("no candidates in response")
		log.Error("LLM response error: %v", err)
		return nil, err
	}

	candidate := response.Candidates[0]

	// Extract text and tool calls
	responseText := e.extractText(candidate.Content)
	rawToolCalls := e.extractToolCalls(candidate.Content)

	log.Info("LLM response: text=%d chars, tool_calls=%d", len(responseText), len(rawToolCalls))
	if responseText != "" {
		logTextPayload("Response text", responseText)
	}

	// Convert tool calls
	toolCalls := make([]ToolCall, 0, len(rawToolCalls))
	for _, tc := range rawToolCalls {
		log.Info("Tool call requested: %s(args %s)", tc.Name, jsonPayloadSummary(tc.Args))
		toolCalls = append(toolCalls, ToolCall{
			ID:         tc.ID,
			Name:       tc.Name,
			Parameters: tc.Args,
		})
	}

	return &LLMResponse{
		Text:      responseText,
		ToolCalls: toolCalls,
	}, nil
}

// SendMessageStream sends a message to the LLM with streaming support.
func (e *ToolExecutor) SendMessageStream(ctx context.Context, message string, callback LLMStreamCallback) (*LLMResponse, error) {
	parts := []Part{{Text: message}}

	params := &SendMessageParams{
		Message: parts,
		Config: &GenerateContentConfig{
			SystemInstruction: e.systemPrompt,
			Tools:             convertRegistryToLLMTools(e.registry),
		},
	}

	return e.sendAndParseStream(ctx, params, callback)
}

// SendToolResultsStream sends tool execution results back to the LLM with streaming support.
func (e *ToolExecutor) SendToolResultsStream(ctx context.Context, results []ToolResult, callback LLMStreamCallback) (*LLMResponse, error) {
	parts := make([]Part, 0, len(results))
	for _, result := range results {
		responseData := map[string]interface{}{
			"result": result.Content,
		}
		if result.Error != "" {
			responseData["error"] = result.Error
		}

		parts = append(parts, Part{
			FunctionResponse: &FunctionResponse{
				Name:     result.Name,
				Response: responseData,
				ID:       result.ToolCallID,
			},
		})
	}

	params := &SendMessageParams{
		Message: parts,
		Config: &GenerateContentConfig{
			SystemInstruction: e.systemPrompt,
			Tools:             convertRegistryToLLMTools(e.registry),
		},
	}

	return e.sendAndParseStream(ctx, params, callback)
}

// sendAndParseStream sends a message to the LLM with streaming and parses the response.
func (e *ToolExecutor) sendAndParseStream(ctx context.Context, params *SendMessageParams, callback LLMStreamCallback) (*LLMResponse, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Log the request
	userMessage := e.extractMessageText(params.Message)
	toolNames := e.extractToolNames(params.Config)
	log.Info("LLM stream request: message=%d chars, tools=%d", len(userMessage), len(toolNames))
	logTextPayload("Request message", userMessage)

	// Send message to LLM with streaming
	eventChan, err := e.client.SendMessageStream(ctx, params)
	if err != nil {
		log.Error("LLM stream call error: %v", err)
		return nil, fmt.Errorf("LLM error: %w", err)
	}

	// Process streaming events
	var textBuilder strings.Builder
	// Accumulate all tool calls from all chunks (tool calls may come in separate chunks)
	var allToolCalls []*FunctionCall
	// Track tool call IDs to avoid duplicates
	seenToolCallIDs := make(map[string]bool)

	for event := range eventChan {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		switch event.Type {
		case StreamEventChunk:
			if event.Chunk != nil && len(event.Chunk.Candidates) > 0 {
				for _, part := range event.Chunk.Candidates[0].Content.Parts {
					if part.Text != "" {
						textBuilder.WriteString(part.Text)
						// Call the callback with the chunk (clean provider-specific artifacts)
						if callback != nil {
							// Clean the chunk to remove </answer> tags that may appear at the end
							cleanedChunk := CleanResponseText(part.Text)
							if cleanedChunk != "" {
								if err := callback(cleanedChunk); err != nil {
									return nil, fmt.Errorf("callback error: %w", err)
								}
							}
						}
					}
					// Accumulate tool calls from each chunk
					if part.FunctionCall != nil {
						// Use tool call ID to deduplicate (or name+args hash if ID is empty)
						toolID := part.FunctionCall.ID
						if toolID == "" {
							toolID = part.FunctionCall.Name
						}
						if !seenToolCallIDs[toolID] {
							seenToolCallIDs[toolID] = true
							allToolCalls = append(allToolCalls, part.FunctionCall)
							log.Debug("Accumulated tool call from stream: %s", part.FunctionCall.Name)
						}
					}
				}
			}

		case StreamEventError:
			log.Error("LLM stream error: %v", event.Error)
			return nil, fmt.Errorf("LLM stream error: %w", event.Error)

		case StreamEventDone:
			// Stream completed
		}
	}

	// Build the final response
	responseText := CleanResponseText(textBuilder.String())

	// Convert accumulated tool calls to ToolCall format
	var toolCalls []ToolCall
	for _, tc := range allToolCalls {
		log.Info("Tool call requested: %s(args %s)", tc.Name, jsonPayloadSummary(tc.Args))
		toolCalls = append(toolCalls, ToolCall{
			ID:         tc.ID,
			Name:       tc.Name,
			Parameters: tc.Args,
		})
	}

	log.Info("LLM stream response: text=%d chars, tool_calls=%d", len(responseText), len(toolCalls))
	if responseText != "" {
		logTextPayload("Response text", responseText)
	}

	return &LLMResponse{
		Text:      responseText,
		ToolCalls: toolCalls,
	}, nil
}

// GetHistory returns the conversation history from the underlying client
func (e *ToolExecutor) GetHistory(curated bool) []Content {
	return e.client.GetHistory(curated)
}

// ClearHistory clears the conversation history
func (e *ToolExecutor) ClearHistory() {
	e.client.ClearHistory()
}

// GetClient returns the underlying LLM client
func (e *ToolExecutor) GetClient() Client {
	return e.client
}

// Helper functions

func (e *ToolExecutor) extractMessageText(parts []Part) string {
	var texts []string
	for _, part := range parts {
		if part.Text != "" {
			texts = append(texts, part.Text)
		}
		if part.FunctionResponse != nil {
			texts = append(texts, fmt.Sprintf("[ToolResult: %s -> %v]", part.FunctionResponse.Name, part.FunctionResponse.Response))
		}
	}
	return strings.Join(texts, " ")
}

func (e *ToolExecutor) extractToolNames(cfg *GenerateContentConfig) []string {
	if cfg == nil || len(cfg.Tools) == 0 {
		return nil
	}
	var names []string
	for _, tool := range cfg.Tools {
		for _, fd := range tool.FunctionDeclarations {
			names = append(names, fd.Name)
		}
	}
	return names
}

func (e *ToolExecutor) extractText(content Content) string {
	var textParts []string
	for _, part := range content.Parts {
		if part.Text != "" {
			textParts = append(textParts, part.Text)
		}
	}
	return strings.Join(textParts, "\n")
}

func (e *ToolExecutor) extractToolCalls(content Content) []*FunctionCall {
	var toolCalls []*FunctionCall
	for _, part := range content.Parts {
		if part.FunctionCall != nil {
			toolCalls = append(toolCalls, part.FunctionCall)
		}
	}
	return toolCalls
}

// convertRegistryToLLMTools converts a ToolRegistry to LLM Tool format
func convertRegistryToLLMTools(registry ToolRegistry) []Tool {
	if registry == nil {
		return nil
	}

	toolsList := registry.List()
	if len(toolsList) == 0 {
		return nil
	}

	functionDeclarations := make([]FunctionDeclaration, 0, len(toolsList))
	for _, tool := range toolsList {
		functionDeclarations = append(functionDeclarations, FunctionDeclaration(tool))
	}

	return []Tool{{FunctionDeclarations: functionDeclarations}}
}
