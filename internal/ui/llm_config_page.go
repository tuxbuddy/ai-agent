package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tuxbuddy/tuxai-agent/internal/config"
	"github.com/tuxbuddy/tuxai-agent/internal/platform"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// LLMConfigPage represents a form-based configuration page for LLM providers
type LLMConfigPage struct {
	visible    bool
	width      int
	height     int
	configPath string

	// View mode: "list" or "edit"
	viewMode string

	// List view state
	providers      []llmProviderItem
	selectedIndex  int
	listScrollTop  int
	listVisibleMax int

	// Edit view state
	editingIndex     int // -1 for new provider
	editProvider     llmProviderItem
	originalProvider llmProviderItem // Original values before editing (for change detection)
	editFocused      int             // Which field is focused
	inputs           []textinput.Model

	// State
	hasListChanges   bool   // Changes in list view (add/delete/set active)
	errorMsg         string
	successMsg       string
	showConfirm      bool
	confirmType      string // "delete", "discard", "save"
	confirmIndex     int
	confirmSelection int // 0=Save, 1=Discard, 2=Cancel
}

// llmProviderItem represents a provider in the list
type llmProviderItem struct {
	Name        string
	Model       string
	BaseURL     string
	APIKey      string
	Temperature float64
	MaxTokens   int
	IsActive    bool
}

// Field indices for LLM edit mode
const (
	llmFieldName = iota
	llmFieldModel
	llmFieldBaseURL
	llmFieldAPIKey
	llmFieldTemperature
	llmFieldMaxTokens
)

const numLLMEditFields = 6

// NewLLMConfigPage creates a new LLM configuration page
func NewLLMConfigPage() *LLMConfigPage {
	page := &LLMConfigPage{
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
func (p *LLMConfigPage) initInputs() {
	p.inputs = make([]textinput.Model, numLLMEditFields)

	// Provider Name
	p.inputs[llmFieldName] = textinput.New()
	p.inputs[llmFieldName].Placeholder = "openai, claude, deepseek..."
	p.inputs[llmFieldName].CharLimit = 32
	p.inputs[llmFieldName].Width = 30

	// Model
	p.inputs[llmFieldModel] = textinput.New()
	p.inputs[llmFieldModel].Placeholder = "gpt-4o, claude-3-5-sonnet..."
	p.inputs[llmFieldModel].CharLimit = 64
	p.inputs[llmFieldModel].Width = 50

	// Base URL
	p.inputs[llmFieldBaseURL] = textinput.New()
	p.inputs[llmFieldBaseURL].Placeholder = "https://api.openai.com/v1 (optional)"
	p.inputs[llmFieldBaseURL].CharLimit = 256
	p.inputs[llmFieldBaseURL].Width = 60

	// API Key
	p.inputs[llmFieldAPIKey] = textinput.New()
	p.inputs[llmFieldAPIKey].Placeholder = "sk-..."
	p.inputs[llmFieldAPIKey].CharLimit = 256
	p.inputs[llmFieldAPIKey].Width = 60
	p.inputs[llmFieldAPIKey].EchoMode = textinput.EchoPassword

	// Temperature
	p.inputs[llmFieldTemperature] = textinput.New()
	p.inputs[llmFieldTemperature].Placeholder = "0.7"
	p.inputs[llmFieldTemperature].CharLimit = 5
	p.inputs[llmFieldTemperature].Width = 10

	// Max Tokens
	p.inputs[llmFieldMaxTokens] = textinput.New()
	p.inputs[llmFieldMaxTokens].Placeholder = "4096"
	p.inputs[llmFieldMaxTokens].CharLimit = 6
	p.inputs[llmFieldMaxTokens].Width = 10
}

// IsVisible returns whether the page is visible
func (p *LLMConfigPage) IsVisible() bool {
	return p.visible
}

// IsConfirmShowing returns whether a confirmation dialog is showing
func (p *LLMConfigPage) IsConfirmShowing() bool {
	return p.showConfirm
}

// Show shows the configuration page
func (p *LLMConfigPage) Show() {
	p.visible = true
	p.viewMode = "list"
	p.selectedIndex = 0
	p.listScrollTop = 0
	p.editingIndex = -1
	p.hasListChanges = false
	p.errorMsg = ""
	p.successMsg = ""
	p.showConfirm = false
	p.loadProviders()
}

// Hide hides the configuration page
func (p *LLMConfigPage) Hide() {
	p.visible = false
	p.showConfirm = false
}

// SetSize sets the page size
func (p *LLMConfigPage) SetSize(width, height int) {
	p.width = width
	p.height = height
}

// loadProviders loads providers from config
func (p *LLMConfigPage) loadProviders() {
	// Find config path using platform.ConfigDirName for correct directory
	homeDir, _ := os.UserHomeDir()
	p.configPath = filepath.Join(homeDir, "."+platform.ConfigDirName, "config.json")

	cfg, err := config.LoadConfig(p.configPath)
	if err != nil {
		p.errorMsg = fmt.Sprintf("Failed to load config: %v", err)
		return
	}

	p.providers = make([]llmProviderItem, 0)
	activeProvider := cfg.GetActiveProvider()

	for providerType, llmCfg := range cfg.Providers {
		item := llmProviderItem{
			Name:        string(providerType),
			Model:       llmCfg.Model,
			BaseURL:     llmCfg.BaseURL,
			APIKey:      llmCfg.APIKey,
			Temperature: llmCfg.Temperature,
			MaxTokens:   llmCfg.MaxTokens,
			IsActive:    providerType == activeProvider,
		}
		p.providers = append(p.providers, item)
	}

	// Sort to put active provider first
	for i, provider := range p.providers {
		if provider.IsActive && i > 0 {
			p.providers[0], p.providers[i] = p.providers[i], p.providers[0]
			break
		}
	}
}

// saveProviders saves providers to config
func (p *LLMConfigPage) saveProviders() error {
	cfg, err := config.LoadConfig(p.configPath)
	if err != nil {
		return err
	}

	// Clear and rebuild providers
	cfg.Providers = make(map[config.ProviderType]config.LLMConfig)
	for _, item := range p.providers {
		providerType := config.ProviderType(item.Name)
		cfg.Providers[providerType] = config.LLMConfig{
			Model:       item.Model,
			BaseURL:     item.BaseURL,
			APIKey:      item.APIKey,
			Temperature: item.Temperature,
			MaxTokens:   item.MaxTokens,
		}
		if item.IsActive {
			cfg.ActiveProvider = providerType
		}
	}

	return cfg.SaveConfig(p.configPath)
}

// HandleKey handles keyboard input and returns an action string
func (p *LLMConfigPage) HandleKey(key string) string {
	// Handle confirm dialog first
	if p.showConfirm {
		return p.handleConfirmKey(key)
	}

	if p.viewMode == "list" {
		return p.handleListKey(key)
	}
	return p.handleEditKey(key)
}

// handleConfirmKey handles keys when confirm dialog is showing
func (p *LLMConfigPage) handleConfirmKey(key string) string {
	switch p.confirmType {
	case "delete":
		switch key {
		case "y", "Y":
			p.deleteProvider(p.confirmIndex)
			p.showConfirm = false
			p.successMsg = "Provider deleted"
		case "n", "N", "esc":
			p.showConfirm = false
		}
	case "edit_discard":
		// Confirmation for exiting edit view with changes
		switch key {
		case "left", "right":
			if p.confirmSelection == 0 {
				p.confirmSelection = 1
			} else {
				p.confirmSelection = 0
			}
		case "enter":
			if p.confirmSelection == 0 {
				// Save changes
				if p.saveCurrentEdit() {
					p.viewMode = "list"
				}
				p.showConfirm = false
			} else {
				// Discard changes
				p.showConfirm = false
				p.viewMode = "list"
			}
		case "esc":
			p.showConfirm = false
		}
	case "discard":
		switch key {
		case "left", "right":
			if p.confirmSelection == 0 {
				p.confirmSelection = 1
			} else {
				p.confirmSelection = 0
			}
		case "enter":
			if p.confirmSelection == 0 {
				// Save changes
				if err := p.saveProviders(); err != nil {
					p.errorMsg = err.Error()
				} else {
					p.hasListChanges = false
					p.successMsg = "Configuration saved"
				}
				p.showConfirm = false
				return "close"
			} else {
				// Discard
				p.showConfirm = false
				return "close"
			}
		case "esc":
			p.showConfirm = false
		}
	}
	return ""
}

// handleListKey handles keys in list view
func (p *LLMConfigPage) handleListKey(key string) string {
	p.errorMsg = ""
	p.successMsg = ""

	switch key {
	case "up", "k":
		if p.selectedIndex > 0 {
			p.selectedIndex--
			if p.selectedIndex < p.listScrollTop {
				p.listScrollTop = p.selectedIndex
			}
		}
	case "down", "j":
		if p.selectedIndex < len(p.providers)-1 {
			p.selectedIndex++
			if p.selectedIndex >= p.listScrollTop+p.listVisibleMax {
				p.listScrollTop = p.selectedIndex - p.listVisibleMax + 1
			}
		}
	case "enter":
		if len(p.providers) > 0 {
			p.startEdit(p.selectedIndex)
		}
	case "n":
		p.startNewProvider()
	case "d":
		if len(p.providers) > 0 {
			p.confirmType = "delete"
			p.confirmIndex = p.selectedIndex
			p.showConfirm = true
		}
	case "a":
		// Set as active provider
		if len(p.providers) > 0 {
			for i := range p.providers {
				p.providers[i].IsActive = (i == p.selectedIndex)
			}
			p.hasListChanges = true
			p.successMsg = fmt.Sprintf("'%s' set as active provider", p.providers[p.selectedIndex].Name)
		}
	case "s":
		if err := p.saveProviders(); err != nil {
			p.errorMsg = err.Error()
		} else {
			p.hasListChanges = false
			p.successMsg = "Configuration saved"
		}
	case "esc":
		if p.hasListChanges {
			p.confirmType = "discard"
			p.confirmSelection = 0
			p.showConfirm = true
		} else {
			return "close"
		}
	}
	return ""
}

// handleEditKey handles keys in edit view
func (p *LLMConfigPage) handleEditKey(key string) string {
	p.errorMsg = ""
	p.successMsg = ""

	switch key {
	case "tab":
		p.nextField()
	case "shift+tab":
		p.prevField()
	case "esc":
		// Check if there are any changes
		if !p.hasEditChanges() {
			// No changes, just go back to list
			p.viewMode = "list"
			return ""
		}
		// Has changes, show confirmation dialog
		p.confirmType = "edit_discard"
		p.confirmSelection = 0 // Default to Save
		p.showConfirm = true
	case "ctrl+s":
		if p.hasEditChanges() {
			p.saveCurrentEdit()
		} else {
			p.successMsg = "No changes to save"
		}
	}
	return ""
}

// nextField moves to next field
func (p *LLMConfigPage) nextField() {
	p.inputs[p.editFocused].Blur()
	p.editFocused = (p.editFocused + 1) % numLLMEditFields
	p.inputs[p.editFocused].Focus()
}

// prevField moves to previous field
func (p *LLMConfigPage) prevField() {
	p.inputs[p.editFocused].Blur()
	p.editFocused = (p.editFocused - 1 + numLLMEditFields) % numLLMEditFields
	p.inputs[p.editFocused].Focus()
}

// startEdit starts editing a provider
func (p *LLMConfigPage) startEdit(index int) {
	p.editingIndex = index
	p.editProvider = p.providers[index]
	p.originalProvider = p.providers[index] // Save original for change detection
	p.viewMode = "edit"
	p.editFocused = llmFieldModel // Start at model field since name shouldn't change often
	p.populateInputs()
	p.inputs[p.editFocused].Focus()
}

// startNewProvider starts creating a new provider
func (p *LLMConfigPage) startNewProvider() {
	p.editingIndex = -1
	p.editProvider = llmProviderItem{
		Temperature: 0.7,
		MaxTokens:   4096,
	}
	p.originalProvider = llmProviderItem{} // Empty for new provider
	p.viewMode = "edit"
	p.editFocused = llmFieldName
	p.populateInputs()
	p.inputs[p.editFocused].Focus()
}

// populateInputs fills inputs from editProvider
func (p *LLMConfigPage) populateInputs() {
	p.inputs[llmFieldName].SetValue(p.editProvider.Name)
	p.inputs[llmFieldModel].SetValue(p.editProvider.Model)
	p.inputs[llmFieldBaseURL].SetValue(p.editProvider.BaseURL)
	p.inputs[llmFieldAPIKey].SetValue(p.editProvider.APIKey)
	p.inputs[llmFieldTemperature].SetValue(fmt.Sprintf("%.2f", p.editProvider.Temperature))
	p.inputs[llmFieldMaxTokens].SetValue(fmt.Sprintf("%d", p.editProvider.MaxTokens))
}

// collectInputs collects values from inputs to editProvider
func (p *LLMConfigPage) collectInputs() {
	p.editProvider.Name = strings.TrimSpace(p.inputs[llmFieldName].Value())
	p.editProvider.Model = strings.TrimSpace(p.inputs[llmFieldModel].Value())
	p.editProvider.BaseURL = strings.TrimSpace(p.inputs[llmFieldBaseURL].Value())
	p.editProvider.APIKey = strings.TrimSpace(p.inputs[llmFieldAPIKey].Value())

	if temp, err := strconv.ParseFloat(p.inputs[llmFieldTemperature].Value(), 64); err == nil {
		p.editProvider.Temperature = temp
	}
	if tokens, err := strconv.Atoi(p.inputs[llmFieldMaxTokens].Value()); err == nil {
		p.editProvider.MaxTokens = tokens
	}
}

// hasEditChanges checks if the current edit has changes compared to original
func (p *LLMConfigPage) hasEditChanges() bool {
	p.collectInputs()
	// For new provider, always has changes if name is not empty
	if p.editingIndex < 0 {
		return p.editProvider.Name != ""
	}
	// Compare with original
	return p.editProvider.Name != p.originalProvider.Name ||
		p.editProvider.Model != p.originalProvider.Model ||
		p.editProvider.BaseURL != p.originalProvider.BaseURL ||
		p.editProvider.APIKey != p.originalProvider.APIKey ||
		p.editProvider.Temperature != p.originalProvider.Temperature ||
		p.editProvider.MaxTokens != p.originalProvider.MaxTokens
}

// saveCurrentEdit saves the current edit to the list and file
// Returns true if saved successfully, false otherwise
func (p *LLMConfigPage) saveCurrentEdit() bool {
	p.collectInputs()

	if p.editProvider.Name == "" {
		p.errorMsg = "Provider name is required"
		return false
	}

	if p.editingIndex >= 0 {
		// Update existing provider
		p.providers[p.editingIndex] = p.editProvider
		// Save to file immediately for edit operations
		if err := p.saveProviders(); err != nil {
			p.errorMsg = err.Error()
			return false
		}
		p.successMsg = "Provider updated"
	} else {
		// Add new provider - this is a list-level change
		p.providers = append(p.providers, p.editProvider)
		p.selectedIndex = len(p.providers) - 1
		p.hasListChanges = true
		p.successMsg = "Provider added (press S to save to file)"
	}
	return true
}

// deleteProvider deletes a provider
func (p *LLMConfigPage) deleteProvider(index int) {
	if index >= 0 && index < len(p.providers) {
		p.providers = append(p.providers[:index], p.providers[index+1:]...)
		if p.selectedIndex >= len(p.providers) {
			p.selectedIndex = len(p.providers) - 1
		}
		if p.selectedIndex < 0 {
			p.selectedIndex = 0
		}
		p.hasListChanges = true
	}
}

// Update handles tea.Msg
func (p *LLMConfigPage) Update(msg tea.Msg) tea.Cmd {
	if !p.visible || p.showConfirm {
		return nil
	}

	if p.viewMode != "edit" {
		return nil
	}

	var cmd tea.Cmd
	p.inputs[p.editFocused], cmd = p.inputs[p.editFocused].Update(msg)
	return cmd
}

// Render renders the configuration page
func (p *LLMConfigPage) Render() string {
	if !p.visible {
		return ""
	}

	if p.viewMode == "edit" {
		return p.renderEditView()
	}
	return p.renderListView()
}

// renderListView renders the list view
func (p *LLMConfigPage) renderListView() string {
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
	activeStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("82"))
	errorStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	successStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("82"))
	pathStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	changedStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("220"))

	linesUsed := 0

	// Header
	title := "⚙ LLM Configuration"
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

	// Provider list
	if len(p.providers) == 0 {
		sb.WriteString(dimStyle.Render("No providers configured. Press 'n' to create one.\n"))
		linesUsed++
	} else {
		// Table header
		sb.WriteString(fmt.Sprintf("  %-12s  %-30s  %-20s  %s\n",
			dimStyle.Render("PROVIDER"),
			dimStyle.Render("MODEL"),
			dimStyle.Render("BASE URL"),
			dimStyle.Render("STATUS")))
		linesUsed++

		// Provider rows
		for i := p.listScrollTop; i < len(p.providers) && i < p.listScrollTop+p.listVisibleMax; i++ {
			provider := p.providers[i]
			name := truncateString(provider.Name, 12)
			model := truncateString(provider.Model, 30)
			baseURL := truncateString(provider.BaseURL, 20)
			if baseURL == "" {
				baseURL = "(default)"
			}
			status := ""
			if provider.IsActive {
				status = activeStyle.Render("● Active")
			}

			if i == p.selectedIndex {
				sb.WriteString(selectedStyle.Render("▶ "))
				sb.WriteString(fmt.Sprintf("%-12s  %-30s  %-20s  %s", name, model, baseURL, status))
			} else {
				sb.WriteString("  ")
				sb.WriteString(fmt.Sprintf("%-12s  %-30s  %-20s  %s", name, model, baseURL, status))
			}
			sb.WriteString("\n")
			linesUsed++
		}

		// Scroll indicator
		if len(p.providers) > p.listVisibleMax {
			sb.WriteString(dimStyle.Render(fmt.Sprintf("\nShowing %d-%d of %d providers\n",
				p.listScrollTop+1,
				min(p.listScrollTop+p.listVisibleMax, len(p.providers)),
				len(p.providers))))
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

	// Calculate padding
	reservedLines := 1 + msgLines
	if p.showConfirm {
		reservedLines++
	}
	paddingLines := p.height - linesUsed - reservedLines - 1
	if paddingLines > 0 {
		sb.WriteString(strings.Repeat("\n", paddingLines))
	}

	// Messages
	if p.errorMsg != "" {
		sb.WriteString(errorStyle.Render("Error: " + p.errorMsg))
		sb.WriteString("\n")
	}
	if p.successMsg != "" {
		sb.WriteString(successStyle.Render("✓ " + p.successMsg))
		sb.WriteString("\n")
	}

	// Bottom bar
	if p.showConfirm {
		sb.WriteString(p.renderConfirmBar())
	} else {
		sb.WriteString(dimStyle.Render("↑/↓: Navigate | Enter: Edit | n: New | d: Delete | a: Set Active | s: Save | Esc: Save & Close"))
	}

	return sb.String()
}

// renderEditView renders the edit view
func (p *LLMConfigPage) renderEditView() string {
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
	title := "⚙ Edit LLM Provider"
	if p.editingIndex < 0 {
		title = "⚙ New LLM Provider"
	}
	sb.WriteString(headerStyle.Render(title))
	sb.WriteString("\n\n")

	// Form fields
	fields := []struct {
		label string
		index int
		hint  string
	}{
		{"Provider:", llmFieldName, "openai, claude, deepseek, glm, ollama, hunyuan"},
		{"Model:", llmFieldModel, ""},
		{"Base URL:", llmFieldBaseURL, "Leave empty for default"},
		{"API Key:", llmFieldAPIKey, ""},
		{"Temperature:", llmFieldTemperature, "0.0 - 2.0"},
		{"Max Tokens:", llmFieldMaxTokens, ""},
	}

	for _, f := range fields {
		if p.editFocused == f.index {
			sb.WriteString(focusedLabelStyle.Render(f.label))
		} else {
			sb.WriteString(labelStyle.Render(f.label))
		}
		sb.WriteString(p.inputs[f.index].View())
		if f.hint != "" && p.editFocused == f.index {
			sb.WriteString(dimStyle.Render("  " + f.hint))
		}
		sb.WriteString("\n")
	}

	sb.WriteString("\n")

	// Messages
	if p.errorMsg != "" {
		sb.WriteString(errorStyle.Render("Error: " + p.errorMsg))
		sb.WriteString("\n")
	}
	if p.successMsg != "" {
		sb.WriteString(successStyle.Render("✓ " + p.successMsg))
		sb.WriteString("\n")
	}

	// Bottom bar
	if p.showConfirm {
		sb.WriteString(p.renderConfirmBar())
	} else {
		sb.WriteString(dimStyle.Render("Tab: Next field | Shift+Tab: Prev field | Ctrl+S: Save | Esc: Save & Back"))
	}

	return sb.String()
}

// renderConfirmBar renders the confirmation bar
func (p *LLMConfigPage) renderConfirmBar() string {
	warningStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("220")).
		Bold(true)
	dimStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("246"))
	selectedStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("39")).
		Bold(true)

	switch p.confirmType {
	case "delete":
		return warningStyle.Render("Delete this provider? ") + dimStyle.Render("(y/n)")
	case "edit_discard":
		var saveBtn, discardBtn string
		if p.confirmSelection == 0 {
			saveBtn = selectedStyle.Render("[Save]")
			discardBtn = dimStyle.Render(" Discard ")
		} else {
			saveBtn = dimStyle.Render(" Save ")
			discardBtn = selectedStyle.Render("[Discard]")
		}
		return warningStyle.Render("Save changes? ") + saveBtn + " " + discardBtn + dimStyle.Render(" (←/→ to select, Enter to confirm, Esc to cancel)")
	case "discard":
		var saveBtn, discardBtn string
		if p.confirmSelection == 0 {
			saveBtn = selectedStyle.Render("[Save]")
			discardBtn = dimStyle.Render(" Discard ")
		} else {
			saveBtn = dimStyle.Render(" Save ")
			discardBtn = selectedStyle.Render("[Discard]")
		}
		return warningStyle.Render("Unsaved changes! ") + saveBtn + " " + discardBtn + dimStyle.Render(" (←/→ to select, Enter to confirm, Esc to cancel)")
	}
	return ""
}
