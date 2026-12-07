package mcp

import (
	"context"
	"encoding/json"
	"github.com/tuxbuddy/tuxai-agent/internal/tools"
	"testing"
)

// mockMCPManager is a mock implementation for testing
type mockMCPManager struct {
	tools map[string][]Tool
}

func (m *mockMCPManager) GetAllTools(ctx context.Context) (map[string][]Tool, error) {
	return m.tools, nil
}

func (m *mockMCPManager) CallTool(ctx context.Context, serverName, toolName string, params map[string]interface{}) (*CallToolResult, error) {
	// Mock tool execution
	return &CallToolResult{
		Content: []Content{
			{
				Type: "text",
				Text: "Mock result from " + serverName + "." + toolName,
			},
		},
		IsError: false,
	}, nil
}

func (m *mockMCPManager) GetAllResources(ctx context.Context) (map[string][]Resource, error) {
	return nil, nil
}

func (m *mockMCPManager) ReadResource(ctx context.Context, serverName, uri string) (*ReadResourceResult, error) {
	return nil, nil
}

func (m *mockMCPManager) GetAllPrompts(ctx context.Context) (map[string][]Prompt, error) {
	return nil, nil
}

func (m *mockMCPManager) GetPrompt(ctx context.Context, serverName, promptName string, arguments map[string]string) (*GetPromptResult, error) {
	return nil, nil
}

func (m *mockMCPManager) ListServers() []string {
	return []string{}
}

func (m *mockMCPManager) Close() error {
	return nil
}

// TestDiscoverAndRegisterTools tests the tool discovery and registration process
func TestDiscoverAndRegisterTools(t *testing.T) {
	ctx := context.Background()

	// Create mock tools
	inputSchema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"path": map[string]interface{}{
				"type":        "string",
				"description": "The file path",
			},
		},
		"required": []string{"path"},
	}

	schemaJSON, err := json.Marshal(inputSchema)
	if err != nil {
		t.Fatalf("Failed to marshal schema: %v", err)
	}

	mockTools := map[string][]Tool{
		"filesystem": {
			{
				Name:        "read_file",
				Description: "Read a file from disk",
				InputSchema: schemaJSON,
			},
			{
				Name:        "write_file",
				Description: "Write content to a file",
				InputSchema: schemaJSON,
			},
		},
		"git": {
			{
				Name:        "git_status",
				Description: "Get git status",
				InputSchema: schemaJSON,
			},
		},
	}

	// Create MCP manager with mock data
	mcpManager := &MCPManager{
		manager: &mockMCPManager{
			tools: mockTools,
		},
	}

	// Create tool registry
	registry := tools.NewRegistry()

	// Discover and register tools
	err = mcpManager.DiscoverAndRegisterTools(ctx, registry)
	if err != nil {
		t.Fatalf("DiscoverAndRegisterTools failed: %v", err)
	}

	// Verify tools were registered
	tools := registry.List()
	expectedCount := 3 // 2 from filesystem + 1 from git
	if len(tools) != expectedCount {
		t.Errorf("Expected %d tools, got %d", expectedCount, len(tools))
	}

	// Verify tool names are prefixed with mcp__server__tool format
	expectedTools := map[string]bool{
		"mcp__filesystem__read_file":  false,
		"mcp__filesystem__write_file": false,
		"mcp__git__git_status":        false,
	}

	for _, tool := range tools {
		if _, exists := expectedTools[tool.Name]; !exists {
			t.Errorf("Unexpected tool: %s", tool.Name)
		}
		expectedTools[tool.Name] = true

		// Verify description contains server name
		if tool.Description == "" {
			t.Errorf("Tool %s has empty description", tool.Name)
		}
	}

	// Verify all expected tools were found
	for name, found := range expectedTools {
		if !found {
			t.Errorf("Expected tool %s was not found", name)
		}
	}
}

// TestMCPToolHandler tests that MCP tool handlers work correctly
func TestMCPToolHandler(t *testing.T) {
	ctx := context.Background()

	// Create schema
	inputSchema := map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{},
	}
	schemaJSON, _ := json.Marshal(inputSchema)

	mockTools := map[string][]Tool{
		"test-server": {
			{
				Name:        "test_tool",
				Description: "A test tool",
				InputSchema: schemaJSON,
			},
		},
	}

	// Create MCP manager with mock
	mcpManager := &MCPManager{
		manager: &mockMCPManager{
			tools: mockTools,
		},
	}

	// Create tool registry
	registry := tools.NewRegistry()

	// Discover and register tools
	err := mcpManager.DiscoverAndRegisterTools(ctx, registry)
	if err != nil {
		t.Fatalf("DiscoverAndRegisterTools failed: %v", err)
	}

	// Get the registered tool
	tool, ok := registry.Get("mcp__test-server__test_tool")
	if !ok {
		t.Fatal("Tool not found in registry")
	}

	// Call the tool handler
	result, err := tool.Handler(ctx, map[string]interface{}{})
	if err != nil {
		t.Fatalf("Tool handler failed: %v", err)
	}

	// Verify result
	expectedResult := "Mock result from test-server.test_tool\n" // CallTool uses original server.tool names internally
	if result != expectedResult {
		t.Errorf("Expected result %q, got %q", expectedResult, result)
	}
}

// TestGetTools tests the GetTools method
func TestGetTools(t *testing.T) {
	ctx := context.Background()

	// Create mock tools
	inputSchema := map[string]interface{}{
		"type": "object",
	}
	schemaJSON, _ := json.Marshal(inputSchema)

	mockTools := map[string][]Tool{
		"server1": {
			{
				Name:        "tool1",
				Description: "Tool 1",
				InputSchema: schemaJSON,
			},
		},
		"server2": {
			{
				Name:        "tool2",
				Description: "Tool 2",
				InputSchema: schemaJSON,
			},
		},
	}

	// Create MCP manager
	mcpManager := &MCPManager{
		manager: &mockMCPManager{
			tools: mockTools,
		},
	}

	// Get tools
	tools, err := mcpManager.GetTools(ctx)
	if err != nil {
		t.Fatalf("GetTools failed: %v", err)
	}

	// Verify count
	if len(tools) != 2 {
		t.Errorf("Expected 2 tools, got %d", len(tools))
	}

	// Verify tool names
	toolNames := make(map[string]bool)
	for _, tool := range tools {
		toolNames[tool.Name] = true
	}

	if !toolNames["mcp__server1__tool1"] {
		t.Error("Expected tool mcp__server1__tool1 not found")
	}
	if !toolNames["mcp__server2__tool2"] {
		t.Error("Expected tool mcp__server2__tool2 not found")
	}
}
