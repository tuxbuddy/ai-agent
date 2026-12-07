package ui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/agent/subagent"
	"github.com/tuxbuddy/tuxai-agent/internal/config"
	"github.com/tuxbuddy/tuxai-agent/internal/platform"
	"github.com/tuxbuddy/tuxai-agent/internal/skills"
	"github.com/tuxbuddy/tuxai-agent/internal/tools"

	"github.com/charmbracelet/lipgloss"
)

// =====================================================
// Styles - Reusable style definitions
// =====================================================

// commandStyles holds common styles used in command output rendering
type commandStyles struct {
	header       lipgloss.Style
	subHeader    lipgloss.Style
	serverName   lipgloss.Style
	connected    lipgloss.Style
	disconnected lipgloss.Style
	disabled     lipgloss.Style
	dim          lipgloss.Style
	toolName     lipgloss.Style
	toolDesc     lipgloss.Style
	enabled      lipgloss.Style
	success      lipgloss.Style
}

// newCommandStyles creates a new set of command styles
func newCommandStyles() commandStyles {
	return commandStyles{
		header:       lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39")),
		subHeader:    lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("147")),
		serverName:   lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("147")),
		connected:    lipgloss.NewStyle().Foreground(lipgloss.Color("82")),
		disconnected: lipgloss.NewStyle().Foreground(lipgloss.Color("196")),
		disabled:     lipgloss.NewStyle().Foreground(lipgloss.Color("241")),
		dim:          lipgloss.NewStyle().Foreground(lipgloss.Color("246")),
		toolName:     lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("220")),
		toolDesc:     lipgloss.NewStyle().Foreground(lipgloss.Color("251")),
		enabled:      lipgloss.NewStyle().Foreground(lipgloss.Color("82")),
		success:      lipgloss.NewStyle().Foreground(lipgloss.Color("82")),
	}
}

// =====================================================
// MCP Commands - Simplified
// =====================================================

// handleMCPCommand handles /mcp commands
func (m *Model) handleMCPCommand(args []string) {
	if m.agent == nil {
		m.showInfoBlock("Agent not initialized")
		return
	}

	if len(args) == 0 {
		m.showMCPStatus(nil)
		return
	}

	switch subCmd := strings.ToLower(args[0]); subCmd {
	case "list", "ls", "status":
		m.showMCPStatus(args[1:])
	case "reload":
		m.reloadMCP(args[1:])
	case "config":
		m.showMCPEditor()
	default:
		m.showMCPStatus(args)
	}
}

// showMCPEditor shows the MCP configuration editor
func (m *Model) showMCPEditor() {
	if m.mcpEditor == nil {
		m.mcpEditor = NewMCPEditor()
	}

	cfg := m.agent.GetConfig()
	m.mcpEditor.SetSize(m.width, m.height-4)
	m.mcpEditor.Show(cfg, m.configPath)
}

// =====================================================
// Text Processing Helpers
// =====================================================

// argsSeparators defines possible separators for Args section in docstrings
var argsSeparators = []string{"\n\nArgs:", "\nArgs:", "Args:"}

// parseArgsFromDescription parses argument descriptions from docstring format
// e.g., "Args:\n    city: Name of the city" -> map["city"] = "Name of the city"
func parseArgsFromDescription(desc string) map[string]string {
	result := make(map[string]string)
	argsIdx := findArgsSectionIndex(desc)
	if argsIdx == -1 {
		return result
	}

	for _, line := range strings.Split(desc[argsIdx:], "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if argName, argDesc := parseArgLine(line); argName != "" && argDesc != "" {
			result[argName] = argDesc
		}
	}
	return result
}

// findArgsSectionIndex finds the start index of Args section in description
func findArgsSectionIndex(desc string) int {
	for _, sep := range argsSeparators {
		if idx := strings.Index(desc, sep); idx != -1 {
			return idx + len(sep)
		}
	}
	return -1
}

// parseArgLine parses a single argument line like "argName (type): description"
func parseArgLine(line string) (name, desc string) {
	colonIdx := strings.Index(line, ":")
	if colonIdx == -1 {
		return "", ""
	}
	argPart := strings.TrimSpace(line[:colonIdx])
	// Remove type annotation if present, e.g., "city (str)" -> "city"
	if parenIdx := strings.Index(argPart, "("); parenIdx != -1 {
		argPart = strings.TrimSpace(argPart[:parenIdx])
	}
	return argPart, strings.TrimSpace(line[colonIdx+1:])
}

// stripArgsSection removes the Args section from a description
func stripArgsSection(desc string) string {
	for _, sep := range argsSeparators {
		if idx := strings.Index(desc, sep); idx != -1 {
			return strings.TrimSpace(desc[:idx])
		}
	}
	return desc
}

// dedentText removes common leading whitespace from all lines
// This normalizes text that may have inconsistent indentation (e.g., Python docstrings)
// It skips the first line when calculating minimum indent, as docstrings often have
// the first line unindented while subsequent lines are indented.
func dedentText(text string) string {
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	if len(lines) <= 1 {
		return text
	}

	// Find minimum indentation from lines after the first (ignoring empty lines)
	// This handles Python docstring format where first line has no indent
	minIndent := -1
	for i := 1; i < len(lines); i++ {
		line := lines[i]
		if strings.TrimSpace(line) == "" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if minIndent == -1 || indent < minIndent {
			minIndent = indent
		}
	}

	if minIndent <= 0 {
		return text
	}

	// Remove common indentation from all lines except the first
	for i := 1; i < len(lines); i++ {
		line := lines[i]
		if strings.TrimSpace(line) == "" {
			lines[i] = ""
		} else if len(line) >= minIndent {
			lines[i] = line[minIndent:]
		}
	}
	return strings.Join(lines, "\n")
}

// indentText adds a prefix to each line of text
// This ensures proper alignment for multi-line content
func indentText(text, indent string) string {
	if text == "" {
		return ""
	}
	// First dedent to normalize, then apply new indent
	text = dedentText(text)
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if line != "" {
			lines[i] = indent + line
		}
	}
	return strings.Join(lines, "\n")
}

// =====================================================
// MCP Tool Info Types and Helpers
// =====================================================

// mcpToolInfo holds information about an MCP tool
type mcpToolInfo struct {
	Name        string
	Description string
	Parameters  map[string]interface{}
	ArgDescs    map[string]string
}

// groupToolsByServer groups tools by their server name
func groupToolsByServer(toolList []*tools.Tool) map[string][]mcpToolInfo {
	result := make(map[string][]mcpToolInfo)
	for _, t := range toolList {
		parts := strings.Split(t.Name, "__")
		if len(parts) >= 3 {
			serverName := parts[1]
			result[serverName] = append(result[serverName], mcpToolInfo{
				Name:        parts[2],
				Description: t.Description,
				Parameters:  t.Parameters,
				ArgDescs:    parseArgsFromDescription(t.Description),
			})
		}
	}
	return result
}

// renderToolDetails renders detailed tool information
func (s commandStyles) renderToolDetails(sb *strings.Builder, tools []mcpToolInfo, baseIndent string) {
	sort.Slice(tools, func(i, j int) bool {
		return tools[i].Name < tools[j].Name
	})

	for _, tool := range tools {
		sb.WriteString(fmt.Sprintf("%s%s\n", baseIndent, s.toolName.Render(tool.Name)))
		s.renderToolDescription(sb, tool, baseIndent+"  ")
		s.renderToolArgs(sb, tool, baseIndent+"  ")
	}
}

// renderToolDescription renders the tool description with proper indentation
func (s commandStyles) renderToolDescription(sb *strings.Builder, tool mcpToolInfo, contentIndent string) {
	if tool.Description == "" {
		return
	}
	desc := stripArgsSection(tool.Description)
	if desc == "" {
		return
	}
	// Apply indent to each line of description
	indentedDesc := indentText(desc, contentIndent)
	sb.WriteString(s.toolDesc.Render(indentedDesc))
	sb.WriteString("\n")
}

// renderToolArgs renders tool arguments with proper indentation
func (s commandStyles) renderToolArgs(sb *strings.Builder, tool mcpToolInfo, contentIndent string) {
	props, ok := tool.Parameters["properties"].(map[string]interface{})
	if !ok || len(props) == 0 {
		return
	}

	sb.WriteString(fmt.Sprintf("%s%s\n", contentIndent, s.dim.Render("Args:")))

	argIndent := contentIndent + "  "
	argNames := sortedKeys(props)
	for _, argName := range argNames {
		argType, argDesc := extractArgInfo(props[argName], tool.ArgDescs[argName])
		argLine := formatArgLine(argName, argType, argDesc)
		// Apply indent to each line of the argument description
		indentedArg := indentText(argLine, argIndent)
		sb.WriteString(s.dim.Render(indentedArg))
		sb.WriteString("\n")
	}
}

// formatArgLine formats a single argument line
func formatArgLine(name, argType, desc string) string {
	if desc != "" {
		return fmt.Sprintf("%s (%s): %s", name, argType, desc)
	}
	return fmt.Sprintf("%s (%s)", name, argType)
}

// extractArgInfo extracts type and description from argument info
func extractArgInfo(argInfo interface{}, fallbackDesc string) (argType, argDesc string) {
	argType = "any"
	if info, ok := argInfo.(map[string]interface{}); ok {
		if t, ok := info["type"].(string); ok {
			argType = t
		}
		if d, ok := info["description"].(string); ok {
			argDesc = d
		}
	}
	if argDesc == "" {
		argDesc = fallbackDesc
	}
	return
}

// sortedKeys returns sorted keys from a map
func sortedKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// =====================================================
// MCP Status Display
// =====================================================

// showMCPStatus shows combined MCP status (servers + tools)
func (m *Model) showMCPStatus(serverFilter []string) {
	mcpManager := m.agent.GetMCPManager()
	if mcpManager == nil {
		m.showInfoBlock("MCP manager not available")
		return
	}

	cfg := m.agent.GetConfig()
	connectedSet := makeConnectedSet(mcpManager.ListServers())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tools, _ := mcpManager.GetTools(ctx)
	toolsByServer := groupToolsByServer(tools)

	styles := newCommandStyles()

	if len(serverFilter) > 0 && serverFilter[0] != "" {
		// Single server details - not collapsible
		var sb strings.Builder
		m.renderServerDetails(&sb, styles, cfg, connectedSet, toolsByServer, serverFilter[0])
		m.showInfoBlock(sb.String())
	} else {
		// Server list - collapsible with two views
		collapsedView := m.renderMCPCollapsedView(styles, cfg, connectedSet, toolsByServer)
		expandedView := m.renderMCPExpandedView(styles, cfg, connectedSet, toolsByServer)
		m.showCollapsibleInfoBlockWithViews(collapsedView, expandedView)
	}
}

// renderMCPCollapsedView renders the collapsed (summary) view of MCP status
func (m *Model) renderMCPCollapsedView(styles commandStyles, cfg *config.AgentConfig, connectedSet map[string]bool, toolsByServer map[string][]mcpToolInfo) string {
	var sb strings.Builder

	sb.WriteString(styles.header.Render("MCP Servers"))
	sb.WriteString("\n\n")

	totalTools := 0
	connectedCount := 0
	for _, serverCfg := range cfg.MCPServers {
		if serverCfg.Disabled {
			continue
		}
		serverTools := toolsByServer[serverCfg.Name]
		totalTools += len(serverTools)
		if connectedSet[serverCfg.Name] {
			connectedCount++
		}
	}

	// Summary line
	enabledCount := 0
	for _, srv := range cfg.MCPServers {
		if !srv.Disabled {
			enabledCount++
		}
	}
	sb.WriteString(fmt.Sprintf("Servers: %d connected / %d enabled | Tools: %d total\n\n", connectedCount, enabledCount, totalTools))

	// Server list with type and tools
	for _, serverCfg := range cfg.MCPServers {
		if serverCfg.Disabled {
			sb.WriteString(styles.disabled.Render(fmt.Sprintf("[Disabled] %s", serverCfg.Name)))
			sb.WriteString("\n")
			continue
		}

		status, statusStyle := getServerStatus(serverCfg.Disabled, connectedSet[serverCfg.Name], styles)
		sb.WriteString(styles.serverName.Render(serverCfg.Name))
		sb.WriteString("\n")
		sb.WriteString(fmt.Sprintf("  Status: %s \n  Type: %s\n", statusStyle.Render(status), getServerType(serverCfg)))

		// Show tool names in collapsed view
		serverTools := toolsByServer[serverCfg.Name]
		if len(serverTools) > 0 {
			toolNames := make([]string, len(serverTools))
			for i, tool := range serverTools {
				toolNames[i] = tool.Name
			}
			sort.Strings(toolNames)
			sb.WriteString(fmt.Sprintf("  Tools (%d): %s\n", len(serverTools), strings.Join(toolNames, ", ")))
		} else {
			sb.WriteString("  Tools (0): none\n")
		}
		sb.WriteString("\n")
	}

	sb.WriteString(styles.dim.Render("Ctrl+E to toggle | " + CmdMCP + " <server> for details\n"))

	return sb.String()
}

// renderMCPExpandedView renders the expanded (detailed) view of MCP status
func (m *Model) renderMCPExpandedView(styles commandStyles, cfg *config.AgentConfig, connectedSet map[string]bool, toolsByServer map[string][]mcpToolInfo) string {
	var sb strings.Builder

	sb.WriteString(styles.header.Render("MCP Servers"))
	sb.WriteString("\n\n")

	totalTools := 0
	for _, serverCfg := range cfg.MCPServers {
		if serverCfg.Disabled {
			sb.WriteString(styles.disabled.Render(fmt.Sprintf("[Disabled] %s", serverCfg.Name)))
			sb.WriteString("\n\n")
			continue
		}

		sb.WriteString(styles.serverName.Render(serverCfg.Name))
		sb.WriteString("\n")

		status, statusStyle := getServerStatus(serverCfg.Disabled, connectedSet[serverCfg.Name], styles)
		sb.WriteString(fmt.Sprintf("  Status: %s\n", statusStyle.Render(status)))
		sb.WriteString(fmt.Sprintf("  Type:   %s\n", getServerType(serverCfg)))

		serverTools := toolsByServer[serverCfg.Name]
		totalTools += len(serverTools)

		// Show full tool details in expanded view
		if len(serverTools) > 0 {
			sb.WriteString(fmt.Sprintf("  Tools (%d):\n", len(serverTools)))
			styles.renderToolDetails(&sb, serverTools, "    ")
		} else {
			sb.WriteString("  Tools (0): none\n")
		}
		sb.WriteString("\n")
	}

	sb.WriteString(fmt.Sprintf("Total: %d servers, %d tools\n", len(cfg.MCPServers), totalTools))
	sb.WriteString(styles.dim.Render("Ctrl+E to toggle | " + CmdMCP + " <server> for details\n"))

	return sb.String()
}

// makeConnectedSet creates a set of connected server names
func makeConnectedSet(servers []string) map[string]bool {
	set := make(map[string]bool)
	for _, name := range servers {
		set[name] = true
	}
	return set
}

// renderServerDetails renders detailed info for a specific server
func (m *Model) renderServerDetails(sb *strings.Builder, styles commandStyles, cfg *config.AgentConfig, connectedSet map[string]bool, toolsByServer map[string][]mcpToolInfo, serverName string) {
	for _, serverCfg := range cfg.MCPServers {
		if serverCfg.Name != serverName {
			continue
		}

		sb.WriteString(styles.header.Render(fmt.Sprintf("MCP Server: %s", serverCfg.Name)))
		sb.WriteString("\n\n")

		// Status
		status, statusStyle := getServerStatus(serverCfg.Disabled, connectedSet[serverCfg.Name], styles)
		sb.WriteString(fmt.Sprintf("Status:  %s\n", statusStyle.Render(status)))

		// Type
		sb.WriteString(fmt.Sprintf("Type:    %s\n", getServerType(serverCfg)))

		// Command or URL
		if serverCfg.Command != "" {
			cmd := serverCfg.Command
			if len(serverCfg.Args) > 0 {
				cmd += " " + strings.Join(serverCfg.Args, " ")
			}
			sb.WriteString(fmt.Sprintf("Command: %s\n", cmd))
		}
		if serverCfg.URL != "" {
			sb.WriteString(fmt.Sprintf("URL:     %s\n", serverCfg.URL))
		}

		// Tools
		serverTools := toolsByServer[serverCfg.Name]
		sb.WriteString(fmt.Sprintf("\nTools (%d):\n", len(serverTools)))
		if len(serverTools) > 0 {
			styles.renderToolDetails(sb, serverTools, "  ")
		} else {
			sb.WriteString("  (no tools available)\n")
		}
		return
	}

	sb.WriteString(fmt.Sprintf("Server '%s' not found\n", serverName))
}

// getServerStatus returns status text and style for a server
func getServerStatus(disabled, connected bool, styles commandStyles) (string, lipgloss.Style) {
	if disabled {
		return "Disabled", styles.disabled
	}
	if connected {
		return "Connected", styles.connected
	}
	return "Disconnected", styles.disconnected
}

// getServerType returns the server type string
func getServerType(serverCfg config.MCPServerConfig) string {
	if serverCfg.Type != "" {
		return serverCfg.Type
	}
	if serverCfg.URL != "" {
		return "sse"
	}
	return "stdio"
}

// =====================================================
// MCP Reload
// =====================================================

// reloadMCP reloads MCP servers
func (m *Model) reloadMCP(args []string) {
	if m.agent == nil {
		m.showInfoBlock("Agent not initialized")
		return
	}

	m.setNotification("Reloading MCP servers...", "loading")

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		if err := m.agent.ReloadConfig(); err != nil {
			m.setNotification(fmt.Sprintf("Failed to reload config: %v", err), "error")
			return
		}

		mcpManager := m.agent.GetMCPManager()
		cfg := m.agent.GetConfig()

		if len(args) > 0 {
			m.reloadSingleMCPServer(ctx, mcpManager, cfg, args[0])
		} else {
			m.reloadAllMCPServers(ctx, mcpManager, cfg)
		}
	}()
}

// reloadSingleMCPServer reloads a specific MCP server
func (m *Model) reloadSingleMCPServer(ctx context.Context, mcpManager mcpServerReloader, cfg *config.AgentConfig, serverName string) {
	if err := mcpManager.StopServer(serverName); err != nil {
		m.setNotification(fmt.Sprintf("Failed to stop %s: %v", serverName, err), "error")
		return
	}

	for _, serverCfg := range cfg.MCPServers {
		if serverCfg.Name == serverName && !serverCfg.Disabled {
			if err := mcpManager.StartServer(ctx, serverCfg); err != nil {
				m.setNotification(fmt.Sprintf("Failed to start %s: %v", serverName, err), "error")
				return
			}
			break
		}
	}
	m.setNotification(fmt.Sprintf("Reloaded MCP server: %s", serverName), "success")
}

// mcpServerReloader defines the interface for reloading MCP servers
type mcpServerReloader interface {
	StopServer(string) error
	StartServer(context.Context, config.MCPServerConfig) error
	StopAll() error
	DiscoverAndRegisterTools(context.Context, *tools.Registry) error
}

// reloadAllMCPServers reloads all MCP servers
func (m *Model) reloadAllMCPServers(ctx context.Context, mcpManager mcpServerReloader, cfg *config.AgentConfig) {
	if err := mcpManager.StopAll(); err != nil {
		m.logger.Warn("Error stopping MCP servers: %v", err)
	}

	successCount, failCount := 0, 0
	for _, serverCfg := range cfg.MCPServers {
		if serverCfg.Disabled {
			continue
		}
		if err := mcpManager.StartServer(ctx, serverCfg); err != nil {
			m.logger.Warn("Failed to start MCP server %s: %v", serverCfg.Name, err)
			failCount++
		} else {
			successCount++
		}
	}

	if err := mcpManager.DiscoverAndRegisterTools(ctx, m.agent.GetToolRegistry()); err != nil {
		m.logger.Warn("Failed to re-register MCP tools: %v", err)
	}

	if failCount > 0 {
		m.setNotification(fmt.Sprintf("MCP reload: %d succeeded, %d failed", successCount, failCount), "warning")
	} else {
		m.setNotification(fmt.Sprintf("MCP reload complete: %d servers", successCount), "success")
	}
}

// =====================================================
// SubAgents Commands
// =====================================================

// handleSubagentsCommand handles /subagents commands
func (m *Model) handleSubagentsCommand(args []string) {
	if m.agent == nil {
		m.showInfoBlock("Agent not initialized")
		return
	}

	if len(args) == 0 {
		m.showSubagentsList()
		return
	}

	switch subCmd := strings.ToLower(args[0]); subCmd {
	case "list", "ls", "status":
		m.showSubagentsList()
	case "show":
		if len(args) > 1 {
			m.showSubagentDetails(args[1])
		} else {
			m.showInfoBlock("Usage: /subagents show <name>")
		}
	case "reload":
		m.reloadSubAgents()
	case "config":
		m.showSubagentsEditor()
	default:
		m.showSubagentDetails(args[0])
	}
}

// showSubagentsEditor shows the SubAgents configuration page (form mode)
func (m *Model) showSubagentsEditor() {
	if m.subagentsConfigPage == nil {
		m.subagentsConfigPage = NewSubAgentsConfigPage()
	}

	m.subagentsConfigPage.SetSize(m.width, m.height-4)
	m.subagentsConfigPage.Show()
}

// reloadSubAgents reloads all sub-agents from configuration
func (m *Model) reloadSubAgents() {
	if m.agent == nil {
		m.showInfoBlock("Agent not initialized")
		return
	}

	m.setNotification("Reloading sub-agents...", "loading")

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		if err := m.agent.ReloadSubAgents(ctx); err != nil {
			m.setNotification(fmt.Sprintf("Failed to reload sub-agents: %v", err), "error")
			return
		}

		count := m.agent.GetSubAgentManager().Count()
		m.setNotification(fmt.Sprintf("Sub-agents reloaded: %d agents", count), "success")
	}()
}

// showSubagentsList shows list of sub-agents with collapsible view
func (m *Model) showSubagentsList() {
	subAgentManager := m.agent.GetSubAgentManager()
	if subAgentManager == nil {
		m.showInfoBlock("SubAgent manager not available")
		return
	}

	agents := subAgentManager.List()
	styles := newCommandStyles()

	if len(agents) == 0 {
		var sb strings.Builder
		sb.WriteString(styles.header.Render("Sub-Agents"))
		sb.WriteString("\n\n")
		sb.WriteString("  No sub-agents configured\n")
		sb.WriteString(styles.dim.Render("  Use " + CmdSubagents + " " + SubCmdConfig + " to add sub-agents\n"))
		m.showInfoBlock(sb.String())
		return
	}

	// Render collapsible views
	collapsedView := m.renderSubagentsCollapsedView(styles, agents)
	expandedView := m.renderSubagentsExpandedView(styles, agents)
	m.showCollapsibleInfoBlockWithViews(collapsedView, expandedView)
}

// renderSubagentsCollapsedView renders the collapsed (summary) view of sub-agents
func (m *Model) renderSubagentsCollapsedView(styles commandStyles, agents []*subagent.SubAgent) string {
	var sb strings.Builder

	sb.WriteString(styles.header.Render("Sub-Agents"))
	sb.WriteString("\n\n")

	// Summary line
	totalTools := 0
	for _, agent := range agents {
		totalTools += len(agent.GetDefinition().Tools)
	}
	sb.WriteString(fmt.Sprintf("Agents: %d | Tools: %d total\n\n", len(agents), totalTools))

	// Agent list with basic info
	for _, agent := range agents {
		def := agent.GetDefinition()
		sb.WriteString(styles.serverName.Render(def.Name))
		if def.DisplayName != "" && def.DisplayName != def.Name {
			sb.WriteString(styles.dim.Render(fmt.Sprintf(" (%s)", def.DisplayName)))
		}
		sb.WriteString("\n")

		if def.Description != "" {
			desc := truncateString(def.Description, 60)
			sb.WriteString(fmt.Sprintf("  %s\n", desc))
		}

		// Show tool names in collapsed view
		if len(def.Tools) > 0 {
			toolNames := make([]string, len(def.Tools))
			copy(toolNames, def.Tools)
			sort.Strings(toolNames)
			sb.WriteString(fmt.Sprintf("  Tools (%d): %s\n", len(def.Tools), strings.Join(toolNames, ", ")))
		} else {
			sb.WriteString("  Tools (0): none\n")
		}
		sb.WriteString("\n")
	}

	sb.WriteString(styles.dim.Render("Ctrl+E to toggle | " + CmdSubagents + " <name> for details\n"))

	return sb.String()
}

// renderSubagentsExpandedView renders the expanded (detailed) view of sub-agents
func (m *Model) renderSubagentsExpandedView(styles commandStyles, agents []*subagent.SubAgent) string {
	var sb strings.Builder

	sb.WriteString(styles.header.Render("Sub-Agents"))
	sb.WriteString("\n\n")

	totalTools := 0
	for _, agent := range agents {
		def := agent.GetDefinition()
		totalTools += len(def.Tools)

		sb.WriteString(styles.serverName.Render(def.Name))
		if def.DisplayName != "" && def.DisplayName != def.Name {
			sb.WriteString(styles.dim.Render(fmt.Sprintf(" (%s)", def.DisplayName)))
		}
		sb.WriteString("\n")

		// Full description
		if def.Description != "" {
			sb.WriteString(fmt.Sprintf("  Description: %s\n", def.Description))
		}
		sb.WriteString(fmt.Sprintf("  Max Steps: %d\n", def.MaxSteps))
		if def.Model != "" {
			sb.WriteString(fmt.Sprintf("  Model: %s\n", def.Model))
		}

		// Show full tool details
		if len(def.Tools) > 0 {
			sb.WriteString(fmt.Sprintf("  Tools (%d):\n", len(def.Tools)))
			toolNames := make([]string, len(def.Tools))
			copy(toolNames, def.Tools)
			sort.Strings(toolNames)
			for _, toolName := range toolNames {
				sb.WriteString(fmt.Sprintf("    • %s\n", toolName))
			}
		} else {
			sb.WriteString("  Tools (0): none\n")
		}

		// Show full prompt in expanded view
		if def.SystemPrompt != "" {
			sb.WriteString("  System Prompt:\n")
			m.renderFullPrompt(&sb, styles, def.SystemPrompt)
		}
		sb.WriteString("\n")
	}

	sb.WriteString(fmt.Sprintf("Total: %d agents, %d tools\n", len(agents), totalTools))
	sb.WriteString(styles.dim.Render("Ctrl+E to toggle | " + CmdSubagents + " <name> for details\n"))

	return sb.String()
}

// showSubagentDetails shows details of a specific sub-agent
func (m *Model) showSubagentDetails(name string) {
	subAgentManager := m.agent.GetSubAgentManager()
	if subAgentManager == nil {
		m.showInfoBlock("SubAgent manager not available")
		return
	}

	agent, found := subAgentManager.Get(name)
	if !found {
		m.showInfoBlock(fmt.Sprintf("Sub-agent '%s' not found", name))
		return
	}

	def := agent.GetDefinition()
	styles := newCommandStyles()
	var sb strings.Builder

	sb.WriteString(styles.header.Render(fmt.Sprintf("Sub-Agent: %s", def.Name)))
	sb.WriteString("\n\n")

	if def.DisplayName != "" {
		sb.WriteString(fmt.Sprintf("  Display Name: %s\n", def.DisplayName))
	}
	sb.WriteString(fmt.Sprintf("  Description: %s\n", def.Description))
	sb.WriteString(fmt.Sprintf("  Max Steps: %d\n", def.MaxSteps))
	if def.Model != "" {
		sb.WriteString(fmt.Sprintf("  Model: %s\n", def.Model))
	}

	sb.WriteString(fmt.Sprintf("\n  Tools (%d):\n", len(def.Tools)))
	for _, tool := range def.Tools {
		sb.WriteString(fmt.Sprintf("    • %s\n", tool))
	}

	// Show prompt preview
	if def.SystemPrompt != "" {
		sb.WriteString("\n  System Prompt Preview:\n")
		m.renderPromptPreview(&sb, styles, def.SystemPrompt, 200, 5)
		// sb.WriteString(styles.dim.Render("\n  Use '/subagents prompt " + name + "' to view full prompt\n"))
	}

	m.showInfoBlock(sb.String())
}

// renderPromptPreview renders a truncated preview of a prompt
func (m *Model) renderPromptPreview(sb *strings.Builder, styles commandStyles, prompt string, maxChars, maxLines int) {
	if len(prompt) > maxChars {
		prompt = prompt[:maxChars-3] + "..."
	}
	lines := strings.Split(prompt, "\n")
	for i, line := range lines {
		if i >= maxLines {
			sb.WriteString("    " + styles.dim.Render("...") + "\n")
			break
		}
		// Indentation outside Render to avoid style affecting spacing
		sb.WriteString("    " + styles.dim.Render(line) + "\n")
	}
}

// renderFullPrompt renders the complete prompt with proper indentation
func (m *Model) renderFullPrompt(sb *strings.Builder, styles commandStyles, prompt string) {
	lines := strings.Split(prompt, "\n")
	for _, line := range lines {
		// Indentation outside Render to avoid style affecting spacing
		sb.WriteString("    " + styles.dim.Render(line) + "\n")
	}
}

// showSubagentPrompt shows the system prompt of a sub-agent
func (m *Model) showSubagentPrompt(name string) {
	subAgentManager := m.agent.GetSubAgentManager()
	if subAgentManager == nil {
		m.showInfoBlock("SubAgent manager not available")
		return
	}

	agent, found := subAgentManager.Get(name)
	if !found {
		m.showInfoBlock(fmt.Sprintf("Sub-agent '%s' not found", name))
		return
	}

	def := agent.GetDefinition()
	styles := newCommandStyles()
	var sb strings.Builder

	sb.WriteString(styles.header.Render(fmt.Sprintf("System Prompt: %s", def.Name)))
	sb.WriteString("\n")
	sb.WriteString(strings.Repeat("─", 50))
	sb.WriteString("\n\n")

	if def.SystemPrompt == "" {
		sb.WriteString("(No system prompt configured)")
	} else {
		sb.WriteString(def.SystemPrompt)
	}

	m.showInfoBlock(sb.String())
}

// =====================================================
// Skills Commands
// =====================================================

// handleSkillsCommand handles /skills commands
func (m *Model) handleSkillsCommand(args []string) {
	if m.agent == nil {
		m.showInfoBlock("Agent not initialized")
		return
	}

	skillManager := m.agent.GetSkillManager()
	if skillManager == nil {
		m.showInfoBlock("Skill manager not available")
		return
	}

	if len(args) == 0 {
		m.showSkillsList()
		return
	}

	switch subCmd := strings.ToLower(args[0]); subCmd {
	case "list", "ls":
		m.showSkillsList()
	case "reload":
		m.reloadSkills()
	case "config":
		m.showSkillsConfig()
	case "on":
		// Activate skill: /skills on <name>
		if len(args) < 2 {
			m.showInfoBlock("Usage: " + CmdSkills + " on <skill-name>")
			return
		}
		skillName := args[1]
		if err := skillManager.Activate(skillName); err != nil {
			m.showInfoBlock(fmt.Sprintf("Failed to activate skill: %v", err))
			return
		}
		skill, _ := skillManager.Get(skillName)
		m.setNotification(fmt.Sprintf("Skill '%s' activated", skill.DisplayName), "success")
	case SubCmdOff:
		// Deactivate skill: /skills off <name>
		if len(args) < 2 {
			m.showInfoBlock("Usage: " + CmdSkills + " " + SubCmdOff + " <skill-name>")
			return
		}
		skillName := args[1]
		skillManager.Deactivate(skillName)
		m.setNotification(fmt.Sprintf("Skill '%s' deactivated", skillName), "success")
	default:
		m.showSkillDetails(args[0])
	}
}

// showSkillsList shows list of all skills
func (m *Model) showSkillsList() {
	skillManager := m.agent.GetSkillManager()
	allSkills := skillManager.List()
	styles := newCommandStyles()

	if len(allSkills) == 0 {
		var sb strings.Builder
		sb.WriteString(styles.header.Render("Skills"))
		sb.WriteString("\n\n")
		sb.WriteString("No skills available.\n")
		sb.WriteString(styles.dim.Render(fmt.Sprintf("Skills can be added in ~/.%s/skills/ or .%s/skills/\n",
			platform.ConfigDirName, platform.ProjectConfigDirName)))
		m.showInfoBlock(sb.String())
		return
	}

	var sb strings.Builder
	sb.WriteString(styles.header.Render("Skills"))
	sb.WriteString("\n\n")

	// Group by type
	alwaysSkills := skillManager.ListByType(skills.SkillTypeAlways)
	manualSkills := skillManager.ListByType(skills.SkillTypeManual)
	requestedSkills := skillManager.ListByType(skills.SkillTypeRequested)

	if len(alwaysSkills) > 0 {
		sb.WriteString(styles.subHeader.Render("Always Active"))
		sb.WriteString("\n")
		for _, skill := range alwaysSkills {
			m.renderSkillItem(&sb, styles, skill, skillManager.IsActive(skill.Name))
		}
		sb.WriteString("\n")
	}

	if len(manualSkills) > 0 {
		sb.WriteString(styles.subHeader.Render("Manual (activate with /skills on <name>)"))
		sb.WriteString("\n")
		for _, skill := range manualSkills {
			m.renderSkillItem(&sb, styles, skill, skillManager.IsActive(skill.Name))
		}
		sb.WriteString("\n")
	}

	if len(requestedSkills) > 0 {
		sb.WriteString(styles.subHeader.Render("On-Demand (LLM can invoke via use_skill)"))
		sb.WriteString("\n")
		for _, skill := range requestedSkills {
			m.renderSkillItem(&sb, styles, skill, skillManager.IsActive(skill.Name))
		}
		sb.WriteString("\n")
	}

	sb.WriteString(fmt.Sprintf("Total: %d skills\n", len(allSkills)))
	sb.WriteString(styles.dim.Render(CmdSkills + " <name> for details | " + CmdSkills + " on <name> to activate\n"))

	m.showInfoBlock(sb.String())
}

// renderSkillItem renders a single skill item in the list
func (m *Model) renderSkillItem(sb *strings.Builder, styles commandStyles, skill *skills.Skill, active bool) {
	status := "○"
	if active {
		status = styles.success.Render("●")
	}

	location := ""
	if skill.Location != "" {
		location = styles.dim.Render(fmt.Sprintf(" [%s]", skill.Location))
	}

	// Show name (for invocation) and display name if different
	nameDisplay := styles.toolName.Render(skill.Name)
	if skill.DisplayName != "" && skill.DisplayName != skill.Name {
		nameDisplay = fmt.Sprintf("%s %s", styles.toolName.Render(skill.Name), styles.dim.Render("("+skill.DisplayName+")"))
	}

	sb.WriteString(fmt.Sprintf("  %s %s%s\n", status, nameDisplay, location))
	if skill.Description != "" {
		sb.WriteString(fmt.Sprintf("    %s\n", styles.dim.Render(skill.Description)))
	}
}

// showSkillDetails shows details of a specific skill
func (m *Model) showSkillDetails(name string) {
	skillManager := m.agent.GetSkillManager()
	skill, found := skillManager.Get(name)
	if !found {
		m.showInfoBlock(fmt.Sprintf("Skill '%s' not found", name))
		return
	}

	styles := newCommandStyles()
	var sb strings.Builder

	sb.WriteString(styles.header.Render(fmt.Sprintf("Skill: %s", skill.Name)))
	sb.WriteString("\n\n")

	sb.WriteString(fmt.Sprintf("  Display Name: %s\n", skill.DisplayName))
	sb.WriteString(fmt.Sprintf("  Type: %s\n", skill.Type))
	sb.WriteString(fmt.Sprintf("  Location: %s\n", skill.Location))
	if skill.Description != "" {
		sb.WriteString(fmt.Sprintf("  Description: %s\n", skill.Description))
	}

	if skillManager.IsActive(skill.Name) {
		sb.WriteString(fmt.Sprintf("  Status: %s\n", styles.success.Render("Active")))
	} else {
		sb.WriteString(fmt.Sprintf("  Status: %s\n", styles.dim.Render("Inactive")))
	}

	if len(skill.Tools) > 0 {
		sb.WriteString(fmt.Sprintf("\n  Tools (%d):\n", len(skill.Tools)))
		for _, tool := range skill.Tools {
			sb.WriteString(fmt.Sprintf("    • %s\n", tool))
		}
	}

	// Show prompt preview
	if skill.Prompt != "" {
		sb.WriteString("\n  Prompt Preview:\n")
		m.renderPromptPreview(&sb, styles, skill.Prompt, 300, 8)
	}

	m.showInfoBlock(sb.String())
}

// reloadSkills reloads all skills from configuration
func (m *Model) reloadSkills() {
	if m.agent == nil {
		m.showInfoBlock("Agent not initialized")
		return
	}

	m.setNotification("Reloading skills...", "loading")

	go func() {
		if err := m.agent.ReloadSkills(); err != nil {
			m.setNotification(fmt.Sprintf("Failed to reload skills: %v", err), "error")
			return
		}

		count := len(m.agent.GetSkillManager().GetNames())
		m.setNotification(fmt.Sprintf("Skills reloaded: %d skills", count), "success")
	}()
}

// showSkillsConfig shows skills configuration info
func (m *Model) showSkillsConfig() {
	styles := newCommandStyles()
	var sb strings.Builder

	sb.WriteString(styles.header.Render("Skills Configuration"))
	sb.WriteString("\n\n")

	sb.WriteString("Skills can be configured in the following locations:\n\n")

	sb.WriteString(styles.subHeader.Render("1. User-level skills"))
	sb.WriteString("\n")
	sb.WriteString(fmt.Sprintf("   ~/.%s/skills/<skill-name>/SKILL.md\n", platform.ConfigDirName))
	sb.WriteString(fmt.Sprintf("   ~/.%s/skills/<skill-name>.md\n", platform.ConfigDirName))
	sb.WriteString(fmt.Sprintf("   ~/.%s/skills/<skill-name>.yaml\n\n", platform.ConfigDirName))

	sb.WriteString(styles.subHeader.Render("2. Project-level skills"))
	sb.WriteString("\n")
	sb.WriteString(fmt.Sprintf("   .%s/skills/<skill-name>/SKILL.md\n", platform.ProjectConfigDirName))
	sb.WriteString(fmt.Sprintf("   .%s/skills/<skill-name>.md\n", platform.ProjectConfigDirName))
	sb.WriteString(fmt.Sprintf("   .%s/skills/<skill-name>.yaml\n\n", platform.ProjectConfigDirName))

	sb.WriteString(styles.subHeader.Render("SKILL.md Format"))
	sb.WriteString("\n")
	sb.WriteString(styles.dim.Render(`  ---
  name: my-skill
  description: What this skill does (LLM uses this to decide when to activate)
  type: manual
  tools: read_file, execute_command
  ---
  # Skill Instructions
  
  The actual prompt content goes here...`))
	sb.WriteString("\n\n")

	sb.WriteString(styles.subHeader.Render("YAML Format"))
	sb.WriteString("\n")
	sb.WriteString(styles.dim.Render(`  name: my-skill
  description: What this skill does
  type: manual  # "always", "manual", or "requested"
  tools: read_file, execute_command
  prompt: |
    The skill's prompt content...`))
	sb.WriteString("\n\n")

	sb.WriteString(styles.dim.Render("Use " + CmdSkills + " reload to reload skills after editing\n"))

	m.showInfoBlock(sb.String())
}

// =====================================================
// LLM Commands
// =====================================================

// handleLLMCommand handles /llm commands
func (m *Model) handleLLMCommand(args []string) {
	if m.agent == nil {
		m.showInfoBlock("Agent not initialized")
		return
	}

	if len(args) == 0 {
		m.showLLMStatus()
		return
	}

	switch subCmd := strings.ToLower(args[0]); subCmd {
	case "status":
		m.showLLMStatus()
	case "use", "switch":
		if len(args) > 1 {
			m.switchLLMProvider(args[1])
		} else {
			m.showInfoBlock("Usage: " + CmdLLM + " " + SubCmdUse + " <provider>")
		}
	case "config":
		m.showLLMConfigPage()
	default:
		m.switchLLMProvider(args[0])
	}
}

// showLLMConfigPage shows the LLM configuration page (form mode like /subagents config)
func (m *Model) showLLMConfigPage() {
	if m.llmConfigPage == nil {
		m.llmConfigPage = NewLLMConfigPage()
	}

	m.llmConfigPage.SetSize(m.width, m.height-4)
	m.llmConfigPage.Show()
}

// showLLMStatus shows current LLM status
func (m *Model) showLLMStatus() {
	cfg := m.agent.GetConfig()
	llmCfg, err := cfg.GetActiveConfig()
	styles := newCommandStyles()
	var sb strings.Builder

	sb.WriteString(styles.header.Render("LLM Status"))
	sb.WriteString("\n\n")

	if err != nil {
		sb.WriteString(fmt.Sprintf("  Error: %v\n", err))
	} else {
		sb.WriteString(fmt.Sprintf("  Provider: %s\n", cfg.GetActiveProvider()))
		sb.WriteString(fmt.Sprintf("  Model: %s\n", llmCfg.Model))
		sb.WriteString(fmt.Sprintf("  Temperature: %.2f\n", llmCfg.Temperature))
		sb.WriteString(fmt.Sprintf("  Max Tokens: %d\n", llmCfg.MaxTokens))

		if llmCfg.BaseURL != "" {
			sb.WriteString(fmt.Sprintf("  Base URL: %s\n", llmCfg.BaseURL))
		}
		if llmCfg.APIKey != "" {
			sb.WriteString(fmt.Sprintf("  API Key: %s\n", maskAPIKey(llmCfg.APIKey)))
		}
		if llmCfg.SupportToolCall != nil {
			sb.WriteString(fmt.Sprintf("  Tool Call: %v\n", *llmCfg.SupportToolCall))
		}
		if llmCfg.EnableReasoningContent {
			sb.WriteString("  Reasoning: enabled\n")
		}
	}

	sb.WriteString("\n")
	sb.WriteString(styles.dim.Render("  Tip: " + CmdLLM + " <provider> to switch, " + CmdLLM + " " + SubCmdConfig + " to manage\n"))

	m.showInfoBlock(sb.String())
}

// maskAPIKey masks an API key for display
func maskAPIKey(key string) string {
	if len(key) <= 8 {
		return key
	}
	return key[:4] + "..." + key[len(key)-4:]
}

// switchLLMProvider switches to a different LLM provider
func (m *Model) switchLLMProvider(providerName string) {
	cfg := m.agent.GetConfig()
	provider := config.ProviderType(providerName)

	if _, ok := cfg.Providers[provider]; !ok {
		m.showInfoBlock(fmt.Sprintf("Provider '%s' not configured. Use " + CmdLLM + " " + SubCmdConfig + " to see available providers.", providerName))
		return
	}

	cfg.ActiveProvider = provider
	if err := m.agent.UpdateConfig(cfg); err != nil {
		m.showInfoBlock(fmt.Sprintf("Failed to switch provider: %v", err))
		return
	}

	llmCfg := cfg.Providers[provider]
	m.setNotification(fmt.Sprintf("Switched to %s (model: %s)", providerName, llmCfg.Model), "success")
}

// =====================================================
// Memory Commands
// =====================================================

// handleMemoryCommand handles /memory commands
func (m *Model) handleMemoryCommand(args []string) {
	if m.memoryManager == nil {
		m.showInfoBlock("Memory manager not initialized")
		return
	}

	if len(args) == 0 {
		m.showMemoryList("")
		return
	}

	switch subCmd := strings.ToLower(args[0]); subCmd {
	case SubCmdList, "ls":
		category := ""
		if len(args) > 1 {
			category = args[1]
		}
		m.showMemoryList(category)
	case SubCmdShow:
		if len(args) > 1 {
			m.showMemoryDetails(args[1])
		} else {
			m.showInfoBlock("Usage: " + CmdMemory + " " + SubCmdShow + " <id>")
		}
	case SubCmdDelete:
		if len(args) > 1 {
			m.deleteMemory(args[1])
		} else {
			m.showInfoBlock("Usage: " + CmdMemory + " " + SubCmdDelete + " <id>")
		}
	case SubCmdClear:
		m.clearAllMemories()
	default:
		// Try to show memory by ID
		m.showMemoryDetails(args[0])
	}
}

// showMemoryList shows all stored memories
func (m *Model) showMemoryList(categoryFilter string) {
	if m.memoryLoader == nil {
		m.showInfoBlock("Memory loader not available")
		return
	}

	content := m.memoryLoader.FormatMemoryList(categoryFilter)
	m.showInfoBlock(content)
}

// showMemoryDetails shows details of a specific memory
func (m *Model) showMemoryDetails(id string) {
	if m.memoryLoader == nil {
		m.showInfoBlock("Memory loader not available")
		return
	}

	content := m.memoryLoader.FormatMemoryDetail(id)
	m.showInfoBlock(content)
}

// deleteMemory deletes a memory by ID
func (m *Model) deleteMemory(id string) {
	if m.memoryManager == nil {
		m.showInfoBlock("Memory manager not available")
		return
	}

	// Get title before deletion
	entry, _ := m.memoryManager.Get(id)
	title := id
	if entry != nil {
		title = entry.Title
	}

	if err := m.memoryManager.Delete(id); err != nil {
		m.showInfoBlock(fmt.Sprintf("Failed to delete memory: %v", err))
		return
	}

	m.setNotification(fmt.Sprintf("Memory deleted: %s", title), "success")
}

// clearAllMemories clears all stored memories
func (m *Model) clearAllMemories() {
	if m.memoryManager == nil {
		m.showInfoBlock("Memory manager not available")
		return
	}

	count := m.memoryManager.Count()
	if count == 0 {
		m.showInfoBlock("No memories to clear")
		return
	}

	if err := m.memoryManager.Clear(); err != nil {
		m.showInfoBlock(fmt.Sprintf("Failed to clear memories: %v", err))
		return
	}

	m.setNotification(fmt.Sprintf("Cleared %d memories", count), "success")
}

// =====================================================
// Helper Functions
// =====================================================

// providerModels maps providers to their common models
var providerModels = map[config.ProviderType][]string{
	config.ProviderOpenAI:   {"gpt-4o", "gpt-4o-mini", "gpt-4-turbo", "gpt-4", "gpt-3.5-turbo"},
	config.ProviderClaude:   {"claude-3-5-sonnet-20241022", "claude-3-opus-20240229", "claude-3-sonnet-20240229", "claude-3-haiku-20240307"},
	config.ProviderDeepSeek: {"deepseek-chat", "deepseek-coder", "deepseek-reasoner"},
	config.ProviderGLM:      {"glm-4", "glm-4-plus", "glm-4-air", "glm-4-flash"},
	config.ProviderOllama:   {"llama3.2", "llama3.1", "codellama", "mistral", "qwen2.5"},
	config.ProviderHunYuan:  {"hunyuan-turbo", "hunyuan-pro", "hunyuan-standard", "hunyuan-lite"},
}

// getProviderModels returns common models for a provider
func getProviderModels(provider config.ProviderType) []string {
	return providerModels[provider]
}

// showInfoBlock shows an info block in the UI
func (m *Model) showInfoBlock(content string) {
	infoBlock := NewInfoBlock(m.nextBlockID, content)
	m.nextBlockID++
	m.blocks = append(m.blocks, infoBlock)
	m.updateViewportWithForceBottom(true) // Force scroll to bottom when showing info block
}

// showCollapsibleInfoBlock shows a collapsible info block in the UI (same content for both views)
func (m *Model) showCollapsibleInfoBlock(content string) {
	m.showCollapsibleInfoBlockWithViews(content, content)
}

// showCollapsibleInfoBlockWithViews shows a collapsible info block with separate collapsed/expanded views
func (m *Model) showCollapsibleInfoBlockWithViews(collapsedView, expandedView string) {
	infoBlock := NewInfoBlock(m.nextBlockID, collapsedView)
	infoBlock.Collapsible = true
	infoBlock.Collapsed = true // Default to collapsed
	infoBlock.ExpandedView = expandedView
	m.nextBlockID++
	m.blocks = append(m.blocks, infoBlock)
	// Auto-select this as the current collapsible block
	m.selectedCollapsibleBlockID = infoBlock.ID
	m.updateViewportWithForceBottom(true) // Force scroll to bottom when showing info block
}
