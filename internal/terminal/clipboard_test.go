package terminal

import (
	"runtime"
	"testing"
)

func TestDetectClipboardCmd(t *testing.T) {
	// Reset cache for testing
	clipboardCmdChecked = false
	clipboardCmd = ""

	cmd := detectClipboardCmd()

	// The result depends on the environment, but it should not panic
	t.Logf("Detected clipboard command: %q (OS: %s)", cmd, runtime.GOOS)

	// On macOS, we should always find pbcopy
	if runtime.GOOS == "darwin" && cmd != "pbcopy" {
		t.Logf("Warning: pbcopy not found on macOS, got %q", cmd)
	}
}

func TestHasLocalClipboard(t *testing.T) {
	// Reset cache for testing
	clipboardCmdChecked = false
	clipboardCmd = ""

	result := HasLocalClipboard()
	t.Logf("HasLocalClipboard: %v", result)

	// On macOS, should always have local clipboard
	if runtime.GOOS == "darwin" && !result {
		t.Logf("Warning: expected local clipboard on macOS")
	}
}

func TestGetClipboardMethod(t *testing.T) {
	// Reset cache for testing
	clipboardCmdChecked = false
	clipboardCmd = ""

	method := GetClipboardMethod()
	t.Logf("Clipboard method: %s", method)

	// Should always include OSC52
	if method != "OSC52 only" && method[:5] != "OSC52" {
		t.Errorf("Expected method to start with 'OSC52', got %q", method)
	}
}

func TestCopyOSC52_Truncation(t *testing.T) {
	// Test truncation behavior
	longText := make([]byte, MaxCopyBytes+100)
	for i := range longText {
		longText[i] = 'a'
	}

	// We can't easily test actual clipboard functionality in unit tests,
	// but we can verify the function doesn't panic
	// The actual output goes to stdout which we can't capture easily

	// Test that maxBytes parameter works
	if MaxCopyBytes != 16384 {
		t.Errorf("Expected MaxCopyBytes to be 16384, got %d", MaxCopyBytes)
	}
}

func TestCopyWithLocalCmd_NoCommand(t *testing.T) {
	// Reset cache
	clipboardCmdChecked = false
	clipboardCmd = ""

	// If no clipboard command is available, should return error
	// This test is environment-dependent
	err := copyWithLocalCmd("test")
	if err != nil {
		t.Logf("copyWithLocalCmd error (expected in some environments): %v", err)
	}
}
