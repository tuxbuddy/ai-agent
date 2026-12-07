package tools

import (
	"context"

	"github.com/tuxbuddy/tuxai-agent/internal/llm"
)

// RegistryAdapter adapts tools.Registry to llm.ToolRegistry interface.
// This allows the llm package to use the tools registry without circular imports.
type RegistryAdapter struct {
	registry *Registry
}

// NewRegistryAdapter creates a new adapter for the given registry
func NewRegistryAdapter(registry *Registry) *RegistryAdapter {
	return &RegistryAdapter{registry: registry}
}

// Execute implements llm.ToolRegistry
func (a *RegistryAdapter) Execute(ctx context.Context, call llm.ToolCall) llm.ToolExecutionResult {
	result := a.registry.Execute(ctx, ToolCall{
		ID:         call.ID,
		Name:       call.Name,
		Parameters: call.Parameters,
	})

	return llm.ToolExecutionResult{
		ToolCallID: result.ToolCallID,
		Content:    result.Content,
		Error:      result.Error,
	}
}

// List implements llm.ToolRegistry
func (a *RegistryAdapter) List() []llm.ToolInfo {
	tools := a.registry.List()
	result := make([]llm.ToolInfo, 0, len(tools))
	for _, tool := range tools {
		result = append(result, llm.ToolInfo{
			Name:        tool.Name,
			Description: tool.Description,
			Parameters:  tool.Parameters,
		})
	}
	return result
}

// GetRegistry returns the underlying registry
func (a *RegistryAdapter) GetRegistry() *Registry {
	return a.registry
}
