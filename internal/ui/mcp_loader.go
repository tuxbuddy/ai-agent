package ui

import (
	"context"
	"sync"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/agent"
	"github.com/tuxbuddy/tuxai-agent/internal/config"

	tea "github.com/charmbracelet/bubbletea"
)

// MCPServerLoadResult represents the result of loading an MCP server
type MCPServerLoadResult struct {
	Name    string
	Success bool
	Error   error
	Tools   int
}

// MCPLoadStartMsg is sent when MCP loading starts
type MCPLoadStartMsg struct {
	Servers []string
}

// MCPServerLoadedMsg is sent when a single MCP server finishes loading
type MCPServerLoadedMsg struct {
	Result MCPServerLoadResult
}

// MCPLoadCompleteMsg is sent when all MCP servers have finished loading
type MCPLoadCompleteMsg struct {
	Results  []MCPServerLoadResult
	Duration time.Duration
}

// AsyncMCPLoader handles asynchronous MCP server loading
type AsyncMCPLoader struct {
	agent   *agent.SmartOpsAgent
	configs []config.MCPServerConfig
	results []MCPServerLoadResult
	mu      sync.Mutex
	started time.Time
}

// NewAsyncMCPLoader creates a new async MCP loader
func NewAsyncMCPLoader(agentInstance *agent.SmartOpsAgent, configs []config.MCPServerConfig) *AsyncMCPLoader {
	return &AsyncMCPLoader{
		agent:   agentInstance,
		configs: configs,
		results: make([]MCPServerLoadResult, 0),
	}
}

// StartLoading starts loading all MCP servers asynchronously
// Returns a tea.Cmd that sends progress messages
func (l *AsyncMCPLoader) StartLoading(progressChan chan<- tea.Msg) tea.Cmd {
	return func() tea.Msg {
		l.started = time.Now()
		mcpManager := l.agent.GetMCPManager()

		// Get server names for start message
		serverNames := make([]string, 0, len(l.configs))
		for _, cfg := range l.configs {
			if !cfg.Disabled {
				serverNames = append(serverNames, cfg.Name)
			}
		}

		// If no servers to load, return immediately
		if len(serverNames) == 0 {
			return MCPLoadCompleteMsg{
				Results:  l.results,
				Duration: time.Since(l.started),
			}
		}

		// Send start message
		progressChan <- MCPLoadStartMsg{Servers: serverNames}

		// Load servers in parallel
		var wg sync.WaitGroup

		for _, cfg := range l.configs {
			if cfg.Disabled {
				continue
			}

			wg.Add(1)
			go func(serverCfg config.MCPServerConfig) {
				defer wg.Done()

				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()

				result := MCPServerLoadResult{
					Name:    serverCfg.Name,
					Success: true,
				}

				// Start the server
				if err := mcpManager.StartServer(ctx, serverCfg); err != nil {
					result.Success = false
					result.Error = err
				}

				// Record result
				l.mu.Lock()
				l.results = append(l.results, result)
				l.mu.Unlock()

				// Send progress message
				progressChan <- MCPServerLoadedMsg{Result: result}
			}(cfg)
		}

		// Wait for all servers to finish
		wg.Wait()

		// Discover and register tools
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		toolRegistry := l.agent.GetToolRegistry()
		if err := mcpManager.DiscoverAndRegisterTools(ctx, toolRegistry); err != nil {
			// Log but don't fail - tools might still be partially available
		}

		// Count tools for each successful server
		toolsMap, _ := mcpManager.GetTools(ctx)
		for i := range l.results {
			if l.results[i].Success {
				for _, tool := range toolsMap {
					// Check if tool belongs to this server
					if containsServerName(tool.Name, l.results[i].Name) {
						l.results[i].Tools++
					}
				}
			}
		}

		// Send complete message
		return MCPLoadCompleteMsg{
			Results:  l.results,
			Duration: time.Since(l.started),
		}
	}
}

// containsServerName checks if a tool name contains the server name
func containsServerName(toolName, serverName string) bool {
	// Tool names are formatted as mcp__<serverName>__<toolName>
	prefix := "mcp__" + serverName + "__"
	return len(toolName) > len(prefix) && toolName[:len(prefix)] == prefix
}

// StartMCPLoadingAsync starts MCP loading asynchronously and returns commands
func StartMCPLoadingAsync(agentInstance *agent.SmartOpsAgent, progressChan chan tea.Msg) tea.Cmd {
	if agentInstance == nil {
		return nil
	}

	cfg := agentInstance.GetConfig()
	if len(cfg.MCPServers) == 0 {
		return nil
	}

	loader := NewAsyncMCPLoader(agentInstance, cfg.MCPServers)
	return loader.StartLoading(progressChan)
}

// ListenMCPProgress listens for MCP loading progress messages
func ListenMCPProgress(progressChan <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-progressChan
		if !ok {
			return nil
		}
		return msg
	}
}
