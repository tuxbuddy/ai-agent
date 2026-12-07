package terminal

import (
	"regexp"
	"strings"

	"github.com/tuxbuddy/tuxai-agent/internal/ansi"
	"github.com/tuxbuddy/tuxai-agent/pkg/logger"
)

// OutputProcessor handles terminal output processing
type OutputProcessor struct {
	maxBufferSize int
	emulator      *TerminalEmulator
}

// NewOutputProcessor creates a new output processor
func NewOutputProcessor(maxBufferSize int) *OutputProcessor {
	return &OutputProcessor{
		maxBufferSize: maxBufferSize,
		emulator:      nil, // Will be set later
	}
}

// SetEmulator sets the terminal emulator for processing
func (p *OutputProcessor) SetEmulator(emulator *TerminalEmulator) {
	p.emulator = emulator
}

// Process processes raw PTY output with logging
func (p *OutputProcessor) Process(currentOutput, newOutput string, log *logger.Logger) string {
	// If we have an emulator, use it to process the output
	if p.emulator != nil {
		// Write the new output to the emulator
		if err := p.emulator.Write([]byte(newOutput)); err != nil {
			if log != nil {
				log.Debug("Error writing to emulator: %v", err)
			}
		}
		// Return the rendered terminal state WITH scrollback for history
		return p.emulator.GetContentWithScrollback()
	}
	
	// Fallback to basic processing if no emulator
	return p.ProcessOutput(currentOutput, newOutput)
}

// ProcessOutput processes raw PTY output
func (p *OutputProcessor) ProcessOutput(currentOutput, newOutput string) string {

	output := newOutput

	// Handle clear screen sequences
	// Common clear sequences: ClearScreenAndHome, ClearScreen, ResetTerminal
	if strings.Contains(output, ansi.ClearScreen) ||
		strings.Contains(output, ansi.ClearScreenAndHome) ||
		strings.Contains(output, ansi.ResetTerminal) {
		// Clear the terminal output
		currentOutput = ""
		// Remove the clear sequence from output
		output = regexp.MustCompile(`\x1b\[2J|\x1b\[H\x1b\[2J|\x1bc`).ReplaceAllString(output, "")
	}

	// Handle line clear sequences that occur during window resize
	// Pattern: ClearLineAndReturn (carriage return + clear line)
	if strings.Contains(output, ansi.ClearLineAndReturn) {
		// Split output by this pattern
		parts := strings.Split(output, ansi.ClearLineAndReturn)
		if len(parts) > 1 {
			// Remove the last line from terminal output (the old prompt)
			lines := strings.Split(currentOutput, "\n")
			if len(lines) > 0 {
				// Keep all but the last line
				currentOutput = strings.Join(lines[:len(lines)-1], "\n")
				if currentOutput != "" {
					currentOutput += "\n"
				}
			}
			// Use only the last part (the new prompt)
			output = parts[len(parts)-1]
		}
	}

	currentOutput += output

	// Keep only last N characters to prevent memory issues
	if len(currentOutput) > p.maxBufferSize {
		currentOutput = currentOutput[len(currentOutput)-p.maxBufferSize:]
	}

	return currentOutput
}

// TruncateLines truncates lines that exceed the maximum width with logging
func (p *OutputProcessor) TruncateLines(output string, maxWidth int, log *logger.Logger) string {
	result := p.TruncateLongLines(output, maxWidth)
	if log != nil {
		lines := strings.Split(result, "\n")
		log.Debug("truncateLongLines: processed %d lines", len(lines))
	}
	return result
}

// TruncateLongLines truncates lines that exceed the maximum width
func (p *OutputProcessor) TruncateLongLines(output string, maxWidth int) string {
	if maxWidth < 20 {
		maxWidth = 20
	}

	// Split output into lines and process each line
	lines := strings.Split(output, "\n")
	var processedLines []string

	for _, line := range lines {
		// Remove ANSI escape sequences for length calculation
		ansiRegex := regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)
		cleanLine := ansiRegex.ReplaceAllString(line, "")

		// If line is too long, truncate it
		if len(cleanLine) > maxWidth {
			// Find the position in the original line that corresponds to maxWidth
			// We need to preserve ANSI codes while truncating
			visibleChars := 0
			truncatePos := 0
			inEscape := false

			for i, r := range line {
				if r == '\x1b' {
					inEscape = true
				}
				if !inEscape {
					visibleChars++
					if visibleChars > maxWidth {
						break
					}
				}
				truncatePos = i + 1
				if inEscape && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
					inEscape = false
				}
			}

			// Truncate and add indicator
			if truncatePos < len(line) {
				processedLines = append(processedLines, line[:truncatePos]+"...")
			} else {
				processedLines = append(processedLines, line)
			}
		} else {
			processedLines = append(processedLines, line)
		}
	}

	return strings.Join(processedLines, "\n")
}
