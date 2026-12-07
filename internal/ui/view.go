package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

var (
	helpStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("241")).
			Background(lipgloss.Color("234"))

	// Style for the current working directory path
	pathStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("39")). // Bright blue color
			Bold(true)

	// Style for the path prefix
	pathPrefixStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("245")) // Gray color
)

// View renders the UI
func (m *Model) View() string {
	if m.width == 0 {
		return "Loading..."
	}

	// Full-screen TUI mode: return empty string to avoid bubbletea overwriting terminal
	// PTY output is written directly to stdout in handlePtyOutput for proper cursor handling
	if m.interactiveMode == InteractiveModeFullScreen && m.fullScreenSession != nil {
		// Return empty string - the terminal is being controlled directly by the full-screen program
		return ""
	}

	// Normal mode: blocks + input + help
	return m.renderNormalView()
}

// renderNormalView renders the standard block-based view
func (m *Model) renderNormalView() string {
	// Main viewport with blocks
	viewportContent := m.viewport.View()

	// Check if there's a pending OSC52 sequence to send
	// We prepend it to the view so it gets sent through bubbletea's render pipeline
	// This is important for nested terminal emulators that may intercept OSC52 from stdout
	osc52Prefix := ""
	if m.pendingOSC52 != "" {
		osc52Prefix = m.pendingOSC52
		m.pendingOSC52 = "" // Clear after use
	}

	// Helper to prepend OSC52 if present
	withOSC52 := func(s string) string {
		if osc52Prefix != "" {
			return osc52Prefix + s
		}
		return s
	}

	// Check if MCP editor is active (highest priority overlay)
	if m.mcpEditor != nil && m.mcpEditor.IsVisible() {
		return withOSC52(m.renderMCPEditorView())
	}

	// Check if SubAgents editor is active
	if m.subagentsEditor != nil && m.subagentsEditor.IsVisible() {
		return withOSC52(m.renderSubagentsEditorView())
	}

	// Check if SubAgents config page is active
	if m.subagentsConfigPage != nil && m.subagentsConfigPage.IsVisible() {
		return withOSC52(m.renderSubagentsConfigPageView())
	}

	// Check if LLM config page is active
	if m.llmConfigPage != nil && m.llmConfigPage.IsVisible() {
		return withOSC52(m.renderLLMConfigPageView())
	}

	// Check if config page is active (highest priority overlay)
	if m.configPage != nil && m.configPage.IsVisible() {
		return withOSC52(m.renderConfigPageView())
	}

	// In REPL mode, render terminal emulator content with cursor instead of input box
	if m.interactiveMode == InteractiveModeREPL {
		return withOSC52(m.renderREPLView(viewportContent))
	}

	// In emulator mode (command running, before REPL detection), render emulator at bottom
	if m.emulatorMode && m.currentBlock != nil {
		return withOSC52(m.renderEmulatorModeView(viewportContent))
	}

	// Check if confirmation dialog is active (highest priority)
	if m.confirmationDialog != nil && m.confirmationDialog.IsActive() {
		return withOSC52(m.renderConfirmationView(viewportContent))
	}

	// Check if sandbox confirmation dialog is active
	if m.sandboxConfirmDialog != nil && m.sandboxConfirmDialog.IsActive() {
		return withOSC52(m.renderSandboxConfirmView(viewportContent))
	}

	// Check if history view is active
	if m.historyView != nil && m.historyView.IsVisible() {
		return withOSC52(m.renderHistoryView())
	}

	// Help text or notification
	var helpText string
	if m.notificationManager != nil && m.notificationManager.HasNotification() {
		// Show notification instead of help text
		helpText = m.notificationManager.Render(m.width)
	} else if m.isAgentProcessing {
		// Agent processing takes priority over selection hint
		helpText = "🤖 Agent Processing... | Esc: Cancel task | Ctrl+D: Quit"
	} else if m.selectionState.HasSelection && (m.selectionState.Selecting || m.selectionState.Start != m.selectionState.End) {
		// Only show selection hint when there's actual content selected (not just a click)
		helpText = "📋 Drag to select & auto-copy | Ctrl+C copy | Esc clears"
	} else if !m.mouseEnabled {
		// Mouse is disabled - show hint about how to re-enable
		helpText = "🖱️  Mouse disabled - Ctrl+Shift+M: Enable mouse | Ctrl+D: Quit"
	} else if m.agentMode {
		helpText = "Agent Mode | Ctrl+A: Command | Ctrl+E: Expand | " + CmdHelp + ": Commands | Ctrl+D: Quit"
	} else {
		helpText = "Command Mode | Ctrl+A: Agent | " + CmdHelp + ": Commands | # prefix for agent | Ctrl+D: Quit"
	}

	help := helpStyle.Width(m.width).Render(helpText)

	// When agent is processing, hide input box
	// viewport.View() returns fixed-height content, so help text will be at bottom
	if m.isAgentProcessing {
		return withOSC52(lipgloss.JoinVertical(lipgloss.Left, viewportContent, help))
	}

	// Path indicator above input area
	pathIndicator := ""
	if cwd := m.getCurrentWorkDir(); cwd != "" {
		pathIndicator = pathPrefixStyle.Render("📁 ") + pathStyle.Render(cwd)
	}

	// Input area
	inputView := m.input.View()

	// Compose the view with path indicator
	var mainView string
	if pathIndicator != "" {
		mainView = lipgloss.JoinVertical(
			lipgloss.Left,
			viewportContent,
			pathIndicator,
			inputView,
		)
	} else {
		mainView = lipgloss.JoinVertical(
			lipgloss.Left,
			viewportContent,
			inputView,
		)
	}

	return withOSC52(lipgloss.JoinVertical(lipgloss.Left, mainView, help))
}

// renderMCPEditorView renders the MCP configuration editor overlay
func (m *Model) renderMCPEditorView() string {
	if m.mcpEditor == nil {
		return ""
	}

	// Set size for MCP editor
	m.mcpEditor.SetSize(m.width, m.height)

	// Render MCP editor centered on screen
	return m.mcpEditor.Render()
}

// renderSubagentsEditorView renders the SubAgents configuration editor overlay
func (m *Model) renderSubagentsEditorView() string {
	if m.subagentsEditor == nil {
		return ""
	}

	// Set size for SubAgents editor
	m.subagentsEditor.SetSize(m.width, m.height)

	// Render SubAgents editor
	return m.subagentsEditor.Render()
}

// renderSubagentsConfigPageView renders the SubAgents configuration page overlay
func (m *Model) renderSubagentsConfigPageView() string {
	if m.subagentsConfigPage == nil {
		return ""
	}

	// Set size for SubAgents config page
	m.subagentsConfigPage.SetSize(m.width, m.height)

	// Render SubAgents config page
	return m.subagentsConfigPage.Render()
}

// renderLLMConfigPageView renders the LLM configuration page overlay
func (m *Model) renderLLMConfigPageView() string {
	if m.llmConfigPage == nil {
		return ""
	}

	// Set size for LLM config page
	m.llmConfigPage.SetSize(m.width, m.height)

	// Render LLM config page
	return m.llmConfigPage.Render()
}

// renderConfigPageView renders the configuration page overlay
func (m *Model) renderConfigPageView() string {
	if m.configPage == nil {
		return ""
	}

	// Set size for config page
	m.configPage.SetSize(m.width, m.height)

	// Render config page centered on screen
	configContent := m.configPage.Render()

	return configContent
}

// renderHistoryView renders the session history overlay
func (m *Model) renderHistoryView() string {
	// Render the history view
	historyContent := m.historyView.Render()

	// Calculate position (center of screen)
	historyLines := strings.Split(historyContent, "\n")
	historyHeight := len(historyLines)

	// Calculate vertical padding to center
	topPadding := (m.height - historyHeight) / 2
	if topPadding < 0 {
		topPadding = 0
	}

	// Calculate horizontal padding to center
	historyWidth := lipgloss.Width(historyContent)
	leftPadding := (m.width - historyWidth) / 2
	if leftPadding < 0 {
		leftPadding = 0
	}
	paddingStr := strings.Repeat(" ", leftPadding)

	// Build the final view
	var sb strings.Builder

	// Add top padding with empty lines
	for i := 0; i < topPadding; i++ {
		sb.WriteString("\n")
	}

	// Add history content (centered horizontally)
	for _, line := range historyLines {
		sb.WriteString(paddingStr)
		sb.WriteString(line)
		sb.WriteString("\n")
	}

	return sb.String()
}

// renderConfirmationView renders the view with inline confirmation panel at bottom
func (m *Model) renderConfirmationView(viewportContent string) string {
	// Render the inline confirmation panel
	dialogContent := m.confirmationDialog.Render(m.width)

	// Build the final view: viewport + confirmation panel (no overlay, inline at bottom)
	return lipgloss.JoinVertical(lipgloss.Left, viewportContent, dialogContent)
}

// renderSandboxConfirmView renders the view with sandbox confirmation panel at bottom.
func (m *Model) renderSandboxConfirmView(viewportContent string) string {
	dialogContent := m.sandboxConfirmDialog.Render(m.width)
	return lipgloss.JoinVertical(lipgloss.Left, viewportContent, dialogContent)
}

// renderEmulatorModeView renders the view when a command is running (emulator mode)
// Shows history blocks + terminal emulator content at the bottom
func (m *Model) renderEmulatorModeView(viewportContent string) string {
	// Help text for running command
	helpText := "Running... | Ctrl+C: Interrupt | Ctrl+D: Quit"
	help := helpStyle.Width(m.width).Render(helpText)

	// Render terminal emulator content
	emulatorContent := m.renderREPLTerminal()

	// Compose the view: viewport (history) + emulator content + help
	return lipgloss.JoinVertical(lipgloss.Left, viewportContent, emulatorContent, help)
}

// renderREPLView renders the view in REPL mode with terminal emulator content
// Shows history blocks (excluding the current interactive block) + REPL terminal
func (m *Model) renderREPLView(viewportContent string) string {
	// Help text for running command (REPL mode is also a running state)
	helpText := "Running... | Ctrl+D: Exit | Ctrl+C: Interrupt"
	help := helpStyle.Width(m.width).Render(helpText)

	// Render terminal emulator content with cursor
	replContent := m.renderREPLTerminal()

	// Compose the view: viewport (history, excluding interactive block) + REPL terminal + help
	return lipgloss.JoinVertical(lipgloss.Left, viewportContent, replContent, help)
}

// renderREPLTerminal renders the REPL terminal emulator content with cursor
func (m *Model) renderREPLTerminal() string {
	if m.pty == nil || m.pty.Emulator == nil {
		return ""
	}

	// Get terminal content with cursor rendering
	return m.pty.Emulator.RenderWithCursor()
}
