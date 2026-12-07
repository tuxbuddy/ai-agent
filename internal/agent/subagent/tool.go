package subagent

import (
	"context"

	"github.com/tuxbuddy/tuxai-agent/internal/tools"
)

// NewTool creates a tool wrapper for a sub-agent with streaming support.
func NewTool(subAgent *SubAgent) *tools.Tool {
	def := subAgent.GetDefinition()

	return &tools.Tool{
		Name:        def.Name,
		Description: def.Description,
		Parameters:  def.InputSchema,
		Handler: func(ctx context.Context, params map[string]interface{}) (string, error) {
			return subAgent.Execute(ctx, params)
		},
		StreamHandler: func(ctx context.Context, params map[string]interface{}, callback tools.ToolStreamCallback) (string, error) {
			return subAgent.ExecuteStream(ctx, params, callback)
		},
	}
}
