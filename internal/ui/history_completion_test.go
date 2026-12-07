package ui

import (
	"io"
	"os"
	"os/exec"
	"runtime"
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/terminal"
	"github.com/tuxbuddy/tuxai-agent/pkg/logger"
)

func TestAddToHistory(t *testing.T) {
	// Create a test logger that discards output
	testLogger := logger.NewWithWriter(io.Discard, logger.LevelDebug, "test")

	m := &Model{
		commandHistory: make([]string, 0),
		historyIndex:   -1,
		maxHistorySize: 10,
		logger:         testLogger,
	}

	// Test adding commands
	m.addToHistory("ls -la")
	if len(m.commandHistory) != 1 {
		t.Errorf("Expected 1 command in history, got %d", len(m.commandHistory))
	}
	if m.commandHistory[0] != "ls -la" {
		t.Errorf("Expected 'ls -la', got %q", m.commandHistory[0])
	}

	// Test avoiding duplicates
	m.addToHistory("ls -la")
	if len(m.commandHistory) != 1 {
		t.Errorf("Expected 1 command after duplicate, got %d", len(m.commandHistory))
	}

	// Test adding different command
	m.addToHistory("pwd")
	if len(m.commandHistory) != 2 {
		t.Errorf("Expected 2 commands, got %d", len(m.commandHistory))
	}

	// Test max history size
	for i := 0; i < 15; i++ {
		m.addToHistory("cmd" + string(rune('a'+i)))
	}
	if len(m.commandHistory) > m.maxHistorySize {
		t.Errorf("History exceeded max size: %d > %d", len(m.commandHistory), m.maxHistorySize)
	}
}

func TestResetHistoryNavigation(t *testing.T) {
	m := &Model{
		commandHistory:   []string{"cmd1", "cmd2", "cmd3"},
		historyIndex:     1,
		historyTempInput: "temp",
	}

	m.resetHistoryNavigation()

	if m.historyIndex != -1 {
		t.Errorf("Expected historyIndex -1, got %d", m.historyIndex)
	}
	if m.historyTempInput != "" {
		t.Errorf("Expected empty historyTempInput, got %q", m.historyTempInput)
	}
}

func TestFindCommonPrefix(t *testing.T) {
	tests := []struct {
		name        string
		completions []string
		expected    string
	}{
		{
			name:        "empty",
			completions: []string{},
			expected:    "",
		},
		{
			name:        "single",
			completions: []string{"hello"},
			expected:    "hello",
		},
		{
			name:        "common prefix",
			completions: []string{"hello", "help", "helicopter"},
			expected:    "hel",
		},
		{
			name:        "no common prefix",
			completions: []string{"abc", "xyz"},
			expected:    "",
		},
		{
			name:        "same strings",
			completions: []string{"test", "test", "test"},
			expected:    "test",
		},
		{
			name:        "file paths",
			completions: []string{"/tmp/file1", "/tmp/file2", "/tmp/file3"},
			expected:    "/tmp/file",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := findCommonPrefix(tt.completions)
			if result != tt.expected {
				t.Errorf("findCommonPrefix(%v) = %q, expected %q", tt.completions, result, tt.expected)
			}
		})
	}
}

func TestGetLastWord(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"", ""},
		{"ls", "ls"},
		{"ls -la", "-la"},
		{"ls -la ", "-la"},
		{"cd /tmp/", "/tmp/"},
		{"echo hello world", "world"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			result := getLastWord(tt.input)
			if result != tt.expected {
				t.Errorf("getLastWord(%q) = %q, expected %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestGetCompletions(t *testing.T) {
	testLogger := logger.NewWithWriter(io.Discard, logger.LevelDebug, "test")
	m := &Model{
		logger: testLogger,
	}

	// Test command completion (first word)
	completions := m.getCompletions("ls")
	// Note: actual results depend on system, just verify no panic
	_ = completions

	// Test file completion
	completions = m.getCompletions("ls /tmp/")
	_ = completions

	// Test empty input
	completions = m.getCompletions("")
	if completions != nil {
		t.Errorf("Expected nil for empty input, got %v", completions)
	}
}

// TestRelativePathCompletion tests that relative path completion works
// when PTY shell is in a different directory than the program's cwd
func TestRelativePathCompletion(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("依赖 /proc/<pid>/cwd 的 PTY 目录探测，darwin 无 /proc；Linux CI 全量运行")
	}
	// Create a temporary directory structure
	tmpDir, err := os.MkdirTemp("", "completion-test-")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	// Create subdirectories and files
	subDir := tmpDir + "/subdir"
	if err := os.Mkdir(subDir, 0755); err != nil {
		t.Fatalf("Failed to create subdir: %v", err)
	}
	testFile := subDir + "/testfile.txt"
	if err := os.WriteFile(testFile, []byte("test"), 0644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	testLogger := logger.NewWithWriter(io.Discard, logger.LevelDebug, "test")

	// Test 1: Without PTY (should use program's cwd)
	m1 := &Model{
		logger: testLogger,
		pty:    nil,
	}
	// This tests the fallback behavior when no PTY is available
	completions := m1.getFileCompletions("sub")
	// Should not find "subdir" because we're not in tmpDir
	t.Logf("Without PTY, completions for 'sub': %v", completions)

	// Test 2: With a mock PTY process in tmpDir
	// Start a simple process in tmpDir to simulate PTY shell
	cmd := exec.Command("sleep", "10")
	cmd.Dir = tmpDir
	if err := cmd.Start(); err != nil {
		t.Fatalf("Failed to start mock process: %v", err)
	}
	defer cmd.Process.Kill()

	m2 := &Model{
		logger: testLogger,
		pty: &terminal.PTY{
			Cmd: cmd,
		},
	}

	// Now relative path completion should work from tmpDir
	completions = m2.getFileCompletions("sub")
	t.Logf("With PTY in %s, completions for 'sub': %v", tmpDir, completions)

	// Should find "subdir"
	found := false
	for _, c := range completions {
		if c == "subdir" || c == "subdir/" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("Expected to find 'subdir' in completions, got: %v", completions)
	}

	// Test completion inside subdir
	completions = m2.getFileCompletions("subdir/test")
	t.Logf("Completions for 'subdir/test': %v", completions)

	found = false
	for _, c := range completions {
		if c == "subdir/testfile.txt" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("Expected to find 'subdir/testfile.txt' in completions, got: %v", completions)
	}
}
