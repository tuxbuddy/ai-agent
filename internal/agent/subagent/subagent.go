package subagent

import (
	"context"
	"fmt"
	"sync"

	"github.com/tuxbuddy/tuxai-agent/internal/agent/executor"
	"github.com/tuxbuddy/tuxai-agent/internal/llm"
	"github.com/tuxbuddy/tuxai-agent/internal/tools"
	"github.com/tuxbuddy/tuxai-agent/pkg/logger"
)

var log = logger.Default().WithModule("subagent")

// SetLogger sets the logger for the subagent package.
func SetLogger(l *logger.Logger) {
	log = l.WithModule("subagent")
}

// Config holds configuration for creating a SubAgent.
type Config struct {
	Definition     *Definition
	Executor       llm.LLMExecutor
	ParentRegistry *tools.Registry // Optional: filter tools from parent registry
	CustomRegistry *tools.Registry // Optional: use custom registry directly
	// ToolExecutor is an optional custom tool executor (for confirmation support).
	// If set, sub-agent's internal tool calls will use this executor.
	ToolExecutor executor.ToolExecutorFunc
	// ToolStreamExecutor is an optional custom streaming tool executor.
	ToolStreamExecutor executor.ToolStreamExecutorFunc
}

// SubAgent represents a specialized agent that can be called as a tool.
type SubAgent struct {
	definition    *Definition
	executor      llm.LLMExecutor
	toolRegistry  *tools.Registry
	reactExecutor *executor.ReActExecutor
	mu            sync.RWMutex
	isRunning     bool
}

// New creates a new sub-agent with the given configuration.
func New(cfg Config) (*SubAgent, error) {
	if cfg.Definition == nil {
		return nil, ErrNilDefinition
	}
	if cfg.Executor == nil {
		return nil, ErrNilExecutor
	}

	// Determine which registry to use
	var registry *tools.Registry
	if cfg.CustomRegistry != nil {
		registry = cfg.CustomRegistry
	} else if cfg.ParentRegistry != nil {
		// Create isolated tool registry from parent
		registry = tools.NewRegistry()
		for _, toolName := range cfg.Definition.Tools {
			if tool, ok := cfg.ParentRegistry.Get(toolName); ok {
				registry.Register(tool)
			}
		}
	} else {
		return nil, ErrNoRegistry
	}

	reactExec := executor.NewReActExecutor(executor.ReActConfig{
		Executor:           cfg.Executor,
		ToolRegistry:       registry,
		MaxSteps:           cfg.Definition.GetMaxSteps(),
		ToolExecutor:       cfg.ToolExecutor,
		ToolStreamExecutor: cfg.ToolStreamExecutor,
	})

	return &SubAgent{
		definition:    cfg.Definition,
		executor:      cfg.Executor,
		toolRegistry:  registry,
		reactExecutor: reactExec,
		isRunning:     false,
	}, nil
}

// NewWithRegistry creates a new sub-agent with a pre-configured tool registry.
func NewWithRegistry(definition *Definition, exec llm.LLMExecutor, registry *tools.Registry) (*SubAgent, error) {
	return New(Config{
		Definition:     definition,
		Executor:       exec,
		CustomRegistry: registry,
	})
}

// Execute runs the sub-agent with the given input.
func (s *SubAgent) Execute(ctx context.Context, input map[string]interface{}) (string, error) {
	return s.ExecuteStream(ctx, input, nil)
}

// ExecuteStream runs the sub-agent with streaming callbacks.
func (s *SubAgent) ExecuteStream(ctx context.Context, input map[string]interface{}, callback tools.ToolStreamCallback) (string, error) {
	s.mu.Lock()
	if s.isRunning {
		s.mu.Unlock()
		return "", fmt.Errorf("%w: %s", ErrAlreadyRunning, s.definition.Name)
	}
	s.isRunning = true
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		s.isRunning = false
		s.mu.Unlock()
	}()

	log.Debug("Starting sub-agent: %s", s.definition.DisplayName)

	// Validate input against schema
	if err := s.validateInput(input); err != nil {
		log.Error("Sub-agent %s validation failed: %v", s.definition.Name, err)
		return "", fmt.Errorf("%w: %v", ErrValidationFailed, err)
	}

	// Build the query from input
	query := s.buildQuery(input)

	// Convert ToolStreamCallback to StreamCallback
	streamCallback := wrapToolStreamCallback(callback, map[string]interface{}{
		"sub_agent": s.definition.Name,
	})

	// Execute using ReAct pattern with streaming
	result, err := s.reactExecutor.ExecuteStream(ctx, query, streamCallback)
	if err != nil {
		log.Error("Sub-agent %s execution failed: %v", s.definition.Name, err)
		return "", fmt.Errorf("sub-agent execution failed: %w", err)
	}

	// Validate output
	if err := s.validateOutput(result); err != nil {
		log.Error("Sub-agent %s output validation failed: %v", s.definition.Name, err)
		return "", fmt.Errorf("%w: %v", ErrValidationFailed, err)
	}

	log.Debug("Sub-agent %s completed: %d chars", s.definition.DisplayName, len(result))

	return result, nil
}

// validateInput validates the input against the schema.
func (s *SubAgent) validateInput(input map[string]interface{}) error {
	if s.definition.InputSchema == nil {
		return nil
	}

	// Check required fields
	if required, ok := s.definition.InputSchema["required"].([]interface{}); ok {
		for _, reqField := range required {
			if fieldName, ok := reqField.(string); ok {
				if _, exists := input[fieldName]; !exists {
					return fmt.Errorf("required field missing: %s", fieldName)
				}
			}
		}
	}

	return nil
}

// validateOutput validates the output against the schema.
func (s *SubAgent) validateOutput(output string) error {
	if output == "" && s.definition.OutputSchema != nil {
		return ErrEmptyOutput
	}
	return nil
}

// buildQuery builds the query from input parameters.
func (s *SubAgent) buildQuery(input map[string]interface{}) string {
	query := s.definition.SystemPrompt + "\n\n"

	query += "Task parameters:\n"
	for key, value := range input {
		query += fmt.Sprintf("- %s: %v\n", key, value)
	}

	query += "\nPlease complete this task using the available tools and the ReAct framework."

	return query
}

// GetDefinition returns the sub-agent definition.
func (s *SubAgent) GetDefinition() *Definition {
	return s.definition
}

// SetToolExecutor sets a custom tool executor for confirmation support.
// This allows sub-agent's internal tool calls to use the same confirmation handler as the parent agent.
func (s *SubAgent) SetToolExecutor(exec executor.ToolExecutorFunc) {
	s.reactExecutor.SetToolExecutor(exec)
}

// SetToolStreamExecutor sets a custom streaming tool executor.
func (s *SubAgent) SetToolStreamExecutor(exec executor.ToolStreamExecutorFunc) {
	s.reactExecutor.SetToolStreamExecutor(exec)
}

// Reset resets the sub-agent state.
func (s *SubAgent) Reset() {
	s.reactExecutor.Reset()
}

// GetSteps returns the execution steps.
func (s *SubAgent) GetSteps() []executor.Step {
	return s.reactExecutor.GetSteps()
}

// GetTools returns the tools available to this sub-agent.
func (s *SubAgent) GetTools() []*tools.Tool {
	if s.toolRegistry == nil {
		return nil
	}
	return s.toolRegistry.List()
}

// GetToolRegistry returns the tool registry for this sub-agent.
func (s *SubAgent) GetToolRegistry() *tools.Registry {
	return s.toolRegistry
}

// wrapToolStreamCallback wraps a ToolStreamCallback to be used as StreamCallback.
func wrapToolStreamCallback(callback tools.ToolStreamCallback, metadata map[string]interface{}) executor.StreamCallback {
	if callback == nil {
		return nil
	}
	return func(event executor.StreamEvent) error {
		return callback(tools.ToolStreamEvent{
			Type:       event.Type.String(),
			StepNumber: event.StepNumber,
			Content:    event.Content,
			ToolCall:   event.Action,
			Metadata:   metadata,
			Error:      event.Error,
		})
	}
}
