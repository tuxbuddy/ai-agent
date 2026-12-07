package ui

import (
	"strings"
	"testing"
	"time"
)

func TestNewCommandBlock(t *testing.T) {
	block := NewCommandBlock(1, "$ ", "ls -la")
	
	if block.ID != 1 {
		t.Errorf("Expected ID 1, got %d", block.ID)
	}
	
	if block.Type != BlockTypeCommand {
		t.Errorf("Expected BlockTypeCommand, got %v", block.Type)
	}
	
	if block.Prompt != "$ " {
		t.Errorf("Expected prompt '$ ', got %q", block.Prompt)
	}
	
	if block.Input != "ls -la" {
		t.Errorf("Expected input 'ls -la', got %q", block.Input)
	}
	
	if block.Status != "running" {
		t.Errorf("Expected status 'running', got %q", block.Status)
	}
	
	if block.Output != "" {
		t.Errorf("Expected empty output, got %q", block.Output)
	}
}

func TestNewAgentBlock(t *testing.T) {
	block := NewAgentBlock(2, "What is Kubernetes?")
	
	if block.ID != 2 {
		t.Errorf("Expected ID 2, got %d", block.ID)
	}
	
	if block.Type != BlockTypeAgent {
		t.Errorf("Expected BlockTypeAgent, got %v", block.Type)
	}
	
	if block.Prompt != "# " {
		t.Errorf("Expected prompt '# ', got %q", block.Prompt)
	}
	
	if block.Input != "What is Kubernetes?" {
		t.Errorf("Expected input 'What is Kubernetes?', got %q", block.Input)
	}
	
	if block.Status != "processing" {
		t.Errorf("Expected status 'processing', got %q", block.Status)
	}
}

func TestBlockAppendOutput(t *testing.T) {
	block := NewCommandBlock(1, "$ ", "echo test")
	
	block.AppendOutput("test")
	if block.Output != "test" {
		t.Errorf("Expected output 'test', got %q", block.Output)
	}
	
	block.AppendOutput("\n")
	if block.Output != "test\n" {
		t.Errorf("Expected output 'test\\n', got %q", block.Output)
	}
	
	block.AppendOutput("more")
	if block.Output != "test\nmore" {
		t.Errorf("Expected output 'test\\nmore', got %q", block.Output)
	}
}

func TestBlockSetOutput(t *testing.T) {
	block := NewCommandBlock(1, "$ ", "echo test")
	
	block.AppendOutput("old")
	block.SetOutput("new")
	
	if block.Output != "new" {
		t.Errorf("Expected output 'new', got %q", block.Output)
	}
}

func TestBlockMarkCompleted(t *testing.T) {
	block := NewCommandBlock(1, "$ ", "echo test")
	
	block.MarkCompleted(0)
	
	if block.Status != "completed" {
		t.Errorf("Expected status 'completed', got %q", block.Status)
	}
	
	if block.ExitCode != 0 {
		t.Errorf("Expected exit code 0, got %d", block.ExitCode)
	}
}

func TestBlockMarkCompletedWithError(t *testing.T) {
	block := NewCommandBlock(1, "$ ", "false")
	
	block.MarkCompleted(1)
	
	if block.Status != "completed" {
		t.Errorf("Expected status 'completed', got %q", block.Status)
	}
	
	if block.ExitCode != 1 {
		t.Errorf("Expected exit code 1, got %d", block.ExitCode)
	}
}

func TestBlockMarkError(t *testing.T) {
	block := NewAgentBlock(1, "test")
	
	block.MarkError()
	
	if block.Status != "error" {
		t.Errorf("Expected status 'error', got %q", block.Status)
	}
}

func TestBlockRender(t *testing.T) {
	block := NewCommandBlock(1, "$ ", "ls -la")
	block.Timestamp = time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	// PTY echoes the command, and UI prepends "$ " to make it "$ ls -la"
	block.SetOutput("ls -la\ntotal 10\ndrwxr-xr-x")
	block.MarkCompleted(0)

	rendered := block.Render(80)

	// Check that rendered output contains key elements
	// Output should have "$ " prepended to make it "$ ls -la"
	if !strings.Contains(rendered, "$ ls -la") {
		t.Error("Rendered output should contain '$ ls -la' (prompt prepended to PTY echo)")
	}

	if !strings.Contains(rendered, "total 10") {
		t.Error("Rendered output should contain output")
	}

	// Render should not be empty
	if rendered == "" {
		t.Error("Rendered output should not be empty")
	}
}

func TestAgentBlockRender(t *testing.T) {
	block := NewAgentBlock(1, "What is Docker?")
	block.Timestamp = time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	block.SetOutput("Docker is a containerization platform...")
	block.MarkCompleted(0)
	
	rendered := block.Render(80)
	
	// Check that rendered output contains key elements
	if !strings.Contains(rendered, "What is Docker?") {
		t.Error("Rendered output should contain input question")
	}
	
	if !strings.Contains(rendered, "Docker is a containerization platform") {
		t.Error("Rendered output should contain output")
	}
	
	// Check for agent indicator
	if !strings.Contains(rendered, "#") {
		t.Error("Rendered output should contain agent indicator")
	}
}

func TestBlockRenderRunningStatus(t *testing.T) {
	block := NewCommandBlock(1, "$ ", "sleep 10")
	block.Timestamp = time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	
	rendered := block.Render(80)
	
	// Should contain running indicator
	if !strings.Contains(rendered, "Running") {
		t.Error("Rendered output should contain running status")
	}
}

func TestBlockRenderProcessingStatus(t *testing.T) {
	block := NewAgentBlock(1, "test question")
	block.Timestamp = time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	
	rendered := block.Render(80)
	
	// Agent blocks should NOT show "Processing" status (they have their own status display)
	if strings.Contains(rendered, "Processing") {
		t.Error("Agent block should not show Processing status")
	}
}

func TestStripANSI(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "CSI color sequence",
			input:    "\x1b[32mgreen\x1b[0m",
			expected: "green",
		},
		{
			name:     "OSC title sequence with BEL",
			input:    "\x1b]0;root@host\x07[root@host]#",
			expected: "[root@host]#",
		},
		{
			name:     "OSC title sequence with ST",
			input:    "\x1b]0;title\x1b\\text",
			expected: "text",
		},
		{
			name:     "Mixed CSI and OSC",
			input:    "\x1b]0;root@" + ip4(21, 6, 123, 240) + "\x07\x1b[32m[root@host workspace]\x1b[0m#",
			expected: "[root@host workspace]#",
		},
		{
			name:     "OSC 777 hook signal",
			input:    "\x1b]777;precmd;0\x07prompt",
			expected: "prompt",
		},
		{
			name:     "Plain text",
			input:    "hello world",
			expected: "hello world",
		},
		{
			name:     "Empty string",
			input:    "",
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := stripANSI(tt.input)
			if result != tt.expected {
				t.Errorf("stripANSI(%q) = %q, expected %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestProcessBackspaces(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "Simple backspace",
			input:    "ab\bc",
			expected: "ac",
		},
		{
			name:     "Zsh ZLE style echo (l backspace ls)",
			input:    "l\bls",
			expected: "ls",
		},
		{
			name:     "Multiple backspaces",
			input:    "abc\b\bde",
			expected: "ade",
		},
		{
			name:     "Backspace at start",
			input:    "\btest",
			expected: "test",
		},
		{
			name:     "Backspace hex form",
			input:    "ab\x08c",
			expected: "ac",
		},
		{
			name:     "No backspaces",
			input:    "hello world",
			expected: "hello world",
		},
		{
			name:     "Empty string",
			input:    "",
			expected: "",
		},
		{
			name:     "All backspaces",
			input:    "abc\b\b\b",
			expected: "",
		},
		{
			name:     "More backspaces than chars",
			input:    "ab\b\b\b\bc",
			expected: "c",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := processBackspaces(tt.input)
			if result != tt.expected {
				t.Errorf("processBackspaces(%q) = %q, expected %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestCleanCommandEcho(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "Zsh command echo with backspace and ANSI",
			input:    "l\bls\x1b[?2004l\r\r\n",
			expected: "ls\r\r\n", // \r\r\n is preserved (only control chars < 32 except \r\n\t are removed)
		},
		{
			name:     "Simple command",
			input:    "ls -la",
			expected: "ls -la",
		},
		{
			name:     "Command with color codes",
			input:    "\x1b[32mls\x1b[0m",
			expected: "ls",
		},
		{
			name:     "Command with OSC sequence",
			input:    "\x1b]777;preexec;ls\x07ls",
			expected: "ls",
		},
		{
			name:     "Complex zsh output",
			input:    "l\bls\x1b[?2004l\r\r\n\x1b]777;preexec;ls\x07",
			expected: "ls\r\r\n",
		},
		{
			name:     "Empty string",
			input:    "",
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := cleanCommandEcho(tt.input)
			if result != tt.expected {
				t.Errorf("cleanCommandEcho(%q) = %q, expected %q", tt.input, result, tt.expected)
			}
		})
	}
}
