// Package executor provides execution strategies for agent operations.
package executor

import (
	"context"

	"github.com/tuxbuddy/ai-agent/internal/llm"
	"github.com/tuxbuddy/ai-agent/internal/tools"
)

// Executor defines the interface for agent execution strategies.
type Executor interface {
	// Execute runs the executor with the given query and returns the result.
	Execute(ctx context.Context, query string) (string, error)

	// ExecuteStream runs the executor with streaming callbacks.
	ExecuteStream(ctx context.Context, query string, callback StreamCallback) (string, error)

	// GetSteps returns the execution steps (for ReAct pattern).
	GetSteps() []Step

	// Reset clears the execution state.
	Reset()

	// GetHistory returns the conversation history.
	GetHistory(curated bool) []llm.Content

	// ClearHistory clears the conversation history.
	ClearHistory()

	// GetClient returns the underlying LLM client.
	GetClient() llm.Client
}

// Step represents a single step in the execution process.
type Step struct {
	Thought     string                 // Reasoning about what to do
	Action      *tools.ToolCall        // Action to take (if any)
	Observation string                 // Result of the action
	Final       bool                   // Whether this is the final answer
	FinalAnswer string                 // The final answer (if Final is true)
	Metadata    map[string]interface{} // Additional metadata
}

// StreamEventType represents the type of streaming event.
type StreamEventType int

const (
	StreamEventThought      StreamEventType = iota
	StreamEventThoughtChunk                 // Incremental thought content during LLM streaming
	StreamEventAction
	StreamEventObservation
	StreamEventError
	StreamEventComplete
)

// streamEventTypeStrings maps StreamEventType to string representation.
var streamEventTypeStrings = map[StreamEventType]string{
	StreamEventThought:      "thought",
	StreamEventThoughtChunk: "thought_chunk",
	StreamEventAction:       "action",
	StreamEventObservation:  "observation",
	StreamEventError:        "error",
	StreamEventComplete:     "complete",
}

// String returns the string representation of StreamEventType.
func (t StreamEventType) String() string {
	if s, ok := streamEventTypeStrings[t]; ok {
		return s
	}
	return "unknown"
}

// ParseStreamEventType converts a string to StreamEventType.
func ParseStreamEventType(s string) StreamEventType {
	for t, str := range streamEventTypeStrings {
		if str == s {
			return t
		}
	}
	return StreamEventObservation // default fallback
}

// StreamEvent represents a streaming event during execution.
type StreamEvent struct {
	Type       StreamEventType
	StepNumber int
	Content    string
	Action     *tools.ToolCall
	Error      error
}

// StreamCallback is called for each event during execution.
// Return an error to abort the execution.
type StreamCallback func(event StreamEvent) error

// Config holds common configuration for executors.
type Config struct {
	MaxSteps int // Maximum execution steps
}

// DefaultConfig returns the default executor configuration.
func DefaultConfig() *Config {
	return &Config{
		MaxSteps: 10,
	}
}
