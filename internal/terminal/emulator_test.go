package terminal

import (
	"strings"
	"testing"
)

func TestTerminalEmulator_Basic(t *testing.T) {
	e := NewTerminalEmulator(80, 24)
	if e == nil {
		t.Fatal("NewTerminalEmulator returned nil")
	}

	// Write some content
	err := e.Write([]byte("Hello, World!"))
	if err != nil {
		t.Fatalf("Write failed: %v", err)
	}

	content := e.GetVisibleContent()
	if !strings.Contains(content, "Hello, World!") {
		t.Errorf("Expected content to contain 'Hello, World!', got: %q", content)
	}
}

func TestTerminalEmulator_Clear(t *testing.T) {
	e := NewTerminalEmulator(80, 24)

	// Write content
	e.Write([]byte("Test content"))

	// Clear
	e.Clear()

	// After clear, the content should be empty or just spaces
	content := e.GetVisibleContent()
	trimmed := strings.TrimSpace(content)
	if trimmed != "" {
		t.Errorf("Expected empty content after Clear, got: %q", trimmed)
	}
}

func TestTerminalEmulator_Reset(t *testing.T) {
	e := NewTerminalEmulator(80, 24)

	// Write content
	e.Write([]byte("Line 1\r\nLine 2\r\nLine 3"))

	// Verify content exists
	content := e.GetVisibleContent()
	if !strings.Contains(content, "Line 1") {
		t.Errorf("Expected content before reset, got: %q", content)
	}

	// Reset
	e.Reset()

	// After reset, the content should be completely empty
	content = e.GetVisibleContent()
	trimmed := strings.TrimSpace(content)
	if trimmed != "" {
		t.Errorf("Expected empty content after Reset, got: %q", trimmed)
	}

	// Scrollback should also be cleared
	contentWithScrollback := e.GetContentWithScrollback()
	trimmedScrollback := strings.TrimSpace(contentWithScrollback)
	if trimmedScrollback != "" {
		t.Errorf("Expected empty scrollback after Reset, got: %q", trimmedScrollback)
	}
}

func TestTerminalEmulator_Resize(t *testing.T) {
	e := NewTerminalEmulator(80, 24)

	// Resize
	e.Resize(120, 40)

	// Write content and verify it works after resize
	err := e.Write([]byte("After resize"))
	if err != nil {
		t.Fatalf("Write after resize failed: %v", err)
	}

	content := e.GetVisibleContent()
	if !strings.Contains(content, "After resize") {
		t.Errorf("Expected content after resize, got: %q", content)
	}
}

func TestTerminalEmulator_GetCursorPosition(t *testing.T) {
	e := NewTerminalEmulator(80, 24)

	// Initial cursor position should be at origin
	x, y := e.GetCursorPosition()
	if x != 0 || y != 0 {
		t.Errorf("Expected cursor at (0,0), got (%d,%d)", x, y)
	}

	// Write some content and check cursor moved
	e.Write([]byte("Hello"))
	x, _ = e.GetCursorPosition()
	if x != 5 {
		t.Errorf("Expected cursor x=5 after writing 'Hello', got x=%d", x)
	}
}

func TestTerminalEmulator_ResetPreservesSize(t *testing.T) {
	e := NewTerminalEmulator(100, 30)

	// Write content
	e.Write([]byte("Test"))

	// Reset
	e.Reset()

	// Write new content - should work with same dimensions
	err := e.Write([]byte("New content"))
	if err != nil {
		t.Fatalf("Write after reset failed: %v", err)
	}

	content := e.GetVisibleContent()
	if !strings.Contains(content, "New content") {
		t.Errorf("Expected 'New content' after reset, got: %q", content)
	}
}

func TestTerminalEmulator_RenderWithCursor(t *testing.T) {
	e := NewTerminalEmulator(40, 10)

	// Write a prompt
	e.Write([]byte(">>> "))

	// Render with cursor
	content := e.RenderWithCursor()

	// Should contain the prompt
	if !strings.Contains(content, ">>>") {
		t.Errorf("Expected content to contain '>>>', got: %q", content)
	}

	// Should contain inverse video escape sequence for cursor
	// \x1b[7m = inverse video on, \x1b[27m = inverse video off
	if !strings.Contains(content, "\x1b[7m") {
		t.Errorf("Expected content to contain cursor (inverse video), got: %q", content)
	}

	// Cursor position should be at end of prompt
	x, y := e.GetCursorPosition()
	if x != 4 || y != 0 {
		t.Errorf("Expected cursor at (4,0) after '>>> ', got (%d,%d)", x, y)
	}
}

func TestTerminalEmulator_RenderWithCursor_MultiLine(t *testing.T) {
	e := NewTerminalEmulator(40, 10)

	// Write multiple lines
	e.Write([]byte("Line 1\r\nLine 2\r\n>>> "))

	content := e.RenderWithCursor()

	// Should contain all lines
	if !strings.Contains(content, "Line 1") {
		t.Errorf("Expected content to contain 'Line 1', got: %q", content)
	}
	if !strings.Contains(content, "Line 2") {
		t.Errorf("Expected content to contain 'Line 2', got: %q", content)
	}
	if !strings.Contains(content, ">>>") {
		t.Errorf("Expected content to contain '>>>', got: %q", content)
	}

	// Cursor should be on line 2 (0-indexed)
	_, y := e.GetCursorPosition()
	if y != 2 {
		t.Errorf("Expected cursor y=2, got y=%d", y)
	}
}

func TestTerminalEmulator_Size(t *testing.T) {
	e := NewTerminalEmulator(80, 24)

	cols, rows := e.Size()
	if cols != 80 || rows != 24 {
		t.Errorf("Expected size 80x24, got %dx%d", cols, rows)
	}

	// Resize and check again
	e.Resize(120, 40)
	cols, rows = e.Size()
	if cols != 120 || rows != 40 {
		t.Errorf("Expected size 120x40 after resize, got %dx%d", cols, rows)
	}
}
