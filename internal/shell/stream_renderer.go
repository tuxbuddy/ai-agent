package shell

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/platform"
)

// StreamRenderer renders Agent streaming events to the terminal
type StreamRenderer struct {
	writer    io.Writer
	stepCount int
	toolCalls int
	startTime time.Time
	spinner   *Spinner
}

// NewStreamRenderer creates a new stream renderer
func NewStreamRenderer(writer io.Writer) *StreamRenderer {
	return &StreamRenderer{
		writer:    writer,
		startTime: time.Now(),
	}
}

// RenderHeader prints the AI response header
func (r *StreamRenderer) RenderHeader() {
	// Banner label follows the agent env prefix (e.g. "AI"). Width is
	// computed from the actual label length so the trailing divider line
	// stays flush.
	label := platform.EnvPrefix
	prefixLen := len(label) + 1 // label + trailing space before the divider
	termWidth := getTerminalWidth()
	fillLen := termWidth - prefixLen
	if fillLen < 4 {
		fillLen = 4
	}
	fmt.Fprintf(r.writer, "\n%s%s%s %s%s%s\n",
		colorBold, label, colorReset,
		colorGray, strings.Repeat(boxHorizontal, fillLen), colorReset)
}

// RenderFooter prints the AI response footer with summary
func (r *StreamRenderer) RenderFooter(steps int, tools int) {
	elapsed := time.Since(r.startTime)
	if steps == 0 {
		steps = r.stepCount
	}
	if tools == 0 {
		tools = r.toolCalls
	}

	termWidth := getTerminalWidth()
	if termWidth < 4 {
		termWidth = 40
	}
	fmt.Fprintf(r.writer, "%s%s%s\n", colorGray, strings.Repeat(boxHorizontal, termWidth), colorReset)
	fmt.Fprintf(r.writer, "%sDone (%.1fs", colorGreen, elapsed.Seconds())
	if steps > 0 {
		fmt.Fprintf(r.writer, ", %d steps", steps)
	}
	if tools > 0 {
		fmt.Fprintf(r.writer, ", %d tool calls", tools)
	}
	fmt.Fprintf(r.writer, ")%s\n\n", colorReset)
}

// RenderErrorFooter prints an error footer
func (r *StreamRenderer) RenderErrorFooter(err error) {
	elapsed := time.Since(r.startTime)
	termWidth := getTerminalWidth()
	if termWidth < 4 {
		termWidth = 40
	}
	// "  Error " is ~8 visible chars
	errorFill := termWidth - 8
	if errorFill < 4 {
		errorFill = 25
	}
	fmt.Fprintf(r.writer, "\n  %sError%s %s%s%s\n",
		colorRed+colorBold, colorReset,
		colorGray, strings.Repeat(boxHorizontal, errorFill), colorReset)
	fmt.Fprintf(r.writer, "  %s%s%s %v\n",
		colorGray, boxVertical, colorReset, err)
	fmt.Fprintf(r.writer, "%s%s%s\n",
		colorGray, strings.Repeat(boxHorizontal, termWidth), colorReset)
	fmt.Fprintf(r.writer, "%s[x] Failed (%.1fs)%s\n\n",
		colorRed, elapsed.Seconds(), colorReset)
}

// RenderThoughtStart begins a thinking block
func (r *StreamRenderer) RenderThoughtStart() {
	fmt.Fprintf(r.writer, "  %sThinking...%s\n", colorGray, colorReset)
}

// RenderThoughtChunk renders a chunk of thinking content
func (r *StreamRenderer) RenderThoughtChunk(content string) {
	lines := strings.Split(content, "\n")
	for _, line := range lines {
		fmt.Fprintf(r.writer, "  %s%s%s %s%s%s\n",
			colorGray, boxVertical, colorReset,
			colorGray, line, colorReset)
	}
}

// RenderThoughtEnd ends a thinking block
func (r *StreamRenderer) RenderThoughtEnd() {
	fmt.Fprintf(r.writer, "  %s%s%s\n", colorGray, boxVertical, colorReset)
}

// RenderActionStart begins a tool action block
func (r *StreamRenderer) RenderActionStart(toolName string, params map[string]string) {
	r.stepCount++
	r.toolCalls++

	fmt.Fprintf(r.writer, "  %sStep %d:%s %s%s%s\n",
		colorYellow+colorBold, r.stepCount, colorReset,
		colorWhite, toolName, colorReset)

	for k, v := range params {
		fmt.Fprintf(r.writer, "  %s%s%s %s%s:%s %s\n",
			colorGray, boxVertical, colorReset,
			colorGray, k, colorReset, v)
	}
}

// RenderActionProgress starts a spinner for action progress
func (r *StreamRenderer) RenderActionProgress(label string) {
	if r.spinner != nil {
		r.spinner.Stop(true, "")
	}
	r.spinner = NewSpinner(r.writer, label)
	r.spinner.Start()
}

// RenderActionComplete stops the spinner and shows result
func (r *StreamRenderer) RenderActionComplete(success bool, message string) {
	if r.spinner != nil {
		r.spinner.Stop(success, message)
		r.spinner = nil
	} else {
		icon := fmt.Sprintf("%s[v]%s", colorGreen, colorReset)
		if !success {
			icon = fmt.Sprintf("%s[x]%s", colorRed, colorReset)
		}
		lines := strings.Split(message, "\n")
		// First line with the icon
		fmt.Fprintf(r.writer, "  %s%s%s %s %s\n",
			colorGray, boxVertical, colorReset, icon, lines[0])
		// Subsequent lines get the │ prefix to stay within the indentation block
		for _, line := range lines[1:] {
			fmt.Fprintf(r.writer, "  %s%s%s %s\n",
				colorGray, boxVertical, colorReset, line)
		}
	}
}

// RenderFinalAnswerStart begins the final answer section
func (r *StreamRenderer) RenderFinalAnswerStart() {
	fmt.Fprintf(r.writer, "  %sAnswer:%s\n", colorBold, colorReset)
}

// RenderFinalAnswerChunk renders a chunk of the final answer (streaming)
func (r *StreamRenderer) RenderFinalAnswerChunk(content string) {
	fmt.Fprint(r.writer, content)
}

// RenderFinalAnswerEnd ends the final answer section
func (r *StreamRenderer) RenderFinalAnswerEnd() {
	fmt.Fprintln(r.writer)
}

// RenderStreamingCursor shows a blinking cursor to indicate streaming
func (r *StreamRenderer) RenderStreamingCursor() {
	fmt.Fprintf(r.writer, "%s▍%s", colorBlink, colorReset)
}

// EraseStreamingCursor erases the streaming cursor
func (r *StreamRenderer) EraseStreamingCursor() {
	fmt.Fprint(r.writer, "\b \b")
}
