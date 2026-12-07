package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/tuxbuddy/tuxai-agent/internal/config"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// SubAgentsConfigPage represents a form-based configuration page for SubAgents
type SubAgentsConfigPage struct {
	visible    bool
	width      int
	height     int
	configPath string

	// View mode: "list" or "edit"
	viewMode string

	// List view state
	agents         []config.SubAgentConfig
	selectedIndex  int
	listScrollTop  int
	listVisibleMax int

	// Edit view state
	editingIndex int // -1 for new agent
	editAgent    config.SubAgentConfig
	editFocused  int // Which field is focused
	inputs       []textinput.Model
	promptArea   textarea.Model // System prompt textarea
	mcpArea      textarea.Model // MCP servers textarea

	// State
	hasListChanges   bool   // Changes in list view (add/delete agents)
	errorMsg         string
	successMsg       string
	showConfirm      bool
	confirmType      string // "delete", "discard", "save"
	confirmIndex     int
	confirmSelection int // 0=Save, 1=Discard, 2=Cancel (for save confirm)
}

// Field indices for edit mode
const (
	fieldName = iota
	fieldDisplayName
	fieldDescription
	fieldBuiltinTools
	fieldMaxSteps
	fieldModel
	fieldSystemPrompt // textarea
	fieldMCPServers   // textarea
)

const numEditFields = 8

// NewSubAgentsConfigPage creates a new SubAgents configuration page
func NewSubAgentsConfigPage() *SubAgentsConfigPage {
	page := &SubAgentsConfigPage{
		visible:        false,
		viewMode:       "list",
		selectedIndex:  0,
		editingIndex:   -1,
		listVisibleMax: 10,
	}
	page.initInputs()
	return page
}

// initInputs initializes text input fields
func (p *SubAgentsConfigPage) initInputs() {
	p.inputs = make([]textinput.Model, 6)

	// Name
	p.inputs[0] = textinput.New()
	p.inputs[0].Placeholder = "unique_agent_name"
	p.inputs[0].CharLimit = 64
	p.inputs[0].Width = 50

	// Display Name
	p.inputs[1] = textinput.New()
	p.inputs[1].Placeholder = "Human Readable Name"
	p.inputs[1].CharLimit = 128
	p.inputs[1].Width = 50

	// Description
	p.inputs[2] = textinput.New()
	p.inputs[2].Placeholder = "Brief description of what this agent does"
	p.inputs[2].CharLimit = 256
	p.inputs[2].Width = 70

	// Builtin Tools
	p.inputs[3] = textinput.New()
	p.inputs[3].Placeholder = "read_file, write_file, execute_command"
	p.inputs[3].CharLimit = 512
	p.inputs[3].Width = 70

	// Max Steps
	p.inputs[4] = textinput.New()
	p.inputs[4].Placeholder = "10"
	p.inputs[4].CharLimit = 3
	p.inputs[4].Width = 10

	// Model
	p.inputs[5] = textinput.New()
	p.inputs[5].Placeholder = "(use default model)"
	p.inputs[5].CharLimit = 64
	p.inputs[5].Width = 50

	// System Prompt textarea
	p.promptArea = textarea.New()
	p.promptArea.Placeholder = "Enter the system prompt for this agent..."
	p.promptArea.ShowLineNumbers = false
	p.promptArea.CharLimit = 0

	// MCP Servers textarea
	p.mcpArea = textarea.New()
	p.mcpArea.Placeholder = `{
  "server_name": {
    "command": "python",
    "args": ["-m", "mcp_server"]
  }
}`
	p.mcpArea.ShowLineNumbers = false
	p.mcpArea.CharLimit = 0
}

// IsVisible returns whether the page is visible
func (p *SubAgentsConfigPage) IsVisible() bool {
	return p.visible
}

// IsConfirmShowing returns whether the confirmation dialog is showing
func (p *SubAgentsConfigPage) IsConfirmShowing() bool {
	return p.showConfirm
}

// Show shows the configuration page
func (p *SubAgentsConfigPage) Show() {
	p.visible = true
	p.viewMode = "list"
	p.configPath = config.GetDefaultSubAgentsConfigPath()
	p.errorMsg = ""
	p.successMsg = ""
	p.hasListChanges = false
	p.loadAgents()
}

// Hide hides the configuration page
func (p *SubAgentsConfigPage) Hide() {
	p.visible = false
	p.viewMode = "list"
	for i := range p.inputs {
		p.inputs[i].Blur()
	}
	p.promptArea.Blur()
	p.mcpArea.Blur()
}

// SetSize sets the page size
func (p *SubAgentsConfigPage) SetSize(width, height int) {
	p.width = width
	p.height = height
	p.listVisibleMax = height - 10
	if p.listVisibleMax < 5 {
		p.listVisibleMax = 5
	}

	// Update textarea sizes based on available space
	textareaWidth := width - 20
	if textareaWidth < 40 {
		textareaWidth = 40
	}

	// Calculate available height for textareas
	// Header(2) + 6 input fields(6) + 2 labels(2) + help(1) + margins(4) = 15 lines for fixed content
	availableForTextareas := height - 18
	if availableForTextareas < 10 {
		availableForTextareas = 10
	}

	// Split between prompt (larger) and MCP (smaller)
	promptHeight := availableForTextareas * 2 / 3
	mcpHeight := availableForTextareas - promptHeight
	if promptHeight < 5 {
		promptHeight = 5
	}
	if mcpHeight < 3 {
		mcpHeight = 3
	}

	p.promptArea.SetWidth(textareaWidth)
	p.promptArea.SetHeight(promptHeight)
	p.mcpArea.SetWidth(textareaWidth)
	p.mcpArea.SetHeight(mcpHeight)
}

// loadAgents loads agents from config file
func (p *SubAgentsConfigPage) loadAgents() {
	p.agents = nil
	data, err := os.ReadFile(p.configPath)
	if err != nil {
		// File doesn't exist, start with empty list
		p.agents = []config.SubAgentConfig{}
		return
	}

	if err := json.Unmarshal(data, &p.agents); err != nil {
		p.errorMsg = fmt.Sprintf("Failed to parse config: %v", err)
		p.agents = []config.SubAgentConfig{}
	}
}

// saveAgents saves agents to config file
func (p *SubAgentsConfigPage) saveAgents() error {
	data, err := json.MarshalIndent(p.agents, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	// Ensure directory exists
	dir := config.GetDefaultSubAgentsConfigPath()
	if err := os.MkdirAll(strings.TrimSuffix(dir, "/subagents.json"), 0755); err != nil {
		return fmt.Errorf("failed to create directory: %w", err)
	}

	if err := os.WriteFile(p.configPath, data, 0644); err != nil {
		return fmt.Errorf("failed to write config: %w", err)
	}

	p.hasListChanges = false
	return nil
}

// HandleKey handles key events
func (p *SubAgentsConfigPage) HandleKey(key string) string {
	// Handle confirmation dialog
	if p.showConfirm {
		return p.handleConfirmKey(key)
	}

	if p.viewMode == "list" {
		return p.handleListKey(key)
	}
	return p.handleEditKey(key)
}

// handleConfirmKey handles keys in confirmation dialog
func (p *SubAgentsConfigPage) handleConfirmKey(key string) string {
	// For delete confirm, use Y/N
	if p.confirmType == "delete" {
		switch key {
		case "y", "Y":
			p.showConfirm = false
			p.deleteAgent(p.confirmIndex)
			return ""
		case "n", "N", "esc":
			p.showConfirm = false
			return ""
		}
		return ""
	}

	// For save/discard confirm (3-button style like MCP editor)
	switch key {
	case "left", "h":
		p.confirmSelection = (p.confirmSelection - 1 + 3) % 3
		return ""
	case "right", "l":
		p.confirmSelection = (p.confirmSelection + 1) % 3
		return ""
	case "enter":
		switch p.confirmSelection {
		case 0: // Save
			p.showConfirm = false
			if p.confirmType == "discard" {
				// In edit view, save the current agent edit first
				p.saveCurrentEdit()
				if p.errorMsg != "" {
					// Validation failed, stay in edit view
					return ""
				}
				// Save to file
				if err := p.saveAgents(); err != nil {
					p.errorMsg = err.Error()
					return ""
				}
				p.successMsg = "Configuration saved"
				p.viewMode = "list"
				return ""
			}
			// In list view (confirmType == "save"), save and close
			if err := p.saveAgents(); err != nil {
				p.errorMsg = err.Error()
				return ""
			}
			return "close"
		case 1: // Discard
			p.showConfirm = false
			if p.confirmType == "discard" {
				// In edit view, discard changes and go back to list
				p.viewMode = "list"
				return ""
			}
			// In list view, discard and close
			return "close"
		case 2: // Cancel
			p.showConfirm = false
			return ""
		}
	case "esc":
		p.showConfirm = false
		return ""
	}
	return ""
}

// handleListKey handles keys in list view
func (p *SubAgentsConfigPage) handleListKey(key string) string {
	switch key {
	case "esc":
		// If there's an error message, first ESC clears it
		if p.errorMsg != "" {
			p.errorMsg = ""
			return ""
		}
		// Only show confirm if there are list-level changes (add/delete)
		if p.hasListChanges {
			p.showConfirm = true
			p.confirmType = "save"
			p.confirmSelection = 0 // Default to Save
			return ""
		}
		return "close"
	case "up", "k":
		if p.selectedIndex > 0 {
			p.selectedIndex--
			if p.selectedIndex < p.listScrollTop {
				p.listScrollTop = p.selectedIndex
			}
		}
	case "down", "j":
		if p.selectedIndex < len(p.agents)-1 {
			p.selectedIndex++
			if p.selectedIndex >= p.listScrollTop+p.listVisibleMax {
				p.listScrollTop = p.selectedIndex - p.listVisibleMax + 1
			}
		}
	case "enter":
		if len(p.agents) > 0 && p.selectedIndex < len(p.agents) {
			p.startEdit(p.selectedIndex)
		}
	case "n", "a": // New agent
		p.startNewAgent()
	case "d", "delete": // Delete agent
		if len(p.agents) > 0 && p.selectedIndex < len(p.agents) {
			p.showConfirm = true
			p.confirmType = "delete"
			p.confirmIndex = p.selectedIndex
		}
	case "c": // Copy/duplicate agent
		if len(p.agents) > 0 && p.selectedIndex < len(p.agents) {
			p.duplicateAgent(p.selectedIndex)
		}
	case "s": // Save
		if err := p.saveAgents(); err != nil {
			p.errorMsg = err.Error()
		} else {
			p.successMsg = "Configuration saved successfully"
		}
	}
	return ""
}

// handleEditKey handles keys in edit view
func (p *SubAgentsConfigPage) handleEditKey(key string) string {
	switch key {
	case "esc":
		// If there's an error message, first ESC clears it
		if p.errorMsg != "" {
			p.errorMsg = ""
			return ""
		}
		// Collect current inputs and show save/discard confirm
		p.collectInputs()
		p.showConfirm = true
		p.confirmType = "discard"
		p.confirmSelection = 0 // Default to Save
		return ""
	case "tab":
		p.nextField()
		return ""
	case "shift+tab":
		p.prevField()
		return ""
	case "enter":
		// For single-line inputs, move to next field
		if p.editFocused < fieldSystemPrompt {
			p.nextField()
			return ""
		}
		// For textareas, let them handle enter (add newline)
		return ""
	}
	// All other keys are handled by Update() for the focused field
	return ""
}

// nextField moves to the next field
func (p *SubAgentsConfigPage) nextField() {
	// Blur current field
	if p.editFocused < len(p.inputs) {
		p.inputs[p.editFocused].Blur()
	} else if p.editFocused == fieldSystemPrompt {
		p.promptArea.Blur()
	} else if p.editFocused == fieldMCPServers {
		p.mcpArea.Blur()
	}

	// Move to next
	if p.editFocused < numEditFields-1 {
		p.editFocused++
	}

	// Focus new field
	if p.editFocused < len(p.inputs) {
		p.inputs[p.editFocused].Focus()
	} else if p.editFocused == fieldSystemPrompt {
		p.promptArea.Focus()
	} else if p.editFocused == fieldMCPServers {
		p.mcpArea.Focus()
	}
}

// prevField moves to the previous field
func (p *SubAgentsConfigPage) prevField() {
	// Blur current field
	if p.editFocused < len(p.inputs) {
		p.inputs[p.editFocused].Blur()
	} else if p.editFocused == fieldSystemPrompt {
		p.promptArea.Blur()
	} else if p.editFocused == fieldMCPServers {
		p.mcpArea.Blur()
	}

	// Move to previous
	if p.editFocused > 0 {
		p.editFocused--
	}

	// Focus new field
	if p.editFocused < len(p.inputs) {
		p.inputs[p.editFocused].Focus()
	} else if p.editFocused == fieldSystemPrompt {
		p.promptArea.Focus()
	} else if p.editFocused == fieldMCPServers {
		p.mcpArea.Focus()
	}
}

// startEdit starts editing an existing agent
func (p *SubAgentsConfigPage) startEdit(index int) {
	p.viewMode = "edit"
	p.editingIndex = index
	p.editAgent = p.agents[index]
	p.editFocused = 0
	p.errorMsg = ""
	p.successMsg = ""
	p.populateInputs()
	p.inputs[0].Focus()
}

// startNewAgent starts creating a new agent
func (p *SubAgentsConfigPage) startNewAgent() {
	p.viewMode = "edit"
	p.editingIndex = -1
	p.editAgent = config.SubAgentConfig{
		MaxSteps: 10,
	}
	p.editFocused = 0
	p.errorMsg = ""
	p.successMsg = ""
	p.populateInputs()
	p.inputs[0].Focus()
}

// populateInputs fills inputs from editAgent
func (p *SubAgentsConfigPage) populateInputs() {
	p.inputs[0].SetValue(p.editAgent.Name)
	p.inputs[1].SetValue(p.editAgent.DisplayName)
	p.inputs[2].SetValue(p.editAgent.Description)
	p.inputs[3].SetValue(strings.Join(p.editAgent.BuiltinTools, ", "))
	if p.editAgent.MaxSteps > 0 {
		p.inputs[4].SetValue(fmt.Sprintf("%d", p.editAgent.MaxSteps))
	} else {
		p.inputs[4].SetValue("10")
	}
	p.inputs[5].SetValue(p.editAgent.Model)

	// System prompt
	p.promptArea.SetValue(p.editAgent.SystemPrompt)

	// MCP Servers - convert to JSON
	mcpJSON := p.mcpServersToJSON(p.editAgent.MCPServers)
	p.mcpArea.SetValue(mcpJSON)
}

// mcpServersToJSON converts MCP servers to JSON string
func (p *SubAgentsConfigPage) mcpServersToJSON(servers []config.MCPServerConfig) string {
	if len(servers) == 0 {
		return ""
	}

	// Convert to map format
	mcpMap := make(map[string]interface{})
	for _, server := range servers {
		serverObj := make(map[string]interface{})
		if server.Command != "" {
			serverObj["command"] = server.Command
		}
		if len(server.Args) > 0 {
			serverObj["args"] = server.Args
		}
		if len(server.Env) > 0 {
			serverObj["env"] = server.Env
		}
		if server.URL != "" {
			serverObj["url"] = server.URL
		}
		if len(server.Headers) > 0 {
			serverObj["headers"] = server.Headers
		}
		if server.Type != "" && server.Type != "stdio" {
			serverObj["type"] = server.Type
		}
		mcpMap[server.Name] = serverObj
	}

	data, err := json.MarshalIndent(mcpMap, "", "  ")
	if err != nil {
		return ""
	}
	return string(data)
}

// jsonToMCPServers parses JSON string to MCP servers
func (p *SubAgentsConfigPage) jsonToMCPServers(jsonStr string) ([]config.MCPServerConfig, error) {
	jsonStr = strings.TrimSpace(jsonStr)
	if jsonStr == "" {
		return nil, nil
	}

	var mcpMap map[string]json.RawMessage
	if err := json.Unmarshal([]byte(jsonStr), &mcpMap); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}

	var servers []config.MCPServerConfig
	for name, data := range mcpMap {
		var server config.MCPServerConfig
		if err := json.Unmarshal(data, &server); err != nil {
			return nil, fmt.Errorf("invalid server '%s': %w", name, err)
		}
		server.Name = name
		servers = append(servers, server)
	}

	return servers, nil
}

// collectInputs collects values from inputs into editAgent
func (p *SubAgentsConfigPage) collectInputs() {
	p.editAgent.Name = strings.TrimSpace(p.inputs[0].Value())
	p.editAgent.DisplayName = strings.TrimSpace(p.inputs[1].Value())
	p.editAgent.Description = strings.TrimSpace(p.inputs[2].Value())

	// Parse builtin tools
	toolsStr := strings.TrimSpace(p.inputs[3].Value())
	if toolsStr != "" {
		tools := strings.Split(toolsStr, ",")
		p.editAgent.BuiltinTools = make([]string, 0, len(tools))
		for _, t := range tools {
			t = strings.TrimSpace(t)
			if t != "" {
				p.editAgent.BuiltinTools = append(p.editAgent.BuiltinTools, t)
			}
		}
	} else {
		p.editAgent.BuiltinTools = nil
	}

	// Parse max steps
	var maxSteps int
	fmt.Sscanf(p.inputs[4].Value(), "%d", &maxSteps)
	if maxSteps <= 0 {
		maxSteps = 10
	}
	p.editAgent.MaxSteps = maxSteps

	p.editAgent.Model = strings.TrimSpace(p.inputs[5].Value())
	p.editAgent.SystemPrompt = p.promptArea.Value()

	// Parse MCP servers
	mcpServers, err := p.jsonToMCPServers(p.mcpArea.Value())
	if err != nil {
		p.errorMsg = fmt.Sprintf("MCP Servers: %v", err)
	} else {
		p.editAgent.MCPServers = mcpServers
	}
}

// saveCurrentEdit saves the current edit
func (p *SubAgentsConfigPage) saveCurrentEdit() {
	p.collectInputs()

	// Validate
	if p.editAgent.Name == "" {
		p.errorMsg = "Name is required"
		return
	}
	if p.editAgent.Description == "" {
		p.errorMsg = "Description is required"
		return
	}
	if p.editAgent.SystemPrompt == "" {
		p.errorMsg = "System prompt is required"
		return
	}

	// Check for duplicate name
	for i, agent := range p.agents {
		if agent.Name == p.editAgent.Name && i != p.editingIndex {
			p.errorMsg = fmt.Sprintf("Agent with name '%s' already exists", p.editAgent.Name)
			return
		}
	}

	if p.editingIndex >= 0 {
		// Update existing
		p.agents[p.editingIndex] = p.editAgent
	} else {
		// Add new - this is a list-level change
		p.agents = append(p.agents, p.editAgent)
		p.selectedIndex = len(p.agents) - 1
		p.hasListChanges = true
	}

	p.errorMsg = ""
	p.successMsg = "Agent saved (press S to save to file)"
	p.viewMode = "list"
}

// deleteAgent deletes an agent
func (p *SubAgentsConfigPage) deleteAgent(index int) {
	if index >= 0 && index < len(p.agents) {
		p.agents = append(p.agents[:index], p.agents[index+1:]...)
		if p.selectedIndex >= len(p.agents) && p.selectedIndex > 0 {
			p.selectedIndex--
		}
		p.hasListChanges = true
		p.successMsg = "Agent deleted (press S to save to file)"
	}
}

// duplicateAgent duplicates an agent
func (p *SubAgentsConfigPage) duplicateAgent(index int) {
	if index >= 0 && index < len(p.agents) {
		newAgent := p.agents[index]
		newAgent.Name = newAgent.Name + "_copy"
		newAgent.DisplayName = newAgent.DisplayName + " (Copy)"
		p.agents = append(p.agents, newAgent)
		p.selectedIndex = len(p.agents) - 1
		p.hasListChanges = true
		p.successMsg = "Agent duplicated"
	}
}

// Update handles bubbletea messages
func (p *SubAgentsConfigPage) Update(msg tea.Msg) tea.Cmd {
	if p.showConfirm {
		return nil
	}

	if p.viewMode != "edit" {
		return nil
	}

	var cmd tea.Cmd

	// Update the focused field
	if p.editFocused < len(p.inputs) {
		p.inputs[p.editFocused], cmd = p.inputs[p.editFocused].Update(msg)
	} else if p.editFocused == fieldSystemPrompt {
		p.promptArea, cmd = p.promptArea.Update(msg)
	} else if p.editFocused == fieldMCPServers {
		p.mcpArea, cmd = p.mcpArea.Update(msg)
	}

	return cmd
}

// Render renders the configuration page
func (p *SubAgentsConfigPage) Render() string {
	if !p.visible {
		return ""
	}

	if p.viewMode == "edit" {
		return p.renderEditView()
	}
	return p.renderListView()
}

// renderListView renders the list view
func (p *SubAgentsConfigPage) renderListView() string {
	var sb strings.Builder

	// Styles
	headerStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("39")).
		Background(lipgloss.Color("236")).
		Padding(0, 1).
		Width(p.width)

	dimStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("246"))
	selectedStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("39"))
	errorStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	successStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("82"))
	pathStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	changedStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("220"))

	// Track lines used for bottom positioning
	linesUsed := 0

	// Header
	title := "⚙ SubAgents Configuration"
	if p.hasListChanges {
		title += changedStyle.Render(" [Modified]")
	}
	sb.WriteString(headerStyle.Render(title))
	sb.WriteString("\n")
	linesUsed++

	// File path
	sb.WriteString(dimStyle.Render("File: "))
	sb.WriteString(pathStyle.Render(p.configPath))
	sb.WriteString("\n\n")
	linesUsed += 2

	// Agent list
	if len(p.agents) == 0 {
		sb.WriteString(dimStyle.Render("No agents configured. Press 'n' to create one.\n"))
		linesUsed++
	} else {
		// Table header - aligned to left with fixed widths
		sb.WriteString(fmt.Sprintf("  %-20s  %-28s  %-6s  %s\n",
			dimStyle.Render("NAME"),
			dimStyle.Render("DISPLAY NAME"),
			dimStyle.Render("TOOLS"),
			dimStyle.Render("DESCRIPTION")))
		linesUsed++

		// Agent rows
		for i := p.listScrollTop; i < len(p.agents) && i < p.listScrollTop+p.listVisibleMax; i++ {
			agent := p.agents[i]
			name := truncateString(agent.Name, 20)
			displayName := truncateString(agent.DisplayName, 28)
			toolCount := fmt.Sprintf("%d", len(agent.BuiltinTools))
			desc := truncateString(agent.Description, 30)

			if i == p.selectedIndex {
				sb.WriteString(selectedStyle.Render("▶ "))
				sb.WriteString(fmt.Sprintf("%-20s  %-28s  %-6s  %s", name, displayName, toolCount, desc))
			} else {
				sb.WriteString("  ")
				sb.WriteString(fmt.Sprintf("%-20s  %-28s  %-6s  %s", name, displayName, toolCount, desc))
			}
			sb.WriteString("\n")
			linesUsed++
		}

		// Scroll indicator
		if len(p.agents) > p.listVisibleMax {
			sb.WriteString(dimStyle.Render(fmt.Sprintf("\nShowing %d-%d of %d agents\n",
				p.listScrollTop+1,
				min(p.listScrollTop+p.listVisibleMax, len(p.agents)),
				len(p.agents))))
			linesUsed += 2
		}
	}

	// Messages
	msgLines := 0
	if p.errorMsg != "" {
		msgLines++
	}
	if p.successMsg != "" {
		msgLines++
	}

	// Calculate padding to push help/confirm to bottom
	// Reserve: 1 line for help, msgLines for messages, 1 for confirm if shown
	reservedLines := 1 + msgLines
	if p.showConfirm {
		reservedLines++
	}
	paddingLines := p.height - linesUsed - reservedLines - 1
	if paddingLines > 0 {
		sb.WriteString(strings.Repeat("\n", paddingLines))
	}

	// Messages (near bottom)
	if p.errorMsg != "" {
		sb.WriteString(errorStyle.Render("Error: " + p.errorMsg))
		sb.WriteString("\n")
	}
	if p.successMsg != "" {
		sb.WriteString(successStyle.Render("✓ " + p.successMsg))
		sb.WriteString("\n")
	}

	// Bottom bar: confirm or help
	if p.showConfirm {
		sb.WriteString(p.renderConfirmBar())
	} else {
		sb.WriteString(dimStyle.Render("↑/↓: Navigate | Enter: Edit | n: New | d: Delete | c: Copy | s: Save | Esc: Save & Close"))
	}

	return sb.String()
}

// renderEditView renders the edit view
func (p *SubAgentsConfigPage) renderEditView() string {
	var sb strings.Builder

	// Styles
	headerStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("39")).
		Background(lipgloss.Color("236")).
		Padding(0, 1).
		Width(p.width)

	labelStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("252")).
		Width(16)
	focusedLabelStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("39")).
		Width(16)
	dimStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("246"))
	errorStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	successStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("82"))

	// Header
	title := "⚙ Edit SubAgent"
	if p.editingIndex < 0 {
		title = "⚙ New SubAgent"
	}
	sb.WriteString(headerStyle.Render(title))
	sb.WriteString("\n\n")

	// Form fields (single line inputs)
	fields := []struct {
		label string
		index int
	}{
		{"Name:", fieldName},
		{"Display Name:", fieldDisplayName},
		{"Description:", fieldDescription},
		{"Builtin Tools:", fieldBuiltinTools},
		{"Max Steps:", fieldMaxSteps},
		{"Model:", fieldModel},
	}

	for _, f := range fields {
		if p.editFocused == f.index {
			sb.WriteString(focusedLabelStyle.Render(f.label))
		} else {
			sb.WriteString(labelStyle.Render(f.label))
		}
		sb.WriteString(p.inputs[f.index].View())
		sb.WriteString("\n")
	}

	// System Prompt (textarea)
	sb.WriteString("\n")
	if p.editFocused == fieldSystemPrompt {
		sb.WriteString(focusedLabelStyle.Render("System Prompt:"))
	} else {
		sb.WriteString(labelStyle.Render("System Prompt:"))
	}
	sb.WriteString("\n")
	sb.WriteString(p.promptArea.View())
	sb.WriteString("\n")

	// MCP Servers (textarea)
	sb.WriteString("\n")
	if p.editFocused == fieldMCPServers {
		sb.WriteString(focusedLabelStyle.Render("MCP Servers:"))
	} else {
		sb.WriteString(labelStyle.Render("MCP Servers:"))
	}
	sb.WriteString(dimStyle.Render(" (JSON format)"))
	sb.WriteString("\n")
	sb.WriteString(p.mcpArea.View())
	sb.WriteString("\n")

	// Messages (near bottom)
	if p.errorMsg != "" {
		sb.WriteString(errorStyle.Render("Error: " + p.errorMsg))
		sb.WriteString("\n")
	}
	if p.successMsg != "" {
		sb.WriteString(successStyle.Render("✓ " + p.successMsg))
		sb.WriteString("\n")
	}

	// Bottom bar: confirm or help
	if p.showConfirm {
		sb.WriteString(p.renderConfirmBar())
	} else {
		sb.WriteString(dimStyle.Render("Tab: Next field | Shift+Tab: Prev field | Esc: Save & Close"))
	}

	return sb.String()
}

// renderConfirmBar renders the confirmation bar at the bottom (like MCP editor)
func (p *SubAgentsConfigPage) renderConfirmBar() string {
	warningStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("220")).
		Bold(true)

	dimStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("246"))

	// For delete, use simple Y/N
	if p.confirmType == "delete" {
		var message string
		if p.confirmIndex < len(p.agents) {
			message = fmt.Sprintf("Delete agent '%s'? ", p.agents[p.confirmIndex].Name)
		}
		return warningStyle.Render("⚠ "+message) + dimStyle.Render("(Y: Yes, N: No)")
	}

	// For save/discard, use 3-button style like MCP editor
	selectedStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("0")).
		Background(lipgloss.Color("39")).
		Padding(0, 1)

	normalStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("252")).
		Padding(0, 1)

	var ssb strings.Builder
	ssb.WriteString(warningStyle.Render("⚠ Unsaved changes: "))

	// Buttons
	buttons := []string{"Save", "Discard", "Cancel"}
	for i, btn := range buttons {
		if i == p.confirmSelection {
			ssb.WriteString(selectedStyle.Render(btn))
		} else {
			ssb.WriteString(normalStyle.Render(btn))
		}
		ssb.WriteString(" ")
	}

	ssb.WriteString(dimStyle.Render("(←/→ select, Enter confirm)"))

	return ssb.String()
}
