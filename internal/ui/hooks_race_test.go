package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"sync"
)

// TestHooksRaceCondition tests that shell hooks work correctly even when
// user's .bashrc sets PROMPT_COMMAND after our hooks would have been injected.
//
// This reproduces a bug where:
// 1. We inject hooks immediately after PTY creation
// 2. User's .bashrc runs and overwrites PROMPT_COMMAND
// 3. Commands hang in "running" state because precmd never fires
func TestHooksRaceCondition(t *testing.T) {
	// Create temporary directory for test
	tmpDir, err := os.MkdirTemp("", "hooks_race_test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	// Create a .bashrc that sets PROMPT_COMMAND (simulates problem machine)
	bashrc := filepath.Join(tmpDir, ".bashrc")
	bashrcContent := `
# Simulated user bashrc that sets PROMPT_COMMAND
# This happens on machines with custom prompts (starship, powerline, etc.)
PROMPT_COMMAND="echo 'user_prompt_command'"
PS1='test$ '
`
	if err := os.WriteFile(bashrc, []byte(bashrcContent), 0644); err != nil {
		t.Fatalf("Failed to write .bashrc: %v", err)
	}

	// Test the NEW behavior: inject hooks AFTER prompt is detected
	t.Run("NewBehavior_InjectAfterPrompt", func(t *testing.T) {
		// Start bash with our test bashrc
		cmd := exec.Command("bash", "--rcfile", bashrc, "-i")
		cmd.Env = append(os.Environ(), "HOME="+tmpDir, "TERM=xterm-256color")

		ptmx, err := pty.Start(cmd)
		if err != nil {
			t.Fatalf("Failed to start PTY: %v", err)
		}
		defer ptmx.Close()
		defer cmd.Process.Kill()

		// Set timeout for the test
		done := make(chan bool)
		go func() {
			time.Sleep(5 * time.Second)
			done <- false
		}()

		// Buffer to collect output（mu 保护：后台 reader 与主 goroutine
		// 的 output.String() 并发访问 strings.Builder 是数据竞争）
		var mu sync.Mutex
		var output strings.Builder

		// Read output in background
		go func() {
			buf := make([]byte, 4096)
			for {
				n, err := ptmx.Read(buf)
				if err != nil {
					return
				}
				mu.Lock()
				output.WriteString(string(buf[:n]))
				mu.Unlock()
			}
		}()

		// Wait a bit for shell to initialize (simulate waiting for prompt)
		time.Sleep(500 * time.Millisecond)

		// Now inject hooks (NEW behavior: after .bashrc has run)
		hooksScript := ShellHooksScript()
		_, err = ptmx.Write([]byte(hooksScript + "\n:\n"))
		if err != nil {
			t.Fatalf("Failed to write hooks: %v", err)
		}

		// Wait for hooks to initialize
		time.Sleep(500 * time.Millisecond)

		// Run a test command
		_, err = ptmx.Write([]byte("echo test_output\n"))
		if err != nil {
			t.Fatalf("Failed to write command: %v", err)
		}

		// Wait for output
		time.Sleep(500 * time.Millisecond)

		// Check output
		mu.Lock()
		out := output.String()
		mu.Unlock()
		t.Logf("PTY output: %q", out)

		// Verify precmd signal was received (hooks are working)
		if !strings.Contains(out, "\x1b]777;precmd;") {
			t.Errorf("Expected precmd signal but not found. Hooks may not be working.")
			t.Logf("This is the bug! User's .bashrc overwrote PROMPT_COMMAND")
		}

		// Verify our precmd is in PROMPT_COMMAND (check if hooks were appended correctly)
		_, err = ptmx.Write([]byte("echo \"PC=$PROMPT_COMMAND\"\n"))
		if err != nil {
			t.Fatalf("Failed to check PROMPT_COMMAND: %v", err)
		}
		time.Sleep(300 * time.Millisecond)

		mu.Lock()
		out = output.String()
		mu.Unlock()
		if strings.Contains(out, "__smart_shell_precmd") && strings.Contains(out, "user_prompt_command") {
			t.Logf("SUCCESS: Both user's PROMPT_COMMAND and our hooks are present")
		} else {
			t.Logf("PROMPT_COMMAND output: %s", out)
		}
	})
}

// TestShellHooksScriptAppendsCorrectly verifies that ShellHooksScript
// appends to existing PROMPT_COMMAND instead of overwriting
func TestShellHooksScriptAppendsCorrectly(t *testing.T) {
	script := ShellHooksScript()

	// Check that the script appends to PROMPT_COMMAND
	if !strings.Contains(script, "${PROMPT_COMMAND:+$PROMPT_COMMAND;}") {
		t.Errorf("ShellHooksScript should append to existing PROMPT_COMMAND, not overwrite")
	}

	// Check that it avoids duplicates
	if !strings.Contains(script, `"$PROMPT_COMMAND" != *"__smart_shell_precmd"*`) {
		t.Errorf("ShellHooksScript should check for duplicates before appending")
	}
}
