package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tuxbuddy/tuxai-agent/internal/config"
	"github.com/tuxbuddy/tuxai-agent/internal/platform"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// MCPEditor represents a text editor for MCP configuration
type MCPEditor struct {
	visible   bool
	width     int
	height    int
	editor    textarea.Model
	configPath string
	originalContent string
	hasChanges bool
	errorMsg   string
	showConfirm bool      // Show confirmation dialog
	confirmSelection int  // 0=Save, 1=Discard, 2=Cancel
}

// NewMCPEditor creates a new MCP configuration editor
func NewMCPEditor() *MCPEditor {
	ta := textarea.New()
	ta.Placeholder = "Enter MCP configuration in JSON format..."
	ta.ShowLineNumbers = true
	ta.SetHeight(20)
	ta.SetWidth(80)
	ta.CharLimit = 0 // No limit
	
	return &MCPEditor{
		visible: false,
		editor:  ta,
	}
}

// IsVisible returns whether the editor is visible
func (e *MCPEditor) IsVisible() bool {
	return e.visible
}

// IsConfirmShowing returns whether the confirmation dialog is showing
func (e *MCPEditor) IsConfirmShowing() bool {
	return e.showConfirm
}

// Show shows the editor and loads the MCP configuration
func (e *MCPEditor) Show(cfg *config.AgentConfig, configPath string) {
	e.visible = true
	e.configPath = configPath
	e.errorMsg = ""
	e.hasChanges = false
	
	// Generate JSON content from MCPServers
	content := e.generateMCPJSON(cfg)
	e.originalContent = content
	e.editor.SetValue(content)
	e.editor.Focus()
}

// Hide hides the editor
func (e *MCPEditor) Hide() {
	e.visible = false
	e.editor.Blur()
}

// SetSize sets the editor size
func (e *MCPEditor) SetSize(width, height int) {
	e.width = width
	e.height = height
	// Reserve space for header (2 lines) and footer (1 line)
	editorHeight := height - 4
	if editorHeight < 5 {
		editorHeight = 5
	}
	editorWidth := width - 4
	if editorWidth < 40 {
		editorWidth = 40
	}
	e.editor.SetHeight(editorHeight)
	e.editor.SetWidth(editorWidth)
}

// generateMCPJSON generates JSON representation of MCP servers
func (e *MCPEditor) generateMCPJSON(cfg *config.AgentConfig) string {
	// Create the mcpServers object format
	mcpServers := make(map[string]interface{})
	
	for _, server := range cfg.MCPServers {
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
		if server.Disabled {
			serverObj["disabled"] = server.Disabled
		}
		
		mcpServers[server.Name] = serverObj
	}
	
	wrapper := map[string]interface{}{
		"mcpServers": mcpServers,
	}
	
	data, err := json.MarshalIndent(wrapper, "", "  ")
	if err != nil {
		return "{\"mcpServers\": {}}"
	}
	return string(data)
}

// HandleKey handles key events and returns an action string
func (e *MCPEditor) HandleKey(key string) string {
	// Handle confirmation dialog
	if e.showConfirm {
		switch key {
		case "left", "h":
			e.confirmSelection = (e.confirmSelection - 1 + 3) % 3
			return ""
		case "right", "l":
			e.confirmSelection = (e.confirmSelection + 1) % 3
			return ""
		case "enter":
			switch e.confirmSelection {
			case 0: // Save
				e.showConfirm = false
				return "save_and_close"
			case 1: // Discard
				e.showConfirm = false
				return "discard"
			case 2: // Cancel
				e.showConfirm = false
				return ""
			}
		case "esc":
			e.showConfirm = false
			return ""
		}
		return ""
	}
	
	// Normal mode
	switch key {
	case "esc":
		// If there's an error message, first ESC clears it
		if e.errorMsg != "" {
			e.errorMsg = ""
			return ""
		}
		if e.hasChanges {
			e.showConfirm = true
			e.confirmSelection = 0 // Default to Save
			return ""
		}
		return "close"
	}
	return ""
}

// Update handles textarea updates
func (e *MCPEditor) Update(msg tea.Msg) tea.Cmd {
	// Don't update editor when confirmation dialog is shown
	if e.showConfirm {
		return nil
	}
	
	var cmd tea.Cmd
	e.editor, cmd = e.editor.Update(msg)
	
	// Check for changes
	if e.editor.Value() != e.originalContent {
		e.hasChanges = true
	}
	
	return cmd
}

// ValidateJSON validates the current content as JSON and returns any error
func (e *MCPEditor) ValidateJSON() error {
	content := e.editor.Value()

	// First check if it's valid JSON at all
	var raw interface{}
	if err := json.Unmarshal([]byte(content), &raw); err != nil {
		e.errorMsg = friendlyError(err)
		return fmt.Errorf("invalid JSON syntax: %w", err)
	}

	// Check if it has the expected structure
	var wrapper struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}

	if err := json.Unmarshal([]byte(content), &wrapper); err != nil {
		e.errorMsg = friendlyError(err)
		return fmt.Errorf("invalid structure: %w", err)
	}

	if wrapper.MCPServers == nil {
		e.errorMsg = "配置缺少 'mcpServers' 字段，请检查 JSON 结构"
		return fmt.Errorf("missing 'mcpServers' field")
	}

	// Validate each server config
	for name, serverData := range wrapper.MCPServers {
		var server config.MCPServerConfig
		if err := json.Unmarshal(serverData, &server); err != nil {
			e.errorMsg = friendlyError(err)
			return fmt.Errorf("invalid config for server '%s': %w", name, err)
		}

		// Check that server has at least command or url
		if server.Command == "" && server.URL == "" {
			e.errorMsg = fmt.Sprintf("服务器 '%s' 配置缺少 'command' 或 'url'", name)
			return fmt.Errorf("server '%s' must have either 'command' or 'url'", name)
		}
	}

	return nil
}

// Save saves the MCP configuration to file
func (e *MCPEditor) Save(cfg *config.AgentConfig) error {
	content := e.editor.Value()

	// Validate JSON first
	if err := e.ValidateJSON(); err != nil {
		// e.errorMsg is already populated by ValidateJSON with a
		// friendly message; just propagate the error.
		return err
	}

	// Parse the JSON to extract mcpServers
	var wrapper struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}

	if err := json.Unmarshal([]byte(content), &wrapper); err != nil {
		e.errorMsg = friendlyError(err)
		return fmt.Errorf("invalid JSON: %w", err)
	}

	// Parse each server
	newServers := make([]config.MCPServerConfig, 0, len(wrapper.MCPServers))
	for name, serverData := range wrapper.MCPServers {
		var server config.MCPServerConfig
		if err := json.Unmarshal(serverData, &server); err != nil {
			e.errorMsg = friendlyError(err)
			return fmt.Errorf("invalid server config for '%s': %w", name, err)
		}
		server.Name = name
		newServers = append(newServers, server)
	}

	// Update config
	cfg.MCPServers = newServers

	// Save to config file
	if e.configPath != "" {
		if err := cfg.SaveConfig(e.configPath); err != nil {
			e.errorMsg = friendlyError(err)
			return fmt.Errorf("failed to save config: %w", err)
		}
	}

	e.originalContent = content
	e.hasChanges = false
	e.errorMsg = ""
	return nil
}

// GetConfigPath returns the config file path
func (e *MCPEditor) GetConfigPath() string {
	return e.configPath
}

// Render renders the editor
func (e *MCPEditor) Render() string {
	if !e.visible {
		return ""
	}
	
	var sb strings.Builder
	
	// Styles
	headerStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("39")).
		Background(lipgloss.Color("236")).
		Padding(0, 1)
	
	dimStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("246"))
	errorStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	pathStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	changedStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("220"))
	
	// Header line: title + file path
	title := "⚙ MCP Server Configuration"
	if e.hasChanges {
		title += changedStyle.Render(" [Modified]")
	}
	sb.WriteString(headerStyle.Render(title))
	sb.WriteString("\n")
	
	// File path
	configDisplay := simplifyPath(e.configPath)
	if configDisplay == "" {
		configDisplay = "(memory only)"
	}
	sb.WriteString(dimStyle.Render("File: "))
	sb.WriteString(pathStyle.Render(configDisplay))
	sb.WriteString("\n")
	
	// Editor
	sb.WriteString(e.editor.View())
	sb.WriteString("\n")
	
	// Bottom bar: error message or help/confirm
	if e.errorMsg != "" {
		sb.WriteString(errorStyle.Render("Error: " + e.errorMsg))
		sb.WriteString(dimStyle.Render(" | Esc: Clear error"))
	} else if e.showConfirm {
		sb.WriteString(e.renderConfirmBar())
	} else {
		sb.WriteString(dimStyle.Render("Esc: Save & Close"))
	}
	
	return sb.String()
}

// renderConfirmBar renders the confirmation bar at the bottom
func (e *MCPEditor) renderConfirmBar() string {
	warningStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("220")).
		Bold(true)
	
	selectedStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("0")).
		Background(lipgloss.Color("39")).
		Padding(0, 1)
	
	normalStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("252")).
		Padding(0, 1)
	
	dimStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("246"))
	
	var sb strings.Builder
	sb.WriteString(warningStyle.Render("⚠ Unsaved changes: "))
	
	// Buttons
	buttons := []string{"Save", "Discard", "Cancel"}
	for i, btn := range buttons {
		if i == e.confirmSelection {
			sb.WriteString(selectedStyle.Render(btn))
		} else {
			sb.WriteString(normalStyle.Render(btn))
		}
		sb.WriteString(" ")
	}
	
	sb.WriteString(dimStyle.Render("(←/→ select, Enter confirm)"))
	
	return sb.String()
}

// getMCPConfigPath returns the path to the MCP configuration file
// It checks multiple locations in order of priority
func getMCPConfigPath(configPath string) string {
	// If a config path is provided, use it
	if configPath != "" {
		return configPath
	}
	
	// Check for ~/.<ConfigDirName>/mcp.json in current directory
	cwd, err := os.Getwd()
	if err == nil {
		localPath := filepath.Join(cwd, "."+platform.ConfigDirName, "mcp.json")
		if _, err := os.Stat(localPath); err == nil {
			return localPath
		}
	}
	
	// Check home directory
	home, err := os.UserHomeDir()
	if err == nil {
		homePath := filepath.Join(home, "."+platform.ConfigDirName, "mcp.json")
		if _, err := os.Stat(homePath); err == nil {
			return homePath
		}
	}
	
	// Return default path (may not exist yet)
	if home != "" {
		return filepath.Join(home, "."+platform.ConfigDirName, "mcp.json")
	}
	
	return ""
}
