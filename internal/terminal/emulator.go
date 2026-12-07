package terminal

import (
	"bytes"
	"fmt"
	"strings"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/ansi"

	"github.com/hinshun/vt10x"
)

// vt10x attribute bit flags (mirrored from unexported constants in vt10x/state.go)
const (
	glyphAttrReverse   = 1 << 0
	glyphAttrUnderline = 1 << 1
	glyphAttrBold      = 1 << 2
	// glyphAttrGfx    = 1 << 3 // not used for rendering
	glyphAttrItalic = 1 << 4
	glyphAttrBlink  = 1 << 5
)

// TerminalEmulator wraps a VT100 terminal emulator with scrollback support
type TerminalEmulator struct {
	term             vt10x.Terminal
	scrollback       []string // Scrollback buffer
	maxScrollback    int
	currentScreen    []string // Current screen snapshot for history
	scrollbackDirty  bool     // Whether scrollback needs to be updated
	lastWriteTime    time.Time // Last write timestamp for batch processing
	batchInterval    time.Duration // Minimum interval between scrollback updates
}

// NewTerminalEmulator creates a new terminal emulator
func NewTerminalEmulator(width, height int) *TerminalEmulator {
	term := vt10x.New(vt10x.WithSize(width, height))
	return &TerminalEmulator{
		term:           term,
		scrollback:     make([]string, 0, 1000),
		maxScrollback:  1000,
		currentScreen:  make([]string, 0),
		batchInterval:  50 * time.Millisecond, // Batch scrollback updates
	}
}

// Write processes input data through the terminal emulator
// Optimized to batch scrollback updates for better performance
func (e *TerminalEmulator) Write(data []byte) error {
	now := time.Now()
	
	// Only save to scrollback periodically, not on every write
	// This significantly reduces CPU usage during rapid output
	if now.Sub(e.lastWriteTime) > e.batchInterval {
		e.saveToScrollback()
		e.lastWriteTime = now
	} else {
		e.scrollbackDirty = true
	}
	
	_, err := e.term.Write(data)
	return err
}

// saveToScrollback saves lines that scroll off screen
func (e *TerminalEmulator) saveToScrollback() {
	cols, rows := e.term.Size()
	
	// Get current screen state
	newScreen := make([]string, rows)
	for row := 0; row < rows; row++ {
		newScreen[row] = e.renderLine(row, cols)
	}
	
	// If we have a previous screen, save lines that scrolled off
	if len(e.currentScreen) > 0 {
		// Find lines that are different (scrolled)
		for i := 0; i < len(e.currentScreen) && i < len(newScreen); i++ {
			if e.currentScreen[i] != newScreen[i] && e.currentScreen[i] != "" {
				// Add to scrollback
				e.scrollback = append(e.scrollback, e.currentScreen[i])
				
				// Trim scrollback if too large
				if len(e.scrollback) > e.maxScrollback {
					e.scrollback = e.scrollback[len(e.scrollback)-e.maxScrollback:]
				}
			}
		}
	}
	
	e.currentScreen = newScreen
}

// Resize changes the terminal size
func (e *TerminalEmulator) Resize(width, height int) {
	e.term.Resize(width, height)
}

// Size returns the current terminal size
func (e *TerminalEmulator) Size() (cols, rows int) {
	return e.term.Size()
}

// Render returns the current terminal screen content as a string
func (e *TerminalEmulator) Render() string {
	var buf bytes.Buffer

	cols, rows := e.term.Size()
	cursor := e.term.Cursor()

	// Render each line
	for row := 0; row < rows; row++ {
		if row > 0 {
			buf.WriteByte('\n')
		}

		line := e.renderLine(row, cols)
		buf.WriteString(line)
	}

	// Add cursor position indicator (optional, for debugging)
	_ = cursor

	return buf.String()
}

// colorToANSI converts a vt10x.Color to an ANSI SGR parameter string.
// isFG indicates whether this is a foreground (true) or background (false) color.
func colorToANSI(c vt10x.Color, isFG bool) string {
	base := 30
	if !isFG {
		base = 40
	}

	// Check for default colors (special sentinel values in vt10x)
	if c == vt10x.DefaultFG || c == vt10x.DefaultBG || c == vt10x.DefaultCursor {
		return ""
	}

	// Standard 16 ANSI colors (0-7 normal, 8-15 bright)
	if c < 8 {
		return fmt.Sprintf("%d", base+int(c))
	}
	if c < 16 {
		return fmt.Sprintf("%d", base+60+int(c)-8) // bright colors: 90-97 / 100-107
	}

	// 256 color palette (xterm)
	if c < 256 {
		return fmt.Sprintf("%d;5;%d", base+8, int(c))
	}

	return ""
}

// glyphSGR builds an ANSI SGR sequence string for the given glyph's attributes.
// Returns "" if the glyph uses all default attributes.
func glyphSGR(g vt10x.Glyph) string {
	var parts []string

	if g.Mode&glyphAttrBold != 0 {
		parts = append(parts, "1")
	}
	if g.Mode&glyphAttrItalic != 0 {
		parts = append(parts, "3")
	}
	if g.Mode&glyphAttrUnderline != 0 {
		parts = append(parts, "4")
	}
	if g.Mode&glyphAttrBlink != 0 {
		parts = append(parts, "5")
	}
	if g.Mode&glyphAttrReverse != 0 {
		parts = append(parts, "7")
	}

	if fg := colorToANSI(g.FG, true); fg != "" {
		parts = append(parts, fg)
	}
	if bg := colorToANSI(g.BG, false); bg != "" {
		parts = append(parts, bg)
	}

	if len(parts) == 0 {
		return ""
	}
	return "\x1b[" + strings.Join(parts, ";") + "m"
}

// glyphNeedsStyle returns true if the glyph has non-default styling
func glyphNeedsStyle(g vt10x.Glyph) bool {
	if g.Mode&(glyphAttrBold|glyphAttrItalic|glyphAttrUnderline|glyphAttrBlink|glyphAttrReverse) != 0 {
		return true
	}
	if g.FG != vt10x.DefaultFG && g.FG != vt10x.DefaultCursor {
		return true
	}
	if g.BG != vt10x.DefaultBG && g.BG != vt10x.DefaultCursor {
		return true
	}
	return false
}

// sameStyle returns true if two glyphs have the same visual attributes
func sameStyle(a, b vt10x.Glyph) bool {
	return a.Mode == b.Mode && a.FG == b.FG && a.BG == b.BG
}

// renderLine renders a single line from the terminal state, preserving ANSI colors
func (e *TerminalEmulator) renderLine(row, cols int) string {
	var buf bytes.Buffer
	styled := false // whether we have an active SGR state

	for col := 0; col < cols; col++ {
		cell := e.term.Cell(col, row)
		r := cell.Char
		if r == 0 {
			r = ' '
		}

		needsStyle := glyphNeedsStyle(cell)

		if needsStyle {
			// Check if style changed from previous cell
			if col == 0 || !sameStyle(e.term.Cell(col-1, row), cell) {
				// Emit reset + new SGR
				if styled {
					buf.WriteString("\x1b[0m")
				}
				buf.WriteString(glyphSGR(cell))
				styled = true
			}
			buf.WriteRune(r)
		} else {
			if styled {
				buf.WriteString("\x1b[0m")
				styled = false
			}
			buf.WriteRune(r)
		}
	}

	// Reset at end of line if styled
	if styled {
		buf.WriteString("\x1b[0m")
	}

	// Trim trailing spaces (but not ANSI reset sequences)
	line := buf.String()
	// Remove trailing reset + spaces pattern
	for strings.HasSuffix(line, "\x1b[0m") {
		line = strings.TrimSuffix(line, "\x1b[0m")
	}
	line = strings.TrimRight(line, " ")

	return line
}

// GetCursorPosition returns the current cursor position
func (e *TerminalEmulator) GetCursorPosition() (x, y int) {
	cursor := e.term.Cursor()
	return cursor.X, cursor.Y
}

// Clear clears the terminal screen
func (e *TerminalEmulator) Clear() {
	// Send clear screen sequence to the terminal
	e.term.Write([]byte(ansi.ClearScreenAndHome))
}

// Reset completely resets the terminal emulator state
// This is used when exiting full-screen mode to clear all residual content
func (e *TerminalEmulator) Reset() {
	cols, rows := e.term.Size()
	// Create a new terminal with the same size
	e.term = vt10x.New(vt10x.WithSize(cols, rows))
	// Clear scrollback and current screen snapshot
	e.scrollback = make([]string, 0, e.maxScrollback)
	e.currentScreen = make([]string, 0)
	e.scrollbackDirty = false
	e.lastWriteTime = time.Time{}
}

// GetVisibleContent returns only the visible content (non-empty lines)
func (e *TerminalEmulator) GetVisibleContent() string {
	var lines []string

	cols, rows := e.term.Size()

	for row := 0; row < rows; row++ {
		line := e.renderLine(row, cols)
		// Include line even if empty to preserve screen structure
		lines = append(lines, line)
	}

	// Join lines and trim trailing empty lines
	content := strings.Join(lines, "\n")
	content = strings.TrimRight(content, "\n")

	return content
}

// GetContentWithScrollback returns content including scrollback buffer
func (e *TerminalEmulator) GetContentWithScrollback() string {
	var allLines []string

	// Add scrollback history
	allLines = append(allLines, e.scrollback...)

	// Add current visible content
	cols, rows := e.term.Size()
	for row := 0; row < rows; row++ {
		line := e.renderLine(row, cols)
		allLines = append(allLines, line)
	}

	// Join and trim
	content := strings.Join(allLines, "\n")
	content = strings.TrimRight(content, "\n")

	return content
}

// Debug returns debug information about the terminal state
func (e *TerminalEmulator) Debug() string {
	cursor := e.term.Cursor()
	cols, rows := e.term.Size()
	return fmt.Sprintf("Terminal: %dx%d, Cursor: (%d,%d)",
		cols, rows, cursor.X, cursor.Y)
}

// RenderWithCursor returns the terminal content with a visible cursor
// The cursor is rendered as a block character or inverse video at its position
// ANSI color attributes are preserved in the output.
func (e *TerminalEmulator) RenderWithCursor() string {
	var buf bytes.Buffer

	cols, rows := e.term.Size()
	cursor := e.term.Cursor()
	cursorVisible := e.term.CursorVisible()

	// Render each line
	for row := 0; row < rows; row++ {
		if row > 0 {
			buf.WriteByte('\n')
		}

		styled := false
		for col := 0; col < cols; col++ {
			cell := e.term.Cell(col, row)
			r := cell.Char
			if r == 0 {
				r = ' '
			}

			// Check if this is the cursor position
			if cursorVisible && row == cursor.Y && col == cursor.X {
				// Reset any active style, then render cursor with inverse video
				if styled {
					buf.WriteString("\x1b[0m")
					styled = false
				}
				buf.WriteString(ansi.CursorInverseOn)
				buf.WriteRune(r)
				buf.WriteString(ansi.CursorInverseOff)
			} else {
				needsStyle := glyphNeedsStyle(cell)
				if needsStyle {
					if col == 0 || !sameStyle(e.term.Cell(col-1, row), cell) ||
						(col > 0 && cursorVisible && row == cursor.Y && col-1 == cursor.X) {
						if styled {
							buf.WriteString("\x1b[0m")
						}
						buf.WriteString(glyphSGR(cell))
						styled = true
					}
					buf.WriteRune(r)
				} else {
					if styled {
						buf.WriteString("\x1b[0m")
						styled = false
					}
					buf.WriteRune(r)
				}
			}
		}
		// Reset at end of line
		if styled {
			buf.WriteString("\x1b[0m")
			styled = false
		}
	}

	// Trim trailing empty lines but keep the structure
	content := buf.String()
	lines := strings.Split(content, "\n")

	// Find last non-empty line
	lastNonEmpty := -1
	for i := len(lines) - 1; i >= 0; i-- {
		trimmed := strings.TrimSpace(lines[i])
		// Also consider lines with only ANSI reset as empty
		trimmed = strings.ReplaceAll(trimmed, "\x1b[0m", "")
		if trimmed != "" {
			lastNonEmpty = i
			break
		}
	}

	// Keep at least the lines up to cursor position
	minLines := cursor.Y + 1
	if lastNonEmpty < minLines-1 {
		lastNonEmpty = minLines - 1
	}

	if lastNonEmpty >= 0 && lastNonEmpty < len(lines)-1 {
		lines = lines[:lastNonEmpty+1]
	}

	return strings.Join(lines, "\n")
}

// RenderLine renders a single line with optional cursor, preserving ANSI colors
func (e *TerminalEmulator) RenderLine(row int, showCursor bool) string {
	var buf bytes.Buffer
	cols, _ := e.term.Size()
	cursor := e.term.Cursor()
	cursorVisible := e.term.CursorVisible() && showCursor
	styled := false

	for col := 0; col < cols; col++ {
		cell := e.term.Cell(col, row)
		r := cell.Char
		if r == 0 {
			r = ' '
		}

		// Check if this is the cursor position
		if cursorVisible && row == cursor.Y && col == cursor.X {
			if styled {
				buf.WriteString("\x1b[0m")
				styled = false
			}
			buf.WriteString(ansi.CursorInverseOn)
			buf.WriteRune(r)
			buf.WriteString(ansi.CursorInverseOff)
		} else {
			needsStyle := glyphNeedsStyle(cell)
			if needsStyle {
				if col == 0 || !sameStyle(e.term.Cell(col-1, row), cell) ||
					(col > 0 && cursorVisible && row == cursor.Y && col-1 == cursor.X) {
					if styled {
						buf.WriteString("\x1b[0m")
					}
					buf.WriteString(glyphSGR(cell))
					styled = true
				}
				buf.WriteRune(r)
			} else {
				if styled {
					buf.WriteString("\x1b[0m")
					styled = false
				}
				buf.WriteRune(r)
			}
		}
	}

	if styled {
		buf.WriteString("\x1b[0m")
	}

	line := buf.String()
	for strings.HasSuffix(line, "\x1b[0m") {
		line = strings.TrimSuffix(line, "\x1b[0m")
	}
	line = strings.TrimRight(line, " ")
	return line
}
