package shell

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"
)

// ============================================================
// 1. Unit Tests: Input Router / OSC Parsing / Command Parsing
// ============================================================

func TestParseAiCommand_ColonPrefix(t *testing.T) {
	tests := []struct {
		input   string
		wantCmd string
		wantArg string
	}{
		{":help", "help", ""},
		{":chat", "chat", ""},
		{":shell", "shell", ""},
		{":mcp list", "mcp", "list"},
		{":context clear", "context", "clear"},
		{":config", "config", ""},
		{":new", "new", ""},
		{":history", "history", ""},
		{":history 3", "history", "3"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			cmd, args := ParseAiCommand(tt.input)
			if cmd != tt.wantCmd {
				t.Errorf("ParseAiCommand(%q) cmd = %q, want %q", tt.input, cmd, tt.wantCmd)
			}
			if args != tt.wantArg {
				t.Errorf("ParseAiCommand(%q) args = %q, want %q", tt.input, args, tt.wantArg)
			}
		})
	}
}

func TestParseAiCommand_AiPrefix(t *testing.T) {
	tests := []struct {
		input   string
		wantCmd string
		wantArg string
	}{
		{"ai-agent help", "help", ""},
		{"ai-agent chat", "chat", ""},
		{"ai-agent shell", "shell", ""},
		{"ai-agent", "help", ""},
		{"ai-agent skills", "skills", ""},
		{"ai-agent skills off my-skill", "skills", "off my-skill"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			cmd, args := ParseAiCommand(tt.input)
			if cmd != tt.wantCmd {
				t.Errorf("ParseAiCommand(%q) cmd = %q, want %q", tt.input, cmd, tt.wantCmd)
			}
			if args != tt.wantArg {
				t.Errorf("ParseAiCommand(%q) args = %q, want %q", tt.input, args, tt.wantArg)
			}
		})
	}
}

func TestParseAiCommand_EdgeCases(t *testing.T) {
	tests := []struct {
		input   string
		wantCmd string
		wantArg string
	}{
		{"", "", ""},
		{"  ", "", ""},
		{":  help  ", "help", ""},
		{"ai-agent  ask  hello  world", "ask", "hello  world"},
		{": ask question", "ask", "question"},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q", tt.input), func(t *testing.T) {
			cmd, args := ParseAiCommand(tt.input)
			if cmd != tt.wantCmd {
				t.Errorf("ParseAiCommand(%q) cmd = %q, want %q", tt.input, cmd, tt.wantCmd)
			}
			if args != tt.wantArg {
				t.Errorf("ParseAiCommand(%q) args = %q, want %q", tt.input, args, tt.wantArg)
			}
		})
	}
}

// ============================================================
// 2. Unit Tests: OSC 777 Parsing
// ============================================================

func TestFindOSC777(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		want int
	}{
		{"no osc", []byte("hello world"), -1},
		{"osc at start", []byte("\033]777;ai-cmd;:help\007"), 0},
		{"osc in middle", []byte("prefix\033]777;ai-cmd;:help\007suffix"), 6},
		{"partial osc", []byte("\033]77"), -1},
		{"empty", []byte{}, -1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := findOSC777(tt.data)
			if got != tt.want {
				t.Errorf("findOSC777(%q) = %d, want %d", tt.data, got, tt.want)
			}
		})
	}
}

func TestParseOSC777_BELTerminator(t *testing.T) {
	data := []byte("\033]777;ai-cmd;:ask how are you\007")
	event, end := parseOSC777(data, 0)
	if event == nil {
		t.Fatal("expected event, got nil")
	}
	if event.Type != "ai-cmd" {
		t.Errorf("type = %q, want %q", event.Type, "ai-cmd")
	}
	if event.Payload != ":ask how are you" {
		t.Errorf("payload = %q, want %q", event.Payload, ":ask how are you")
	}
	if end != len(data) {
		t.Errorf("end = %d, want %d", end, len(data))
	}
}

func TestParseOSC777_STTerminator(t *testing.T) {
	data := []byte("\033]777;precmd;0\033\\")
	event, end := parseOSC777(data, 0)
	if event == nil {
		t.Fatal("expected event, got nil")
	}
	if event.Type != "precmd" {
		t.Errorf("type = %q, want %q", event.Type, "precmd")
	}
	if event.Payload != "0" {
		t.Errorf("payload = %q, want %q", event.Payload, "0")
	}
	if end != len(data) {
		t.Errorf("end = %d, want %d", end, len(data))
	}
}

func TestParseOSC777_Incomplete(t *testing.T) {
	data := []byte("\033]777;ai-cmd;:help") // no terminator
	event, _ := parseOSC777(data, 0)
	if event != nil {
		t.Errorf("expected nil for incomplete sequence, got %+v", event)
	}
}

func TestExtractOSCEvents_MixedContent(t *testing.T) {
	// Simulate: "prompt$ " + OSC preexec + "ls output\n" + OSC precmd
	data := []byte("prompt$ \033]777;preexec;ls\007ls\nfile1 file2\n\033]777;precmd;0\007prompt$ ")

	events, cleaned := extractOSCEvents(data)

	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(events))
	}
	if events[0].Type != "preexec" {
		t.Errorf("event[0].Type = %q, want 'preexec'", events[0].Type)
	}
	if events[0].Payload != "ls" {
		t.Errorf("event[0].Payload = %q, want 'ls'", events[0].Payload)
	}
	if events[1].Type != "precmd" {
		t.Errorf("event[1].Type = %q, want 'precmd'", events[1].Type)
	}
	if events[1].Payload != "0" {
		t.Errorf("event[1].Payload = %q, want '0'", events[1].Payload)
	}

	// Cleaned should have the non-OSC content
	cleanedStr := string(cleaned)
	if !strings.Contains(cleanedStr, "prompt$ ") {
		t.Errorf("cleaned should contain prompt, got %q", cleanedStr)
	}
	if !strings.Contains(cleanedStr, "file1 file2") {
		t.Errorf("cleaned should contain ls output, got %q", cleanedStr)
	}
	if strings.Contains(cleanedStr, "\033]777") {
		t.Errorf("cleaned should not contain OSC sequences, got %q", cleanedStr)
	}
}

func TestExtractOSCEvents_NoOSC(t *testing.T) {
	data := []byte("just regular output\n")
	events, cleaned := extractOSCEvents(data)

	if len(events) != 0 {
		t.Errorf("expected 0 events, got %d", len(events))
	}
	if string(cleaned) != string(data) {
		t.Errorf("cleaned should equal input, got %q", cleaned)
	}
}

func TestExtractOSCEvents_OnlyOSC(t *testing.T) {
	data := []byte("\033]777;ai-cmd;:help\007")
	events, cleaned := extractOSCEvents(data)

	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	if events[0].Type != "ai-cmd" {
		t.Errorf("event type = %q, want 'ai-cmd'", events[0].Type)
	}
	if len(cleaned) != 0 {
		t.Errorf("cleaned should be empty, got %q", cleaned)
	}
}

func TestExtractOSCEvents_AiCmdWithColon(t *testing.T) {
	data := []byte("\033]777;ai-cmd;:ask what is 1+1\007")
	events, cleaned := extractOSCEvents(data)

	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	if events[0].Payload != ":ask what is 1+1" {
		t.Errorf("payload = %q, want ':ask what is 1+1'", events[0].Payload)
	}
	if len(cleaned) != 0 {
		t.Errorf("cleaned should be empty for pure OSC, got %q", cleaned)
	}
}

// ============================================================
// 3. Unit Tests: Shell Adapter / Factory
// ============================================================

func TestShellType(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{"/bin/bash", "bash"},
		{"/usr/bin/bash", "bash"},
		{"/bin/zsh", "zsh"},
		{"/usr/local/bin/zsh", "zsh"},
		{"/usr/bin/fish", "fish"},
		{"/bin/sh", "posix"},
		{"/bin/dash", "posix"},
		{"/bin/ash", "posix"},
		{"/usr/bin/unknown", "posix"},
		{"bash-5.2", "bash"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got := shellType(tt.path)
			if got != tt.want {
				t.Errorf("shellType(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

func TestNewShellAdapter(t *testing.T) {
	tests := []struct {
		path     string
		wantName string
	}{
		{"/bin/bash", "bash"},
		{"/bin/zsh", "zsh"},
		{"/usr/bin/fish", "fish"},
		{"/bin/sh", "posix"},
		{"/bin/dash", "posix"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			adapter := NewShellAdapter(tt.path)
			if adapter.ShellName() != tt.wantName {
				t.Errorf("NewShellAdapter(%q).ShellName() = %q, want %q",
					tt.path, adapter.ShellName(), tt.wantName)
			}
		})
	}
}

func TestDetectShell(t *testing.T) {
	// With explicit override
	got := detectShell("/usr/local/bin/zsh")
	if got != "/usr/local/bin/zsh" {
		t.Errorf("detectShell with override: got %q, want /usr/local/bin/zsh", got)
	}

	// With empty override, should use $SHELL or fallback
	got = detectShell("")
	if got == "" {
		t.Error("detectShell with empty override should return non-empty")
	}
}

func TestBashAdapterInjectMethod(t *testing.T) {
	a := &BashAdapter{Path: "/bin/bash"}
	if a.InjectMethod() != InjectViaRCFile {
		t.Error("BashAdapter should use InjectViaRCFile")
	}
}

func TestZshAdapterInjectMethod(t *testing.T) {
	a := &ZshAdapter{Path: "/bin/zsh"}
	if a.InjectMethod() != InjectViaZDOTDIR {
		t.Error("ZshAdapter should use InjectViaZDOTDIR")
	}
}

func TestFishAdapterInjectMethod(t *testing.T) {
	a := &FishAdapter{Path: "/usr/bin/fish"}
	if a.InjectMethod() != InjectViaInitCmd {
		t.Error("FishAdapter should use InjectViaInitCmd")
	}
}

func TestPOSIXAdapterInjectMethod(t *testing.T) {
	a := &POSIXAdapter{Path: "/bin/sh"}
	if a.InjectMethod() != InjectViaStdin {
		t.Error("POSIXAdapter should use InjectViaStdin")
	}
}

func TestBashAdapterBuildCommand(t *testing.T) {
	a := &BashAdapter{Path: "/bin/bash"}
	cmd, err := a.BuildCommand()
	if err != nil {
		t.Fatalf("BuildCommand failed: %v", err)
	}
	defer a.Cleanup()

	if cmd.Path != "/bin/bash" {
		t.Errorf("cmd.Path = %q, want /bin/bash", cmd.Path)
	}

	// Should have --rcfile and -i args
	hasRCFile := false
	hasInteractive := false
	for _, arg := range cmd.Args {
		if arg == "--rcfile" {
			hasRCFile = true
		}
		if arg == "-i" {
			hasInteractive = true
		}
	}
	if !hasRCFile {
		t.Error("bash command should have --rcfile flag")
	}
	if !hasInteractive {
		t.Error("bash command should have -i flag")
	}

	// Check that tmp file exists
	if a.tmpFile == "" {
		t.Error("tmpFile should be set after BuildCommand")
	}
	if _, err := os.Stat(a.tmpFile); os.IsNotExist(err) {
		t.Error("tmpFile should exist on disk")
	}
}

func TestBashAdapterCleanup(t *testing.T) {
	a := &BashAdapter{Path: "/bin/bash"}
	_, err := a.BuildCommand()
	if err != nil {
		t.Fatalf("BuildCommand failed: %v", err)
	}
	tmpFile := a.tmpFile
	a.Cleanup()

	if _, err := os.Stat(tmpFile); !os.IsNotExist(err) {
		t.Error("tmpFile should be removed after Cleanup")
	}
}

func TestBashInitScriptContent(t *testing.T) {
	a := &BashAdapter{Path: "/bin/bash"}
	script := a.InitScript()

	// Must source user environment
	if !strings.Contains(script, "source ~/.bashrc") || !strings.Contains(script, "/etc/profile") {
		t.Error("bash init should source user environment")
	}
	// Must define `ai-agent` function (platform.BinaryName) for command interception
	if !strings.Contains(script, "ai-agent()") {
		t.Error("bash init should define ai-agent() function")
	}
	// Must define `:` function override for colon-prefix commands
	if !strings.Contains(script, ":()") {
		t.Error("bash init should define :() function override")
	}
	// Must have OSC 777 output in the ai-agent function
	if !strings.Contains(script, `\033]777;ai-cmd`) {
		t.Error("bash init should emit OSC 777 ai-cmd")
	}
	// Must define command_not_found_handle for ":ask", ":help" etc. (no space)
	if !strings.Contains(script, "command_not_found_handle") {
		t.Error("bash init should define command_not_found_handle for colon-prefixed commands")
	}
	// Must NOT use bind -x on Enter (\C-m) — this was the old broken approach
	if strings.Contains(script, `"\C-m"`) {
		t.Error("bash init should NOT bind Enter key — commands are handled by shell functions")
	}
	// Must have preexec/precmd hooks
	if !strings.Contains(script, "preexec") || !strings.Contains(script, "precmd") {
		t.Error("bash init should have preexec/precmd hooks")
	}
	// preexec should skip ai-agent commands
	if !strings.Contains(script, "ai-agent\\ *") || !strings.Contains(script, "return") {
		t.Error("bash init preexec should skip ai-agent commands")
	}
}

func TestZshInitScriptContent(t *testing.T) {
	a := &ZshAdapter{Path: "/bin/zsh"}
	script := a.InitScript()

	if !strings.Contains(script, "zle -N accept-line") {
		t.Error("zsh init should override accept-line widget")
	}
	if !strings.Contains(script, `\033]777;ai-cmd`) {
		t.Error("zsh init should emit OSC 777 ai-cmd")
	}
	if !strings.Contains(script, "add-zsh-hook") {
		t.Error("zsh init should use add-zsh-hook for preexec/precmd")
	}
}

func TestFishInitScriptContent(t *testing.T) {
	a := &FishAdapter{Path: "/usr/bin/fish"}
	script := a.InitScript()

	if !strings.Contains(script, `bind \r`) {
		t.Error("fish init should bind Enter key")
	}
	if !strings.Contains(script, `\033]777;ai-cmd`) {
		t.Error("fish init should emit OSC 777 ai-cmd")
	}
	if !strings.Contains(script, "fish_preexec") {
		t.Error("fish init should use fish_preexec event")
	}
}

func TestZshAdapterBuildAndCleanup(t *testing.T) {
	// Skip if zsh not available
	zshPath, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh not available")
	}

	a := &ZshAdapter{Path: zshPath}
	cmd, err := a.BuildCommand()
	if err != nil {
		t.Fatalf("BuildCommand failed: %v", err)
	}

	// Should have ZDOTDIR env
	hasZDOTDIR := false
	for _, env := range cmd.Env {
		if strings.HasPrefix(env, "ZDOTDIR=") {
			hasZDOTDIR = true
		}
	}
	if !hasZDOTDIR {
		t.Error("zsh command should have ZDOTDIR env")
	}

	// Cleanup
	tmpDir := a.tmpDir
	if tmpDir == "" {
		t.Error("tmpDir should be set after BuildCommand")
	}
	a.Cleanup()
	if _, err := os.Stat(tmpDir); !os.IsNotExist(err) {
		t.Error("tmpDir should be removed after Cleanup")
	}
}

// ============================================================
// 4. Integration Tests: PTY IO behavior
//    These tests spawn a real shell in a PTY and verify behavior.
// ============================================================

// waitForOutput reads from ptmx until the output contains `substr` or timeout.
func waitForOutput(ptmx *os.File, substr string, timeout time.Duration) (string, bool) {
	deadline := time.Now().Add(timeout)
	var collected bytes.Buffer
	buf := make([]byte, 4096)

	for time.Now().Before(deadline) {
		ptmx.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		n, err := ptmx.Read(buf)
		if n > 0 {
			collected.Write(buf[:n])
			if strings.Contains(collected.String(), substr) {
				return collected.String(), true
			}
		}
		if err != nil && !os.IsTimeout(err) {
			break
		}
	}
	return collected.String(), false
}

// drainOutput reads all available output from ptmx.
func drainOutput(ptmx *os.File, duration time.Duration) string {
	var collected bytes.Buffer
	buf := make([]byte, 4096)
	deadline := time.Now().Add(duration)

	for time.Now().Before(deadline) {
		ptmx.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		n, _ := ptmx.Read(buf)
		if n > 0 {
			collected.Write(buf[:n])
		}
	}
	return collected.String()
}

// TestPTY_NoDoubleEcho verifies that a command typed into a PTY shell
// produces exactly ONE echo of the input, not two.
func TestPTY_NoDoubleEcho(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	// Start a bash shell in a PTY (like our PTYShell does)
	cmd := exec.Command(bashPath, "--norc", "--noprofile", "-i")
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "PS1=TESTPROMPT$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	// Wait for initial prompt
	_, found := waitForOutput(ptmx, "TESTPROMPT$", 3*time.Second)
	if !found {
		t.Fatal("timed out waiting for initial prompt")
	}

	// Type "echo hello" + Enter
	input := "echo hello\r"
	ptmx.Write([]byte(input))

	// Wait for command output
	output, found := waitForOutput(ptmx, "hello", 3*time.Second)
	if !found {
		t.Fatalf("timed out waiting for echo output, got: %q", output)
	}

	// The PTY should echo "echo hello" exactly once (the shell's echo).
	// Count occurrences of "echo hello" — should be exactly 1 (the echo from shell).
	// If the outer terminal also echoes, we'd see 2.
	echoCount := strings.Count(output, "echo hello")
	if echoCount != 1 {
		t.Errorf("expected 'echo hello' to appear exactly 1 time (shell echo only), got %d times.\nFull output:\n%q",
			echoCount, output)
	}
}

// TestPTY_CommandOutputNewlines verifies that command output lines
// are properly separated (not run together).
func TestPTY_CommandOutputNewlines(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	cmd := exec.Command(bashPath, "--norc", "--noprofile", "-i")
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "PS1=PROMPT$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	// Wait for prompt
	waitForOutput(ptmx, "PROMPT$", 3*time.Second)

	// Run a multi-line output command
	ptmx.Write([]byte("printf 'line1\\nline2\\nline3\\n'\r"))

	output, found := waitForOutput(ptmx, "line3", 3*time.Second)
	if !found {
		t.Fatalf("timed out waiting for printf output, got: %q", output)
	}

	// Verify each line appears in the output
	if !strings.Contains(output, "line1") {
		t.Errorf("output should contain 'line1', got: %q", output)
	}
	if !strings.Contains(output, "line2") {
		t.Errorf("output should contain 'line2', got: %q", output)
	}
	if !strings.Contains(output, "line3") {
		t.Errorf("output should contain 'line3', got: %q", output)
	}
}

// TestPTY_SpecialKeys verifies that Ctrl+C works (sends SIGINT).
func TestPTY_CtrlC(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	cmd := exec.Command(bashPath, "--norc", "--noprofile", "-i")
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "PS1=P$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	waitForOutput(ptmx, "P$", 3*time.Second)

	// Start a long-running command
	ptmx.Write([]byte("sleep 100\r"))
	time.Sleep(200 * time.Millisecond)

	// Send Ctrl+C (0x03)
	ptmx.Write([]byte{0x03})

	// Should return to prompt
	_, found := waitForOutput(ptmx, "P$", 3*time.Second)
	if !found {
		t.Error("Ctrl+C should return to prompt after interrupting sleep")
	}
}

// TestPTY_ExitCommand verifies that 'exit' terminates the shell.
func TestPTY_ExitCommand(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	cmd := exec.Command(bashPath, "--norc", "--noprofile", "-i")
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "PS1=P$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()

	waitForOutput(ptmx, "P$", 3*time.Second)

	ptmx.Write([]byte("exit\r"))

	// Process should exit
	done := make(chan error, 1)
	go func() {
		_, err := cmd.Process.Wait()
		done <- err
	}()

	select {
	case <-done:
		// good — process exited
	case <-time.After(3 * time.Second):
		cmd.Process.Kill()
		t.Error("shell process should exit after 'exit' command")
	}
}

// TestPTY_PipeCommands verifies that pipes work correctly.
func TestPTY_PipeCommands(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	cmd := exec.Command(bashPath, "--norc", "--noprofile", "-i")
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "PS1=P$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	waitForOutput(ptmx, "P$", 3*time.Second)

	// Test pipe: echo + grep
	ptmx.Write([]byte("echo -e 'apple\\nbanana\\ncherry' | grep banana\r"))

	output, found := waitForOutput(ptmx, "banana", 3*time.Second)
	if !found {
		t.Fatalf("pipe command should produce output with 'banana', got: %q", output)
	}

	// Wait for prompt to reappear
	_, found = waitForOutput(ptmx, "P$", 3*time.Second)
	if !found {
		t.Error("should return to prompt after pipe command")
	}
}

// TestPTY_CDCommand verifies that cd changes directory.
func TestPTY_CDCommand(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	cmd := exec.Command(bashPath, "--norc", "--noprofile", "-i")
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "PS1=P$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	waitForOutput(ptmx, "P$", 3*time.Second)

	ptmx.Write([]byte("cd /tmp && pwd\r"))

	output, found := waitForOutput(ptmx, "/tmp", 3*time.Second)
	if !found {
		t.Fatalf("cd + pwd should output /tmp, got: %q", output)
	}
}

// TestPTY_EnvironmentVariables verifies env var operations.
func TestPTY_EnvironmentVariables(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	cmd := exec.Command(bashPath, "--norc", "--noprofile", "-i")
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "PS1=P$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	waitForOutput(ptmx, "P$", 3*time.Second)

	ptmx.Write([]byte("export TAITEST=hello123 && echo $TAITEST\r"))

	output, found := waitForOutput(ptmx, "hello123", 3*time.Second)
	if !found {
		t.Fatalf("env var should be set and echo'd, got: %q", output)
	}
}

// ============================================================
// 5. Integration Tests: OSC 777 Interception (simulated)
//    Test that OSC events are correctly extracted from PTY output.
// ============================================================

// TestOSCInterception_SimulatedBashHook simulates what happens when
// the bash init script emits OSC 777 events.
func TestOSCInterception_SimulatedBashHook(t *testing.T) {
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	cmd := exec.Command(bashPath, "--norc", "--noprofile", "-i")
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "PS1=P$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	waitForOutput(ptmx, "P$", 3*time.Second)

	// Simulate what our bash hook does: emit an OSC 777 sequence
	ptmx.Write([]byte("printf '\\033]777;ai-cmd;:help\\007'\r"))

	// Read PTY output and check we can parse the OSC event
	output, _ := waitForOutput(ptmx, "P$", 3*time.Second)

	// The raw output should contain our OSC sequence
	if findOSC777([]byte(output)) < 0 {
		// It's possible the terminal ate it; try extracting from what we have
		t.Log("OSC 777 not found in output — terminal may have consumed it")
		t.Log("Testing extractOSCEvents with synthetic data instead")

		// Fallback: test with synthetic data that mimics the output
		synth := []byte("P$ printf '...'\r\n\033]777;ai-cmd;:help\007P$ ")
		events, cleaned := extractOSCEvents(synth)
		if len(events) != 1 || events[0].Type != "ai-cmd" {
			t.Errorf("synthetic OSC extraction failed: events=%+v", events)
		}
		if strings.Contains(string(cleaned), "\033]777") {
			t.Error("cleaned output should not contain OSC sequences")
		}
	} else {
		events, cleaned := extractOSCEvents([]byte(output))
		found := false
		for _, ev := range events {
			if ev.Type == "ai-cmd" && ev.Payload == ":help" {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected ai-cmd event with payload ':help', events=%+v", events)
		}
		if strings.Contains(string(cleaned), "\033]777") {
			t.Error("cleaned output should not contain OSC sequences")
		}
	}
}

// ============================================================
// 6. IO Forwarding Tests
//    Test the forwardPTYOutput logic with mocked pipes.
// ============================================================

// TestForwardPTYOutput_DirectPassthrough verifies that non-OSC data
// is passed through unchanged.
func TestForwardPTYOutput_DirectPassthrough(t *testing.T) {
	// Create a pipe to simulate PTY output
	pReader, pWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pReader.Close()
	defer pWriter.Close()

	// Create a pipe to capture stdout
	origStdout := os.Stdout
	outReader, outWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer outReader.Close()
	os.Stdout = outWriter

	defer func() {
		os.Stdout = origStdout
	}()

	s := &PTYShell{
		ptyFile: pReader,
		done:    make(chan struct{}),
	}

	// Start forwarding in background
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.forwardPTYOutput(int32(pReader.Fd()))
	}()

	// Write test data
	testData := "hello world\nline2\n"
	pWriter.Write([]byte(testData))

	// Give it time to process
	time.Sleep(100 * time.Millisecond)

	// Stop
	close(s.done)
	pWriter.Close()
	wg.Wait()
	outWriter.Close()

	// Read captured stdout
	var buf bytes.Buffer
	io.Copy(&buf, outReader)

	if buf.String() != testData {
		t.Errorf("expected %q, got %q", testData, buf.String())
	}
}

// TestForwardPTYOutput_OSCStripping verifies that OSC 777 sequences
// are stripped from output while non-OSC content passes through.
func TestForwardPTYOutput_OSCStripping(t *testing.T) {
	pReader, pWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pReader.Close()
	defer pWriter.Close()

	origStdout := os.Stdout
	outReader, outWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer outReader.Close()
	os.Stdout = outWriter
	defer func() {
		os.Stdout = origStdout
	}()

	s := &PTYShell{
		ptyFile: pReader,
		done:    make(chan struct{}),
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.forwardPTYOutput(int32(pReader.Fd()))
	}()

	// Write data containing OSC 777 sequence
	testData := "before\033]777;preexec;ls\007after"
	pWriter.Write([]byte(testData))
	time.Sleep(100 * time.Millisecond)

	close(s.done)
	pWriter.Close()
	wg.Wait()
	outWriter.Close()

	var buf bytes.Buffer
	io.Copy(&buf, outReader)

	output := buf.String()
	if strings.Contains(output, "\033]777") {
		t.Errorf("output should not contain OSC 777 sequences, got: %q", output)
	}
	if !strings.Contains(output, "before") {
		t.Errorf("output should contain 'before', got: %q", output)
	}
	if !strings.Contains(output, "after") {
		t.Errorf("output should contain 'after', got: %q", output)
	}
}

// ============================================================
// 7. End-to-End PTY Session Test
//    Verifies a full session: startup, run command, get output, exit.
// ============================================================

func TestPTY_FullSession(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	cmd := exec.Command(bashPath, "--norc", "--noprofile", "-i")
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "PS1=TEST$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	// Step 1: Wait for initial prompt
	_, found := waitForOutput(ptmx, "TEST$", 3*time.Second)
	if !found {
		t.Fatal("step 1: timed out waiting for initial prompt")
	}

	// Step 2: Run a command
	ptmx.Write([]byte("echo session_test_marker\r"))
	output, found := waitForOutput(ptmx, "session_test_marker", 3*time.Second)
	if !found {
		t.Fatalf("step 2: command output not received, got: %q", output)
	}

	// Step 3: Run another command
	ptmx.Write([]byte("echo $((2+3))\r"))
	output, found = waitForOutput(ptmx, "5", 3*time.Second)
	if !found {
		t.Fatalf("step 3: arithmetic output not received, got: %q", output)
	}

	// Step 4: Exit
	ptmx.Write([]byte("exit\r"))

	done := make(chan struct{})
	go func() {
		cmd.Process.Wait()
		close(done)
	}()

	select {
	case <-done:
		// success
	case <-time.After(3 * time.Second):
		t.Error("step 4: shell should exit cleanly")
	}
}

// ============================================================
// 8. PTY with Init Script (bash --rcfile)
//    Verifies that the bash adapter's init script loads correctly.
// ============================================================

func TestPTY_BashAdapterWithInitScript(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	adapter := &BashAdapter{Path: bashPath}
	cmd, err := adapter.BuildCommand()
	if err != nil {
		t.Fatalf("BuildCommand failed: %v", err)
	}
	defer adapter.Cleanup()

	// Override PS1 to make prompt detection reliable
	cmd.Env = append(cmd.Env, "PS1=BTEST$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	// Wait for prompt (may take longer due to sourcing rcfile)
	_, found := waitForOutput(ptmx, "$", 5*time.Second)
	if !found {
		t.Fatal("timed out waiting for bash prompt with init script")
	}

	// Run a command to verify shell works
	ptmx.Write([]byte("echo adapter_test_ok\r"))
	output, found := waitForOutput(ptmx, "adapter_test_ok", 3*time.Second)
	if !found {
		t.Fatalf("command not executed in adapter shell, got: %q", output)
	}

	// Exit cleanly
	ptmx.Write([]byte("exit\r"))
	done := make(chan struct{})
	go func() {
		cmd.Process.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Error("shell should exit")
	}
}

// ============================================================
// 9. Stress / Edge Case Tests
// ============================================================

// TestPTY_LargeOutput verifies that large output doesn't get truncated or corrupted.
func TestPTY_LargeOutput(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	cmd := exec.Command(bashPath, "--norc", "--noprofile", "-i")
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "PS1=P$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	waitForOutput(ptmx, "P$", 3*time.Second)

	// Generate 100 lines of output
	ptmx.Write([]byte("for i in $(seq 1 100); do echo \"line_$i\"; done\r"))

	// Should see the last line
	output, found := waitForOutput(ptmx, "line_100", 5*time.Second)
	if !found {
		t.Fatalf("large output truncated, missing line_100. Output length: %d", len(output))
	}
}

// TestPTY_RapidCommands verifies that rapid successive commands work.
func TestPTY_RapidCommands(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	cmd := exec.Command(bashPath, "--norc", "--noprofile", "-i")
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "PS1=P$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	waitForOutput(ptmx, "P$", 3*time.Second)

	// Send multiple commands rapidly
	for i := 1; i <= 5; i++ {
		ptmx.Write([]byte(fmt.Sprintf("echo rapid_%d\r", i)))
	}

	// All should appear in output
	output, found := waitForOutput(ptmx, "rapid_5", 5*time.Second)
	if !found {
		t.Fatalf("rapid commands: missing rapid_5. Got output length: %d", len(output))
	}

	for i := 1; i <= 5; i++ {
		marker := fmt.Sprintf("rapid_%d", i)
		if !strings.Contains(output, marker) {
			t.Errorf("rapid commands: missing %s in output", marker)
		}
	}
}

// ============================================================
// 10. PTY Integration: ai-agent/colon function OSC 777 emission
//     Verifies that `ai-agent help` and `:help` emit OSC 777 ai-cmd events.
// ============================================================

// TestPTY_TuxaiFunctionEmitsOSC777 verifies that typing "ai-agent help" in a bash
// shell with the init script causes the ai-agent() function to emit an OSC 777 sequence.
func TestPTY_TuxaiFunctionEmitsOSC777(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	adapter := &BashAdapter{Path: bashPath}
	cmd, err := adapter.BuildCommand()
	if err != nil {
		t.Fatalf("BuildCommand failed: %v", err)
	}
	defer adapter.Cleanup()

	cmd.Env = append(cmd.Env, "PS1=OSC$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	// Wait for initial prompt
	_, found := waitForOutput(ptmx, "$", 5*time.Second)
	if !found {
		t.Fatal("timed out waiting for prompt")
	}

	// Type "ai-agent help" and press Enter
	ptmx.Write([]byte("ai-agent help\r"))

	// The ai-agent() shell function should emit: ESC]777;ai-cmd;ai-agent help BEL
	// Read PTY output and look for the OSC 777 sequence
	output, found := waitForOutput(ptmx, "\033]777;ai-cmd;", 5*time.Second)
	if !found {
		t.Fatalf("ai-agent() function did not emit OSC 777. Output: %q", output)
	}

	// Verify the payload contains "ai-agent help"
	if !strings.Contains(output, "ai-agent help") {
		t.Errorf("OSC 777 payload should contain 'ai-agent help', got: %q", output)
	}
}

// TestPTY_ColonNoSpaceEmitsOSC777 verifies that typing ":help" (no space)
// goes through command_not_found_handle and emits an OSC 777 sequence.
func TestPTY_ColonNoSpaceEmitsOSC777(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	adapter := &BashAdapter{Path: bashPath}
	cmd, err := adapter.BuildCommand()
	if err != nil {
		t.Fatalf("BuildCommand failed: %v", err)
	}
	defer adapter.Cleanup()

	cmd.Env = append(cmd.Env, "PS1=OSC$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	_, found := waitForOutput(ptmx, "$", 5*time.Second)
	if !found {
		t.Fatal("timed out waiting for prompt")
	}

	// Type ":help" (no space) — should be caught by command_not_found_handle
	ptmx.Write([]byte(":help\r"))

	output, found := waitForOutput(ptmx, "\033]777;ai-cmd;", 5*time.Second)
	if !found {
		t.Fatalf("command_not_found_handle did not emit OSC 777 for ':help'. Output: %q", output)
	}

	if !strings.Contains(output, ":help") {
		t.Errorf("OSC 777 payload should contain ':help', got: %q", output)
	}
}

// TestPTY_ColonWithSpaceEmitsOSC777 verifies that typing ": help" (with space)
// goes through the :() function override and emits an OSC 777 sequence.
func TestPTY_ColonWithSpaceEmitsOSC777(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	adapter := &BashAdapter{Path: bashPath}
	cmd, err := adapter.BuildCommand()
	if err != nil {
		t.Fatalf("BuildCommand failed: %v", err)
	}
	defer adapter.Cleanup()

	cmd.Env = append(cmd.Env, "PS1=OSC$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	_, found := waitForOutput(ptmx, "$", 5*time.Second)
	if !found {
		t.Fatal("timed out waiting for prompt")
	}

	// Type ": help" (with space) — should be caught by :() function override
	ptmx.Write([]byte(": help\r"))

	output, found := waitForOutput(ptmx, "\033]777;ai-cmd;", 5*time.Second)
	if !found {
		t.Fatalf(":() function did not emit OSC 777 for ': help'. Output: %q", output)
	}

	if !strings.Contains(output, "help") {
		t.Errorf("OSC 777 payload should contain 'help', got: %q", output)
	}
}

// TestPTY_ColonAskWithArgsEmitsOSC777 verifies ":ask what is docker" works.
func TestPTY_ColonAskWithArgsEmitsOSC777(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	adapter := &BashAdapter{Path: bashPath}
	cmd, err := adapter.BuildCommand()
	if err != nil {
		t.Fatalf("BuildCommand failed: %v", err)
	}
	defer adapter.Cleanup()

	cmd.Env = append(cmd.Env, "PS1=OSC$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	_, found := waitForOutput(ptmx, "$", 5*time.Second)
	if !found {
		t.Fatal("timed out waiting for prompt")
	}

	// Type ":ask what is docker" — caught by command_not_found_handle
	// Note: bash parses ":ask" as the command, "what", "is", "docker" as args
	ptmx.Write([]byte(":ask what is docker\r"))

	output, found := waitForOutput(ptmx, "\033]777;ai-cmd;", 5*time.Second)
	if !found {
		t.Fatalf("command_not_found_handle did not emit OSC 777 for ':ask'. Output: %q", output)
	}

	if !strings.Contains(output, ":ask") {
		t.Errorf("OSC 777 payload should contain ':ask', got: %q", output)
	}
}

// TestPTY_TuxaiAskEmitsOSC777 verifies that "ai-agent ask how are you" emits correct OSC 777.
func TestPTY_TuxaiAskEmitsOSC777(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	adapter := &BashAdapter{Path: bashPath}
	cmd, err := adapter.BuildCommand()
	if err != nil {
		t.Fatalf("BuildCommand failed: %v", err)
	}
	defer adapter.Cleanup()

	cmd.Env = append(cmd.Env, "PS1=OSC$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	_, found := waitForOutput(ptmx, "$", 5*time.Second)
	if !found {
		t.Fatal("timed out waiting for prompt")
	}

	ptmx.Write([]byte("ai-agent ask how are you\r"))

	output, found := waitForOutput(ptmx, "\033]777;ai-cmd;", 5*time.Second)
	if !found {
		t.Fatalf("ai-agent ask did not emit OSC 777. Output: %q", output)
	}

	if !strings.Contains(output, "ai-agent ask how are you") {
		t.Errorf("OSC 777 payload should contain 'ai-agent ask how are you', got: %q", output)
	}
}

// TestPTY_NormalCommandNotIntercepted verifies that normal commands (not ai/colon)
// are NOT intercepted and execute normally through bash.
func TestPTY_NormalCommandNotIntercepted(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	adapter := &BashAdapter{Path: bashPath}
	cmd, err := adapter.BuildCommand()
	if err != nil {
		t.Fatalf("BuildCommand failed: %v", err)
	}
	defer adapter.Cleanup()

	cmd.Env = append(cmd.Env, "PS1=OSC$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	_, found := waitForOutput(ptmx, "$", 5*time.Second)
	if !found {
		t.Fatal("timed out waiting for prompt")
	}

	// Run a normal command — should NOT produce OSC 777 ai-cmd
	ptmx.Write([]byte("echo normal_command_test\r"))

	output, found := waitForOutput(ptmx, "normal_command_test", 3*time.Second)
	if !found {
		t.Fatalf("normal command did not execute, got: %q", output)
	}

	// Verify no ai-cmd OSC was emitted (preexec/precmd OSC may exist, but not ai-cmd)
	if strings.Contains(output, "\033]777;ai-cmd;") {
		t.Error("normal command should NOT produce ai-cmd OSC 777")
	}
}

// TestPTY_ColonNoArgsIsNoop verifies that bare ":" (no args) still works as no-op.
func TestPTY_ColonNoArgsIsNoop(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	adapter := &BashAdapter{Path: bashPath}
	cmd, err := adapter.BuildCommand()
	if err != nil {
		t.Fatalf("BuildCommand failed: %v", err)
	}
	defer adapter.Cleanup()

	cmd.Env = append(cmd.Env, "PS1=NOP$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	_, found := waitForOutput(ptmx, "$", 5*time.Second)
	if !found {
		t.Fatal("timed out waiting for prompt")
	}

	// Bare ":" with no args should act as no-op (exit code 0)
	ptmx.Write([]byte(":\r"))
	// Wait briefly, then check exit code
	time.Sleep(200 * time.Millisecond)
	ptmx.Write([]byte("echo $?\r"))

	output, found := waitForOutput(ptmx, "0", 3*time.Second)
	if !found {
		t.Fatalf("bare ':' did not return exit code 0, got: %q", output)
	}
}

// TestPTY_TerminalSize verifies that PTY size can be set.
func TestPTY_TerminalSize(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("PTY 集成测试在 Linux CI 全量运行；darwin bash3.2 + PTY 时序不稳定，上游亦无 darwin CI")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	cmd := exec.Command(bashPath, "--norc", "--noprofile", "-i")
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "PS1=P$ ")

	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()

	// Set a specific size
	err = pty.Setsize(ptmx, &pty.Winsize{Rows: 40, Cols: 120})
	if err != nil {
		t.Fatalf("failed to set PTY size: %v", err)
	}

	waitForOutput(ptmx, "P$", 3*time.Second)

	// Check with tput
	ptmx.Write([]byte("tput cols\r"))
	output, found := waitForOutput(ptmx, "120", 3*time.Second)
	if !found {
		t.Logf("tput cols didn't return 120 (may not be supported), got: %q", output)
	}

	ptmx.Write([]byte("tput lines\r"))
	output, found = waitForOutput(ptmx, "40", 3*time.Second)
	if !found {
		t.Logf("tput lines didn't return 40 (may not be supported), got: %q", output)
	}
}
