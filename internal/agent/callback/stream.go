// Package callback provides callback utilities for agent streaming.
package callback

import (
	"github.com/tuxbuddy/tuxai-agent/internal/agent/executor"
	"github.com/tuxbuddy/tuxai-agent/internal/tools"
)

// ToToolStreamEvent converts executor.StreamEvent to tools.ToolStreamEvent.
func ToToolStreamEvent(e executor.StreamEvent, metadata map[string]interface{}) tools.ToolStreamEvent {
	return tools.ToolStreamEvent{
		Type:       e.Type.String(),
		StepNumber: e.StepNumber,
		Content:    e.Content,
		ToolCall:   e.Action,
		Metadata:   metadata,
		Error:      e.Error,
	}
}

// WrapToolStreamCallback wraps a ToolStreamCallback to be used as StreamCallback.
func WrapToolStreamCallback(callback tools.ToolStreamCallback, metadata map[string]interface{}) executor.StreamCallback {
	if callback == nil {
		return nil
	}
	return func(event executor.StreamEvent) error {
		return callback(ToToolStreamEvent(event, metadata))
	}
}
