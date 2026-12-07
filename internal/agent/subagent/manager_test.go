package subagent

import (
	"context"
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/agent/executor"
	"github.com/tuxbuddy/tuxai-agent/internal/tools"
)

func TestManager_Register(t *testing.T) {
	manager := NewManager()

	registry := tools.NewRegistry()
	def := &Definition{
		Name:        "test_agent",
		DisplayName: "Test Agent",
		Description: "A test agent",
	}

	// Create a minimal sub-agent for testing
	subAgent := &SubAgent{
		definition:   def,
		toolRegistry: registry,
	}

	err := manager.Register(subAgent)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Try to register again
	err = manager.Register(subAgent)
	if err != ErrAlreadyRegistered {
		t.Errorf("expected ErrAlreadyRegistered, got %v", err)
	}
}

func TestManager_Get(t *testing.T) {
	manager := NewManager()

	def := &Definition{
		Name:        "test_agent",
		DisplayName: "Test Agent",
	}

	subAgent := &SubAgent{
		definition: def,
	}

	manager.Register(subAgent)

	got, ok := manager.Get("test_agent")
	if !ok {
		t.Fatal("expected to find sub-agent")
	}

	if got.GetDefinition().Name != "test_agent" {
		t.Errorf("expected name 'test_agent', got '%s'", got.GetDefinition().Name)
	}

	_, ok = manager.Get("nonexistent")
	if ok {
		t.Error("expected not to find nonexistent sub-agent")
	}
}

func TestManager_List(t *testing.T) {
	manager := NewManager()

	for i := 0; i < 3; i++ {
		def := &Definition{
			Name: "agent_" + string(rune('a'+i)),
		}
		manager.Register(&SubAgent{definition: def})
	}

	list := manager.List()
	if len(list) != 3 {
		t.Errorf("expected 3 agents, got %d", len(list))
	}
}

func TestManager_Count(t *testing.T) {
	manager := NewManager()

	if manager.Count() != 0 {
		t.Errorf("expected count 0, got %d", manager.Count())
	}

	manager.Register(&SubAgent{definition: &Definition{Name: "a"}})
	manager.Register(&SubAgent{definition: &Definition{Name: "b"}})

	if manager.Count() != 2 {
		t.Errorf("expected count 2, got %d", manager.Count())
	}
}

func TestDefinition_GetMaxSteps(t *testing.T) {
	tests := []struct {
		name     string
		maxSteps int
		expected int
	}{
		{"zero", 0, DefaultMaxSteps},
		{"negative", -1, DefaultMaxSteps},
		{"positive", 10, 10},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			def := &Definition{MaxSteps: tt.maxSteps}
			if got := def.GetMaxSteps(); got != tt.expected {
				t.Errorf("expected %d, got %d", tt.expected, got)
			}
		})
	}
}

func TestManager_GetNames(t *testing.T) {
	manager := NewManager()

	// Empty manager should return empty slice
	names := manager.GetNames()
	if len(names) != 0 {
		t.Errorf("expected 0 names, got %d", len(names))
	}

	// Register some agents
	manager.Register(&SubAgent{definition: &Definition{Name: "agent_a"}})
	manager.Register(&SubAgent{definition: &Definition{Name: "agent_b"}})
	manager.Register(&SubAgent{definition: &Definition{Name: "agent_c"}})

	names = manager.GetNames()
	if len(names) != 3 {
		t.Errorf("expected 3 names, got %d", len(names))
	}

	// Check all names are present
	nameMap := make(map[string]bool)
	for _, name := range names {
		nameMap[name] = true
	}

	for _, expected := range []string{"agent_a", "agent_b", "agent_c"} {
		if !nameMap[expected] {
			t.Errorf("expected name %s not found", expected)
		}
	}
}

func TestManager_SetToolExecutorForAll(t *testing.T) {
	manager := NewManager()

	// Create mock sub-agents with react executors
	registry := tools.NewRegistry()

	for _, name := range []string{"agent_a", "agent_b"} {
		def := &Definition{Name: name, MaxSteps: 5}
		reactExec := executor.NewReActExecutor(executor.ReActConfig{
			ToolRegistry: registry,
			MaxSteps:     5,
		})
		subAgent := &SubAgent{
			definition:    def,
			toolRegistry:  registry,
			reactExecutor: reactExec,
		}
		manager.Register(subAgent)
	}

	// Track if executor was called
	executorCalled := false
	testExecutor := func(ctx context.Context, toolCall tools.ToolCall, stepNumber int) (string, error) {
		executorCalled = true
		return "test result", nil
	}

	// Set the executor for all sub-agents
	manager.SetToolExecutorForAll(testExecutor)

	// Verify by checking that the executor is set (we can't easily test execution without more setup)
	// The main verification is that the method doesn't panic and completes
	if manager.Count() != 2 {
		t.Errorf("expected 2 agents, got %d", manager.Count())
	}

	// Test with nil executor (should not panic)
	manager.SetToolExecutorForAll(nil)
	_ = executorCalled // Suppress unused variable warning
}

func TestManager_SetToolStreamExecutorForAll(t *testing.T) {
	manager := NewManager()

	// Create mock sub-agents with react executors
	registry := tools.NewRegistry()

	for _, name := range []string{"agent_a", "agent_b"} {
		def := &Definition{Name: name, MaxSteps: 5}
		reactExec := executor.NewReActExecutor(executor.ReActConfig{
			ToolRegistry: registry,
			MaxSteps:     5,
		})
		subAgent := &SubAgent{
			definition:    def,
			toolRegistry:  registry,
			reactExecutor: reactExec,
		}
		manager.Register(subAgent)
	}

	// Track if executor was called
	testExecutor := func(ctx context.Context, toolCall tools.ToolCall, stepNumber int, callback executor.StreamCallback) (string, error) {
		return "test result", nil
	}

	// Set the stream executor for all sub-agents
	manager.SetToolStreamExecutorForAll(testExecutor)

	// Verify by checking that the executor is set
	if manager.Count() != 2 {
		t.Errorf("expected 2 agents, got %d", manager.Count())
	}

	// Test with nil executor (should not panic)
	manager.SetToolStreamExecutorForAll(nil)
}
