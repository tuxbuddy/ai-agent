package ui

import (
	"context"
	"fmt"
	"strings"

	"github.com/tuxbuddy/tuxai-agent/internal/agent"
	"github.com/tuxbuddy/tuxai-agent/internal/config"
	"github.com/tuxbuddy/tuxai-agent/internal/platform"

	"github.com/charmbracelet/lipgloss"
)

var (
	// Welcome message styles
	WelcomeHeaderStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("39"))

	WelcomeSectionStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("214")).
				Bold(true)

	WelcomeItemStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("252")).
				PaddingLeft(2)

	WelcomeSubItemStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("246")).
				PaddingLeft(4)

	WelcomeHintStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("240")).
				Italic(true).
				PaddingLeft(2)

	WelcomeWarningStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("208")).
				PaddingLeft(2)

	WelcomeErrorStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("196")).
				PaddingLeft(2)

	WelcomeSuccessStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("82")).
				PaddingLeft(2)

	WelcomeCodeStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("117")).
				Background(lipgloss.Color("236")).
				Padding(0, 1)
)

// GenerateWelcomeMessage generates a welcome message with agent information
func GenerateWelcomeMessage(agentInstance *agent.SmartOpsAgent) string {
	if agentInstance == nil {
		return generateBasicWelcome()
	}

	var welcome strings.Builder

	// Header
	welcome.WriteString(WelcomeHeaderStyle.Render(fmt.Sprintf("%s - AI-Powered Terminal", platform.AgentDescription)))
	welcome.WriteString("\n\n")

	// Get configuration
	cfg := agentInstance.GetConfig()

	// LLM Configuration Section - Show first
	welcome.WriteString(WelcomeSectionStyle.Render(">> LLM Configuration"))
	welcome.WriteString("\n")
	llmInfo := formatLLMProvider(cfg)
	welcome.WriteString(WelcomeItemStyle.Render(llmInfo))
	welcome.WriteString("\n")

	// Tools Summary - count built-in, MCP, and sub-agent tools separately
	subAgentManager := agentInstance.GetSubAgentManager()
	var subAgentCount int
	var subAgentMCPTools int
	subAgentNames := make(map[string]bool)

	if subAgentManager != nil {
		subAgents := subAgentManager.List()
		subAgentCount = len(subAgents)
		for _, sa := range subAgents {
			def := sa.GetDefinition()
			subAgentNames[def.Name] = true
			// Count MCP tools within sub-agents (mcp__ prefix indicates MCP tool)
			for _, tool := range sa.GetTools() {
				if strings.HasPrefix(tool.Name, "mcp__") {
					subAgentMCPTools++
				}
			}
		}
	}

	// Count main agent tools (excluding sub-agent entry tools)
	mcpManager := agentInstance.GetMCPManager()
	allTools := agentInstance.GetTools()
	builtInTools := 0
	mcpTools := 0
	for _, tool := range allTools {
		// Skip sub-agent entry tools
		if subAgentNames[tool.Name] {
			continue
		}
		// MCP tools have mcp__ prefix
		if strings.HasPrefix(tool.Name, "mcp__") {
			mcpTools++
		} else {
			builtInTools++
		}
	}

	// Total MCP tools = main agent MCP + sub-agent MCP
	totalMCPTools := mcpTools + subAgentMCPTools
	totalTools := builtInTools + totalMCPTools

	welcome.WriteString(WelcomeItemStyle.Render(fmt.Sprintf("  Sub-Agents: %d | Tools: %d (Built-in %d + MCP %d)",
		subAgentCount, totalTools, builtInTools, totalMCPTools)))
	welcome.WriteString("\n")

	// Show MCP servers configuration (MCP loads asynchronously)
	configuredMCPServers := 0
	for _, srv := range cfg.MCPServers {
		if !srv.Disabled {
			configuredMCPServers++
		}
	}
	if configuredMCPServers > 0 {
		// Show configured servers (they will load asynchronously)
		var serverNames []string
		for _, srv := range cfg.MCPServers {
			if !srv.Disabled {
				serverNames = append(serverNames, srv.Name)
			}
		}
		serverList := strings.Join(serverNames, ", ")
		welcome.WriteString(WelcomeSubItemStyle.Render(fmt.Sprintf("  MCP Servers: %s (loading...)", serverList)))
		welcome.WriteString("\n")
	} else {
		// Check if any servers are already connected (for backward compatibility)
		var mcpServerCount int
		if mcpManager != nil {
			mcpServerCount = len(mcpManager.ListServers())
		}
		if mcpServerCount > 0 {
			servers := mcpManager.ListServers()
			serverList := strings.Join(servers, ", ")
			welcome.WriteString(WelcomeSubItemStyle.Render(fmt.Sprintf("  MCP Servers: %s", serverList)))
			welcome.WriteString("\n")

			// Show tool count
			ctx := context.Background()
			toolsMap, err := mcpManager.GetTools(ctx)
			if err == nil && len(toolsMap) > 0 {
				welcome.WriteString(WelcomeSubItemStyle.Render(fmt.Sprintf("  -> %d tools available", len(toolsMap))))
				welcome.WriteString("\n")
			}
		}
	}

	// Initialization Warnings Section (if any)
	initWarnings := agentInstance.GetInitWarnings()
	if len(initWarnings) > 0 {
		welcome.WriteString("\n")
		welcome.WriteString(WelcomeSectionStyle.Render(">> Warnings"))
		welcome.WriteString("\n")
		for _, w := range initWarnings {
			var style lipgloss.Style
			var prefix string
			if w.IsError {
				style = WelcomeErrorStyle
				prefix = "✗"
			} else {
				style = WelcomeWarningStyle
				prefix = "!"
			}
			msg := fmt.Sprintf("  %s [%s] %s: %s", prefix, w.Component, w.Name, w.Message)
			welcome.WriteString(style.Render(msg))
			welcome.WriteString("\n")
		}
	}

	// Quick Start Section
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeSectionStyle.Render(">> Quick Start"))
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeItemStyle.Render("  # <query>    Ask AI Agent to help"))
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeItemStyle.Render("  Ctrl+A       Toggle Agent/Shell mode"))
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeItemStyle.Render("  " + CmdHelp + "        Show all commands"))
	welcome.WriteString("\n")

	// Session Management Section
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeSectionStyle.Render(">> Session"))
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeItemStyle.Render("  " + CmdNew + "         Start new session"))
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeItemStyle.Render("  " + CmdHistory + "     Browse session history"))
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeItemStyle.Render("  " + CmdClear + "       Clear screen (keep session)"))
	welcome.WriteString("\n")

	// Shortcuts hint
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeHintStyle.Render("Shortcuts: Ctrl+E Expand | Ctrl+D Quit | Drag to select & auto-copy"))
	welcome.WriteString("\n")

	return welcome.String()
}

// generateBasicWelcome generates a basic welcome message when agent is not available
func generateBasicWelcome() string {
	var welcome strings.Builder

	// Header
	welcome.WriteString(WelcomeHeaderStyle.Render(fmt.Sprintf("%s - AI-Powered Terminal", platform.AgentDescription)))
	welcome.WriteString("\n\n")

	// Warning about missing config
	welcome.WriteString(WelcomeWarningStyle.Render("! Agent not initialized - config file not found or invalid"))
	welcome.WriteString("\n\n")

	// Config hint
	welcome.WriteString(WelcomeSectionStyle.Render(">> Configuration"))
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeItemStyle.Render(fmt.Sprintf("  Config dir:  /etc/%s/", platform.ConfigDirName)))
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeItemStyle.Render(fmt.Sprintf("  Config file: /etc/%s/config.json", platform.ConfigDirName)))
	welcome.WriteString("\n\n")

	// Quick start guide
	welcome.WriteString(generateQuickStartSection())

	// Usage Hints
	welcome.WriteString(WelcomeHintStyle.Render("Restart after configuration | Shell commands work normally | Ctrl+D to quit"))
	welcome.WriteString("\n")

	return welcome.String()
}

// GenerateConfigErrorWelcome generates a welcome message with configuration error details
func GenerateConfigErrorWelcome(err error) string {
	var welcome strings.Builder

	// Header
	welcome.WriteString(WelcomeHeaderStyle.Render(fmt.Sprintf("%s - AI-Powered Terminal", platform.AgentDescription)))
	welcome.WriteString("\n\n")

	// Error section
	welcome.WriteString(WelcomeSectionStyle.Render(">> Configuration Error"))
	welcome.WriteString("\n")

	// Check if it's a ConfigError with detailed information
	if configErr, ok := err.(*config.ConfigError); ok {
		welcome.WriteString(WelcomeErrorStyle.Render(fmt.Sprintf("✗ %s", configErr.Message)))
		welcome.WriteString("\n")

		if configErr.Details != "" {
			welcome.WriteString(WelcomeItemStyle.Render(fmt.Sprintf("  Details: %s", configErr.Details)))
			welcome.WriteString("\n")
		}

		if configErr.Suggestion != "" {
			welcome.WriteString("\n")
			welcome.WriteString(WelcomeSectionStyle.Render(">> Solution"))
			welcome.WriteString("\n")
			// Format suggestion with proper indentation
			lines := strings.Split(configErr.Suggestion, "\n")
			for _, line := range lines {
				if strings.TrimSpace(line) != "" {
					welcome.WriteString(WelcomeItemStyle.Render(line))
				}
				welcome.WriteString("\n")
			}
		}
	} else {
		// Generic error
		welcome.WriteString(WelcomeErrorStyle.Render(fmt.Sprintf("✗ %v", err)))
		welcome.WriteString("\n\n")

		// Show quick start guide for generic errors
		welcome.WriteString(generateQuickStartSection())
	}

	// Usage Hints
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeHintStyle.Render("Restart after configuration | Shell commands work normally | Ctrl+D to quit"))
	welcome.WriteString("\n")

	return welcome.String()
}

// generateQuickStartSection generates the quick start guide section
func generateQuickStartSection() string {
	var sb strings.Builder

	sb.WriteString(WelcomeSectionStyle.Render(">> Quick Start"))
	sb.WriteString("\n")

	sb.WriteString(WelcomeItemStyle.Render("Create config file to get started:"))
	sb.WriteString("\n")
	sb.WriteString(WelcomeSubItemStyle.Render(fmt.Sprintf("Path: /etc/%s/config.json", platform.ConfigDirName)))
	sb.WriteString("\n")
	sb.WriteString(WelcomeSubItemStyle.Render(`Example: {"active_provider":"deepseek","providers":{"deepseek":{"api_key":"your-key"}}}`))
	sb.WriteString("\n\n")

	return sb.String()
}

// formatLLMProvider formats the LLM provider information
func formatLLMProvider(cfg *config.AgentConfig) string {
	llmConfig, err := cfg.GetActiveConfig()
	if err != nil {
		return fmt.Sprintf("Provider: %s (not configured)", cfg.ActiveProvider)
	}

	model := llmConfig.Model
	if model == "" {
		model = "default"
	}

	// Use provider type as display name
	providerName := string(cfg.ActiveProvider)

	return fmt.Sprintf("Provider: %s | Model: %s | Temp: %.1f",
		providerName, model, llmConfig.Temperature)
}

// GenerateMockWelcomeMessage generates a welcome message for mock/demo mode
func GenerateMockWelcomeMessage() string {
	var welcome strings.Builder

	// Header
	welcome.WriteString(WelcomeHeaderStyle.Render(fmt.Sprintf("%s - AI-Powered Terminal", platform.AgentDescription)))
	welcome.WriteString("\n\n")

	// Quick Start Section
	welcome.WriteString(WelcomeSectionStyle.Render(">> Quick Start"))
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeItemStyle.Render("  # <query>    Ask AI Agent to help"))
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeItemStyle.Render("  Ctrl+A       Toggle Agent/Shell mode"))
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeItemStyle.Render("  " + CmdHelp + "        Show all commands"))
	welcome.WriteString("\n\n")

	// Session Management Section
	welcome.WriteString(WelcomeSectionStyle.Render(">> Session"))
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeItemStyle.Render("  " + CmdNew + "         Start new session"))
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeItemStyle.Render("  " + CmdHistory + "     Browse session history"))
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeItemStyle.Render("  " + CmdClear + "       Clear screen (keep session)"))
	welcome.WriteString("\n\n")

	// Config Info
	welcome.WriteString(WelcomeSectionStyle.Render(">> Configuration"))
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeItemStyle.Render("Provider: hunyuan | Model: hunyuan-trubos | Temp: 0.7"))
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeItemStyle.Render("  MCP: 2 | Sub-Agents: 3 | Tools: 20 (Built-in 12 + MCP 8)"))
	welcome.WriteString("\n")
	welcome.WriteString(WelcomeSubItemStyle.Render("  MCP Servers: filesystem-server, git-server"))
	welcome.WriteString("\n\n")

	// Shortcuts
	welcome.WriteString(WelcomeHintStyle.Render("Shortcuts: Ctrl+E Expand | Ctrl+D Quit | Drag to select & auto-copy"))
	welcome.WriteString("\n")

	return welcome.String()
}
