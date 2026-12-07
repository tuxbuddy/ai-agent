package llm

import (
	"context"
	"sync"
)

// Message represents a message in the agent conversation
type Message struct {
	Role        string        // "user", "assistant", "tool", "system"
	Content     string        // Message content
	ToolCalls   []interface{} // Tool calls (for assistant messages)
	ToolCallID  string        // Tool call ID (for tool response messages)
	ToolResults []interface{} // Tool results (for user messages with tool results)
}


// Client is the unified interface for all LLM providers
type Client interface {
	// SendMessage sends a message and returns the response
	SendMessage(ctx context.Context, params *SendMessageParams) (*GenerateContentResponse, error)

	// SendMessageStream sends a message and streams the response
	SendMessageStream(ctx context.Context, params *SendMessageParams) (<-chan StreamEvent, error)

	// GetHistory returns the conversation history
	GetHistory(curated bool) []Content

	// AddHistory adds a content to history
	AddHistory(content Content)

	// SetHistory replaces the entire history
	SetHistory(history []Content)

	// ClearHistory clears the conversation history
	ClearHistory()

	// SetTools sets the available tools/functions
	SetTools(tools []Tool)

	// GetLastPromptTokenCount returns the token count of the last prompt
	GetLastPromptTokenCount() int

	// GetMetrics returns client metrics
	GetMetrics() *ClientMetrics

	// Close cleans up resources
	Close() error
}

// BaseClient provides common functionality for all LLM clients
type BaseClient struct {
	config              *GenerateContentConfig
	history             []Content
	lastPromptTokenCount int
	metrics             *ClientMetrics
	mu                  sync.RWMutex
}

// NewBaseClient creates a new base client
func NewBaseClient(config *GenerateContentConfig) *BaseClient {
	if config == nil {
		config = &GenerateContentConfig{
			Temperature: 0.7,
			TopP:        0.95,
			MaxTokens:   4096,
		}
	}

	return &BaseClient{
		config:  config,
		history: make([]Content, 0),
		metrics: &ClientMetrics{},
	}
}

// GetHistory returns the conversation history
func (c *BaseClient) GetHistory(curated bool) []Content {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if curated {
		return c.extractCuratedHistory(c.history)
	}

	// Deep copy to prevent external modifications
	historyCopy := make([]Content, len(c.history))
	copy(historyCopy, c.history)
	return historyCopy
}

// AddHistory adds a content to history
func (c *BaseClient) AddHistory(content Content) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.history = append(c.history, content)
}

// SetHistory replaces the entire history
// It also sanitizes the history to remove incomplete tool calls that could cause API errors
func (c *BaseClient) SetHistory(history []Content) {
	c.mu.Lock()
	defer c.mu.Unlock()
	sanitized := c.sanitizeHistory(history)
	c.history = make([]Content, len(sanitized))
	copy(c.history, sanitized)
}

// sanitizeHistory removes incomplete tool call sequences from history.
// This handles the case where a tool call was interrupted (e.g., by Ctrl+C)
// before its response was recorded, which would cause API errors like:
// "An assistant message with 'tool_calls' must be followed by tool messages responding to each 'tool_call_id'"
func (c *BaseClient) sanitizeHistory(history []Content) []Content {
	if len(history) == 0 {
		return history
	}

	// Collect all tool call IDs from model messages
	pendingToolCalls := make(map[string]bool)
	// Track which tool calls have responses
	respondedToolCalls := make(map[string]bool)

	// First pass: collect all tool call IDs and their responses
	for _, content := range history {
		for _, part := range content.Parts {
			if part.FunctionCall != nil && part.FunctionCall.ID != "" {
				pendingToolCalls[part.FunctionCall.ID] = true
			}
			if part.FunctionResponse != nil && part.FunctionResponse.ID != "" {
				respondedToolCalls[part.FunctionResponse.ID] = true
			}
		}
	}

	// Find tool calls without responses
	incompleteCalls := make(map[string]bool)
	for id := range pendingToolCalls {
		if !respondedToolCalls[id] {
			incompleteCalls[id] = true
		}
	}

	// If no incomplete calls, return original history
	if len(incompleteCalls) == 0 {
		return history
	}

	// Second pass: filter out messages with incomplete tool calls
	// and any orphaned tool responses
	sanitized := make([]Content, 0, len(history))
	for _, content := range history {
		hasIncompleteCalls := false
		
		// Check if this message contains incomplete tool calls
		for _, part := range content.Parts {
			if part.FunctionCall != nil && part.FunctionCall.ID != "" {
				if incompleteCalls[part.FunctionCall.ID] {
					hasIncompleteCalls = true
					break
				}
			}
		}

		// Skip messages with incomplete tool calls
		if hasIncompleteCalls {
			continue
		}

		sanitized = append(sanitized, content)
	}

	return sanitized
}

// ClearHistory clears the conversation history
func (c *BaseClient) ClearHistory() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.history = make([]Content, 0)
}

// SetTools sets the available tools
func (c *BaseClient) SetTools(tools []Tool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.config.Tools = tools
}

// GetLastPromptTokenCount returns the token count of the last prompt
func (c *BaseClient) GetLastPromptTokenCount() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.lastPromptTokenCount
}

// GetMetrics returns client metrics
func (c *BaseClient) GetMetrics() *ClientMetrics {
	c.mu.RLock()
	defer c.mu.RUnlock()

	// Return a deep copy to prevent external modifications and to avoid
	// sharing mutable state with the internal metrics struct.
	//
	// *c.metrics copies the ClientMetrics struct by value, which in turn
	// copies the Retries field (RetryMetrics) by value. RetryMetrics is
	// a struct of value types (ints, time.Time) plus an `error` interface
	// (LastError). Value-type fields are independent after the copy; the
	// error interface is immutable by convention, so sharing the
	// underlying error value is safe.
	//
	// The previous code had a redundant `metricsCopy.Retries = c.metrics.Retries`
	// assignment that was a no-op (the dereference above already copied
	// the struct) and misleadingly suggested Retries was a slice needing
	// an explicit copy. It has been removed for clarity; if Retries is
	// ever changed to a slice/map/pointer type, a real deep copy must be
	// added here.
	metricsCopy := *c.metrics
	return &metricsCopy
}

// updateMetrics updates client metrics
func (c *BaseClient) updateMetrics(success bool, tokensUsed int) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.metrics.TotalRequests++
	if success {
		c.metrics.SuccessfulRequests++
	} else {
		c.metrics.FailedRequests++
	}
	c.metrics.TotalTokensUsed += tokensUsed
}

// extractCuratedHistory filters out invalid turns from history
// This ensures subsequent requests are accepted by the model
func (c *BaseClient) extractCuratedHistory(history []Content) []Content {
	if len(history) == 0 {
		return []Content{}
	}

	curated := make([]Content, 0, len(history))
	i := 0
	length := len(history)

	for i < length {
		if history[i].Role == "user" {
			curated = append(curated, history[i])
			i++
		} else {
			// Collect consecutive model outputs
			modelOutputs := []Content{}
			isValid := true

			for i < length && history[i].Role == "model" {
				modelOutputs = append(modelOutputs, history[i])
				if isValid && !c.isValidContent(&history[i]) {
					isValid = false
				}
				i++
			}

			// Only include valid model outputs
			if isValid {
				curated = append(curated, modelOutputs...)
			}
		}
	}

	// Also sanitize the curated history to remove incomplete tool calls
	// This handles cases where a tool call was requested but not responded to
	// (e.g., max_steps reached, cancellation, or other interruptions)
	return c.sanitizeHistory(curated)
}

// isValidContent checks if a content is valid
func (c *BaseClient) isValidContent(content *Content) bool {
	if content == nil || len(content.Parts) == 0 {
		return false
	}

	for _, part := range content.Parts {
		// Empty parts are invalid
		if c.isEmptyPart(&part) {
			return false
		}
		// Empty non-thought text is invalid
		if !c.isThoughtPart(&part) && part.Text == "" && part.FunctionCall == nil && part.FunctionResponse == nil {
			return false
		}
	}

	return true
}

// isEmptyPart checks if a part is completely empty
func (c *BaseClient) isEmptyPart(part *Part) bool {
	return part.Text == "" &&
		part.FunctionCall == nil &&
		part.FunctionResponse == nil &&
		part.InlineData == nil &&
		part.Thought == ""
}

// isThoughtPart checks if a part is a thought
func (c *BaseClient) isThoughtPart(part *Part) bool {
	return part.Thought != "" || part.ThoughtSignature != ""
}

// Close implements the Client interface
func (c *BaseClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	
	c.history = nil
	c.config = nil
	c.metrics = nil
	return nil
}
