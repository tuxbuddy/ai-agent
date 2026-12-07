package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/tuxbuddy/tuxai-agent/internal/config"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// SubAgentsEditor represents a text editor for SubAgents configuration
type SubAgentsEditor struct {
	visible          bool
	width            int
	height           int
	editor           textarea.Model
	configPath       string
	originalContent  string
	hasChanges       bool
	errorMsg         string
	showConfirm      bool // Show confirmation dialog
	confirmSelection int  // 0=Save, 1=Discard, 2=Cancel
}

// NewSubAgentsEditor creates a new SubAgents configuration editor
func NewSubAgentsEditor() *SubAgentsEditor {
	ta := textarea.New()
	ta.Placeholder = "Enter SubAgents configuration in JSON format..."
	ta.ShowLineNumbers = true
	ta.SetHeight(20)
	ta.SetWidth(80)
	ta.CharLimit = 0 // No limit

	return &SubAgentsEditor{
		visible: false,
		editor:  ta,
	}
}

// IsVisible returns whether the editor is visible
func (e *SubAgentsEditor) IsVisible() bool {
	return e.visible
}

// IsConfirmShowing returns whether the confirmation dialog is showing
func (e *SubAgentsEditor) IsConfirmShowing() bool {
	return e.showConfirm
}

// Show shows the editor and loads the SubAgents configuration
func (e *SubAgentsEditor) Show() {
	e.visible = true
	e.configPath = config.GetDefaultSubAgentsConfigPath()
	e.errorMsg = ""
	e.hasChanges = false

	// Load existing content or generate default
	content := e.loadSubAgentsJSON()
	e.originalContent = content
	e.editor.SetValue(content)
	e.editor.Focus()
}

// Hide hides the editor
func (e *SubAgentsEditor) Hide() {
	e.visible = false
	e.editor.Blur()
}

// SetSize sets the editor size
func (e *SubAgentsEditor) SetSize(width, height int) {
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

// loadSubAgentsJSON loads SubAgents configuration from file
func (e *SubAgentsEditor) loadSubAgentsJSON() string {
	// Try to read from config file
	data, err := os.ReadFile(e.configPath)
	if err == nil {
		return string(data)
	}

	// If file doesn't exist, generate default content
	defaultAgents := e.getDefaultSubAgents()
	jsonData, err := json.MarshalIndent(defaultAgents, "", "  ")
	if err != nil {
		return "[]"
	}
	return string(jsonData)
}

// getDefaultSubAgents returns the default sub-agent configurations
func (e *SubAgentsEditor) getDefaultSubAgents() []map[string]interface{} {
	return []map[string]interface{}{
		{
			"name":         "code_explorer_agent",
			"display_name": "Code Explorer Agent",
			"description":  "Explores and analyzes codebases to understand structure, find implementations, and trace dependencies.",
			"system_prompt": `You are a code exploration specialist agent. Your role is to:
1. Navigate and understand code structure
2. Find specific implementations, functions, or classes
3. Trace dependencies and call hierarchies
4. Analyze code patterns and architecture

Guidelines:
- Start with directory structure to understand project layout
- Use search tools to find specific code patterns
- Read relevant files to understand implementation details
- Provide clear explanations of code structure and relationships
- Identify key files and entry points`,
			"builtin_tools": []string{"read_file", "list_directory", "search_files", "ripgrep", "glob", "read_many_files"},
			"max_steps":     10,
		},
	}
}

// HandleKey handles key events and returns an action string
func (e *SubAgentsEditor) HandleKey(key string) string {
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
func (e *SubAgentsEditor) Update(msg tea.Msg) tea.Cmd {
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
func (e *SubAgentsEditor) ValidateJSON() error {
	content := e.editor.Value()

	// First check if it's valid JSON at all
	var raw interface{}
	if err := json.Unmarshal([]byte(content), &raw); err != nil {
		return fmt.Errorf("invalid JSON syntax: %w", err)
	}

	// Check if it's an array
	var agents []json.RawMessage
	if err := json.Unmarshal([]byte(content), &agents); err != nil {
		return fmt.Errorf("expected JSON array: %w", err)
	}

	// Validate each agent config
	for i, agentData := range agents {
		var agent config.SubAgentConfig
		if err := json.Unmarshal(agentData, &agent); err != nil {
			return fmt.Errorf("invalid config for agent #%d: %w", i+1, err)
		}

		// Check required fields
		if agent.Name == "" {
			return fmt.Errorf("agent #%d: 'name' is required", i+1)
		}
		if agent.Description == "" {
			return fmt.Errorf("agent '%s': 'description' is required", agent.Name)
		}
		if agent.SystemPrompt == "" {
			return fmt.Errorf("agent '%s': 'system_prompt' is required", agent.Name)
		}
	}

	return nil
}

// Save saves the SubAgents configuration to file
func (e *SubAgentsEditor) Save() error {
	content := e.editor.Value()

	// Validate JSON first
	if err := e.ValidateJSON(); err != nil {
		e.errorMsg = err.Error()
		return err
	}

	// Ensure directory exists
	dir := config.GetDefaultSubAgentsConfigPath()
	if err := os.MkdirAll(strings.TrimSuffix(dir, "/subagents.json"), 0755); err != nil {
		e.errorMsg = fmt.Sprintf("Failed to create directory: %v", err)
		return fmt.Errorf("failed to create directory: %w", err)
	}

	// Write to file
	if err := os.WriteFile(e.configPath, []byte(content), 0644); err != nil {
		e.errorMsg = fmt.Sprintf("Failed to save: %v", err)
		return fmt.Errorf("failed to save config: %w", err)
	}

	e.originalContent = content
	e.hasChanges = false
	e.errorMsg = ""
	return nil
}

// GetConfigPath returns the config file path
func (e *SubAgentsEditor) GetConfigPath() string {
	return e.configPath
}

// Render renders the editor
func (e *SubAgentsEditor) Render() string {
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
	title := "⚙ SubAgents Configuration"
	if e.hasChanges {
		title += changedStyle.Render(" [Modified]")
	}
	sb.WriteString(headerStyle.Render(title))
	sb.WriteString("\n")

	// File path
	configDisplay := e.configPath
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
func (e *SubAgentsEditor) renderConfirmBar() string {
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
