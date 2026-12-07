package agent

import (
	"github.com/tuxbuddy/tuxai-agent/internal/agent/executor"
	"github.com/tuxbuddy/tuxai-agent/internal/agent/subagent"
	"github.com/tuxbuddy/tuxai-agent/internal/tools"
)

// Re-export types for backward compatibility.

// ReActStep represents a single step in the ReAct loop.
// This is a re-export of executor.Step for backward compatibility.
type ReActStep struct {
	Thought     string
	Action      *tools.ToolCall
	Observation string
	Final       bool
	FinalAnswer string
	Metadata    map[string]interface{}
}

// StreamEventType represents the type of streaming event.
type StreamEventType = executor.StreamEventType

// Stream event type constants.
const (
	StreamEventThought      = executor.StreamEventThought
	StreamEventThoughtChunk = executor.StreamEventThoughtChunk
	StreamEventAction       = executor.StreamEventAction
	StreamEventObservation  = executor.StreamEventObservation
	StreamEventError        = executor.StreamEventError
	StreamEventComplete     = executor.StreamEventComplete
)

// ParseStreamEventType converts a string to StreamEventType.
var ParseStreamEventType = executor.ParseStreamEventType

// StreamEvent represents a streaming event during agent execution.
type StreamEvent = executor.StreamEvent

// StreamCallback is called for each event during agent execution.
type StreamCallback = executor.StreamCallback

// SubAgentDefinition is an alias for subagent.Definition.
type SubAgentDefinition = subagent.Definition

// SubAgentManager is an alias for subagent.Manager.
type SubAgentManager = subagent.Manager

// NewSubAgentManager creates a new sub-agent manager.
var NewSubAgentManager = subagent.NewManager
