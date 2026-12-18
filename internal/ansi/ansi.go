// Package ansi provides centralized management of ANSI escape sequences.
// This package consolidates all ANSI control sequences used throughout the application
// to improve maintainability and avoid scattered raw escape codes.
package ansi

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/oekit/pkg/stringx"
)

// =============================================================================
// Control Characters
// =============================================================================

const (
	// ESC is the escape character that starts ANSI sequences
	ESC = '\x1b'
	// BEL is the bell character, used to terminate OSC sequences
	BEL = '\x07'
	// CSI is the Control Sequence Introducer (ESC + [)
	CSI = "\x1b["
	// OSC is the Operating System Command introducer (ESC + ])
	OSC = "\x1b]"
	// ST is the String Terminator (ESC + \)
	ST = "\x1b\\"
)

// =============================================================================
// Cursor Movement Keys (for PTY input)
// =============================================================================

// Key sequences for cursor movement and special keys
var (
	// Arrow keys
	KeyUp    = []byte("\x1b[A")
	KeyDown  = []byte("\x1b[B")
	KeyRight = []byte("\x1b[C")
	KeyLeft  = []byte("\x1b[D")

	// Navigation keys
	KeyHome     = []byte("\x1b[H")
	KeyEnd      = []byte("\x1b[F")
	KeyPageUp   = []byte("\x1b[5~")
	KeyPageDown = []byte("\x1b[6~")
	KeyInsert   = []byte("\x1b[2~")
	KeyDelete   = []byte("\x1b[3~")

	// Function keys
	KeyF1  = []byte("\x1bOP")
	KeyF2  = []byte("\x1bOQ")
	KeyF3  = []byte("\x1bOR")
	KeyF4  = []byte("\x1bOS")
	KeyF5  = []byte("\x1b[15~")
	KeyF6  = []byte("\x1b[17~")
	KeyF7  = []byte("\x1b[18~")
	KeyF8  = []byte("\x1b[19~")
	KeyF9  = []byte("\x1b[20~")
	KeyF10 = []byte("\x1b[21~")
	KeyF11 = []byte("\x1b[23~")
	KeyF12 = []byte("\x1b[24~")
)

// =============================================================================
// Screen Control Sequences
// =============================================================================

// Alternate screen buffer sequences
const (
	// AltScreenEnable enters the alternate screen buffer (xterm)
	AltScreenEnable = "\x1b[?1049h"
	// AltScreenDisable exits the alternate screen buffer (xterm)
	AltScreenDisable = "\x1b[?1049l"
	// AltScreenEnableOld is the older alternate screen sequence
	AltScreenEnableOld = "\x1b[?47h"
	// AltScreenDisableOld is the older alternate screen disable sequence
	AltScreenDisableOld = "\x1b[?47l"
	// AltScreenEnableVariant is a variant alternate screen sequence
	AltScreenEnableVariant = "\x1b[?1047h"
	// AltScreenDisableVariant is a variant alternate screen disable sequence
	AltScreenDisableVariant = "\x1b[?1047l"
)

// Screen clearing sequences
const (
	// ClearScreen clears the entire screen
	ClearScreen = "\x1b[2J"
	// ClearScreenAndHome clears screen and moves cursor to home
	ClearScreenAndHome = "\x1b[H\x1b[2J"
	// ClearScreenAlt is an alternative clear screen sequence
	ClearScreenAlt = "\x1b[2J\x1b[H"
	// ClearScrollback clears the scrollback buffer
	ClearScrollback = "\x1b[3J"
	// ClearLine clears the current line
	ClearLine = "\x1b[K"
	// ClearLineAndReturn clears line with carriage return
	ClearLineAndReturn = "\r\x1b[K"
	// ResetTerminal resets terminal to initial state
	ResetTerminal = "\x1bc"
)

// Cursor control sequences
const (
	// CursorHome moves cursor to home position (1,1)
	CursorHome = "\x1b[H"
	// CursorHide hides the cursor
	CursorHide = "\x1b[?25l"
	// CursorShow shows the cursor
	CursorShow = "\x1b[?25h"
	// CursorInverseOn enables inverse video (for cursor display)
	CursorInverseOn = "\x1b[7m"
	// CursorInverseOff disables inverse video
	CursorInverseOff = "\x1b[27m"
)

// Scroll region control
const (
	// ScrollRegionReset resets scroll region to full screen
	ScrollRegionReset = "\x1b[r"
)

// =============================================================================
// Application Mode Sequences
// =============================================================================

// Application cursor mode (DECCKM)
const (
	// DECCKMEnable enables application cursor keys mode
	DECCKMEnable = "\x1b[?1h"
	// DECCKMDisable disables application cursor keys mode
	DECCKMDisable = "\x1b[?1l"
)

// =============================================================================
// Mouse Tracking Control
// =============================================================================

// Mouse tracking disable sequences (for cleanup after full-screen programs)
const (
	// MouseTrackingDisable disables all mouse tracking modes
	MouseTrackingDisable = "\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l\x1b[?1015l"
)

// Individual mouse mode sequences
const (
	MouseMode1000Disable = "\x1b[?1000l" // Disable X10 mouse mode
	MouseMode1002Disable = "\x1b[?1002l" // Disable button event tracking
	MouseMode1003Disable = "\x1b[?1003l" // Disable any event tracking
	MouseMode1006Disable = "\x1b[?1006l" // Disable SGR extended mode
	MouseMode1015Disable = "\x1b[?1015l" // Disable urxvt extended mode
)

// =============================================================================
// Text Styling (Colors and Attributes)
// =============================================================================

// Text attributes
const (
	// Reset resets all text attributes
	Reset = "\x1b[0m"
	// Bold enables bold text
	Bold = "\x1b[1m"
	// Dim enables dim/faint text
	Dim = "\x1b[2m"
	// Italic enables italic text
	Italic = "\x1b[3m"
	// Underline enables underlined text
	Underline = "\x1b[4m"
	// Blink enables blinking text
	Blink = "\x1b[5m"
	// Reverse enables reverse video
	Reverse = "\x1b[7m"
	// Hidden enables hidden text
	Hidden = "\x1b[8m"
	// Strikethrough enables strikethrough text
	Strikethrough = "\x1b[9m"
)

// 256-color foreground colors (using 38;5;N format)
const (
	// Common colors for UI elements
	ColorCyan        = "\x1b[38;5;39m"
	ColorBlue        = "\x1b[38;5;75m"
	ColorGreen       = "\x1b[38;5;120m"
	ColorYellow      = "\x1b[38;5;226m"
	ColorRed         = "\x1b[38;5;196m"
	ColorGray        = "\x1b[38;5;246m"
	ColorWhite       = "\x1b[38;5;252m"
	ColorBrightWhite = "\x1b[38;5;255m"
)

// =============================================================================
// Composite Sequences (for common operations)
// =============================================================================

// FullScreenExitCleanup is the sequence to clean up after exiting full-screen mode
// This resets the main screen state before re-entering alternate screen
const FullScreenExitCleanup = CursorHome + ClearScrollback + ScrollRegionReset + ClearScreen

// =============================================================================
// Byte Slice Versions (for efficient comparisons)
// =============================================================================

// ByteSequences contains byte slice versions of common sequences for efficient comparison
var ByteSequences = struct {
	AltScreenEnable         []byte
	AltScreenEnableOld      []byte
	AltScreenEnableVariant  []byte
	AltScreenDisable        []byte
	AltScreenDisableOld     []byte
	AltScreenDisableVariant []byte
	DECCKMEnable            []byte
	DECCKMDisable           []byte
	ClearScreenAndHome      []byte
	ClearScreenAlt          []byte
	CursorHide              []byte
}{
	AltScreenEnable:         []byte(AltScreenEnable),
	AltScreenEnableOld:      []byte(AltScreenEnableOld),
	AltScreenEnableVariant:  []byte(AltScreenEnableVariant),
	AltScreenDisable:        []byte(AltScreenDisable),
	AltScreenDisableOld:     []byte(AltScreenDisableOld),
	AltScreenDisableVariant: []byte(AltScreenDisableVariant),
	DECCKMEnable:            []byte(DECCKMEnable),
	DECCKMDisable:           []byte(DECCKMDisable),
	ClearScreenAndHome:      []byte(ClearScreenAndHome),
	ClearScreenAlt:          []byte(ClearScreenAlt),
	CursorHide:              []byte(CursorHide),
}

// =============================================================================
// Debug Utilities
// =============================================================================

// knownSequences maps common ANSI sequences to human-readable names
var knownSequences = map[string]string{
	"\x1b[?1049h": "ALT_SCREEN_ENABLE",
	"\x1b[?1049l": "ALT_SCREEN_DISABLE",
	"\x1b[?47h":   "ALT_SCREEN_ENABLE_OLD",
	"\x1b[?47l":   "ALT_SCREEN_DISABLE_OLD",
	"\x1b[?1047h": "ALT_SCREEN_ENABLE_VARIANT",
	"\x1b[?1047l": "ALT_SCREEN_DISABLE_VARIANT",
	"\x1b[?1h":    "DECCKM_ENABLE",
	"\x1b[?1l":    "DECCKM_DISABLE",
	"\x1b[2J":     "CLEAR_SCREEN",
	"\x1b[3J":     "CLEAR_SCROLLBACK",
	"\x1b[H":      "CURSOR_HOME",
	"\x1b[K":      "CLEAR_LINE_TO_END",
	"\x1b[J":      "CLEAR_TO_SCREEN_END",
	"\x1b[?25l":   "CURSOR_HIDE",
	"\x1b[?25h":   "CURSOR_SHOW",
	"\x1b[r":      "SCROLL_REGION_RESET",
	"\x1bc":       "RESET_TERMINAL",
	"\x1b[0m":     "RESET_ATTRS",
	"\x1b[1m":     "BOLD",
	"\x1b[7m":     "REVERSE",
	"\x1b[27m":    "REVERSE_OFF",
	"\x1b[?7h":    "WRAP_ENABLE",
	"\x1b[?7l":    "WRAP_DISABLE",
	"\x1b[?12h":   "CURSOR_BLINK_ENABLE",
	"\x1b[?12l":   "CURSOR_BLINK_DISABLE",
	"\x1b[?1000h": "MOUSE_X10_ENABLE",
	"\x1b[?1000l": "MOUSE_X10_DISABLE",
	"\x1b[?1002h": "MOUSE_BTN_EVENT_ENABLE",
	"\x1b[?1002l": "MOUSE_BTN_EVENT_DISABLE",
	"\x1b[?1003h": "MOUSE_ANY_EVENT_ENABLE",
	"\x1b[?1003l": "MOUSE_ANY_EVENT_DISABLE",
	"\x1b[?1006h": "MOUSE_SGR_ENABLE",
	"\x1b[?1006l": "MOUSE_SGR_DISABLE",
	"\x1b[?2004h": "BRACKETED_PASTE_ENABLE",
	"\x1b[?2004l": "BRACKETED_PASTE_DISABLE",
	"\x1b7":       "CURSOR_SAVE",
	"\x1b8":       "CURSOR_RESTORE",
	"\x1b[s":      "CURSOR_SAVE_CSI",
	"\x1b[u":      "CURSOR_RESTORE_CSI",
	"\x1b(B":      "CHARSET_ASCII",
	"\x1b(0":      "CHARSET_GRAPHICS",
	"\x1b=":       "KEYPAD_APP_MODE",
	"\x1b>":       "KEYPAD_NUMERIC_MODE",
}

// csiPattern matches CSI sequences: ESC [ params letter
var csiPattern = regexp.MustCompile(`\x1b\[([0-9;?]*)([A-Za-z@])`)

// oscPattern matches OSC sequences: ESC ] ... (BEL or ST)
var oscPattern = regexp.MustCompile(`\x1b\]([^\x07\x1b]*)([\x07]|\x1b\\)`)

// ParseSequence parses a single ANSI sequence and returns a human-readable description
func ParseSequence(seq string) string {
	// Check known sequences first
	if name, ok := knownSequences[seq]; ok {
		return name
	}

	// Parse CSI sequences
	if matches := csiPattern.FindStringSubmatch(seq); matches != nil {
		params := matches[1]
		cmd := matches[2]
		return parseCsiCommand(params, cmd)
	}

	// Parse OSC sequences
	if strings.HasPrefix(seq, "\x1b]") {
		return parseOscSequence(seq)
	}

	return fmt.Sprintf("UNKNOWN(%q)", seq)
}

// parseCsiCommand parses a CSI command and returns a description
func parseCsiCommand(params, cmd string) string {
	switch cmd {
	case "A":
		return fmt.Sprintf("CURSOR_UP(%s)", defaultParam(params, "1"))
	case "B":
		return fmt.Sprintf("CURSOR_DOWN(%s)", defaultParam(params, "1"))
	case "C":
		return fmt.Sprintf("CURSOR_RIGHT(%s)", defaultParam(params, "1"))
	case "D":
		return fmt.Sprintf("CURSOR_LEFT(%s)", defaultParam(params, "1"))
	case "H", "f":
		parts := strings.Split(params, ";")
		row := defaultParam(getIndex(parts, 0), "1")
		col := defaultParam(getIndex(parts, 1), "1")
		return fmt.Sprintf("CURSOR_POS(%s,%s)", row, col)
	case "J":
		switch params {
		case "", "0":
			return "CLEAR_TO_SCREEN_END"
		case "1":
			return "CLEAR_TO_SCREEN_START"
		case "2":
			return "CLEAR_SCREEN"
		case "3":
			return "CLEAR_SCROLLBACK"
		}
	case "K":
		switch params {
		case "", "0":
			return "CLEAR_LINE_TO_END"
		case "1":
			return "CLEAR_LINE_TO_START"
		case "2":
			return "CLEAR_LINE"
		}
	case "L":
		return fmt.Sprintf("INSERT_LINES(%s)", defaultParam(params, "1"))
	case "M":
		return fmt.Sprintf("DELETE_LINES(%s)", defaultParam(params, "1"))
	case "P":
		return fmt.Sprintf("DELETE_CHARS(%s)", defaultParam(params, "1"))
	case "@":
		return fmt.Sprintf("INSERT_CHARS(%s)", defaultParam(params, "1"))
	case "X":
		return fmt.Sprintf("ERASE_CHARS(%s)", defaultParam(params, "1"))
	case "m":
		return parseSgrParams(params)
	case "r":
		if params == "" {
			return "SCROLL_REGION_RESET"
		}
		parts := strings.Split(params, ";")
		top := defaultParam(getIndex(parts, 0), "1")
		bottom := defaultParam(getIndex(parts, 1), "max")
		return fmt.Sprintf("SCROLL_REGION(%s,%s)", top, bottom)
	case "h":
		if strings.HasPrefix(params, "?") {
			return fmt.Sprintf("DEC_SET(%s)", params[1:])
		}
		return fmt.Sprintf("SET_MODE(%s)", params)
	case "l":
		if strings.HasPrefix(params, "?") {
			return fmt.Sprintf("DEC_RESET(%s)", params[1:])
		}
		return fmt.Sprintf("RESET_MODE(%s)", params)
	case "d":
		return fmt.Sprintf("CURSOR_LINE(%s)", defaultParam(params, "1"))
	case "G":
		return fmt.Sprintf("CURSOR_COL(%s)", defaultParam(params, "1"))
	case "S":
		return fmt.Sprintf("SCROLL_UP(%s)", defaultParam(params, "1"))
	case "T":
		return fmt.Sprintf("SCROLL_DOWN(%s)", defaultParam(params, "1"))
	case "c":
		return "DEVICE_ATTRS_REQUEST"
	case "n":
		if params == "6" {
			return "CURSOR_POS_REQUEST"
		}
		return fmt.Sprintf("DEVICE_STATUS(%s)", params)
	}
	return fmt.Sprintf("CSI_%s(%s)", cmd, params)
}

// parseSgrParams parses SGR (Select Graphic Rendition) parameters
func parseSgrParams(params string) string {
	if params == "" || params == "0" {
		return "RESET_ATTRS"
	}
	parts := strings.Split(params, ";")
	var attrs []string
	for i := 0; i < len(parts); i++ {
		p := parts[i]
		switch p {
		case "0":
			attrs = append(attrs, "RESET")
		case "1":
			attrs = append(attrs, "BOLD")
		case "2":
			attrs = append(attrs, "DIM")
		case "3":
			attrs = append(attrs, "ITALIC")
		case "4":
			attrs = append(attrs, "UNDERLINE")
		case "5":
			attrs = append(attrs, "BLINK")
		case "7":
			attrs = append(attrs, "REVERSE")
		case "8":
			attrs = append(attrs, "HIDDEN")
		case "9":
			attrs = append(attrs, "STRIKETHROUGH")
		case "22":
			attrs = append(attrs, "NORMAL_INTENSITY")
		case "23":
			attrs = append(attrs, "NOT_ITALIC")
		case "24":
			attrs = append(attrs, "NOT_UNDERLINE")
		case "25":
			attrs = append(attrs, "NOT_BLINK")
		case "27":
			attrs = append(attrs, "NOT_REVERSE")
		case "28":
			attrs = append(attrs, "NOT_HIDDEN")
		case "29":
			attrs = append(attrs, "NOT_STRIKETHROUGH")
		case "30", "31", "32", "33", "34", "35", "36", "37":
			attrs = append(attrs, fmt.Sprintf("FG_%d", atoi(p)-30))
		case "38":
			if i+2 < len(parts) && parts[i+1] == "5" {
				attrs = append(attrs, fmt.Sprintf("FG_256(%s)", parts[i+2]))
				i += 2
			} else if i+4 < len(parts) && parts[i+1] == "2" {
				attrs = append(attrs, fmt.Sprintf("FG_RGB(%s,%s,%s)", parts[i+2], parts[i+3], parts[i+4]))
				i += 4
			}
		case "39":
			attrs = append(attrs, "FG_DEFAULT")
		case "40", "41", "42", "43", "44", "45", "46", "47":
			attrs = append(attrs, fmt.Sprintf("BG_%d", atoi(p)-40))
		case "48":
			if i+2 < len(parts) && parts[i+1] == "5" {
				attrs = append(attrs, fmt.Sprintf("BG_256(%s)", parts[i+2]))
				i += 2
			} else if i+4 < len(parts) && parts[i+1] == "2" {
				attrs = append(attrs, fmt.Sprintf("BG_RGB(%s,%s,%s)", parts[i+2], parts[i+3], parts[i+4]))
				i += 4
			}
		case "49":
			attrs = append(attrs, "BG_DEFAULT")
		case "90", "91", "92", "93", "94", "95", "96", "97":
			attrs = append(attrs, fmt.Sprintf("FG_BRIGHT_%d", atoi(p)-90))
		case "100", "101", "102", "103", "104", "105", "106", "107":
			attrs = append(attrs, fmt.Sprintf("BG_BRIGHT_%d", atoi(p)-100))
		default:
			attrs = append(attrs, p)
		}
	}
	return fmt.Sprintf("SGR(%s)", strings.Join(attrs, ","))
}

// parseOscSequence parses an OSC sequence
func parseOscSequence(seq string) string {
	// Remove ESC ] prefix and terminator
	content := seq[2:]
	if strings.HasSuffix(content, "\x07") {
		content = content[:len(content)-1]
	} else if strings.HasSuffix(content, "\x1b\\") {
		content = content[:len(content)-2]
	}

	parts := strings.SplitN(content, ";", 2)
	if len(parts) == 0 {
		return "OSC_EMPTY"
	}

	cmd := parts[0]
	param := ""
	if len(parts) > 1 {
		param = parts[1]
	}

	switch cmd {
	case "0":
		return fmt.Sprintf("SET_TITLE_AND_ICON(%q)", param)
	case "1":
		return fmt.Sprintf("SET_ICON(%q)", param)
	case "2":
		return fmt.Sprintf("SET_TITLE(%q)", param)
	case "4":
		return fmt.Sprintf("SET_COLOR(%s)", param)
	case "10":
		if param == "?" {
			return "QUERY_FG_COLOR"
		}
		return fmt.Sprintf("SET_FG_COLOR(%s)", param)
	case "11":
		if param == "?" {
			return "QUERY_BG_COLOR"
		}
		return fmt.Sprintf("SET_BG_COLOR(%s)", param)
	case "52":
		return fmt.Sprintf("CLIPBOARD(%s)", truncate(param, 20))
	case "112":
		return "RESET_CURSOR_COLOR"
	}
	return fmt.Sprintf("OSC_%s(%s)", cmd, truncate(param, 30))
}

// FormatOutput formats PTY output for debug logging
// It converts control characters and ANSI sequences to readable format
func FormatOutput(output string) string {
	var result strings.Builder
	i := 0
	for i < len(output) {
		c := output[i]

		// Check for ESC sequence
		if c == 0x1b && i+1 < len(output) {
			// Try to match known sequences
			matched := false
			for seq, name := range knownSequences {
				if strings.HasPrefix(output[i:], seq) {
					result.WriteString("[" + name + "]")
					i += len(seq)
					matched = true
					break
				}
			}
			if matched {
				continue
			}

			// Try to match CSI sequence
			if matches := csiPattern.FindStringSubmatch(output[i:]); matches != nil {
				fullMatch := matches[0]
				desc := parseCsiCommand(matches[1], matches[2])
				result.WriteString("[" + desc + "]")
				i += len(fullMatch)
				continue
			}

			// Try to match OSC sequence
			if output[i+1] == ']' {
				if matches := oscPattern.FindStringSubmatch(output[i:]); matches != nil {
					fullMatch := matches[0]
					desc := parseOscSequence(fullMatch)
					result.WriteString("[" + desc + "]")
					i += len(fullMatch)
					continue
				}
			}

			// Simple escape sequences
			if i+1 < len(output) {
				next := output[i+1]
				switch next {
				case '7':
					result.WriteString("[CURSOR_SAVE]")
					i += 2
					continue
				case '8':
					result.WriteString("[CURSOR_RESTORE]")
					i += 2
					continue
				case '=':
					result.WriteString("[KEYPAD_APP_MODE]")
					i += 2
					continue
				case '>':
					result.WriteString("[KEYPAD_NUMERIC_MODE]")
					i += 2
					continue
				case 'c':
					result.WriteString("[RESET_TERMINAL]")
					i += 2
					continue
				case '(':
					if i+2 < len(output) {
						charset := output[i+2]
						result.WriteString(fmt.Sprintf("[CHARSET_%c]", charset))
						i += 3
						continue
					}
				}
			}

			// Unknown ESC sequence - show raw
			result.WriteString("[ESC]")
			i++
			continue
		}

		// Control characters
		switch c {
		case '\r':
			result.WriteString("[CR]")
		case '\n':
			result.WriteString("[LF]\n")
		case '\t':
			result.WriteString("[TAB]")
		case '\b':
			result.WriteString("[BS]")
		case 0x07:
			result.WriteString("[BEL]")
		case 0x0e:
			result.WriteString("[SO]") // Shift Out
		case 0x0f:
			result.WriteString("[SI]") // Shift In
		default:
			if c < 0x20 {
				result.WriteString(fmt.Sprintf("[0x%02X]", c))
			} else {
				result.WriteByte(c)
			}
		}
		i++
	}
	return result.String()
}

// FormatOutputCompact formats PTY output in a more compact way
// Groups consecutive text and shows sequences inline
func FormatOutputCompact(output string) string {
	var result strings.Builder
	var textBuf strings.Builder

	flushText := func() {
		if textBuf.Len() > 0 {
			text := textBuf.String()
			if len(text) > 50 {
				result.WriteString(fmt.Sprintf("TEXT[%d](%q...)", len(text), text[:50]))
			} else {
				result.WriteString(fmt.Sprintf("TEXT(%q)", text))
			}
			result.WriteString(" ")
			textBuf.Reset()
		}
	}

	i := 0
	for i < len(output) {
		c := output[i]

		// Check for ESC sequence
		if c == 0x1b && i+1 < len(output) {
			flushText()

			// Try to match known sequences
			matched := false
			for seq, name := range knownSequences {
				if strings.HasPrefix(output[i:], seq) {
					result.WriteString(name + " ")
					i += len(seq)
					matched = true
					break
				}
			}
			if matched {
				continue
			}

			// Try to match CSI sequence
			if matches := csiPattern.FindStringSubmatch(output[i:]); matches != nil {
				fullMatch := matches[0]
				desc := parseCsiCommand(matches[1], matches[2])
				result.WriteString(desc + " ")
				i += len(fullMatch)
				continue
			}

			// Try to match OSC sequence
			if output[i+1] == ']' {
				if matches := oscPattern.FindStringSubmatch(output[i:]); matches != nil {
					fullMatch := matches[0]
					desc := parseOscSequence(fullMatch)
					result.WriteString(desc + " ")
					i += len(fullMatch)
					continue
				}
			}

			// Unknown - skip ESC
			result.WriteString("ESC ")
			i++
			continue
		}

		// Printable characters go to text buffer
		if c >= 0x20 && c < 0x7f {
			textBuf.WriteByte(c)
			i++
			continue
		}

		// Control characters
		flushText()
		switch c {
		case '\r':
			result.WriteString("CR ")
		case '\n':
			result.WriteString("LF ")
		case '\t':
			result.WriteString("TAB ")
		case '\b':
			result.WriteString("BS ")
		case 0x07:
			result.WriteString("BEL ")
		default:
			result.WriteString(fmt.Sprintf("0x%02X ", c))
		}
		i++
	}
	flushText()
	return strings.TrimSpace(result.String())
}

// Helper functions
func defaultParam(p, def string) string {
	if p == "" {
		return def
	}
	return p
}

func getIndex(arr []string, i int) string {
	if i < len(arr) {
		return arr[i]
	}
	return ""
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c >= '0' && c <= '9' {
			n = n*10 + int(c-'0')
		}
	}
	return n
}

func truncate(s string, maxLen int) string {
	if out, truncated := stringx.TruncBytes(s, maxLen); truncated {
		return out + "..."
	}
	return s
}
