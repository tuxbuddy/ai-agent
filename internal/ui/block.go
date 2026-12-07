package ui

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

// ansiRegex matches ANSI CSI escape sequences (e.g., \x1b[0m, \x1b[32m, \x1b[?2004l)
// The pattern includes optional '?' for private mode sequences like bracketed paste mode
var ansiRegex = regexp.MustCompile(`\x1b\[\??[0-9;]*[a-zA-Z]`)

// oscRegex matches OSC (Operating System Command) sequences (e.g., \x1b]0;title\a)
// OSC sequences are terminated by BEL (\a or \x07) or ST (\x1b\\)
var oscRegex = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

// stripANSI removes ANSI escape sequences from a string
// This includes both CSI sequences and OSC sequences
func stripANSI(s string) string {
	s = ansiRegex.ReplaceAllString(s, "")
	s = oscRegex.ReplaceAllString(s, "")
	return s
}

// processBackspaces processes backspace characters (\b or \x08) in a string
// It simulates the effect of backspace by removing the preceding character
// This is needed for zsh which uses ZLE and outputs backspaces during line editing
func processBackspaces(s string) string {
	var result []rune
	for _, r := range s {
		if r == '\b' || r == 0x08 {
			// Backspace: remove last character if any
			if len(result) > 0 {
				result = result[:len(result)-1]
			}
		} else {
			result = append(result, r)
		}
	}
	return string(result)
}

// cleanCommandEcho cleans command echo output by stripping ANSI sequences,
// processing backspaces, and removing control characters
// This is used to extract the actual command from PTY echo output
func cleanCommandEcho(s string) string {
	// First strip ANSI sequences
	s = stripANSI(s)
	// Then process backspaces
	s = processBackspaces(s)
	// Remove other control characters except newlines
	var result []rune
	for _, r := range s {
		if r >= 32 || r == '\n' || r == '\r' || r == '\t' {
			result = append(result, r)
		}
	}
	return string(result)
}

// BlockType represents the type of a block
type BlockType int

const (
	BlockTypeCommand BlockType = iota
	BlockTypeAgent
	BlockTypeInfo // For informational messages like welcome
)

// Block represents a single command or agent interaction block
type Block struct {
	ID           int           // Unique identifier
	Type         BlockType     // Type of block
	Timestamp    time.Time     // When the block was created
	Prompt       string        // The prompt (e.g., "$ ", "#")
	Input        string        // User input
	Output       string        // Output/response (used as collapsed view for collapsible blocks)
	Status       string        // Status indicator (running, completed, error)
	ExitCode     int           // Exit code for commands
	AgentProcess *AgentProcess // Agent processing steps (for agent blocks)
	Collapsible  bool          // Whether this block supports collapse/expand
	Collapsed    bool          // Whether this block is currently collapsed (for info blocks)
	ExpandedView string        // Content to show when expanded (for collapsible info blocks)

	// Render cache fields for performance optimization
	renderCache      string // Cached rendered content
	renderCacheWidth int    // Width used for cached render
	renderCacheKey   string // Cache key based on content hash
	dirty            bool   // Whether cache needs refresh
}

// GetDisplayContent returns the content to display based on collapse state
func (b *Block) GetDisplayContent() string {
	if !b.Collapsible {
		return b.Output
	}
	if b.Collapsed {
		return b.Output // Output is the collapsed view
	}
	if b.ExpandedView != "" {
		return b.ExpandedView
	}
	return b.Output
}

// IsCollapsible returns true if this block can be collapsed/expanded
func (b *Block) IsCollapsible() bool {
	if b.Collapsible {
		return true
	}
	// Agent blocks with completed process are collapsible
	if b.Type == BlockTypeAgent && b.AgentProcess != nil && b.Status == "completed" {
		return true
	}
	return false
}

// IsCollapsed returns true if this block is currently in collapsed state
func (b *Block) IsCollapsed() bool {
	if b.Type == BlockTypeAgent && b.AgentProcess != nil {
		return b.AgentProcess.Collapsed
	}
	return b.Collapsed
}

// NewCommandBlock creates a new command block
func NewCommandBlock(id int, prompt, input string) *Block {
	return &Block{
		ID:        id,
		Type:      BlockTypeCommand,
		Timestamp: time.Now(),
		Prompt:    prompt,
		Input:     input,
		Output:    "",
		Status:    "running",
	}
}

// NewAgentBlock creates a new agent block
func NewAgentBlock(id int, input string) *Block {
	return &Block{
		ID:           id,
		Type:         BlockTypeAgent,
		Timestamp:    time.Now(),
		Prompt:       "# ",
		Input:        input,
		Output:       "",
		Status:       "processing",
		AgentProcess: NewAgentProcess(), // Initialize with empty process
	}
}

// NewBlock creates a generic block (for info, welcome, etc.)
func NewBlock(id int, blockType BlockType, content string) *Block {
	return &Block{
		ID:        id,
		Type:      blockType,
		Timestamp: time.Now(),
		Prompt:    "",
		Input:     "",
		Output:    content,
		Status:    "completed",
	}
}

// NewInfoBlock creates a new info block (alias for NewBlock with BlockTypeInfo)
func NewInfoBlock(id int, content string) *Block {
	return NewBlock(id, BlockTypeInfo, content)
}

// NewWelcomeBlock creates a new welcome block (alias for NewInfoBlock)
func NewWelcomeBlock(id int, content string) *Block {
	return NewInfoBlock(id, content)
}

// NewHistoryAgentBlock creates an agent block for displaying historical conversations.
// Unlike NewAgentBlock, this creates a block that's already marked as completed
// and is used for rendering past conversations from session history.
// Note: AgentProcess can be set after creation to display tool calls and thinking steps.
func NewHistoryAgentBlock(id int, input string) *Block {
	return &Block{
		ID:           id,
		Type:         BlockTypeAgent,
		Timestamp:    time.Now(),
		Prompt:       "# ",
		Input:        input,
		Output:       "",
		Status:       "completed",
		AgentProcess: nil, // Can be set later for detailed process info
	}
}

// AppendOutput appends output to the block
func (b *Block) AppendOutput(output string) {
	b.Output += output
	b.dirty = true // Invalidate cache
}

// SetOutput sets the output
func (b *Block) SetOutput(output string) {
	b.Output = output
	b.dirty = true // Invalidate cache
}

// MarkCompleted marks the block as completed
func (b *Block) MarkCompleted(exitCode int) {
	b.Status = "completed"
	b.ExitCode = exitCode
	b.dirty = true // Invalidate cache
	// If this is an agent block, mark process as complete
	if b.Type == BlockTypeAgent && b.AgentProcess != nil {
		b.AgentProcess.IsComplete = true
	}
}

// MarkError marks the block as error
func (b *Block) MarkError() {
	b.Status = "error"
	b.dirty = true // Invalidate cache
}

// ToggleCollapse toggles the collapse state of this block
func (b *Block) ToggleCollapse() {
	if b.Type == BlockTypeAgent && b.AgentProcess != nil {
		b.AgentProcess.Toggle()
	} else {
		b.Collapsed = !b.Collapsed
	}
	b.dirty = true // Invalidate cache
}

// InvalidateCache marks the block's render cache as dirty
func (b *Block) InvalidateCache() {
	b.dirty = true
}

// getCacheKey generates a cache key based on block state
func (b *Block) getCacheKey() string {
	// Include all state that affects rendering
	agentSteps := 0
	agentCollapsed := false
	if b.AgentProcess != nil {
		agentSteps = len(b.AgentProcess.Steps)
		agentCollapsed = b.AgentProcess.Collapsed
	}
	return fmt.Sprintf("%d:%s:%s:%d:%v:%v:%d:%v",
		b.ID, b.Status, b.Output, b.ExitCode, b.Collapsed, agentCollapsed, agentSteps, b.Collapsible)
}

// Render renders the block with styling
// Uses caching for completed blocks to avoid redundant rendering
func (b *Block) Render(width int) string {
	// Check cache validity for completed blocks only
	// Running/processing blocks need fresh renders
	if b.Status == "completed" || b.Status == "error" {
		cacheKey := b.getCacheKey()
		if !b.dirty && b.renderCache != "" && b.renderCacheWidth == width && b.renderCacheKey == cacheKey {
			return b.renderCache
		}
		// Update cache after rendering
		defer func() {
			b.renderCacheWidth = width
			b.renderCacheKey = cacheKey
			b.dirty = false
		}()
	}

	var sb strings.Builder

	// Header with timestamp and type indicator
	headerStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("241")).
		Faint(true)

	typeIndicator := ">"
	typeColor := lipgloss.Color("75") // Blue for commands
	switch b.Type {
	case BlockTypeAgent:
		typeIndicator = "#"
		typeColor = lipgloss.Color("213") // Pink for agent
	case BlockTypeInfo:
		typeIndicator = "i"
		typeColor = lipgloss.Color("39") // Cyan for info
	}

	indicatorStyle := lipgloss.NewStyle().
		Foreground(typeColor).
		Bold(true)

	timeStr := b.Timestamp.Format("15:04:05")
	header := lipgloss.JoinHorizontal(
		lipgloss.Left,
		indicatorStyle.Render(typeIndicator+" "),
		headerStyle.Render(timeStr),
	)

	// Input line with prompt
	promptStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("120")). // Green
		Bold(true)

	inputStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("255")) // White

	// Calculate content width for input line wrapping
	inputContentWidth := width - 4 - runewidth.StringWidth(b.Prompt)
	if inputContentWidth < 20 {
		inputContentWidth = 20
	}

	inputLine := ""
	// For command blocks: don't show input line because PTY echoes the command.
	// We prepend "$ " to the output to show the prompt uniformly.
	// For non-command blocks (agent, info): show input line as usual.
	if b.Type != BlockTypeCommand && (b.Prompt != "" || b.Input != "") {
		// Check if input needs wrapping
		inputWidth := runewidth.StringWidth(b.Input)
		if inputWidth <= inputContentWidth {
			// Input fits in one line
			inputLine = lipgloss.JoinHorizontal(
				lipgloss.Left,
				promptStyle.Render(b.Prompt),
				inputStyle.Render(b.Input),
			)
		} else {
			// Input needs wrapping - wrap the input text and add prompt to first line
			wrappedInput := wrapText(b.Input, inputContentWidth)
			wrappedLines := strings.Split(wrappedInput, "\n")
			var inputLines []string
			for i, line := range wrappedLines {
				if i == 0 {
					// First line has prompt
					inputLines = append(inputLines, promptStyle.Render(b.Prompt)+inputStyle.Render(line))
				} else {
					// Continuation lines are indented to align with first line's content
					indent := strings.Repeat(" ", runewidth.StringWidth(b.Prompt))
					inputLines = append(inputLines, indent+inputStyle.Render(line))
				}
			}
			inputLine = strings.Join(inputLines, "\n")
		}
	}

	// Output area - preserve original output including ANSI codes
	output := ""
	displayContent := b.GetDisplayContent()

	if b.Type == BlockTypeCommand {
		if displayContent != "" {
			displayContent = promptStyle.Render("$ ") + displayContent
		} else if b.Input != "" {
			// Fullscreen command with no captured output - show the input command
			displayContent = promptStyle.Render("$ ") + inputStyle.Render(b.Input)
		}
	}

	if displayContent != "" {
		// Calculate max width for content
		// PTY width is set to (fullWidth - 4), so we should use the same or larger
		// to avoid re-wrapping PTY output that's already formatted
		contentWidth := width - 4 // Match PTY width setting
		if contentWidth < 40 {
			contentWidth = 40
		}

		// Process lines - only wrap if significantly longer than content width
		// Most PTY output is already formatted for the terminal width
		var processedLines []string
		lines := strings.Split(displayContent, "\n")

		for i, line := range lines {
			// Calculate visual width WITHOUT ANSI codes (handles CJK correctly)
			cleanLine := stripANSI(line)
			lineWidth := runewidth.StringWidth(cleanLine)

			// For command blocks: first line ($ command) has no left margin to align with ">"
			// Other lines have 2 space left margin for indentation
			leftMargin := "  "
			if b.Type == BlockTypeCommand && i == 0 {
				leftMargin = ""
			}

			if lineWidth <= contentWidth {
				// Line fits, add with left margin
				processedLines = append(processedLines, leftMargin+line)
			} else {
				// Line too long, need to wrap (preserving ANSI codes)
				wrapped := wrapLineWithANSI(line, contentWidth)
				for j, wl := range wrapped {
					if j == 0 {
						processedLines = append(processedLines, leftMargin+wl)
					} else {
						processedLines = append(processedLines, "  "+wl) // continuation lines always indented
					}
				}
			}
		}

		output = strings.Join(processedLines, "\n")
	}

	// For agent blocks, render the process if available
	agentProcessOutput := ""
	if b.Type == BlockTypeAgent && b.AgentProcess != nil {
		agentProcessOutput = b.AgentProcess.Render(width - 8)
	}

	// Status indicator
	statusStyle := lipgloss.NewStyle()
	statusText := ""
	switch b.Status {
	case "running":
		statusStyle = statusStyle.Foreground(lipgloss.Color("226")) // Yellow
		statusText = "... Running..."
	case "interactive":
		// No status text for interactive mode - REPL view handles its own display
		statusText = ""
	case "processing":
		statusStyle = statusStyle.Foreground(lipgloss.Color("226")) // Yellow
		statusText = "... Processing..."
	case "completed":
		if b.ExitCode == 0 {
			statusStyle = statusStyle.Foreground(lipgloss.Color("120")) // Green
			statusText = "[OK]"
		} else {
			statusStyle = statusStyle.Foreground(lipgloss.Color("196")) // Red
			statusText = fmt.Sprintf("[ERR] exit code: %d", b.ExitCode)
		}
	case "error":
		statusStyle = statusStyle.Foreground(lipgloss.Color("196")) // Red
		statusText = "[ERR] Error"
	}

	// Compose the block content
	sb.WriteString(header)
	sb.WriteString("\n")
	if inputLine != "" {
		sb.WriteString(inputLine)
	}

	// For agent blocks, prefer process output over plain output
	if b.Type == BlockTypeAgent && agentProcessOutput != "" {
		if inputLine != "" {
			sb.WriteString("\n")
		}
		sb.WriteString(agentProcessOutput)
	} else if output != "" {
		if inputLine != "" {
			sb.WriteString("\n")
		}
		sb.WriteString(output)
	}

	// Always show status for completed/error, only show for running/processing if in progress
	// Don't show status for info blocks or agent blocks (agent has its own status display)
	if statusText != "" && b.Type != BlockTypeInfo && b.Type != BlockTypeAgent {
		sb.WriteString("\n")
		sb.WriteString("  ") // Add left margin to align with output
		sb.WriteString(statusStyle.Render(statusText))
	}

	// Add separator line at the bottom (no left/right borders)
	separatorStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("240"))
	separator := separatorStyle.Render(strings.Repeat("─", width))

	result := sb.String() + "\n" + separator
	b.renderCache = result
	return result
}

// wrapLineWithANSI wraps a line while preserving ANSI escape sequences
// ANSI sequences are treated as zero-width and kept intact
func wrapLineWithANSI(line string, maxWidth int) []string {
	if maxWidth <= 0 {
		return []string{line}
	}

	var result []string
	var currentLine strings.Builder
	currentWidth := 0
	i := 0
	runes := []rune(line)

	for i < len(runes) {
		// Check for ANSI escape sequence start
		if runes[i] == '\x1b' && i+1 < len(runes) && runes[i+1] == '[' {
			// Find the end of the ANSI sequence
			start := i
			i += 2 // Skip \x1b[
			for i < len(runes) && !((runes[i] >= 'a' && runes[i] <= 'z') || (runes[i] >= 'A' && runes[i] <= 'Z')) {
				i++
			}
			if i < len(runes) {
				i++ // Include the terminating letter
			}
			// Write the entire ANSI sequence (zero width)
			currentLine.WriteString(string(runes[start:i]))
			continue
		}

		r := runes[i]
		runeW := runewidth.RuneWidth(r)

		// Check if adding this rune would exceed the width
		if currentWidth+runeW > maxWidth && currentWidth > 0 {
			// Save current line and start a new one
			result = append(result, currentLine.String())
			currentLine.Reset()
			currentWidth = 0
		}

		currentLine.WriteRune(r)
		currentWidth += runeW
		i++
	}

	// Add the last line if it has content
	if currentLine.Len() > 0 {
		result = append(result, currentLine.String())
	}

	// If no lines were created, return empty line
	if len(result) == 0 {
		result = append(result, "")
	}

	return result
}
