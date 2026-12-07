package tools

import (
	"context"
	"sync"
)

// Tool represents a tool that can be used by an agent
type Tool struct {
	Name          string                 `json:"name"`
	Description   string                 `json:"description"`
	Parameters    map[string]interface{} `json:"parameters"`
	Handler       ToolHandler            `json:"-"`
	StreamHandler StreamToolHandler      `json:"-"` // Optional: handler that supports streaming callbacks
}

// ToolHandler is a function that executes a tool
type ToolHandler func(ctx context.Context, params map[string]interface{}) (string, error)

// ToolStreamEvent represents a streaming event during tool execution
type ToolStreamEvent struct {
	Type       string                 `json:"type"`      // "thought", "action", "observation", "error", "complete"
	StepNumber int                    `json:"step"`      // Step number in the execution
	Content    string                 `json:"content"`   // Event content
	ToolCall   *ToolCall              `json:"tool_call"` // Tool call info (for action events)
	Metadata   map[string]interface{} `json:"metadata"`  // Additional metadata
	Error      error                  `json:"-"`         // Error (for error events)
}

// ToolStreamCallback is called for each event during tool execution
// Return an error to abort the execution
type ToolStreamCallback func(event ToolStreamEvent) error

// StreamToolHandler is a function that executes a tool with streaming support
type StreamToolHandler func(ctx context.Context, params map[string]interface{}, callback ToolStreamCallback) (string, error)

// ToolCall represents a request to call a tool
type ToolCall struct {
	ID         string                 `json:"id"`
	Name       string                 `json:"name"`
	Parameters map[string]interface{} `json:"parameters"`
}

// ToolResult represents the result of a tool call
type ToolResult struct {
	ToolCallID string `json:"tool_call_id"`
	Content    string `json:"content"`
	Error      string `json:"error,omitempty"`
}

// Registry manages available tools.
//
// Registry is safe for concurrent use. All map accesses are guarded by an
// RWMutex so that background goroutines (e.g. async MCP loaders) and the
// main ReAct executor can register / read tools concurrently without
// triggering Go's "concurrent map read and map write" fatal panic.
type Registry struct {
	mu    sync.RWMutex
	tools map[string]*Tool
}

// NewRegistry creates a new tool registry
func NewRegistry() *Registry {
	return &Registry{
		tools: make(map[string]*Tool),
	}
}

// Register registers a new tool
func (r *Registry) Register(tool *Tool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tools[tool.Name] = tool
}

// Unregister removes a tool by name
func (r *Registry) Unregister(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.tools[name]; ok {
		delete(r.tools, name)
		return true
	}
	return false
}

// Get retrieves a tool by name.
//
// The returned *Tool pointer is safe to use after the lock is released:
// once a tool has been registered the *Tool struct is never mutated.
// A subsequent Unregister(name) only removes the map entry; existing
// callers that already hold the pointer continue to see a stable Tool.
func (r *Registry) Get(name string) (*Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tool, ok := r.tools[name]
	return tool, ok
}

// List returns all registered tools (snapshot).
func (r *Registry) List() []*Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tools := make([]*Tool, 0, len(r.tools))
	for _, tool := range r.tools {
		tools = append(tools, tool)
	}
	return tools
}

// Execute executes a tool call
func (r *Registry) Execute(ctx context.Context, call ToolCall) ToolResult {
	tool, ok := r.Get(call.Name)
	if !ok {
		return ToolResult{
			ToolCallID: call.ID,
			Error:      "tool not found: " + call.Name,
		}
	}

	result, err := tool.Handler(ctx, call.Parameters)
	if err != nil {
		return ToolResult{
			ToolCallID: call.ID,
			Error:      err.Error(),
		}
	}

	return ToolResult{
		ToolCallID: call.ID,
		Content:    result,
	}
}

// ExecuteStream executes a tool call with streaming support
// If the tool has a StreamHandler, it will be used; otherwise falls back to regular Handler
func (r *Registry) ExecuteStream(ctx context.Context, call ToolCall, callback ToolStreamCallback) ToolResult {
	tool, ok := r.Get(call.Name)
	if !ok {
		return ToolResult{
			ToolCallID: call.ID,
			Error:      "tool not found: " + call.Name,
		}
	}

	// Use StreamHandler if available
	if tool.StreamHandler != nil {
		result, err := tool.StreamHandler(ctx, call.Parameters, callback)
		if err != nil {
			return ToolResult{
				ToolCallID: call.ID,
				Error:      err.Error(),
			}
		}
		return ToolResult{
			ToolCallID: call.ID,
			Content:    result,
		}
	}

	// Fallback to regular handler
	result, err := tool.Handler(ctx, call.Parameters)
	if err != nil {
		return ToolResult{
			ToolCallID: call.ID,
			Error:      err.Error(),
		}
	}

	return ToolResult{
		ToolCallID: call.ID,
		Content:    result,
	}
}

// ToOpenAITools converts tools to OpenAI function format
func (r *Registry) ToOpenAITools() []map[string]interface{} {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tools := make([]map[string]interface{}, 0, len(r.tools))
	for _, tool := range r.tools {
		tools = append(tools, map[string]interface{}{
			"type": "function",
			"function": map[string]interface{}{
				"name":        tool.Name,
				"description": tool.Description,
				"parameters":  tool.Parameters,
			},
		})
	}
	return tools
}

// ToClaudeTools converts tools to Claude tool format
func (r *Registry) ToClaudeTools() []map[string]interface{} {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tools := make([]map[string]interface{}, 0, len(r.tools))
	for _, tool := range r.tools {
		tools = append(tools, map[string]interface{}{
			"name":         tool.Name,
			"description":  tool.Description,
			"input_schema": tool.Parameters,
		})
	}
	return tools
}
