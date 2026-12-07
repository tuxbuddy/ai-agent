// Package subagent provides sub-agent management for the agent system.
package subagent

// DefaultMaxSteps is the default maximum steps for sub-agents.
const DefaultMaxSteps = 5

// Definition defines the configuration for a sub-agent.
type Definition struct {
	Name         string                 // Unique name for the sub-agent
	DisplayName  string                 // Human-readable display name
	Description  string                 // Description of what the sub-agent does
	SystemPrompt string                 // Custom system prompt for the sub-agent
	InputSchema  map[string]interface{} // JSON schema for input validation
	OutputSchema map[string]interface{} // JSON schema for output validation
	Tools        []string               // List of tool names this sub-agent can use
	MaxSteps     int                    // Maximum steps for ReAct loop
	Model        string                 // Optional: specific model for this sub-agent
}

// Validate validates the definition.
func (d *Definition) Validate() error {
	if d.Name == "" {
		return ErrEmptyName
	}
	return nil
}

// GetMaxSteps returns the max steps, using default if not set.
func (d *Definition) GetMaxSteps() int {
	if d.MaxSteps <= 0 {
		return DefaultMaxSteps
	}
	return d.MaxSteps
}
