package shell

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/tuxbuddy/ai-agent/internal/platform"

	"golang.org/x/term"

	"github.com/oekit/concurrency/async"
)

// ANSI color codes
const (
	colorReset     = "\033[0m"
	colorBold      = "\033[1m"
	colorDim       = "\033[2m"
	colorItalic    = "\033[3m"
	colorUnderline = "\033[4m"
	colorBlink     = "\033[5m"
	colorReverse   = "\033[7m"

	colorRed     = "\033[31m"
	colorGreen   = "\033[32m"
	colorYellow  = "\033[33m"
	colorBlue    = "\033[34m"
	colorMagenta = "\033[35m"
	colorCyan    = "\033[36m"
	colorGray    = "\033[90m"
	colorWhite   = "\033[97m"

	colorBgRed    = "\033[41m"
	colorBgGreen  = "\033[42m"
	colorBgYellow = "\033[43m"
)

// Unicode box drawing characters
const (
	boxTopLeft     = "┌"
	boxTopRight    = "┐"
	boxBottomLeft  = "└"
	boxBottomRight = "┘"
	boxHorizontal  = "─"
	boxVertical    = "│"
	boxTeeRight    = "├"
	boxTeeLeft     = "┤"
	boxCross       = "┼"
)

// Spinner frames
var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// Spinner displays an animated spinner in the terminal
type Spinner struct {
	writer  io.Writer
	label   string
	running bool
	mu      sync.Mutex
	done    chan struct{}
	start   time.Time
}

// NewSpinner creates a new spinner
func NewSpinner(writer io.Writer, label string) *Spinner {
	return &Spinner{
		writer: writer,
		label:  label,
		done:   make(chan struct{}),
	}
}

// Start begins the spinner animation
func (sp *Spinner) Start() {
	sp.mu.Lock()
	if sp.running {
		sp.mu.Unlock()
		return
	}
	sp.running = true
	sp.start = time.Now()
	sp.mu.Unlock()

	async.GoSafe(func() {
		idx := 0
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-sp.done:
				return
			case <-ticker.C:
				sp.mu.Lock()
				if !sp.running {
					sp.mu.Unlock()
					return
				}
				elapsed := time.Since(sp.start)
				frame := spinnerFrames[idx%len(spinnerFrames)]
				fmt.Fprintf(sp.writer, "\r  %s%s %s%s %s(%.1fs)%s",
					colorCyan, boxVertical, frame, sp.label,
					colorGray, elapsed.Seconds(), colorReset)
				idx++
				sp.mu.Unlock()
			}
		}
	})
}

// ClearLine stops the spinner without printing a result line — it just erases
// the current spinner output. This is used when something else (e.g. a
// confirmation prompt) will take over the line. The caller must hold no locks.
func (sp *Spinner) ClearLine() {
	sp.mu.Lock()
	defer sp.mu.Unlock()

	if !sp.running {
		return
	}
	sp.running = false
	close(sp.done)

	// Erase the spinner line using the actual terminal width
	width := getTerminalWidth()
	fmt.Fprintf(sp.writer, "\r%s\r", strings.Repeat(" ", width))
}

// Stop stops the spinner and shows the result
func (sp *Spinner) Stop(success bool, message string) {
	sp.mu.Lock()
	defer sp.mu.Unlock()

	if !sp.running {
		return
	}
	sp.running = false
	close(sp.done)

	elapsed := time.Since(sp.start)
	icon := fmt.Sprintf("%s[v]%s", colorGreen, colorReset)
	if !success {
		icon = fmt.Sprintf("%s[x]%s", colorRed, colorReset)
	}

	// Clear spinner line and print result, handling multi-line messages
	lines := strings.Split(message, "\n")
	// First line includes the icon and elapsed time
	fmt.Fprintf(sp.writer, "\r  %s%s %s %s %s(%.1fs)%s\n",
		colorCyan, boxVertical, icon, lines[0],
		colorGray, elapsed.Seconds(), colorReset)
	// Subsequent lines get the │ prefix to stay within the indentation block
	for _, line := range lines[1:] {
		fmt.Fprintf(sp.writer, "  %s%s%s %s\n",
			colorCyan, boxVertical, colorReset, line)
	}
}

// RenderSeparatorLine renders a horizontal separator line
func RenderSeparatorLine(writer io.Writer, width int) {
	if width <= 0 {
		width = 40
	}
	fmt.Fprintf(writer, "%s%s%s\n", colorGray, strings.Repeat(boxHorizontal, width), colorReset)
}

// RenderBoxedText renders text in a Unicode box
func RenderBoxedText(writer io.Writer, title string, content string, width int) {
	if width <= 4 {
		width = 40
	}

	innerWidth := width - 4 // Account for borders and spaces

	// Top border
	titleStr := ""
	if title != "" {
		titleStr = fmt.Sprintf(" %s ", title)
	}
	topFill := innerWidth - len(titleStr) + 2
	if topFill < 0 {
		topFill = 0
	}
	fmt.Fprintf(writer, "  %s%s%s%s%s%s\n",
		colorGray, boxTopLeft, boxHorizontal, titleStr,
		strings.Repeat(boxHorizontal, topFill), boxTopRight+colorReset)

	// Content lines
	lines := strings.Split(content, "\n")
	for _, line := range lines {
		// Truncate if too long
		displayLine := line
		if len(displayLine) > innerWidth {
			displayLine = displayLine[:innerWidth-1] + "…"
		}
		padding := innerWidth - len(displayLine)
		if padding < 0 {
			padding = 0
		}
		fmt.Fprintf(writer, "  %s%s%s %s%s%s%s\n",
			colorGray, boxVertical, colorReset,
			displayLine, strings.Repeat(" ", padding),
			colorGray, boxVertical+colorReset)
	}

	// Bottom border
	fmt.Fprintf(writer, "  %s%s%s%s%s\n",
		colorGray, boxBottomLeft, strings.Repeat(boxHorizontal, innerWidth+2),
		boxBottomRight, colorReset)
}

// getTerminalWidth returns the current terminal width, defaulting to 80 if it cannot be determined.
func getTerminalWidth() int {
	width, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || width <= 0 {
		return 80
	}
	return width
}

// RenderInlineBashDecision renders the 6-step-pipeline bash decision
// explanation in the pty confirmation panel.
//
// Post Phase-4 (B-option): this is the sole decision-line renderer; the
// old RenderInlineRisk (which rendered a Low/Medium/High/Critical badge)
// was removed along with the RiskLevel concept. The new pipeline's
// decision model is read-only → rules → sandbox auto-allow → ask, which
// maps poorly to Low/Medium/High/Critical. Instead we show:
//
//	│
//	│ [?] Approve? destructive write: /path/to/file  (sandboxed)
//	│     [a]lways to remember
//
// `path` is the BashDecisionPath enum string (kept for audit logs only;
// not rendered to the user — it carried no signal for end-users and made
// the prompt visually noisy). `reason` is the human-readable Reason.
func RenderInlineBashDecision(writer io.Writer, path string, reason string, useSandbox bool) {
	_ = path // kept in the signature for callers / future audit hooks

	// Empty separator line under the params.
	fmt.Fprintf(writer, "  %s%s%s\n", colorGray, boxVertical, colorReset)

	icon := "[?]"
	iconColor := colorCyan + colorBold

	// Decision line: │ [?] Approve? <reason>  (sandboxed)
	// Sandbox status is appended inline so it stays on a single line and
	// users immediately see both "what to confirm" and "is it isolated".
	suffix := ""
	if useSandbox {
		suffix = colorGray + "  (sandboxed)" + colorReset
	}
	fmt.Fprintf(writer, "  %s%s%s %s%s Approve?%s %s%s\n",
		colorGray, boxVertical, colorReset,
		iconColor, icon, colorReset,
		reason, suffix)

	// Tip line: short nudge toward [a]lways.
	fmt.Fprintf(writer, "  %s%s%s     %s[a]lways to remember this choice%s\n",
		colorGray, boxVertical, colorReset, colorGray, colorReset)
}

func RenderRiskBanner(writer io.Writer, level string, description string) {
	var colorCode string
	var icon string

	switch strings.ToUpper(level) {
	case "LOW":
		colorCode = colorYellow
		icon = "[!]"
	case "MEDIUM":
		colorCode = colorYellow + colorBold
		icon = "[!]"
	case "HIGH":
		colorCode = colorRed + colorBold
		icon = "[!]"
	case "CRITICAL":
		colorCode = colorRed + colorBold + colorBlink
		icon = "[!]"
	default:
		colorCode = colorYellow
		icon = "[i]"
	}

	// "  [!] Risk: medium " is the prefix, fill the rest with ─
	// Approximate visible length
	prefixLen := 4 + 7 + len(level) + 1 // "  " + icon + " Risk: " + level + " "
	termWidth := getTerminalWidth()
	fillLen := termWidth - prefixLen
	if fillLen < 4 {
		fillLen = 4
	}

	fmt.Fprintf(writer, "\n  %s%s Risk: %s%s %s%s%s\n",
		colorCode, icon, level, colorReset,
		colorGray, strings.Repeat(boxHorizontal, fillLen), colorReset)
	fmt.Fprintf(writer, "  %s%s%s %s\n",
		colorGray, boxVertical, colorReset, description)
}

// RenderConfirmationPrompt renders a confirmation prompt
func RenderConfirmationPrompt(writer io.Writer) {
	fmt.Fprintf(writer, "  %s%s%s [%sY%s] Execute  [%sn%s] Reject  [%se%s] Edit  [%sa%s] Always  [%sr%s] Reject+reason\n",
		colorGray, boxVertical, colorReset,
		colorGreen, colorReset,
		colorRed, colorReset,
		colorYellow, colorReset,
		colorCyan, colorReset,
		colorMagenta, colorReset)
	fmt.Fprintf(writer, "  %s%s%s > ", colorGray, boxVertical, colorReset)
}

// PrintKeybindings prints available keyboard shortcuts
func PrintKeybindings() {
	bin := platform.BinaryName
	bindings := fmt.Sprintf(`
Keyboard Shortcuts:
────────────────────────────────────────
  Navigation (readline / native shell):
    Ctrl+A        Move to beginning of line
    Ctrl+E        Move to end of line
    Ctrl+B        Move back one character
    Ctrl+F        Move forward one character
    Alt+B         Move back one word
    Alt+F         Move forward one word

  Editing:
    Ctrl+D        Delete character (or exit if empty)
    Ctrl+H        Backspace
    Ctrl+K        Kill (cut) to end of line
    Ctrl+U        Kill (cut) to beginning of line
    Ctrl+W        Kill (cut) previous word
    Ctrl+Y        Yank (paste) killed text
    Ctrl+T        Transpose characters

  History:
    Ctrl+P / ↑    Previous command
    Ctrl+N / ↓    Next command
    Ctrl+R        Reverse search history

  Completion:
    Tab           Auto-complete
    Tab Tab       Show all completions

Custom Shortcuts (%s):
────────────────────────────────────────
    Ctrl+G        Toggle shell/chat mode

Commands (':' prefix or '%s' prefix):
────────────────────────────────────────
    :chat         Enter AI chat mode
    :shell        Back to shell mode
    :new          Start a new session
    :history      List / load sessions
    :help         Show all commands
    :mcp          MCP tools management
    :config       Configuration settings
    :context      Context management
`, platform.AgentDescription, bin)
	fmt.Println(bindings)
}
