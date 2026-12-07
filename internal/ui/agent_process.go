package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/ansi"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

// ProcessStep represents a single step in the agent's processing
type ProcessStep struct {
	StepNumber int             // ReAct step number (from executor)
	Type       ProcessStepType // Type of this sub-step
	Timestamp  time.Time
	Content    string
	Metadata   map[string]interface{}
}

// ProcessStepType represents the type of a process step
type ProcessStepType int

const (
	ProcessStepThought ProcessStepType = iota
	ProcessStepThoughtChunk // Incremental thought content during streaming
	ProcessStepAction
	ProcessStepObservation
	ProcessStepError
	ProcessStepFinalAnswer // Final answer step - content should be rendered in final answer area
)

// AgentProcess represents the agent's processing state
type AgentProcess struct {
	Steps         []ProcessStep
	FinalAnswer   string
	IsComplete    bool
	Collapsed     bool // Whether the process is collapsed (showing only final answer)
	currentStepNo int  // Current ReAct step number being processed
}

// NewAgentProcess creates a new agent process
func NewAgentProcess() *AgentProcess {
	return &AgentProcess{
		Steps:         make([]ProcessStep, 0),
		Collapsed:     false,
		IsComplete:    false,
		currentStepNo: 0,
	}
}

// AddThought adds a thought step (legacy, uses auto-increment step number)
func (p *AgentProcess) AddThought(content string) {
	p.AddThoughtWithStep(p.currentStepNo+1, content)
}

// AddThoughtWithStep adds a thought step with explicit step number
func (p *AgentProcess) AddThoughtWithStep(stepNumber int, content string) {
	p.currentStepNo = stepNumber
	step := ProcessStep{
		StepNumber: stepNumber,
		Type:       ProcessStepThought,
		Timestamp:  time.Now(),
		Content:    content,
		Metadata:   make(map[string]interface{}),
	}
	p.Steps = append(p.Steps, step)
}

// AppendThoughtChunk appends incremental thought content to the current thinking step.
// If the last step is a thought chunk, it appends to it; otherwise creates a new thought chunk step.
func (p *AgentProcess) AppendThoughtChunk(chunk string) {
	p.AppendThoughtChunkWithStep(p.currentStepNo, chunk)
}

// AppendThoughtChunkWithStep appends thought chunk with explicit step number
func (p *AgentProcess) AppendThoughtChunkWithStep(stepNumber int, chunk string) {
	// Update current step number
	if stepNumber > p.currentStepNo {
		p.currentStepNo = stepNumber
	}

	// Find the last thought chunk step or create a new one
	if len(p.Steps) > 0 {
		lastStep := &p.Steps[len(p.Steps)-1]
		if lastStep.Type == ProcessStepThoughtChunk && lastStep.StepNumber == stepNumber {
			// Append to existing thought chunk of same step
			// Keep original timestamp (don't update on each chunk)
			lastStep.Content += chunk
			return
		}
	}

	// Create a new thought chunk step
	step := ProcessStep{
		StepNumber: stepNumber,
		Type:       ProcessStepThoughtChunk,
		Timestamp:  time.Now(),
		Content:    chunk,
		Metadata:   make(map[string]interface{}),
	}
	p.Steps = append(p.Steps, step)
}

// AddAction adds an action step (legacy, uses current step number)
func (p *AgentProcess) AddAction(toolName string, params map[string]interface{}) {
	p.AddActionWithStep(p.currentStepNo, toolName, params)
}

// AddActionWithStep adds an action step with explicit step number
func (p *AgentProcess) AddActionWithStep(stepNumber int, toolName string, params map[string]interface{}) {
	p.currentStepNo = stepNumber
	step := ProcessStep{
		StepNumber: stepNumber,
		Type:       ProcessStepAction,
		Timestamp:  time.Now(),
		Content:    toolName,
		Metadata:   map[string]interface{}{"params": params},
	}
	p.Steps = append(p.Steps, step)
}

// AddObservation adds an observation step (legacy, uses current step number)
func (p *AgentProcess) AddObservation(content string) {
	p.AddObservationWithStep(p.currentStepNo, content)
}

// AddObservationWithStep adds an observation step with explicit step number
func (p *AgentProcess) AddObservationWithStep(stepNumber int, content string) {
	p.currentStepNo = stepNumber
	step := ProcessStep{
		StepNumber: stepNumber,
		Type:       ProcessStepObservation,
		Timestamp:  time.Now(),
		Content:    content,
		Metadata:   make(map[string]interface{}),
	}
	p.Steps = append(p.Steps, step)
}

// AddError adds an error step (legacy, uses current step number)
func (p *AgentProcess) AddError(content string) {
	p.AddErrorWithStep(p.currentStepNo, content)
}

// AddErrorWithStep adds an error step with explicit step number
func (p *AgentProcess) AddErrorWithStep(stepNumber int, content string) {
	p.currentStepNo = stepNumber
	step := ProcessStep{
		StepNumber: stepNumber,
		Type:       ProcessStepError,
		Timestamp:  time.Now(),
		Content:    content,
		Metadata:   make(map[string]interface{}),
	}
	p.Steps = append(p.Steps, step)
}

// GetReActStepCount returns the number of complete ReAct steps (unique step numbers)
func (p *AgentProcess) GetReActStepCount() int {
	seen := make(map[int]bool)
	for _, step := range p.Steps {
		if step.StepNumber > 0 {
			seen[step.StepNumber] = true
		}
	}
	return len(seen)
}

// ConvertLastThinkingToFinalAnswer converts the last thinking step to final answer type.
// This prevents duplicate rendering since the last thinking is typically the final answer.
func (p *AgentProcess) ConvertLastThinkingToFinalAnswer(stepNumber int, finalAnswer string) {
	// Set the final answer
	p.FinalAnswer = finalAnswer

	// Find and convert the last thinking step to final answer type
	for i := len(p.Steps) - 1; i >= 0; i-- {
		step := &p.Steps[i]
		if step.Type == ProcessStepThought || step.Type == ProcessStepThoughtChunk {
			// Convert this step to final answer type so it won't be rendered as thinking
			step.Type = ProcessStepFinalAnswer
			break // Only process the last thinking step
		}
	}
}

// Complete marks the process as complete with a final answer
func (p *AgentProcess) Complete(finalAnswer string) {
	p.FinalAnswer = finalAnswer
	p.IsComplete = true
	// Auto-collapse when complete
	p.Collapsed = true
}

// Toggle toggles the collapsed state
func (p *AgentProcess) Toggle() {
	p.Collapsed = !p.Collapsed
}

// Render renders the agent process
func (p *AgentProcess) Render(width int) string {
	var sb strings.Builder

	// If collapsed and complete, only show final answer with expand hint
	if p.Collapsed && p.IsComplete {
		sb.WriteString(p.renderCollapsed(width))
		return sb.String()
	}

	// Group steps by ReAct step number and render
	lastStepNo := -1
	for _, step := range p.Steps {
		// Skip FinalAnswer type steps - they will be rendered in renderFinalAnswer
		if step.Type == ProcessStepFinalAnswer {
			continue
		}

		// Add step header when entering a new ReAct step
		if step.StepNumber > 0 && step.StepNumber != lastStepNo {
			if lastStepNo > 0 {
				sb.WriteString("\n") // Add spacing between steps
			}
			sb.WriteString(p.renderStepHeader(step.StepNumber, width))
			lastStepNo = step.StepNumber
		}
		sb.WriteString(p.renderStepContent(step, width))
	}

	// Show final answer if complete
	if p.IsComplete && p.FinalAnswer != "" {
		sb.WriteString(p.renderFinalAnswer(width))
	}

	return sb.String()
}

// renderStepHeader renders the header for a ReAct step
func (p *AgentProcess) renderStepHeader(stepNumber int, _ int) string {
	return fmt.Sprintf("  %s%s-- Step %d --%s\n", ansi.Bold, ansi.ColorCyan, stepNumber, ansi.Reset)
}

// renderCollapsed renders the collapsed view
func (p *AgentProcess) renderCollapsed(width int) string {
	var sb strings.Builder

	// Calculate content width for wrapping
	contentWidth := width - 4 // Account for padding
	if contentWidth < 20 {
		contentWidth = 20
	}

	// Final answer with word wrapping
	answerStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("255"))

	// Wrap the final answer text
	wrappedAnswer := wrapText(p.FinalAnswer, contentWidth)
	// Add left padding to each line
	lines := strings.Split(wrappedAnswer, "\n")
	for i, line := range lines {
		lines[i] = "  " + line
	}
	sb.WriteString(answerStyle.Render(strings.Join(lines, "\n")))
	sb.WriteString("\n")

	// Hint to expand
	hintStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("240")).
		Italic(true).
		PaddingLeft(2).
		MarginTop(1)

	stepCount := p.GetReActStepCount()
	hint := fmt.Sprintf("(Completed in %d steps - Ctrl+E to expand)", stepCount)
	sb.WriteString(hintStyle.Render(hint))

	return sb.String()
}

// renderStepContent renders the content of a single process step (without step number header)
func (p *AgentProcess) renderStepContent(step ProcessStep, width int) string {
	var sb strings.Builder

	// Calculate content width for wrapping (account for padding)
	contentWidth := width - 8
	if contentWidth < 20 {
		contentWidth = 20
	}

	timestamp := step.Timestamp.Format("15:04:05.000")

	switch step.Type {
	case ProcessStepThought:
		// Skip rendering if thought content is empty
		if strings.TrimSpace(step.Content) == "" {
			return ""
		}

		sb.WriteString("    ")
		sb.WriteString(ansi.Bold + ansi.ColorYellow + "Thought" + ansi.Reset)
		sb.WriteString(ansi.ColorGray + fmt.Sprintf(" (%s)", timestamp) + ansi.Reset)
		sb.WriteString("\n")
		// Wrap content and add padding
		wrappedContent := wrapText(step.Content, contentWidth)
		for _, line := range strings.Split(wrappedContent, "\n") {
			sb.WriteString("      ")
			sb.WriteString(ansi.Italic + ansi.ColorWhite + line + ansi.Reset)
			sb.WriteString("\n")
		}

	case ProcessStepThoughtChunk:
		// Skip rendering if thought chunk content is empty
		if strings.TrimSpace(step.Content) == "" {
			return ""
		}

		sb.WriteString("    ")
		sb.WriteString(ansi.Bold + ansi.ColorYellow + "Thinking" + ansi.Reset)
		sb.WriteString(ansi.ColorGray + fmt.Sprintf(" (%s)", timestamp) + ansi.Reset)
		sb.WriteString("\n")
		// Wrap content and add padding
		wrappedContent := wrapText(step.Content, contentWidth)
		for _, line := range strings.Split(wrappedContent, "\n") {
			sb.WriteString("      ")
			sb.WriteString(ansi.Italic + ansi.ColorWhite + line + ansi.Reset)
			sb.WriteString("\n")
		}

	case ProcessStepAction:
		sb.WriteString("    ")
		sb.WriteString(ansi.Bold + ansi.ColorBlue + "Action" + ansi.Reset)
		sb.WriteString(ansi.ColorGray + fmt.Sprintf(" (%s)", timestamp) + ansi.Reset)
		sb.WriteString("\n")
		sb.WriteString("    ")
		sb.WriteString(ansi.ColorWhite + fmt.Sprintf("Tool: %s", step.Content) + ansi.Reset)

		// Render parameters if available
		if params, ok := step.Metadata["params"].(map[string]interface{}); ok && len(params) > 0 {
			sb.WriteString("\n")
			for key, value := range params {
				valueStr := fmt.Sprintf("%v", value)
				// Wrap long parameter values
				if runewidth.StringWidth(valueStr) > contentWidth-10 {
					valueStr = wrapText(valueStr, contentWidth-10)
				}
				sb.WriteString("      ")
				sb.WriteString(ansi.ColorGray + fmt.Sprintf("- %s: %s", key, valueStr) + ansi.Reset)
				sb.WriteString("\n")
			}
		} else {
			sb.WriteString("\n")
		}

	case ProcessStepObservation:
		sb.WriteString("    ")
		sb.WriteString(ansi.Bold + ansi.ColorGreen + "Result" + ansi.Reset)
		sb.WriteString(ansi.ColorGray + fmt.Sprintf(" (%s)", timestamp) + ansi.Reset)
		sb.WriteString("\n")

		// Wrap content and add padding
		wrappedContent := wrapText(step.Content, contentWidth)
		for _, line := range strings.Split(wrappedContent, "\n") {
			sb.WriteString("      ")
			sb.WriteString(ansi.ColorWhite + line + ansi.Reset)
			sb.WriteString("\n")
		}

	case ProcessStepError:
		sb.WriteString("    ")
		sb.WriteString(ansi.Bold + ansi.ColorRed + "Error" + ansi.Reset)
		sb.WriteString(ansi.ColorGray + fmt.Sprintf(" (%s)", timestamp) + ansi.Reset)
		sb.WriteString("\n")
		// Wrap content and add padding
		wrappedContent := wrapText(step.Content, contentWidth)
		for _, line := range strings.Split(wrappedContent, "\n") {
			sb.WriteString("      ")
			sb.WriteString(ansi.ColorRed + line + ansi.Reset)
			sb.WriteString("\n")
		}
	}

	return sb.String()
}

// renderFinalAnswer renders the final answer section
func (p *AgentProcess) renderFinalAnswer(width int) string {
	var sb strings.Builder

	// Calculate safe separator width
	separatorWidth := width - 8
	if separatorWidth < 20 {
		separatorWidth = 20
	}

	// Calculate content width for wrapping
	contentWidth := width - 8 // Account for padding
	if contentWidth < 20 {
		contentWidth = 20
	}

	// Separator
	sepStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("240")).
		PaddingTop(1).
		PaddingBottom(1)

	sb.WriteString(sepStyle.Render("  " + strings.Repeat("─", separatorWidth)))
	sb.WriteString("\n")

	// Final answer label
	labelStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("39")). // Cyan
		Bold(true).
		PaddingLeft(2)

	sb.WriteString(labelStyle.Render(">> Final Answer:"))
	sb.WriteString("\n")

	// Answer content with word wrapping
	answerStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("255"))

	// Wrap the final answer text
	wrappedAnswer := wrapText(p.FinalAnswer, contentWidth)
	// Add left padding to each line
	lines := strings.Split(wrappedAnswer, "\n")
	for i, line := range lines {
		lines[i] = "    " + line
	}
	sb.WriteString(answerStyle.Render(strings.Join(lines, "\n")))

	return sb.String()
}

// wrapText wraps text to fit within the specified width, handling CJK characters correctly.
// It preserves existing newlines and wraps long lines.
func wrapText(text string, maxWidth int) string {
	if maxWidth <= 0 {
		return text
	}

	var result strings.Builder
	lines := strings.Split(text, "\n")

	for lineIdx, line := range lines {
		if lineIdx > 0 {
			result.WriteString("\n")
		}

		// Check if line needs wrapping
		lineWidth := runewidth.StringWidth(line)
		if lineWidth <= maxWidth {
			result.WriteString(line)
			continue
		}

		// Wrap long line
		wrappedLines := wrapSingleLine(line, maxWidth)
		result.WriteString(strings.Join(wrappedLines, "\n"))
	}

	return result.String()
}

// wrapSingleLine wraps a single line of text to fit within maxWidth.
// It handles CJK characters and tries to break at word boundaries for ASCII text.
func wrapSingleLine(line string, maxWidth int) []string {
	if maxWidth <= 0 {
		return []string{line}
	}

	var result []string
	var currentLine strings.Builder
	var currentWord strings.Builder
	currentWidth := 0
	currentWordWidth := 0

	flushWord := func() {
		if currentWord.Len() == 0 {
			return
		}
		word := currentWord.String()
		wordWidth := currentWordWidth

		// Check if adding this word would exceed the width
		if currentWidth+wordWidth > maxWidth && currentWidth > 0 {
			// Save current line and start a new one
			result = append(result, currentLine.String())
			currentLine.Reset()
			currentWidth = 0
		}

		// If word itself is longer than maxWidth, we need to break it
		if wordWidth > maxWidth {
			for _, r := range word {
				runeW := runewidth.RuneWidth(r)
				if currentWidth+runeW > maxWidth && currentWidth > 0 {
					result = append(result, currentLine.String())
					currentLine.Reset()
					currentWidth = 0
				}
				currentLine.WriteRune(r)
				currentWidth += runeW
			}
		} else {
			currentLine.WriteString(word)
			currentWidth += wordWidth
		}

		currentWord.Reset()
		currentWordWidth = 0
	}

	for _, r := range line {
		runeW := runewidth.RuneWidth(r)

		// Check if this is a CJK character or punctuation (can break after)
		if runeW == 2 || r == ' ' || r == '\t' {
			// Flush any pending ASCII word first
			flushWord()

			// For space, just add it
			if r == ' ' || r == '\t' {
				if currentWidth+runeW > maxWidth && currentWidth > 0 {
					result = append(result, currentLine.String())
					currentLine.Reset()
					currentWidth = 0
				}
				currentLine.WriteRune(r)
				currentWidth += runeW
			} else {
				// CJK character - can break before or after
				if currentWidth+runeW > maxWidth && currentWidth > 0 {
					result = append(result, currentLine.String())
					currentLine.Reset()
					currentWidth = 0
				}
				currentLine.WriteRune(r)
				currentWidth += runeW
			}
		} else {
			// ASCII character - accumulate into word
			currentWord.WriteRune(r)
			currentWordWidth += runeW
		}
	}

	// Flush any remaining word
	flushWord()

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
