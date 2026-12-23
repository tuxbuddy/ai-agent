// Package mcp 实现 MCP（Model Context Protocol）客户端：stdio/SSE/HTTP
// 传输、工具发现注册、SSRF 防护。
//
// pending-kernel-parity（issue #1）：goagent-kernel v0.99.4 /
// goagent-runtime v0.21.1 目前不提供 MCP 客户端层（kernel/runtime 包
// 清单：checkpoint/sideeffect/agentloop/pipeline/...，无 mcp 包）。
// 本层是本地差异化能力，kernel 提供对等机制前保持自研；收敛进展见
// docs/kernel-runtime-convergence.md 的映射表。
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/tuxbuddy/ai-agent/internal/config"
	"github.com/tuxbuddy/ai-agent/internal/tools"
)

// MCPManagerInterface defines the interface for MCP manager operations
type MCPManagerInterface interface {
	GetAllTools(ctx context.Context) (map[string][]Tool, error)
	CallTool(ctx context.Context, serverName, toolName string, params map[string]interface{}) (*CallToolResult, error)
	GetAllResources(ctx context.Context) (map[string][]Resource, error)
	ReadResource(ctx context.Context, serverName, uri string) (*ReadResourceResult, error)
	GetAllPrompts(ctx context.Context) (map[string][]Prompt, error)
	GetPrompt(ctx context.Context, serverName, promptName string, arguments map[string]string) (*GetPromptResult, error)
	ListServers() []string
	Close() error
}

// MCPManager manages MCP servers using the new MCP implementation
type MCPManager struct {
	manager MCPManagerInterface
}

// NewMCPManager creates a new MCP manager
func NewMCPManager() *MCPManager {
	return &MCPManager{
		manager: NewManager(ImplementationInfo{
			Name:    "ai-agent",
			Version: "1.0.0",
		}),
	}
}

// LoadFromConfig loads MCP servers from configuration
func (m *MCPManager) LoadFromConfig(ctx context.Context, configPath string) error {
	// Get the underlying Manager
	mgr, ok := m.manager.(*Manager)
	if !ok {
		return fmt.Errorf("invalid manager type")
	}

	// Load MCP configuration
	var config *MCPConfig
	var err error

	if configPath != "" {
		config, err = LoadConfig(configPath)
	} else {
		// Use default config path
		defaultPath, pathErr := DefaultConfigPath()
		if pathErr != nil {
			return fmt.Errorf("failed to get default config path: %w", pathErr)
		}
		config, err = LoadConfig(defaultPath)
	}

	if err != nil {
		return fmt.Errorf("failed to load MCP config: %w", err)
	}

	// Load servers from config
	if err := mgr.LoadFromConfig(ctx, config); err != nil {
		return fmt.Errorf("failed to load MCP servers: %w", err)
	}

	return nil
}

// StartServer starts an MCP server
func (m *MCPManager) StartServer(ctx context.Context, cfg config.MCPServerConfig) error {
	// Get the underlying Manager
	mgr, ok := m.manager.(*Manager)
	if !ok {
		return fmt.Errorf("invalid manager type")
	}

	// Determine transport type
	var transportType TransportType
	switch cfg.Type {
	case "stdio":
		transportType = TransportStdio
	case "sse":
		transportType = TransportSSE
	case "http":
		transportType = TransportHTTP
	case "":
		// Auto-detect: if URL is set, use SSE; otherwise use stdio
		if cfg.URL != "" {
			transportType = TransportSSE
		} else {
			transportType = TransportStdio
		}
	default:
		return fmt.Errorf("unsupported transport type: %s", cfg.Type)
	}

	// Convert config.MCPServerConfig to ServerConfig
	mcpConfig := ServerConfig{
		Name:     cfg.Name,
		Type:     transportType,
		Command:  cfg.Command,
		Args:     cfg.Args,
		Env:      cfg.Env,
		URL:      cfg.URL,
		Headers:  cfg.Headers,
		Disabled: cfg.Disabled,
	}

	return mgr.AddServer(ctx, mcpConfig)
}

// StopServer stops an MCP server
func (m *MCPManager) StopServer(name string) error {
	// Get the underlying Manager
	mgr, ok := m.manager.(*Manager)
	if !ok {
		return fmt.Errorf("invalid manager type")
	}

	return mgr.RemoveServer(name)
}

// GetTools returns all tools from all MCP servers
func (m *MCPManager) GetTools(ctx context.Context) ([]*tools.Tool, error) {
	toolsMap, err := m.manager.GetAllTools(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get tools: %w", err)
	}

	var allTools []*tools.Tool
	for serverName, mcpTools := range toolsMap {
		for _, mcpTool := range mcpTools {
			// Parse input schema from JSON
			var params map[string]interface{}
			if err := json.Unmarshal(mcpTool.InputSchema, &params); err != nil {
				// If parsing fails, use empty params
				params = make(map[string]interface{})
			}

			// Convert Tool to agent.Tool
			// Use "__" as separator to comply with API tool name pattern ^[a-zA-Z0-9_-]+$
			tool := &tools.Tool{
				Name:        fmt.Sprintf("mcp__%s__%s", serverName, mcpTool.Name),
				Description: mcpTool.Description,
				Parameters:  params,
			}
			allTools = append(allTools, tool)
		}
	}

	return allTools, nil
}

// DiscoverAndRegisterTools discovers tools from all MCP servers and registers them to the tool registry
func (m *MCPManager) DiscoverAndRegisterTools(ctx context.Context, registry *tools.Registry) error {
	// Get all tools from all MCP servers
	toolsMap, err := m.manager.GetAllTools(ctx)
	if err != nil {
		// Simplify error message
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("timeout listing tools")
		}
		return err
	}

	// Convert and register each MCP tool
	for serverName, mcpTools := range toolsMap {
		for _, mcpTool := range mcpTools {
			// Parse input schema from JSON
			var params map[string]interface{}
			if err := json.Unmarshal(mcpTool.InputSchema, &params); err != nil {
				// If parsing fails, use empty params
				params = make(map[string]interface{})
			}

			// Create tool name with server prefix to avoid naming conflicts
			// Use "__" as separator to comply with API tool name pattern ^[a-zA-Z0-9_-]+$
			toolName := fmt.Sprintf("mcp__%s__%s", serverName, mcpTool.Name)

			// Create handler that calls the MCP tool
			handler := m.createMCPToolHandler(serverName, mcpTool.Name)

			// Convert Tool to agent.Tool
			tool := &tools.Tool{
				Name:        toolName,
				Description: fmt.Sprintf("[MCP:%s] %s", serverName, mcpTool.Description),
				Parameters:  params,
				Handler:     handler,
			}

			// Register the tool
			registry.Register(tool)
		}
	}

	return nil
}

// createMCPToolHandler creates a handler function for an MCP tool
func (m *MCPManager) createMCPToolHandler(serverName, toolName string) tools.ToolHandler {
	return func(ctx context.Context, params map[string]interface{}) (string, error) {
		// Call the MCP tool through the manager
		result, err := m.manager.CallTool(ctx, serverName, toolName, params)
		if err != nil {
			if ctx.Err() == context.DeadlineExceeded {
				return "", fmt.Errorf("MCP tool '%s' timeout, please check if MCP server '%s' is responding", toolName, serverName)
			}
			return "", fmt.Errorf("MCP tool '%s' call failed: %v", toolName, err)
		}

		// Check if the result is an error
		if result.IsError {
			// Try to extract error message from content
			var errMsg string
			for _, content := range result.Content {
				if content.Text != "" {
					errMsg += content.Text
				}
			}
			if errMsg == "" {
				errMsg = "unknown error"
			}
			return "", fmt.Errorf("MCP tool '%s' execution error: %s", toolName, errMsg)
		}

		// Combine all content from the result
		var output string
		for _, content := range result.Content {
			if content.Text != "" {
				output += content.Text + "\n"
			}
		}

		return output, nil
	}
}

// CallTool calls a tool on an MCP server
func (m *MCPManager) CallTool(ctx context.Context, serverName, toolName string, params map[string]interface{}) (string, error) {
	result, err := m.manager.CallTool(ctx, serverName, toolName, params)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("tool '%s' timeout, please check if MCP server '%s' is responding", toolName, serverName)
		}
		return "", fmt.Errorf("failed to call tool '%s': %v", toolName, err)
	}

	// Convert result to string
	if result.IsError {
		// Try to extract error message from content
		var errMsg string
		for _, content := range result.Content {
			if content.Text != "" {
				errMsg += content.Text
			}
		}
		if errMsg == "" {
			errMsg = "unknown error"
		}
		return "", fmt.Errorf("tool '%s' execution error: %s", toolName, errMsg)
	}

	// Combine all content
	var output string
	for _, content := range result.Content {
		if content.Text != "" {
			output += content.Text + "\n"
		}
	}

	return output, nil
}

// GetResources returns all resources from all MCP servers
func (m *MCPManager) GetResources(ctx context.Context) (map[string][]Resource, error) {
	return m.manager.GetAllResources(ctx)
}

// ReadResource reads a resource from a specific server
func (m *MCPManager) ReadResource(ctx context.Context, serverName, uri string) (*ReadResourceResult, error) {
	return m.manager.ReadResource(ctx, serverName, uri)
}

// GetPrompts returns all prompts from all MCP servers
func (m *MCPManager) GetPrompts(ctx context.Context) (map[string][]Prompt, error) {
	return m.manager.GetAllPrompts(ctx)
}

// GetPrompt gets a prompt from a specific server
func (m *MCPManager) GetPrompt(ctx context.Context, serverName, promptName string, arguments map[string]string) (*GetPromptResult, error) {
	return m.manager.GetPrompt(ctx, serverName, promptName, arguments)
}

// ListServers returns the names of all connected servers
func (m *MCPManager) ListServers() []string {
	return m.manager.ListServers()
}

// StopAll stops all MCP servers
func (m *MCPManager) StopAll() error {
	return m.manager.Close()
}

// MCPToolCall represents a tool call in MCP format
type MCPToolCall struct {
	Server string                 `json:"server" yaml:"server"`
	Tool   string                 `json:"tool" yaml:"tool"`
	Params map[string]interface{} `json:"params" yaml:"params"`
}
