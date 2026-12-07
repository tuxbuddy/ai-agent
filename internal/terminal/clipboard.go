package terminal

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

// MaxCopyBytes limits OSC52 payload to avoid terminal truncation.
const MaxCopyBytes = 16384

// clipboardCmd caches the detected clipboard command
var clipboardCmd string
var clipboardCmdChecked bool

// ttyFile caches the opened /dev/tty file handle
var ttyFile *os.File
var ttyMu sync.Mutex
var ttyOpened bool

// BuildOSC52Sequence builds an OSC52 escape sequence for the given text.
// This can be used to send the sequence through a TUI framework's render pipeline
// instead of writing directly to stdout/tty.
// Returns the escape sequence string and whether the text was truncated.
func BuildOSC52Sequence(text string, isTmux bool, maxBytes int) (string, bool) {
	if maxBytes <= 0 {
		maxBytes = MaxCopyBytes
	}

	data := []byte(text)
	truncated := false
	if len(data) > maxBytes {
		data = data[:maxBytes]
		truncated = true
	}

	payload := base64.StdEncoding.EncodeToString(data)

	var seq string
	if isTmux {
		// tmux DCS passthrough; double ESC inside
		seq = fmt.Sprintf("\x1bPtmux;\x1b\x1b]52;c;%s\x1b\x1b\\\x1b\\", payload)
	} else {
		// Standard OSC52 with ST terminator
		seq = fmt.Sprintf("\x1b]52;c;%s\x1b\\", payload)
	}

	return seq, truncated
}

// getTTY returns a file handle to /dev/tty for direct terminal access.
// This is important for sending escape sequences in TUI applications
// that use alternate screen mode, as writing to stdout may not reach
// the actual terminal.
func getTTY() (*os.File, error) {
	ttyMu.Lock()
	defer ttyMu.Unlock()

	if ttyOpened {
		return ttyFile, nil
	}
	ttyOpened = true

	// Try to open /dev/tty for direct terminal access
	f, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
	if err == nil {
		ttyFile = f
		return ttyFile, nil
	}

	// On Windows or if /dev/tty is not available, fall back to stdout
	return nil, err
}

// CloseTTY closes the cached TTY file handle.
// Should be called during cleanup.
func CloseTTY() {
	ttyMu.Lock()
	defer ttyMu.Unlock()

	if ttyFile != nil {
		ttyFile.Close()
		ttyFile = nil
	}
	ttyOpened = false
}

// detectClipboardCmd detects available clipboard command for the current environment.
// Returns the command name or empty string if none available.
func detectClipboardCmd() string {
	if clipboardCmdChecked {
		return clipboardCmd
	}
	clipboardCmdChecked = true

	switch runtime.GOOS {
	case "darwin":
		// macOS: pbcopy is always available
		if _, err := exec.LookPath("pbcopy"); err == nil {
			clipboardCmd = "pbcopy"
		}
	case "linux":
		// Linux: check for Wayland first, then X11
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			if _, err := exec.LookPath("wl-copy"); err == nil {
				clipboardCmd = "wl-copy"
			}
		}
		if clipboardCmd == "" && os.Getenv("DISPLAY") != "" {
			// X11 environment
			if _, err := exec.LookPath("xclip"); err == nil {
				clipboardCmd = "xclip"
			} else if _, err := exec.LookPath("xsel"); err == nil {
				clipboardCmd = "xsel"
			}
		}
	case "windows":
		// Windows: clip.exe is always available
		if _, err := exec.LookPath("clip.exe"); err == nil {
			clipboardCmd = "clip.exe"
		}
	}

	return clipboardCmd
}

// copyWithLocalCmd copies text to clipboard using local command (pbcopy, xclip, wl-copy, etc.)
// Returns error if copy failed or no clipboard command available.
func copyWithLocalCmd(text string) error {
	cmd := detectClipboardCmd()
	if cmd == "" {
		return errors.New("no clipboard command available")
	}

	var execCmd *exec.Cmd
	switch cmd {
	case "pbcopy":
		execCmd = exec.Command("pbcopy")
	case "wl-copy":
		execCmd = exec.Command("wl-copy")
	case "xclip":
		execCmd = exec.Command("xclip", "-selection", "clipboard")
	case "xsel":
		execCmd = exec.Command("xsel", "--clipboard", "--input")
	case "clip.exe":
		execCmd = exec.Command("clip.exe")
	default:
		return fmt.Errorf("unknown clipboard command: %s", cmd)
	}

	execCmd.Stdin = strings.NewReader(text)
	return execCmd.Run()
}

// CopyOSC52 writes text to the system clipboard using OSC52, with optional tmux passthrough.
// Returns number of bytes actually sent (after truncation) and whether truncation occurred.
func CopyOSC52(text string, isTmux bool, maxBytes int) (int, bool, error) {
	if maxBytes <= 0 {
		maxBytes = MaxCopyBytes
	}
	data := []byte(text)
	truncated := false
	if len(data) > maxBytes {
		data = data[:maxBytes]
		truncated = true
	}

	err := sendOSC52(string(data), isTmux)
	if err != nil {
		return 0, truncated, err
	}
	return len(data), truncated, nil
}

// CopyToClipboard copies text to clipboard using multiple methods for better compatibility.
// It tries OSC52 first (works over SSH), then falls back to local clipboard commands.
// Returns number of bytes copied, whether truncated, and any error.
func CopyToClipboard(text string, isTmux bool, maxBytes int) (int, bool, error) {
	if maxBytes <= 0 {
		maxBytes = MaxCopyBytes
	}

	data := []byte(text)
	truncated := false
	if len(data) > maxBytes {
		data = data[:maxBytes]
		text = string(data)
		truncated = true
	}

	// Try multiple methods for maximum compatibility
	var osc52Err, localErr error

	// 1. Try OSC52 via /dev/tty first (bypasses TUI stdout buffering)
	osc52Err = sendOSC52(text, isTmux)

	// 2. Try local clipboard command as backup
	// This ensures clipboard works even if terminal doesn't support OSC52
	localErr = copyWithLocalCmd(text)

	// If both methods failed, return the more informative error
	if osc52Err != nil && localErr != nil {
		// Prefer local error as it's usually more actionable
		return 0, truncated, fmt.Errorf("clipboard copy failed: OSC52: %v; local: %v", osc52Err, localErr)
	}

	// At least one method succeeded
	return len(data), truncated, nil
}

// sendOSC52 sends the OSC52 sequence to the terminal.
// It tries /dev/tty first for direct terminal access (important in TUI apps),
// then falls back to stdout.
func sendOSC52(text string, isTmux bool) error {
	payload := base64.StdEncoding.EncodeToString([]byte(text))

	// Build the escape sequence
	var seq string
	if isTmux {
		// tmux DCS passthrough; double ESC inside
		seq = fmt.Sprintf("\x1bPtmux;\x1b\x1b]52;c;%s\x1b\x1b\\\x1b\\", payload)
	} else {
		// Standard OSC52 with ST terminator
		seq = fmt.Sprintf("\x1b]52;c;%s\x1b\\", payload)
	}

	// Try to write to /dev/tty first for direct terminal access
	// This is important because TUI apps (like bubbletea) use alternate screen
	// and stdout may be buffered or managed by the TUI framework
	tty, err := getTTY()
	if err == nil && tty != nil {
		n, writeErr := tty.WriteString(seq)
		if writeErr == nil && n == len(seq) {
			return nil
		}
		// Fall through to stdout if tty write failed
	}

	// Fallback to stdout
	n, err := fmt.Fprint(os.Stdout, seq)
	if err != nil {
		return err
	}
	if n != len(seq) {
		return errors.New("partial write for OSC52 sequence")
	}
	return nil
}

// HasLocalClipboard returns true if a local clipboard command is available.
func HasLocalClipboard() bool {
	return detectClipboardCmd() != ""
}

// GetClipboardMethod returns a description of the clipboard method being used.
func GetClipboardMethod() string {
	cmd := detectClipboardCmd()
	methods := []string{}

	// Check if /dev/tty is available
	if _, err := getTTY(); err == nil {
		methods = append(methods, "OSC52(/dev/tty)")
	} else {
		methods = append(methods, "OSC52(stdout)")
	}

	if cmd != "" {
		methods = append(methods, cmd)
	}

	return strings.Join(methods, " + ")
}
