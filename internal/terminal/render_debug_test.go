package terminal

import (
	"fmt"
	"testing"
)

func TestDebugRenderFull(t *testing.T) {
	emu := NewTerminalEmulator(80, 24)

	// Simulate what bash PTY would send: command echo + colored output
	// This mimics: user types "echo -e '\033[31mRED\033[0m'"
	input := "$ echo -e '\\033[31mRED\\033[0m \\033[32mGREEN\\033[0m'\r\n"
	input += "\x1b[31mRED\x1b[0m \x1b[32mGREEN\x1b[0m\r\n"
	input += "$ "

	emu.Write([]byte(input))

	content := emu.RenderWithCursor()
	fmt.Printf("RenderWithCursor raw: %q\n", content)

	visible := emu.GetVisibleContent()
	fmt.Printf("GetVisibleContent raw: %q\n", visible)

	// Check if colors are preserved
	if content == "" {
		t.Error("RenderWithCursor returned empty string")
	}
	if !containsANSI(content) {
		t.Error("RenderWithCursor lost ANSI color codes!")
		t.Logf("Content: %q", content)
	}
	if !containsANSI(visible) {
		t.Error("GetVisibleContent lost ANSI color codes!")
		t.Logf("Content: %q", visible)
	}

	// Also test with bold+color combo
	emu2 := NewTerminalEmulator(80, 24)
	emu2.Write([]byte("\x1b[1;33mBOLD YELLOW\x1b[0m normal\r\n"))
	content2 := emu2.RenderWithCursor()
	fmt.Printf("Bold+Color raw: %q\n", content2)
	if !containsANSI(content2) {
		t.Error("Bold+Color lost ANSI codes!")
	}

	// Test 256 colors
	emu3 := NewTerminalEmulator(80, 24)
	emu3.Write([]byte("\x1b[38;5;196mRed256\x1b[0m\r\n"))
	content3 := emu3.RenderWithCursor()
	fmt.Printf("256color raw: %q\n", content3)
	if !containsANSI(content3) {
		t.Error("256 color lost ANSI codes!")
	}
}

func containsANSI(s string) bool {
	for i := 0; i < len(s)-1; i++ {
		if s[i] == '\x1b' && s[i+1] == '[' {
			// Check if it's an SGR sequence (not just cursor stuff)
			for j := i + 2; j < len(s); j++ {
				if s[j] == 'm' {
					return true
				}
				if (s[j] < '0' || s[j] > '9') && s[j] != ';' {
					break
				}
			}
		}
	}
	return false
}
