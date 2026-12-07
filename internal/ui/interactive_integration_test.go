package ui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// TestInteractiveCommandFlow tests the full interactive command workflow
func TestInteractiveCommandFlow(t *testing.T) {
	// Create a model with a real PTY
	m, err := NewModel("/tmp/test-interactive.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()

	// Disable CommandTracker for this test to use old behavior
	m.useCommandTracker = false

	// Clear welcome block for this test to simplify assertions
	m.blocks = make([]*Block, 0)
	m.nextBlockID = 1

	// Initialize the model
	m.width = 100
	m.height = 30
	m.updateSizes()

	// NOTE: IsInteractive() method was removed - interactive mode is now detected
	// dynamically via ScanOutput() based on ANSI sequences in PTY output.

	// Test: Enter a regular command (should complete normally)
	m.input.SetValue("echo hello")
	cmd := m.handleEnterKey()
	if cmd != nil {
		cmd() // Execute the command
	}

	// Verify that a block was created
	if len(m.blocks) != 1 {
		t.Errorf("Expected 1 block, got %d", len(m.blocks))
	}

	if m.interactiveMode != InteractiveModeNone {
		t.Error("Expected interactive mode to be None for regular command")
	}

	// Test 3: Simulate entering an interactive REPL command
	// Note: REPL mode is now detected dynamically, not pre-detected
	m.input.SetValue("python3")
	cmd = m.handleEnterKey()
	if cmd != nil {
		cmd()
	}

	// Allow some time for the command to be sent to PTY
	time.Sleep(100 * time.Millisecond)

	// Verify block was created (REPL mode is detected dynamically, not immediately)
	if len(m.blocks) != 2 {
		t.Errorf("Expected 2 blocks, got %d", len(m.blocks))
	}

	lastBlock := m.blocks[len(m.blocks)-1]
	// Block status is "running" initially, will become "interactive" when REPL is detected
	if lastBlock.Status != "running" && lastBlock.Status != "interactive" {
		t.Errorf("Expected block status to be 'running' or 'interactive', got %s", lastBlock.Status)
	}

	// Manually enter REPL mode for subsequent tests
	// Note: In the new implementation, REPL mode uses direct terminal output
	// so we need to set up the state differently
	m.interactiveMode = InteractiveModeREPL
	lastBlock.Status = "interactive"
	m.currentBlock = nil // REPL mode clears currentBlock

	// Test 4: In Direct IO mode, input goes directly to PTY via handleREPLKeyMsg
	// The textarea is not used in REPL mode, so we test key handling instead
	// Simulate typing 'a' in REPL mode
	keyMsg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}}
	cmd = m.handleREPLKeyMsg(keyMsg)

	// Should return nil (no bubbletea command needed)
	if cmd != nil {
		t.Error("Expected handleREPLKeyMsg to return nil")
	}

	// Block count should remain the same
	if len(m.blocks) != 2 {
		t.Errorf("Expected still 2 blocks (no new block in REPL mode), got %d", len(m.blocks))
	}

	// Test 5: Ctrl+D sends EOF to PTY but doesn't immediately exit REPL mode
	// (REPL mode exits when shell prompt is detected in output)
	msg := tea.KeyMsg{Type: tea.KeyCtrlD}
	m.handleREPLKeyMsg(msg)

	// REPL mode is still active until shell prompt is detected
	// This is expected behavior - we just sent EOF, haven't processed output yet
	if m.interactiveMode != InteractiveModeREPL {
		t.Log("Note: REPL mode exited immediately after Ctrl+D (may depend on PTY response)")
	}

	// Test 6: Verify Ctrl+C in interactive mode doesn't quit
	m.interactiveMode = InteractiveModeREPL
	// Note: In REPL mode, currentBlock is nil (output goes directly to terminal)
	msg = tea.KeyMsg{Type: tea.KeyCtrlC}
	cmd = m.handleKeyMsg(msg)

	// Should not return quit command (returns nil instead)
	if cmd != nil {
		// If it's a quit command, that would be wrong
		t.Error("Expected Ctrl+C in interactive mode to send interrupt signal, not quit")
	}

	if m.interactiveMode != InteractiveModeREPL {
		t.Error("Ctrl+C should not exit interactive mode, it should send interrupt")
	}
}

// TestFullScreenModeFlow tests the full-screen TUI mode workflow
func TestFullScreenModeFlow(t *testing.T) {
	// Create a model with a real PTY
	m, err := NewModel("/tmp/test-fullscreen.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()

	// Clear welcome block
	m.blocks = make([]*Block, 0)
	m.nextBlockID = 1

	// Initialize the model
	m.width = 100
	m.height = 30
	m.updateSizes()

	m.input.SetValue("less /etc/passwd")
	cmd := m.handleEnterKey()
	if cmd != nil {
		cmd()
	}

	// Verify command block is created but NOT in full-screen mode yet
	// Full-screen mode will be entered when alternate screen sequence is detected
	if m.interactiveMode == InteractiveModeFullScreen {
		t.Error("Full-screen mode should not be entered immediately - it's now dynamic")
	}

	// Test 3: Simulate receiving alternate screen sequence to enter full-screen mode
	m.interactiveDetector.ResetScan()
	if m.interactiveDetector.ScanOutput([]byte("\x1b[?1049h")) {
		// Manually enter full-screen mode as the handler would
		if m.currentBlock != nil {
			m.enterFullScreenMode(m.currentBlock.Input, m.currentBlock)
		}
	}

	// Now verify full-screen mode is activated
	if m.interactiveMode != InteractiveModeFullScreen {
		t.Errorf("Expected interactive mode to be FullScreen after ANSI sequence, got %v", m.interactiveMode)
	}

	if m.fullScreenSession == nil {
		t.Error("Expected fullScreenSession to be created")
	} else {
		if !m.fullScreenSession.IsActive {
			t.Error("Expected session to be active")
		}
	}

	// Test 4: Test key forwarding in full-screen mode
	// Arrow keys should be forwarded to PTY
	msg := tea.KeyMsg{Type: tea.KeyDown}
	_ = m.handleKeyMsg(msg)

	// Test 5: ESC key should be forwarded to PTY (not exit full-screen mode)
	msg = tea.KeyMsg{Type: tea.KeyEscape}
	_ = m.handleKeyMsg(msg)

	// ESC should NOT exit full-screen mode - it should be forwarded to the program
	if m.interactiveMode != InteractiveModeFullScreen {
		t.Errorf("Expected to stay in full-screen mode after ESC, got %v", m.interactiveMode)
	}

	// Test 6: Full-screen mode exits when program sends alternate screen disable sequence
	// Simulate program exit by calling doExitFullScreenMode directly
	_ = m.doExitFullScreenMode()

	if m.interactiveMode != InteractiveModeNone {
		t.Errorf("Expected interactive mode to be None after exit, got %v", m.interactiveMode)
	}

	if m.fullScreenSession != nil {
		t.Error("Expected fullScreenSession to be nil after exit")
	}

	// Test 7: Verify input is cleared after exiting full-screen mode
	if m.input.Value() != "" {
		t.Errorf("Expected input to be cleared after exiting full-screen mode, got %q", m.input.Value())
	}
}

// TestFullScreenInputIsolation tests that input is not captured by textarea in full-screen mode
func TestFullScreenInputIsolation(t *testing.T) {
	m, err := NewModel("/tmp/test-input-isolation.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()

	m.width = 100
	m.height = 30
	m.updateSizes()

	// Enter full-screen mode manually
	testBlock := NewCommandBlock(1, "$ ", "top")
	m.interactiveMode = InteractiveModeFullScreen
	m.fullScreenSession = NewFullScreenSession("top", testBlock)

	// Simulate typing characters in full-screen mode
	// These should NOT go to the input textarea
	testKeys := []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune{'a'}},
		{Type: tea.KeyRunes, Runes: []rune{'b'}},
		{Type: tea.KeyRunes, Runes: []rune{'c'}},
	}

	for _, key := range testKeys {
		// Use Update to simulate full message flow
		_, _ = m.Update(key)
	}

	// Input should still be empty
	if m.input.Value() != "" {
		t.Errorf("Input should be empty in full-screen mode, got %q", m.input.Value())
	}

	// Exit full-screen mode
	_ = m.doExitFullScreenMode()

	// Input should still be empty after exit
	if m.input.Value() != "" {
		t.Errorf("Input should be empty after exiting full-screen mode, got %q", m.input.Value())
	}
}

// TestFullScreenCtrlCBehavior tests that Ctrl+C in full-screen mode forwards to PTY
func TestFullScreenCtrlCBehavior(t *testing.T) {
	m, err := NewModel("/tmp/test-ctrlc.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()

	m.width = 100
	m.height = 30
	m.updateSizes()

	// Enter full-screen mode
	testBlock := NewCommandBlock(1, "$ ", "top")
	m.interactiveMode = InteractiveModeFullScreen
	m.fullScreenSession = NewFullScreenSession("top", testBlock)

	// Send Ctrl+C
	msg := tea.KeyMsg{Type: tea.KeyCtrlC}
	cmd := m.handleKeyMsg(msg)

	// Should return nil (not quit)
	if cmd != nil {
		t.Error("Ctrl+C in full-screen mode should not return a command")
	}

	// Should still be in full-screen mode (Ctrl+C is forwarded, not handled)
	if m.interactiveMode != InteractiveModeFullScreen {
		t.Error("Ctrl+C should not exit full-screen mode directly")
	}
}

// TestShellPromptDetection tests detection of shell prompt to exit full-screen mode
func TestShellPromptDetection(t *testing.T) {
	m, err := NewModel("/tmp/test-prompt.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()

	tests := []struct {
		name     string
		output   string
		expected bool
	}{
		{"bash prompt $", "user@host:~$ ", true},
		{"bash prompt #", "root@host:~# ", true},
		{"zsh prompt", "[user@host ~]$ ", true},
		{"workspace prompt", "[root@workspace]# ", true},
		{"normal output", "Hello, World!", false},
		{"partial prompt", "user@host:", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := m.detectShellPrompt(tt.output)
			if result != tt.expected {
				t.Errorf("detectShellPrompt(%q) = %v, want %v", tt.output, result, tt.expected)
			}
		})
	}
}

// TestFullScreenKeyForwarding tests that keys are properly forwarded in full-screen mode
func TestFullScreenKeyForwarding(t *testing.T) {
	m, err := NewModel("/tmp/test-keyforward.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()

	m.width = 100
	m.height = 30
	m.updateSizes()

	// Manually enter full-screen mode
	testBlock := NewCommandBlock(1, "$ ", "test")
	m.interactiveMode = InteractiveModeFullScreen
	m.fullScreenSession = NewFullScreenSession("test", testBlock)

	// Test various keys - all should be forwarded (none should exit)
	tests := []struct {
		key    tea.KeyType
		keyStr string
	}{
		{tea.KeyUp, "up"},
		{tea.KeyDown, "down"},
		{tea.KeyLeft, "left"},
		{tea.KeyRight, "right"},
		{tea.KeyEnter, "enter"},
		{tea.KeyTab, "tab"},
		{tea.KeyCtrlC, "ctrl+c"},
		{tea.KeyCtrlD, "ctrl+d"},
		{tea.KeyEscape, "esc"}, // ESC should also be forwarded
	}

	for _, tt := range tests {
		t.Run(tt.keyStr, func(t *testing.T) {
			// Reset mode for each test
			testBlock := NewCommandBlock(1, "$ ", "test")
			m.interactiveMode = InteractiveModeFullScreen
			m.fullScreenSession = NewFullScreenSession("test", testBlock)

			msg := tea.KeyMsg{Type: tt.key}
			m.handleKeyMsg(msg)

			// All keys should be forwarded, not exit full-screen mode
			if m.interactiveMode != InteractiveModeFullScreen {
				t.Errorf("Expected %s to not exit full-screen mode", tt.keyStr)
			}
		})
	}
}

// NOTE: TestInteractiveCommandDetection was removed because IsInteractive() method
// no longer exists. Interactive mode is now detected dynamically via ScanOutput()
// based on ANSI sequences in PTY output.

// TestANSISequenceDetection tests detection of alternate screen sequences
func TestANSISequenceDetection(t *testing.T) {
	tests := []struct {
		name     string
		output   string
		expected bool
	}{
		{
			name:     "xterm alternate screen",
			output:   "\x1b[?1049h",
			expected: true,
		},
		{
			name:     "older alternate screen",
			output:   "\x1b[?47h",
			expected: true,
		},
		{
			name:     "variant alternate screen",
			output:   "\x1b[?1047h",
			expected: true,
		},
		{
			name:     "vim startup sequence",
			output:   "\x1b[?1049h\x1b[22;0;0t\x1b[>4;2m\x1b[?1h\x1b=\x1b[?2004h",
			expected: true,
		},
		{
			name:     "top startup",
			output:   "\x1b[?1049h\x1b[H\x1b[2J",
			expected: true,
		},
		{
			name:     "normal ls output",
			output:   "file1.txt\nfile2.txt\nfile3.txt\n",
			expected: false,
		},
		{
			name:     "colored output",
			output:   "\x1b[32mgreen\x1b[0m \x1b[31mred\x1b[0m",
			expected: false,
		},
		{
			name:     "clear screen only",
			output:   "\x1b[2J\x1b[H",
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			detector := NewInteractiveCommandDetector()
			detector.ResetScan()
			result := detector.ScanOutput([]byte(tt.output))
			if result != tt.expected {
				t.Errorf("ScanOutput(%q) = %v, want %v", tt.name, result, tt.expected)
			}
		})
	}
}

// TestREPLModeTerminalEmulator tests that REPL mode uses terminal emulator for rendering
func TestREPLModeTerminalEmulator(t *testing.T) {
	m, err := NewModel("/tmp/test-repl-emulator.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()

	m.width = 100
	m.height = 30
	m.updateSizes()

	// Create a test block and enter REPL mode
	testBlock := NewCommandBlock(1, "$ ", "python3")
	m.blocks = append(m.blocks, testBlock)
	m.currentBlock = testBlock

	// Simulate entering REPL mode via enterREPLMode
	cmd := m.enterREPLMode("python3", testBlock)

	// Verify state after entering REPL mode
	if m.interactiveMode != InteractiveModeREPL {
		t.Errorf("Expected InteractiveModeREPL, got %v", m.interactiveMode)
	}

	// Block status should be "interactive"
	if testBlock.Status != "interactive" {
		t.Errorf("Expected block status to be 'interactive', got %s", testBlock.Status)
	}

	// Should return a command (ListenPTY)
	if cmd == nil {
		t.Error("Expected enterREPLMode to return a command")
	}

	// Test View() returns REPL view (not empty) in REPL mode
	view := m.View()
	if view == "" {
		t.Error("Expected View() to return non-empty REPL view")
	}

	// Verify terminal emulator is properly sized
	if m.pty != nil && m.pty.Emulator != nil {
		cols, rows := m.pty.Emulator.Size()
		if cols <= 0 || rows <= 0 {
			t.Errorf("Expected terminal emulator to have valid size, got %dx%d", cols, rows)
		}
	}

	// Test exiting REPL mode
	cmd = m.doExitREPLMode()

	if m.interactiveMode != InteractiveModeNone {
		t.Errorf("Expected InteractiveModeNone after exit, got %v", m.interactiveMode)
	}

	// Should return a command (ListenPTY)
	if cmd == nil {
		t.Error("Expected doExitREPLMode to return a command")
	}
}
