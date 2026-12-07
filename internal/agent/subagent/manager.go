package subagent

import (
	"sync"

	"github.com/tuxbuddy/tuxai-agent/internal/agent/executor"
	"github.com/tuxbuddy/tuxai-agent/internal/tools"
)

// Manager manages multiple sub-agents.
type Manager struct {
	subAgents map[string]*SubAgent
	mu        sync.RWMutex
}

// NewManager creates a new sub-agent manager.
func NewManager() *Manager {
	return &Manager{
		subAgents: make(map[string]*SubAgent),
	}
}

// Register registers a new sub-agent.
func (m *Manager) Register(subAgent *SubAgent) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	name := subAgent.GetDefinition().Name
	if _, exists := m.subAgents[name]; exists {
		return ErrAlreadyRegistered
	}

	m.subAgents[name] = subAgent
	return nil
}

// Get retrieves a sub-agent by name.
func (m *Manager) Get(name string) (*SubAgent, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	subAgent, ok := m.subAgents[name]
	return subAgent, ok
}

// List returns all registered sub-agents.
func (m *Manager) List() []*SubAgent {
	m.mu.RLock()
	defer m.mu.RUnlock()

	agents := make([]*SubAgent, 0, len(m.subAgents))
	for _, agent := range m.subAgents {
		agents = append(agents, agent)
	}
	return agents
}

// RegisterAsTools registers all sub-agents as tools in the given registry.
func (m *Manager) RegisterAsTools(registry *tools.Registry) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, subAgent := range m.subAgents {
		tool := NewTool(subAgent)
		registry.Register(tool)
	}
}

// Reset resets all sub-agents.
func (m *Manager) Reset() {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, subAgent := range m.subAgents {
		subAgent.Reset()
	}
}

// Count returns the number of registered sub-agents.
func (m *Manager) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.subAgents)
}

// SetToolExecutorForAll sets a custom tool executor for all registered sub-agents.
// This allows sub-agents' internal tool calls to use the same confirmation handler as the parent agent.
func (m *Manager) SetToolExecutorForAll(exec executor.ToolExecutorFunc) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, subAgent := range m.subAgents {
		subAgent.SetToolExecutor(exec)
	}
}

// SetToolStreamExecutorForAll sets a custom streaming tool executor for all registered sub-agents.
func (m *Manager) SetToolStreamExecutorForAll(exec executor.ToolStreamExecutorFunc) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, subAgent := range m.subAgents {
		subAgent.SetToolStreamExecutor(exec)
	}
}

// GetNames returns the names of all registered sub-agents.
func (m *Manager) GetNames() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	names := make([]string, 0, len(m.subAgents))
	for name := range m.subAgents {
		names = append(names, name)
	}
	return names
}

// Clear removes all registered sub-agents.
// This is used during reload to start fresh.
func (m *Manager) Clear() {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.subAgents = make(map[string]*SubAgent)
}

// Unregister removes a sub-agent by name.
func (m *Manager) Unregister(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.subAgents[name]; exists {
		delete(m.subAgents, name)
		return true
	}
	return false
}
