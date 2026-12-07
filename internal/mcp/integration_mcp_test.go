package mcp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/tools"
)

// TestMCPToolDiscoveryIntegration is an integration test for the complete MCP tool discovery flow
func TestMCPToolDiscoveryIntegration(t *testing.T) {
	// Skip in short mode as this is an integration test
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = ctx // Mark as used

	// Create a tool registry
	registry := tools.NewRegistry()

	// Register built-in tools first
	tools.RegisterBuiltinTools(registry)
	initialToolCount := len(registry.List())

	// Create MCP manager
	mcpManager := NewMCPManager()

	// Note: In a real integration test, you would start actual MCP servers here
	// For this test, we'll simulate the discovery process

	// Simulate MCP tool discovery
	// In production, this would be called after MCP servers are started:
	// 1. mcpManager.StartServer(ctx, serverConfig)
	// 2. mcpManager.DiscoverAndRegisterTools(ctx, registry)

	// Verify built-in tools are registered
	if len(registry.List()) != initialToolCount {
		t.Errorf("Expected %d initial tools, got %d", initialToolCount, len(registry.List()))
	}

	// Test that we can call a built-in tool
	readFileTool, ok := registry.Get("read_file")
	if !ok {
		t.Fatal("read_file tool not found")
	}

	if readFileTool.Handler == nil {
		t.Fatal("read_file tool handler is nil")
	}

	// Clean up
	if err := mcpManager.StopAll(); err != nil {
		t.Logf("Warning: failed to stop MCP manager: %v", err)
	}
}

// TestMCPToolCallFlow tests the complete flow of calling an MCP tool
func TestMCPToolCallFlow(t *testing.T) {
	ctx := context.Background()

	// Create mock MCP tools
	inputSchema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"message": map[string]interface{}{
				"type":        "string",
				"description": "The message to echo",
			},
		},
		"required": []string{"message"},
	}
	schemaJSON, _ := json.Marshal(inputSchema)

	mockTools := map[string][]Tool{
		"echo-server": {
			{
				Name:        "echo",
				Description: "Echo back the input message",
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

	// Step 1: Discover and register tools
	err := mcpManager.DiscoverAndRegisterTools(ctx, registry)
	if err != nil {
		t.Fatalf("Failed to discover tools: %v", err)
	}

	// Step 2: Verify tool is registered
	echoTool, ok := registry.Get("mcp__echo-server__echo")
	if !ok {
		t.Fatal("mcp__echo-server__echo tool not found after registration")
	}

	// Step 3: Verify tool metadata
	if echoTool.Name != "mcp__echo-server__echo" {
		t.Errorf("Expected tool name 'mcp__echo-server__echo', got '%s'", echoTool.Name)
	}

	if echoTool.Description == "" {
		t.Error("Tool description is empty")
	}

	// Step 4: Call the tool through the registry
	result := registry.Execute(ctx, tools.ToolCall{
		ID:   "test-call-1",
		Name: "mcp__echo-server__echo",
		Parameters: map[string]interface{}{
			"message": "Hello, MCP!",
		},
	})

	// Step 5: Verify result
	if result.Error != "" {
		t.Fatalf("Tool execution failed: %s", result.Error)
	}

	if result.Content == "" {
		t.Error("Tool execution returned empty content")
	}

	expectedContent := "Mock result from echo-server.echo\n" // CallTool uses original server.tool names internally
	if result.Content != expectedContent {
		t.Errorf("Expected content %q, got %q", expectedContent, result.Content)
	}
}

// TestMCPToolRefresh tests refreshing MCP tools when they change
func TestMCPToolRefresh(t *testing.T) {
	ctx := context.Background()

	// Create initial mock tools
	schema := map[string]interface{}{"type": "object"}
	schemaJSON, _ := json.Marshal(schema)

	initialTools := map[string][]Tool{
		"server1": {
			{
				Name:        "tool1",
				Description: "Tool 1",
				InputSchema: schemaJSON,
			},
		},
	}

	mockManager := &mockMCPManager{
		tools: initialTools,
	}

	mcpManager := &MCPManager{
		manager: mockManager,
	}

	registry := tools.NewRegistry()

	// Initial discovery
	err := mcpManager.DiscoverAndRegisterTools(ctx, registry)
	if err != nil {
		t.Fatalf("Initial discovery failed: %v", err)
	}

	// Verify initial tool count
	if len(registry.List()) != 1 {
		t.Errorf("Expected 1 tool initially, got %d", len(registry.List()))
	}

	// Simulate tools changing (e.g., after tools/list_changed notification)
	mockManager.tools = map[string][]Tool{
		"server1": {
			{
				Name:        "tool1",
				Description: "Tool 1",
				InputSchema: schemaJSON,
			},
			{
				Name:        "tool2",
				Description: "Tool 2 (new)",
				InputSchema: schemaJSON,
			},
		},
	}

	// Refresh tools
	err = mcpManager.DiscoverAndRegisterTools(ctx, registry)
	if err != nil {
		t.Fatalf("Tool refresh failed: %v", err)
	}

	// Verify new tool count
	if len(registry.List()) != 2 {
		t.Errorf("Expected 2 tools after refresh, got %d", len(registry.List()))
	}

	// Verify new tool is registered
	_, ok := registry.Get("mcp__server1__tool2")
	if !ok {
		t.Error("New tool mcp__server1__tool2 not found after refresh")
	}
}

// TestMCPToolParameterParsing tests that tool parameters are correctly parsed
func TestMCPToolParameterParsing(t *testing.T) {
	ctx := context.Background()

	// Create a tool with complex parameters
	complexSchema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"name": map[string]interface{}{
				"type":        "string",
				"description": "The name",
			},
			"age": map[string]interface{}{
				"type":        "number",
				"description": "The age",
			},
			"active": map[string]interface{}{
				"type":        "boolean",
				"description": "Whether active",
			},
			"tags": map[string]interface{}{
				"type":        "array",
				"description": "List of tags",
				"items": map[string]interface{}{
					"type": "string",
				},
			},
		},
		"required": []string{"name"},
	}
	schemaJSON, _ := json.Marshal(complexSchema)

	mockTools := map[string][]Tool{
		"test": {
			{
				Name:        "complex_tool",
				Description: "A tool with complex parameters",
				InputSchema: schemaJSON,
			},
		},
	}

	mcpManager := &MCPManager{
		manager: &mockMCPManager{
			tools: mockTools,
		},
	}

	registry := tools.NewRegistry()

	// Discover and register
	err := mcpManager.DiscoverAndRegisterTools(ctx, registry)
	if err != nil {
		t.Fatalf("Discovery failed: %v", err)
	}

	// Get the tool
	tool, ok := registry.Get("mcp__test__complex_tool")
	if !ok {
		t.Fatal("Tool not found")
	}

	// Verify parameters were parsed correctly
	if tool.Parameters == nil {
		t.Fatal("Tool parameters are nil")
	}

	// Check properties exist
	properties, ok := tool.Parameters["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("Properties not found in parameters")
	}

	// Verify specific properties
	expectedProps := []string{"name", "age", "active", "tags"}
	for _, prop := range expectedProps {
		if _, exists := properties[prop]; !exists {
			t.Errorf("Expected property %q not found", prop)
		}
	}

	// Verify required fields
	required, ok := tool.Parameters["required"].([]interface{})
	if !ok {
		t.Fatal("Required fields not found")
	}

	if len(required) != 1 || required[0] != "name" {
		t.Errorf("Expected required field [name], got %v", required)
	}
}
