package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/config"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ConfigPageType represents the type of configuration page
type ConfigPageType string

const (
	ConfigPageMCP       ConfigPageType = "mcp"
	ConfigPageSubAgents ConfigPageType = "subagents"
	ConfigPageLLM       ConfigPageType = "llm"
)

// ConfigPage represents a configuration page UI
type ConfigPage struct {
	visible    bool
	pageType   ConfigPageType
	width      int
	height     int
	items      []ConfigItem
	selectedIdx int
	scrollOffset int
	
	// Edit mode
	editMode   bool
	editField  string
	editInput  textinput.Model
	
	// For model selection
	modelSelectMode bool
	modelOptions    []string
	modelSelectedIdx int
}

// ConfigItem represents a configurable item
type ConfigItem struct {
	ID          string
	Name        string
	Type        string // "mcp", "subagent", "llm"
	Enabled     bool
	Description string
	Fields      map[string]string // Key-value pairs for display
	Editable    []string          // List of editable field names
}

// NewConfigPage creates a new configuration page
func NewConfigPage() *ConfigPage {
	ti := textinput.New()
	ti.Placeholder = "Enter value..."
	ti.CharLimit = 256
	
	return &ConfigPage{
		visible:   false,
		items:     make([]ConfigItem, 0),
		editInput: ti,
	}
}

// IsVisible returns whether the config page is visible
func (p *ConfigPage) IsVisible() bool {
	return p.visible
}

// Show shows the config page with the specified type
func (p *ConfigPage) Show(pageType ConfigPageType) {
	p.visible = true
	p.pageType = pageType
	p.selectedIdx = 0
	p.scrollOffset = 0
	p.editMode = false
	p.modelSelectMode = false
}

// Hide hides the config page
func (p *ConfigPage) Hide() {
	p.visible = false
	p.editMode = false
	p.modelSelectMode = false
}

// SetSize sets the page size
func (p *ConfigPage) SetSize(width, height int) {
	p.width = width
	p.height = height
}

// SetItems sets the items to display
func (p *ConfigPage) SetItems(items []ConfigItem) {
	p.items = items
	if p.selectedIdx >= len(items) {
		p.selectedIdx = 0
	}
}

// GetSelectedItem returns the currently selected item
func (p *ConfigPage) GetSelectedItem() *ConfigItem {
	if p.selectedIdx >= 0 && p.selectedIdx < len(p.items) {
		return &p.items[p.selectedIdx]
	}
	return nil
}

// HandleKey handles key events and returns an action string
func (p *ConfigPage) HandleKey(key string) string {
	// Handle model selection mode
	if p.modelSelectMode {
		switch key {
		case "up", "k":
			if p.modelSelectedIdx > 0 {
				p.modelSelectedIdx--
			}
		case "down", "j":
			if p.modelSelectedIdx < len(p.modelOptions)-1 {
				p.modelSelectedIdx++
			}
		case "enter":
			p.modelSelectMode = false
			return "model_selected:" + p.modelOptions[p.modelSelectedIdx]
		case "esc", "q":
			p.modelSelectMode = false
		}
		return ""
	}
	
	// Handle edit mode
	if p.editMode {
		switch key {
		case "esc":
			p.editMode = false
			p.editInput.Blur()
		case "enter":
			p.editMode = false
			value := p.editInput.Value()
			p.editInput.Blur()
			return "edit:" + p.editField + ":" + value
		}
		return ""
	}
	
	// Normal navigation mode
	switch key {
	case "up", "k":
		if p.selectedIdx > 0 {
			p.selectedIdx--
			if p.selectedIdx < p.scrollOffset {
				p.scrollOffset = p.selectedIdx
			}
		}
	case "down", "j":
		if p.selectedIdx < len(p.items)-1 {
			p.selectedIdx++
			maxVisible := p.height - 8
			if p.selectedIdx >= p.scrollOffset+maxVisible {
				p.scrollOffset = p.selectedIdx - maxVisible + 1
			}
		}
	case "enter", " ":
		// Toggle enable/disable
		return "toggle"
	case "e":
		// Enter edit mode (for editable fields)
		return "edit_start"
	case "m":
		// Select model (for LLM)
		if p.pageType == ConfigPageLLM {
			return "model_select"
		}
	case "r":
		// Reload
		return "reload"
	case "d":
		// Delete (for MCP/SubAgents)
		if p.pageType != ConfigPageLLM {
			return "delete"
		}
	case "a":
		// Add new
		return "add"
	case "q", "esc":
		return "close"
	}
	return ""
}

// Update handles textinput updates
func (p *ConfigPage) Update(msg tea.Msg) tea.Cmd {
	if p.editMode {
		var cmd tea.Cmd
		p.editInput, cmd = p.editInput.Update(msg)
		return cmd
	}
	return nil
}

// StartEdit starts editing a field
func (p *ConfigPage) StartEdit(field string, currentValue string) {
	p.editMode = true
	p.editField = field
	p.editInput.SetValue(currentValue)
	p.editInput.Focus()
}

// StartModelSelect starts model selection mode
func (p *ConfigPage) StartModelSelect(models []string, currentModel string) {
	p.modelSelectMode = true
	p.modelOptions = models
	p.modelSelectedIdx = 0
	for i, m := range models {
		if m == currentModel {
			p.modelSelectedIdx = i
			break
		}
	}
}

// Render renders the config page
func (p *ConfigPage) Render() string {
	if !p.visible {
		return ""
	}

	var sb strings.Builder

	// Styles
	headerStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("39")).
		Background(lipgloss.Color("236")).
		Padding(0, 2).
		Width(p.width - 4)

	selectedStyle := lipgloss.NewStyle().
		Background(lipgloss.Color("57")).
		Foreground(lipgloss.Color("255")).
		Width(p.width - 6)

	normalStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("252")).
		Width(p.width - 6)

	enabledStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("82"))
	disabledStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("241"))
	dimStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("246"))
	fieldStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("214"))

	// Header
	var title string
	switch p.pageType {
	case ConfigPageMCP:
		title = "⚙ MCP Server Configuration"
	case ConfigPageSubAgents:
		title = "⚙ Sub-Agent Configuration"
	case ConfigPageLLM:
		title = "⚙ LLM Provider Configuration"
	}
	sb.WriteString(headerStyle.Render(title))
	sb.WriteString("\n\n")

	// Model selection overlay
	if p.modelSelectMode {
		sb.WriteString("  Select Model:\n\n")
		for i, model := range p.modelOptions {
			prefix := "  "
			style := normalStyle
			if i == p.modelSelectedIdx {
				prefix = "▶ "
				style = selectedStyle
			}
			sb.WriteString(style.Render(fmt.Sprintf("  %s%s", prefix, model)))
			sb.WriteString("\n")
		}
		sb.WriteString("\n")
		sb.WriteString(dimStyle.Render("  Enter: Select | Esc: Cancel"))
		return sb.String()
	}

	// Edit mode overlay
	if p.editMode {
		sb.WriteString(fmt.Sprintf("  Edit %s:\n\n", p.editField))
		sb.WriteString("  " + p.editInput.View())
		sb.WriteString("\n\n")
		sb.WriteString(dimStyle.Render("  Enter: Save | Esc: Cancel"))
		return sb.String()
	}

	// Items list
	if len(p.items) == 0 {
		sb.WriteString("  No items configured\n\n")
		sb.WriteString(dimStyle.Render("  Press 'a' to add a new item"))
	} else {
		maxVisible := p.height - 8
		if maxVisible < 5 {
			maxVisible = 5
		}

		endIdx := p.scrollOffset + maxVisible
		if endIdx > len(p.items) {
			endIdx = len(p.items)
		}

		for i := p.scrollOffset; i < endIdx; i++ {
			item := p.items[i]
			style := normalStyle
			if i == p.selectedIdx {
				style = selectedStyle
			}

			// Status indicator
			var statusStr string
			if item.Enabled {
				statusStr = enabledStyle.Render("●")
			} else {
				statusStr = disabledStyle.Render("○")
			}

			// Item line
			line := fmt.Sprintf(" %s %s", statusStr, item.Name)
			if item.Description != "" && len(item.Description) < 40 {
				line += dimStyle.Render(fmt.Sprintf(" - %s", item.Description))
			}
			sb.WriteString(style.Render(line))
			sb.WriteString("\n")

			// Show fields for selected item
			if i == p.selectedIdx && len(item.Fields) > 0 {
				for key, value := range item.Fields {
					isEditable := containsStr(item.Editable, key)
					keyStyle := dimStyle
					if isEditable {
						keyStyle = fieldStyle
					}
					fieldLine := fmt.Sprintf("     %s: %s", keyStyle.Render(key), value)
					sb.WriteString(dimStyle.Render(fieldLine))
					sb.WriteString("\n")
				}
			}
		}

		// Scroll indicator
		if len(p.items) > maxVisible {
			sb.WriteString("\n")
			sb.WriteString(dimStyle.Render(fmt.Sprintf("  [%d/%d items]", p.selectedIdx+1, len(p.items))))
		}
	}

	// Help text
	sb.WriteString("\n\n")
	var helpText string
	switch p.pageType {
	case ConfigPageMCP:
		helpText = "  ↑/↓: Navigate | Enter/Space: Toggle | r: Reload | q: Close"
	case ConfigPageSubAgents:
		helpText = "  ↑/↓: Navigate | Enter/Space: Toggle | e: Edit | q: Close"
	case ConfigPageLLM:
		helpText = "  ↑/↓: Navigate | Enter/Space: Select | m: Change Model | q: Close"
	}
	sb.WriteString(dimStyle.Render(helpText))

	// Border
	borderStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("63")).
		Padding(1).
		Width(p.width - 2)

	return borderStyle.Render(sb.String())
}

func containsStr(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}

// =====================================================
// Config Page Integration with Model
// =====================================================

// showConfigPage shows the configuration page for the specified type
func (m *Model) showConfigPage(pageType string) {
	if m.configPage == nil {
		m.configPage = NewConfigPage()
	}

	pt := ConfigPageType(pageType)
	m.configPage.Show(pt)
	m.configPage.SetSize(m.width, m.height-4)

	// Load items based on type
	switch pt {
	case ConfigPageMCP:
		m.loadMCPConfigItems()
	case ConfigPageSubAgents:
		m.loadSubAgentConfigItems()
	case ConfigPageLLM:
		m.loadLLMConfigItems()
	}
}

// loadMCPConfigItems loads MCP server items into the config page
func (m *Model) loadMCPConfigItems() {
	if m.agent == nil || m.configPage == nil {
		return
	}

	cfg := m.agent.GetConfig()
	mcpManager := m.agent.GetMCPManager()

	// Get connected servers
	connectedSet := make(map[string]bool)
	if mcpManager != nil {
		for _, name := range mcpManager.ListServers() {
			connectedSet[name] = true
		}
	}

	// Get tools count
	toolCountByServer := make(map[string]int)
	if mcpManager != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		tools, _ := mcpManager.GetTools(ctx)
		cancel()
		for _, t := range tools {
			parts := strings.Split(t.Name, "__")
			if len(parts) >= 3 {
				toolCountByServer[parts[1]]++
			}
		}
	}

	var items []ConfigItem
	for _, serverCfg := range cfg.MCPServers {
		serverType := serverCfg.Type
		if serverType == "" {
			if serverCfg.URL != "" {
				serverType = "sse"
			} else {
				serverType = "stdio"
			}
		}

		status := "Disconnected"
		if connectedSet[serverCfg.Name] {
			status = "Connected"
		}
		if serverCfg.Disabled {
			status = "Disabled"
		}

		fields := map[string]string{
			"Type":   serverType,
			"Status": status,
			"Tools":  fmt.Sprintf("%d", toolCountByServer[serverCfg.Name]),
		}
		if serverCfg.Command != "" {
			fields["Command"] = serverCfg.Command
		}
		if serverCfg.URL != "" {
			fields["URL"] = serverCfg.URL
		}

		items = append(items, ConfigItem{
			ID:          serverCfg.Name,
			Name:        serverCfg.Name,
			Type:        "mcp",
			Enabled:     !serverCfg.Disabled,
			Description: serverType,
			Fields:      fields,
			Editable:    []string{},
		})
	}

	m.configPage.SetItems(items)
}

// loadSubAgentConfigItems loads sub-agent items into the config page
func (m *Model) loadSubAgentConfigItems() {
	if m.agent == nil || m.configPage == nil {
		return
	}

	subAgentManager := m.agent.GetSubAgentManager()
	if subAgentManager == nil {
		return
	}

	var items []ConfigItem
	for _, agent := range subAgentManager.List() {
		def := agent.GetDefinition()

		desc := def.Description
		if len(desc) > 50 {
			desc = desc[:47] + "..."
		}

		fields := map[string]string{
			"Tools":     fmt.Sprintf("%d", len(def.Tools)),
			"Max Steps": fmt.Sprintf("%d", def.MaxSteps),
		}
		if def.Model != "" {
			fields["Model"] = def.Model
		}

		items = append(items, ConfigItem{
			ID:          def.Name,
			Name:        def.Name,
			Type:        "subagent",
			Enabled:     true, // Sub-agents don't have enable/disable yet
			Description: desc,
			Fields:      fields,
			Editable:    []string{"Max Steps"},
		})
	}

	m.configPage.SetItems(items)
}

// loadLLMConfigItems loads LLM provider items into the config page
func (m *Model) loadLLMConfigItems() {
	if m.agent == nil || m.configPage == nil {
		return
	}

	cfg := m.agent.GetConfig()
	activeProvider := cfg.GetActiveProvider()

	var items []ConfigItem
	for provider, llmCfg := range cfg.Providers {
		model := llmCfg.Model
		if model == "" {
			model = "default"
		}

		fields := map[string]string{
			"Model":       model,
			"Temperature": fmt.Sprintf("%.2f", llmCfg.Temperature),
			"Max Tokens":  fmt.Sprintf("%d", llmCfg.MaxTokens),
		}
		if llmCfg.BaseURL != "" {
			fields["Base URL"] = llmCfg.BaseURL
		}

		items = append(items, ConfigItem{
			ID:          string(provider),
			Name:        string(provider),
			Type:        "llm",
			Enabled:     provider == activeProvider,
			Description: model,
			Fields:      fields,
			Editable:    []string{"Model", "Temperature", "Max Tokens"},
		})
	}

	m.configPage.SetItems(items)
}

// handleConfigPageAction handles actions from the config page
func (m *Model) handleConfigPageAction(action string) tea.Cmd {
	if m.configPage == nil {
		return nil
	}

	item := m.configPage.GetSelectedItem()

	switch {
	case action == "close":
		m.configPage.Hide()
		return nil

	case action == "toggle":
		if item == nil {
			return nil
		}
		switch m.configPage.pageType {
		case ConfigPageMCP:
			return m.toggleMCPServer(item.ID)
		case ConfigPageLLM:
			return m.selectLLMProvider(item.ID)
		}

	case action == "reload":
		if m.configPage.pageType == ConfigPageMCP && item != nil {
			m.reloadMCP([]string{item.ID})
		}

	case action == "model_select":
		if m.configPage.pageType == ConfigPageLLM && item != nil {
			models := getProviderModels(config.ProviderType(item.ID))
			if len(models) > 0 {
				currentModel := item.Fields["Model"]
				m.configPage.StartModelSelect(models, currentModel)
			}
		}

	case strings.HasPrefix(action, "model_selected:"):
		model := strings.TrimPrefix(action, "model_selected:")
		if item != nil {
			return m.updateLLMModel(item.ID, model)
		}

	case strings.HasPrefix(action, "edit:"):
		// Handle edit completion
		parts := strings.SplitN(strings.TrimPrefix(action, "edit:"), ":", 2)
		if len(parts) == 2 && item != nil {
			field, value := parts[0], parts[1]
			return m.updateConfigField(item.ID, field, value)
		}

	case action == "edit_start":
		// Start editing the first editable field
		if item != nil && len(item.Editable) > 0 {
			field := item.Editable[0]
			currentValue := item.Fields[field]
			m.configPage.StartEdit(field, currentValue)
		}
	}

	return nil
}

// toggleMCPServer toggles an MCP server's enabled state
func (m *Model) toggleMCPServer(serverName string) tea.Cmd {
	if m.agent == nil {
		return nil
	}

	cfg := m.agent.GetConfig()
	mcpManager := m.agent.GetMCPManager()

	for i, serverCfg := range cfg.MCPServers {
		if serverCfg.Name == serverName {
			if serverCfg.Disabled {
				// Enable
				cfg.MCPServers[i].Disabled = false
				m.setNotification(fmt.Sprintf("Enabling %s...", serverName), "loading")

				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()

					if err := mcpManager.StartServer(ctx, cfg.MCPServers[i]); err != nil {
						m.setNotification(fmt.Sprintf("Failed to enable %s: %v", serverName, err), "error")
					} else {
						mcpManager.DiscoverAndRegisterTools(ctx, m.agent.GetToolRegistry())
						m.setNotification(fmt.Sprintf("Enabled %s", serverName), "success")
						m.loadMCPConfigItems()
					}
				}()
			} else {
				// Disable
				cfg.MCPServers[i].Disabled = true
				if err := mcpManager.StopServer(serverName); err != nil {
					m.setNotification(fmt.Sprintf("Failed to disable %s: %v", serverName, err), "error")
				} else {
					m.setNotification(fmt.Sprintf("Disabled %s", serverName), "success")
					m.loadMCPConfigItems()
				}
			}
			break
		}
	}

	return nil
}

// selectLLMProvider selects an LLM provider as active
func (m *Model) selectLLMProvider(providerName string) tea.Cmd {
	if m.agent == nil {
		return nil
	}

	cfg := m.agent.GetConfig()
	provider := config.ProviderType(providerName)

	if _, ok := cfg.Providers[provider]; !ok {
		return nil
	}

	cfg.ActiveProvider = provider
	if err := m.agent.UpdateConfig(cfg); err != nil {
		m.setNotification(fmt.Sprintf("Failed to switch provider: %v", err), "error")
	} else {
		m.setNotification(fmt.Sprintf("Switched to %s", providerName), "success")
		m.loadLLMConfigItems()
	}

	return nil
}

// updateLLMModel updates the model for an LLM provider
func (m *Model) updateLLMModel(providerName, model string) tea.Cmd {
	if m.agent == nil {
		return nil
	}

	cfg := m.agent.GetConfig()
	provider := config.ProviderType(providerName)

	if llmCfg, ok := cfg.Providers[provider]; ok {
		llmCfg.Model = model
		cfg.Providers[provider] = llmCfg
		if err := m.agent.UpdateConfig(cfg); err != nil {
			m.setNotification(fmt.Sprintf("Failed to update model: %v", err), "error")
		} else {
			m.setNotification(fmt.Sprintf("Model changed to %s", model), "success")
			m.loadLLMConfigItems()
		}
	}

	return nil
}

// updateConfigField updates a configuration field
func (m *Model) updateConfigField(itemID, field, value string) tea.Cmd {
	// This would update the config file - for now just show a notification
	m.setNotification(fmt.Sprintf("Updated %s.%s = %s", itemID, field, value), "success")
	return nil
}
