package shell

import (
	"bytes"
	"strings"

	"github.com/tuxbuddy/tuxai-agent/internal/platform"
)

// OSC 777 escape sequence constants.
// Format: ESC ] 777 ; <type> ; <payload> BEL
// ESC = \033 (0x1b), BEL = \007 (0x07)
const (
	oscPrefix = "\033]777;"
	oscBEL    = "\007"
	oscST     = "\033\\" // alternative string terminator

	// OSC 777 event types
	oscTypeAiCmd  = "tuxai-cmd"
	oscTypePreexec = "preexec"
	oscTypePrecmd  = "precmd"
)

// oscEvent represents a parsed OSC 777 event.
type oscEvent struct {
	Type    string // "tuxai-cmd", "ai-toggle", "preexec", "precmd"
	Payload string // command text, exit code, etc.
}

// findOSC777 scans data for the OSC 777 prefix.
// Returns the index of the ESC character, or -1 if not found.
func findOSC777(data []byte) int {
	return bytes.Index(data, []byte(oscPrefix))
}

// endOfOSC returns the index just past the BEL or ST terminator.
// If no terminator is found, returns -1.
func endOfOSC(data []byte, start int) int {
	for i := start; i < len(data); i++ {
		if data[i] == 0x07 { // BEL
			return i + 1
		}
		// Check for ESC \ (ST)
		if data[i] == 0x1b && i+1 < len(data) && data[i+1] == '\\' {
			return i + 2
		}
	}
	return -1
}

// parseOSC777 parses an OSC 777 sequence starting at data[start].
// Returns the parsed event and the index past the terminator.
// Returns nil if the sequence is incomplete or malformed.
func parseOSC777(data []byte, start int) (*oscEvent, int) {
	prefixLen := len(oscPrefix)
	if start+prefixLen > len(data) {
		return nil, -1
	}

	// Find the terminator
	end := endOfOSC(data, start+prefixLen)
	if end < 0 {
		return nil, -1 // incomplete sequence
	}

	// Extract the payload between prefix and terminator
	payload := string(data[start+prefixLen : end-1]) // -1 to exclude BEL
	if data[end-1] != 0x07 {
		// ST terminator: exclude both ESC and backslash
		payload = string(data[start+prefixLen : end-2])
	}

	// Split type;payload
	parts := strings.SplitN(payload, ";", 2)
	event := &oscEvent{
		Type: parts[0],
	}
	if len(parts) > 1 {
		event.Payload = parts[1]
	}

	return event, end
}

// extractOSCEvents scans data for all OSC 777 events.
// Returns the events found and the data with OSC sequences removed.
func extractOSCEvents(data []byte) (events []*oscEvent, cleaned []byte) {
	cleaned = make([]byte, 0, len(data))
	pos := 0

	for pos < len(data) {
		idx := findOSC777(data[pos:])
		if idx < 0 {
			// No more OSC sequences
			cleaned = append(cleaned, data[pos:]...)
			break
		}

		// Copy data before the OSC sequence
		cleaned = append(cleaned, data[pos:pos+idx]...)

		// Parse the OSC sequence
		event, end := parseOSC777(data, pos+idx)
		if event == nil {
			// Malformed/incomplete — pass through
			cleaned = append(cleaned, data[pos+idx:]...)
			break
		}

		events = append(events, event)
		pos = pos + idx + (end - (pos + idx))
	}

	return events, cleaned
}

// ParseAiCommand parses a raw command string from OSC 777 tuxai-cmd event.
// Supports both `:command args` and `ai command args` formats.
// Returns the command name and arguments string.
//
// Kept for backward compatibility with existing call sites/tests; new code
// should prefer ParseAiCommandWithPrefix when it needs to know whether the
// caller used the strict ":" form.
func ParseAiCommand(raw string) (cmd string, args string) {
	cmd, args, _ = ParseAiCommandWithPrefix(raw)
	return cmd, args
}

// ParseAiCommandWithPrefix is like ParseAiCommand but also reports whether
// the input came in via the strict ":cmd" form. The strict form is used by
// callers that want to distinguish unambiguous slash-style commands (where a
// typo should produce an error) from the lenient `<binary> <free text>` form
// (where unknown words are intentionally forwarded to the AI).
func ParseAiCommandWithPrefix(raw string) (cmd string, args string, colonPrefixed bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false
	}

	// Strip prefix
	//
	// Accepted forms:
	//   ":cmd args"                -> invoke cmd (strict / colonPrefixed=true)
	//   "<binary> cmd args"        -> invoke cmd (normally "tuxai ...")
	//   "ai ..."                 -> also accepted as a compat alias when the
	//                                 active binary differs from "ai"
	//   bare "<binary>"            -> show help
	binPrefix := platform.BinaryName + " "
	switch {
	case strings.HasPrefix(raw, ":"):
		raw = strings.TrimPrefix(raw, ":")
		colonPrefixed = true
	case strings.HasPrefix(raw, binPrefix):
		raw = strings.TrimPrefix(raw, binPrefix)
	case raw == platform.BinaryName:
		return "help", "", false
	}

	raw = strings.TrimSpace(raw)
	parts := strings.SplitN(raw, " ", 2)
	cmd = parts[0]
	if len(parts) > 1 {
		args = strings.TrimSpace(parts[1])
	}

	return cmd, args, colonPrefixed
}
