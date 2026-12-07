package ui

import (
	"strings"
	"testing"
	"time"
)

// TestCommandTracker_Integration tests the integrated command tracking functionality
func TestCommandTracker_Integration(t *testing.T) {
	// Create a model with CommandTracker enabled
	m, err := NewModel("/tmp/test-tracker-integration.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()
	
	// Verify CommandTracker is enabled
	if !m.useCommandTracker {
		t.Error("Expected CommandTracker to be enabled by default")
	}
	
	if m.commandTracker == nil {
		t.Fatal("CommandTracker should be initialized")
	}
	
	// Clear welcome block
	m.blocks = make([]*Block, 0)
	m.nextBlockID = 1
	
	// Initialize the model
	m.width = 100
	m.height = 30
	m.updateSizes()
}

// TestCommandTracker_HookInjection tests shell hook injection
func TestCommandTracker_HookInjection(t *testing.T) {
	m, err := NewModel("/tmp/test-hook-injection.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()
	
	// Check if hooks were injected (should happen in NewModel)
	// We can't directly test if hooks were written to PTY,
	// but we can verify the method exists and doesn't crash
	if m.pty == nil {
		t.Fatal("PTY should be initialized")
	}
	
	// The hooks should have been injected during NewModel
	// Log should contain injection message
	// m.logger.Println("Hook injection test completed")
}

// TestCommandTracker_SimulatePreexec tests preexec signal handling
func TestCommandTracker_SimulatePreexec(t *testing.T) {
	m, err := NewModel("/tmp/test-preexec.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()
	
	// Clear welcome block and reset hooks initialization state for testing
	m.blocks = make([]*Block, 0)
	m.nextBlockID = 1
	m.hooksInitializing = false // Reset for testing
	m.hooksNotInjected = false  // Allow handlePtyOutput to process signals
	m.hooksNotInjected = false  // Allow handlePtyOutput to process signals
	
	// Create a command block
	block := NewCommandBlock(m.nextBlockID, "$ ", "ls")
	m.nextBlockID++
	m.blocks = append(m.blocks, block)
	m.currentBlock = block
	
	// Simulate preexec signal in PTY output
	preexecSignal := "\x1b]777;preexec;ls\x07"
	m.handlePtyOutput(preexecSignal)
	
	// Verify tracker detected command start
	if !m.commandTracker.IsRunning() {
		t.Error("Expected command to be running after preexec signal")
	}
	
	if m.commandTracker.GetCurrentCommand() != "ls" {
		t.Errorf("Expected command 'ls', got %q", m.commandTracker.GetCurrentCommand())
	}
}

// TestCommandTracker_SimulatePrecmd tests precmd signal handling
func TestCommandTracker_SimulatePrecmd(t *testing.T) {
	m, err := NewModel("/tmp/test-precmd.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()
	
	// Clear welcome block and reset hooks initialization state for testing
	m.blocks = make([]*Block, 0)
	m.nextBlockID = 1
	m.hooksInitializing = false // Reset for testing
	m.hooksNotInjected = false  // Allow handlePtyOutput to process signals
	m.hooksNotInjected = false  // Allow handlePtyOutput to process signals
	
	// Create a command block
	block := NewCommandBlock(m.nextBlockID, "$ ", "echo hello")
	m.nextBlockID++
	m.blocks = append(m.blocks, block)
	m.currentBlock = block
	
	// Simulate command execution
	preexecSignal := "\x1b]777;preexec;echo hello\x07"
	m.handlePtyOutput(preexecSignal)
	
	// Add some output
	m.handlePtyOutput("hello\n")
	
	// Simulate command completion
	precmdSignal := "\x1b]777;precmd;0\x07"
	m.handlePtyOutput(precmdSignal)
	
	// Verify command completed
	if m.commandTracker.IsRunning() {
		t.Error("Expected command to be completed after precmd signal")
	}
	
	if m.commandTracker.GetLastExitCode() != 0 {
		t.Errorf("Expected exit code 0, got %d", m.commandTracker.GetLastExitCode())
	}
	
	// Verify block was marked as completed
	if block.Status != "completed" {
		t.Errorf("Expected block status 'completed', got %q", block.Status)
	}
	
	// Verify current block was cleared
	if m.currentBlock != nil {
		t.Error("Expected currentBlock to be nil after completion")
	}
}

// TestCommandTracker_StripHookSignals_Display tests that hook signals are stripped from display
// NOTE: With the simplified approach, command echo is NOT filtered - it's normal PTY behavior.
// We only strip hook signals and content after precmd (shell prompt).
func TestCommandTracker_StripHookSignals_Display(t *testing.T) {
	m, err := NewModel("/tmp/test-strip-signals.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()
	
	// Clear welcome block and reset hooks initialization state for testing
	m.blocks = make([]*Block, 0)
	m.nextBlockID = 1
	m.hooksInitializing = false // Reset for testing
	m.hooksNotInjected = false  // Allow handlePtyOutput to process signals
	
	// Create a command block
	block := NewCommandBlock(m.nextBlockID, "$ ", "echo test")
	m.nextBlockID++
	m.blocks = append(m.blocks, block)
	m.currentBlock = block
	m.emulatorMode = true // Enable emulator mode
	
	// Reset terminal emulator
	if m.pty != nil && m.pty.Emulator != nil {
		m.pty.Emulator.Reset()
	}
	
	// Simulate output with preexec hook signal
	// "before" is command echo - in simplified approach, it's kept (normal PTY behavior)
	// "middle_after" is actual command output
	output := "before\x1b]777;preexec;echo test\x07middle_after"
	m.handlePtyOutput(output)
	
	// Verify hook signals were stripped from emulator output
	var emulatorOutput string
	if m.pty != nil && m.pty.Emulator != nil {
		emulatorOutput = m.pty.Emulator.GetVisibleContent()
	}
	
	if strings.Contains(emulatorOutput, "\x1b]777;preexec") {
		t.Error("Emulator output should not contain preexec signal")
	}
	
	// With simplified approach, command echo "before" IS kept (it's normal terminal behavior)
	if !strings.Contains(emulatorOutput, "before") {
		t.Errorf("Simplified approach: command echo should be kept, got %q", emulatorOutput)
	}
	
	// Verify content after preexec (actual output) is preserved
	if !strings.Contains(emulatorOutput, "middle_after") {
		t.Errorf("Expected emulator output to contain content after preexec, got %q", emulatorOutput)
	}
}

// TestCommandTracker_PartialPtyOutput tests handling of PTY output that arrives in fragments
// NOTE: With simplified approach, we don't buffer partial output - we just strip signals.
// Command echo is preserved as normal PTY behavior.
func TestCommandTracker_PartialPtyOutput(t *testing.T) {
	m, err := NewModel("/tmp/test-partial-pty.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()
	
	// Clear welcome block and reset hooks initialization state for testing
	m.blocks = make([]*Block, 0)
	m.nextBlockID = 1
	m.hooksInitializing = false
	m.hooksNotInjected = false
	
	// Create a command block
	block := NewCommandBlock(m.nextBlockID, "$ ", "ls")
	m.nextBlockID++
	m.blocks = append(m.blocks, block)
	m.currentBlock = block
	m.emulatorMode = true
	
	// Reset terminal emulator
	if m.pty != nil && m.pty.Emulator != nil {
		m.pty.Emulator.Reset()
	}
	
	// Simulate fragmented PTY output:
	// First read: partial command echo "l"
	// With simplified approach, this is displayed immediately (no buffering)
	m.handlePtyOutput("l")
	
	var emulatorOutput string
	if m.pty != nil && m.pty.Emulator != nil {
		emulatorOutput = m.pty.Emulator.GetVisibleContent()
	}
	// Simplified approach: partial output is shown immediately
	if !strings.Contains(emulatorOutput, "l") {
		t.Errorf("Simplified approach: partial output should be displayed immediately. Got: %q", emulatorOutput)
	}
	
	// Second read: rest of echo + preexec + actual output
	m.handlePtyOutput("s\r\n\x1b]777;preexec;ls\x07file1.txt\nfile2.txt\n")
	
	// Now verify the output
	if m.pty != nil && m.pty.Emulator != nil {
		emulatorOutput = m.pty.Emulator.GetVisibleContent()
	}
	
	// With simplified approach, command echo "ls" IS kept (normal terminal behavior)
	// We just strip the hook signals
	if !strings.Contains(emulatorOutput, "file1.txt") || !strings.Contains(emulatorOutput, "file2.txt") {
		t.Errorf("Expected actual command output, got: %q", emulatorOutput)
	}
	
	// Hook signal should be stripped
	if strings.Contains(emulatorOutput, "\x1b]777;preexec") {
		t.Error("Hook signals should be stripped")
	}
}

// TestCommandTracker_InternalHookPreexecIgnored tests that internal hook signals are stripped.
// With simplified approach, we just strip all control signals.
func TestCommandTracker_InternalHookPreexecIgnored(t *testing.T) {
	m, err := NewModel("/tmp/test-internal-hook.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()
	
	// Clear welcome block and reset hooks initialization state for testing
	m.blocks = make([]*Block, 0)
	m.nextBlockID = 1
	m.hooksInitializing = false
	m.hooksNotInjected = false
	
	// Create a command block
	block := NewCommandBlock(m.nextBlockID, "$ ", "ls")
	m.nextBlockID++
	m.blocks = append(m.blocks, block)
	m.currentBlock = block
	m.emulatorMode = true
	
	// Reset terminal emulator
	if m.pty != nil && m.pty.Emulator != nil {
		m.pty.Emulator.Reset()
	}
	
	// Mark command as running (preexec was received in previous read)
	m.commandTracker.ScanOutput("\x1b]777;preexec;ls --color=auto\x07")
	
	// Simulate the PTY output:
	// Actual output + internal hook preexec + precmd
	output := "\x1b[0m\x1b[38;5;33mbin\x1b[0m  build  cmd\r\n\x1b]777;preexec;__smart_shell_precmd\x07\x1b]777;precmd;0\x07"
	m.handlePtyOutput(output)
	
	// After precmd, command completes and output is transferred to block
	blockOutput := block.Output
	
	// Actual output should appear
	if !strings.Contains(blockOutput, "bin") || !strings.Contains(blockOutput, "build") || !strings.Contains(blockOutput, "cmd") {
		t.Errorf("Actual command output should be preserved, got: %q", blockOutput)
	}
	
	// Internal hook signal should be stripped
	if strings.Contains(blockOutput, "__smart_shell_precmd") {
		t.Errorf("Internal hook signal should be stripped from output, got: %q", blockOutput)
	}
}

// TestCommandTracker_PreexecAfterPrecmdIgnored tests that content after precmd is stripped.
// With simplified approach, everything after precmd (shell prompt area) is removed.
func TestCommandTracker_PreexecAfterPrecmdIgnored(t *testing.T) {
	m, err := NewModel("/tmp/test-preexec-after-precmd.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()
	
	// Clear welcome block and reset hooks initialization state for testing
	m.blocks = make([]*Block, 0)
	m.nextBlockID = 1
	m.hooksInitializing = false
	m.hooksNotInjected = false
	
	// Create a command block
	block := NewCommandBlock(m.nextBlockID, "$ ", "ls")
	m.nextBlockID++
	m.blocks = append(m.blocks, block)
	m.currentBlock = block
	m.emulatorMode = true
	
	// Reset terminal emulator
	if m.pty != nil && m.pty.Emulator != nil {
		m.pty.Emulator.Reset()
	}
	
	// Mark command as running (preexec was received in previous read)
	m.commandTracker.ScanOutput("\x1b]777;preexec;ls --color=auto\x07")
	
	// Simulate PTY output with PROMPT_COMMAND's printf after precmd:
	output := "\x1b[0m\x1b[38;5;33mbin\x1b[0m  build  cmd\r\n" +
		"\x1b]777;preexec;__smart_shell_precmd\x07" +
		"\x1b]777;precmd;0\x07" +
		"\x1b]777;preexec;printf \"\\033]0;%s@%s\\007\" \"${USER}\" \"${ETH1IP}\"\x07" +
		"\x1b]0;user@host\x07"
	m.handlePtyOutput(output)
	
	// Check the block's output
	blockOutput := block.Output
	
	// Actual output should appear
	if !strings.Contains(blockOutput, "bin") || !strings.Contains(blockOutput, "build") || !strings.Contains(blockOutput, "cmd") {
		t.Errorf("Actual command output should be preserved, got: %q", blockOutput)
	}
	
	// Content after precmd (printf output) should NOT appear
	if strings.Contains(blockOutput, "user@host") {
		t.Errorf("Content after precmd should be stripped, got: %q", blockOutput)
	}
}

// TestCommandTracker_CommandContainsSmartShellString tests that commands containing
// "__smart_shell_" as an argument are NOT incorrectly filtered.
// This is an edge case where user's command happens to contain our hook function name.
func TestCommandTracker_CommandContainsSmartShellString(t *testing.T) {
	tracker := NewCommandTracker()
	
	// Simulate: echo "__smart_shell_test"
	// The preexec signal contains "__smart_shell_" but as an argument, not as the command itself
	input := "echo \"__smart_shell_test\"\r\n" +
		"\x1b]777;preexec;echo \"__smart_shell_test\"\x07" +
		"__smart_shell_test\n" +
		"\x1b]777;preexec;__smart_shell_precmd\x07" +
		"\x1b]777;precmd;0\x07"
	
	output, hasPreexec, hasPrecmd := tracker.ExtractCommandOutput(input, false)
	
	// Should find the real preexec (echo command), not skip it
	if !hasPreexec {
		t.Error("Should detect preexec for echo command")
	}
	if !hasPrecmd {
		t.Error("Should detect precmd")
	}
	// Output should be the echo result, not the command echo
	if !strings.Contains(output, "__smart_shell_test") {
		t.Errorf("Expected output to contain '__smart_shell_test', got: %q", output)
	}
	// Should not contain the command echo line
	if strings.Contains(output, "echo \"") {
		t.Errorf("Should not contain command echo, got: %q", output)
	}
}

// TestCommandTracker_isInternalHookSignal tests the internal hook detection function
func TestCommandTracker_isInternalHookSignal(t *testing.T) {
	tests := []struct {
		name     string
		signal   string
		expected bool
	}{
		{
			name:     "our precmd hook",
			signal:   "\x1b]777;preexec;__smart_shell_precmd\x07",
			expected: true,
		},
		{
			name:     "our preexec hook",
			signal:   "\x1b]777;preexec;__smart_shell_preexec\x07",
			expected: true,
		},
		{
			name:     "normal command",
			signal:   "\x1b]777;preexec;ls --color=auto\x07",
			expected: false,
		},
		{
			name:     "command with __smart_shell_ as argument",
			signal:   "\x1b]777;preexec;echo \"__smart_shell_test\"\x07",
			expected: false,
		},
		{
			name:     "command starting with similar prefix",
			signal:   "\x1b]777;preexec;__smart_other_func\x07",
			expected: false,
		},
		{
			name:     "printf for terminal title",
			signal:   "\x1b]777;preexec;printf \"\\033]0;%s\\007\" \"test\"\x07",
			expected: false,
		},
	}
	
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isInternalHookSignal(tt.signal)
			if result != tt.expected {
				t.Errorf("isInternalHookSignal(%q) = %v, want %v", tt.signal, result, tt.expected)
			}
		})
	}
}

// TestCommandTracker_AutoREPLDetection tests automatic REPL detection via timer
func TestCommandTracker_AutoREPLDetection(t *testing.T) {
	m, err := NewModel("/tmp/test-auto-repl.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()
	
	// Set a very short threshold for testing
	m.commandTracker.interactiveThreshold = 50 * time.Millisecond
	
	// Clear welcome block and reset hooks initialization state for testing
	m.blocks = make([]*Block, 0)
	m.nextBlockID = 1
	m.hooksInitializing = false // Reset for testing
	m.hooksNotInjected = false  // Allow handlePtyOutput to process signals
	
	// Create a command block for unknown REPL
	block := NewCommandBlock(m.nextBlockID, "$ ", "unknown_repl")
	m.nextBlockID++
	m.blocks = append(m.blocks, block)
	m.currentBlock = block
	
	// Simulate command start
	preexecSignal := "\x1b]777;preexec;unknown_repl\x07"
	m.handlePtyOutput(preexecSignal)
	
	// Verify command is running
	if !m.commandTracker.IsRunning() {
		t.Fatal("Expected command to be running")
	}
	
	// Initially not interactive
	if m.interactiveMode != InteractiveModeNone {
		t.Error("Expected mode to be None initially")
	}
	
	// Wait for threshold
	time.Sleep(100 * time.Millisecond)
	
	// Simulate timer trigger by calling checkAndEnterREPLMode directly
	// (In real usage, this is called via InteractiveModeCheckMsg)
	m.checkAndEnterREPLMode()
	
	// Should now be in REPL mode
	if m.interactiveMode != InteractiveModeREPL {
		t.Errorf("Expected to enter REPL mode after threshold, got mode %v", m.interactiveMode)
	}
	
	if block.Status != "interactive" {
		t.Errorf("Expected block status 'interactive', got %q", block.Status)
	}
}

// TestCommandTracker_Fallback tests fallback to old detection when tracker is disabled
// Note: When useCommandTracker is false, REPL mode detection is done dynamically
// via handlePtyOutputFallback, not statically in handleEnterKey
func TestCommandTracker_Fallback(t *testing.T) {
	m, err := NewModel("/tmp/test-fallback.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()
	
	// Disable CommandTracker and reset hooks initialization state
	m.useCommandTracker = false
	m.hooksInitializing = false // Reset for testing
	m.hooksNotInjected = false  // Allow handlePtyOutput to process signals
	
	// Clear welcome block
	m.blocks = make([]*Block, 0)
	m.nextBlockID = 1
	m.width = 100
	m.height = 30
	m.updateSizes()
	
	// Enter a known REPL command
	m.input.SetValue("python3")
	cmd := m.handleEnterKey()
	if cmd != nil {
		cmd()
	}
	
	// With tracker disabled, REPL mode is NOT detected statically in handleEnterKey
	// It would be detected dynamically via handlePtyOutputFallback when output is received
	// So initially, mode should be None
	if m.interactiveMode != InteractiveModeNone {
		t.Errorf("Expected mode None initially (fallback uses dynamic detection), got mode %v", m.interactiveMode)
	}
	
	// Verify a command block was created
	if m.currentBlock == nil {
		t.Error("Expected currentBlock to be set")
	}
	if m.currentBlock.Status != "running" {
		t.Errorf("Expected block status 'running', got %q", m.currentBlock.Status)
	}
}

// TestCommandTracker_ExitCode tests exit code capture
func TestCommandTracker_ExitCode(t *testing.T) {
	// Test with exit code 0
	t.Run("exit_code_0", func(t *testing.T) {
		m, err := NewModel("/tmp/test-exitcode-0.log", "")
		if err != nil {
			t.Fatalf("Failed to create model: %v", err)
		}
		defer m.Cleanup()
		
		m.blocks = make([]*Block, 0)
		m.nextBlockID = 1
		m.hooksInitializing = false // Reset for testing
	m.hooksNotInjected = false  // Allow handlePtyOutput to process signals
		
		block := NewCommandBlock(m.nextBlockID, "$ ", "true")
		m.nextBlockID++
		m.blocks = append(m.blocks, block)
		m.currentBlock = block
		
		m.handlePtyOutput("\x1b]777;preexec;true\x07")
		m.handlePtyOutput("\x1b]777;precmd;0\x07")
		
		if m.commandTracker.GetLastExitCode() != 0 {
			t.Errorf("Expected exit code 0, got %d", m.commandTracker.GetLastExitCode())
		}
	})
	
	// Test with exit code 1
	t.Run("exit_code_1", func(t *testing.T) {
		m, err := NewModel("/tmp/test-exitcode-1.log", "")
		if err != nil {
			t.Fatalf("Failed to create model: %v", err)
		}
		defer m.Cleanup()
		
		m.blocks = make([]*Block, 0)
		m.nextBlockID = 1
		m.hooksInitializing = false // Reset for testing
	m.hooksNotInjected = false  // Allow handlePtyOutput to process signals
		
		block := NewCommandBlock(m.nextBlockID, "$ ", "false")
		m.nextBlockID++
		m.blocks = append(m.blocks, block)
		m.currentBlock = block
		
		// First hook: command starts
		m.handlePtyOutput("\x1b]777;preexec;false\x07")
		
		if !m.commandTracker.IsRunning() {
			t.Error("Expected command to be running after preexec")
		}
		
		// Second hook: command ends with exit code 1
		m.handlePtyOutput("\x1b]777;precmd;1\x07")
		
		// Note: After handlePtyOutput processes precmd, it calls Reset()
		// So we need to check the block's exit code, not the tracker's
		if block.ExitCode != 1 {
			t.Errorf("Expected block exit code 1, got %d", block.ExitCode)
		}
		
		if block.Status != "completed" {
			t.Errorf("Expected block status 'completed', got %s", block.Status)
		}
	})
}

// TestRunningCommandKeyForwarding tests that keys are forwarded to PTY when a command is running
// This is critical for interactive prompts like ai chat Y/n
func TestRunningCommandKeyForwarding(t *testing.T) {
	m, err := NewModel("/tmp/test-running-key-forward.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()
	
	// Clear welcome block and reset hooks initialization state for testing
	m.blocks = make([]*Block, 0)
	m.nextBlockID = 1
	m.hooksInitializing = false
	m.hooksNotInjected = false
	
	// Create a command block and simulate command running
	block := NewCommandBlock(m.nextBlockID, "$ ", "lss")
	m.nextBlockID++
	m.blocks = append(m.blocks, block)
	m.currentBlock = block
	
	// Simulate preexec hook (command started)
	m.handlePtyOutput("\x1b]777;preexec;lss\x07")
	
	// Verify command is running
	if !m.commandTracker.IsRunning() {
		t.Fatal("Expected command to be running")
	}
	
	// Verify interactive mode is still None (not REPL yet)
	if m.interactiveMode != InteractiveModeNone {
		t.Errorf("Expected interactive mode None, got %v", m.interactiveMode)
	}
	
	// Verify that handleRunningCommandKeyMsg would be called
	// (we can't easily test PTY writes, but we can verify the conditions)
	if !m.useCommandTracker || !m.commandTracker.IsRunning() || m.currentBlock == nil {
		t.Error("Conditions for handleRunningCommandKeyMsg not met")
	}
}

// TestLateCommandEchoFiltering tests output handling with simplified approach.
// NOTE: With simplified approach, command echo is NOT filtered - it's normal PTY behavior.
// We only strip hook signals.
func TestLateCommandEchoFiltering(t *testing.T) {
	m, err := NewModel("/tmp/test-late-echo.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()
	
	// Clear welcome block and reset hooks initialization state for testing
	m.blocks = make([]*Block, 0)
	m.nextBlockID = 1
	m.hooksInitializing = false
	m.hooksNotInjected = false
	
	// Create a command block
	block := NewCommandBlock(m.nextBlockID, "$ ", "ls")
	m.nextBlockID++
	m.blocks = append(m.blocks, block)
	m.currentBlock = block
	m.emulatorMode = true
	
	// Reset terminal emulator
	if m.pty != nil && m.pty.Emulator != nil {
		m.pty.Emulator.Reset()
	}
	
	// Simulate first PTY read: preexec signal
	m.handlePtyOutput("\x1b]777;preexec;ls --color=auto\x07")
	
	// Verify command is running
	if !m.commandTracker.IsRunning() {
		t.Fatal("Expected command to be running after preexec")
	}
	
	// Simulate second PTY read: command echo
	// With simplified approach, this IS displayed (normal terminal behavior)
	m.handlePtyOutput("ls\r\n")
	
	// Verify echo is in buffer (simplified approach keeps it)
	bufferedOutput := m.commandOutputBuffer.String()
	if !strings.Contains(bufferedOutput, "ls") {
		t.Errorf("Simplified approach: command echo should be in buffer, got: %q", bufferedOutput)
	}
	
	// Simulate actual command output
	m.handlePtyOutput("\x1b[0m\x1b[38;5;33mbin\x1b[0m  build  cmd\r\n")
	
	// Verify actual output is captured
	bufferedOutput = m.commandOutputBuffer.String()
	if !strings.Contains(bufferedOutput, "bin") {
		t.Errorf("Actual command output should be captured, got: %q", bufferedOutput)
	}
}

// TestOutputBeforeEchoOrder tests the extreme case where command output arrives
// BEFORE command echo due to PTY scheduling unpredictability.
//
// Scenario:
//   1. User types "ls" and presses Enter
//   2. PTY read 1: preexec signal (shell processes command)
//   3. PTY read 2: actual output (command executes fast)
//   4. PTY read 3: command echo (tty driver echo delayed)
//
// With simplified approach, output order would be:
//   file1.txt    <- actual output
//   file2.txt
//   ls           <- late echo (displayed at wrong position!)
//
// This test documents this known limitation. The simplified approach accepts
// this edge case because:
//   1. It's extremely rare in practice (tty echo is usually immediate)
//   2. The alternative (filtering by signal boundaries) has worse problems
//   3. The visual impact is minor (just ordering, no data loss)
func TestOutputBeforeEchoOrder(t *testing.T) {
	m, err := NewModel("/tmp/test-output-before-echo.log", "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer m.Cleanup()
	
	// Setup
	m.blocks = make([]*Block, 0)
	m.nextBlockID = 1
	m.hooksInitializing = false
	m.hooksNotInjected = false
	
	block := NewCommandBlock(m.nextBlockID, "$ ", "ls")
	m.nextBlockID++
	m.blocks = append(m.blocks, block)
	m.currentBlock = block
	m.emulatorMode = true
	
	if m.pty != nil && m.pty.Emulator != nil {
		m.pty.Emulator.Reset()
	}
	
	// Step 1: preexec arrives first
	m.handlePtyOutput("\x1b]777;preexec;ls\x07")
	if !m.commandTracker.IsRunning() {
		t.Fatal("Expected command to be running")
	}
	
	// Step 2: Actual output arrives BEFORE echo (rare but possible)
	m.handlePtyOutput("file1.txt\nfile2.txt\n")
	
	// Step 3: Command echo arrives late
	m.handlePtyOutput("ls\r\n")
	
	// Step 4: precmd signals completion
	m.handlePtyOutput("\x1b]777;precmd;0\x07")
	
	// Verify all content is captured (order may be "wrong" but no data loss)
	output := block.Output
	if !strings.Contains(output, "file1.txt") {
		t.Errorf("Should contain file1.txt, got: %q", output)
	}
	if !strings.Contains(output, "file2.txt") {
		t.Errorf("Should contain file2.txt, got: %q", output)
	}
	if !strings.Contains(output, "ls") {
		t.Errorf("Should contain command echo 'ls', got: %q", output)
	}
	
	// Document the expected behavior: echo appears AFTER actual output
	// This is a known limitation of the simplified approach
	outputLines := strings.Split(strings.TrimSpace(output), "\n")
	t.Logf("Output order: %v", outputLines)
	
	// In this edge case, "ls" would appear after "file2.txt"
	// We accept this because:
	// 1. The visual output still shows the command (via Block rendering with "$ " prefix)
	// 2. All data is preserved
	// 3. This scenario is extremely rare
}


