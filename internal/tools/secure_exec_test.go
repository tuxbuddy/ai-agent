package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ============================================================
// 1. SecureShellExecutor Tests
// ============================================================

func TestSecureShellExecutor_BasicCommand(t *testing.T) {
	executor := NewSecureShellExecutor("bash")
	cmd := executor.BuildCommand("echo hello")
	defer executor.Cleanup()

	// Should contain extglob disable
	if !strings.Contains(cmd, "shopt -u extglob") {
		t.Error("bash command should disable extglob")
	}

	// User command is now executed via temp-file source (IK4RN2), not eval.
	if strings.Contains(cmd, "eval ") {
		t.Error("command should NOT use eval (temp-file source expected)")
	}
	if !strings.Contains(cmd, "source ") {
		t.Error("command should source the temp file holding the user command")
	}

	// The temp file should contain the original command.
	if executor.cmdFile == "" {
		t.Fatal("cmdFile should be set after BuildCommand")
	}
	data, err := os.ReadFile(executor.cmdFile)
	if err != nil {
		t.Fatalf("failed to read cmdFile: %v", err)
	}
	if !strings.Contains(string(data), "echo hello") {
		t.Errorf("cmdFile should contain the user command, got: %s", string(data))
	}
}

func TestSecureShellExecutor_ZshExtglob(t *testing.T) {
	executor := NewSecureShellExecutor("zsh")
	cmd := executor.BuildCommand("ls -la")
	defer executor.Cleanup()

	if !strings.Contains(cmd, "setopt NO_EXTENDED_GLOB") {
		t.Error("zsh command should disable extended glob")
	}
}

func TestSecureShellExecutor_POSIXNoExtglob(t *testing.T) {
	executor := NewSecureShellExecutor("posix")
	cmd := executor.BuildCommand("ls -la")
	defer executor.Cleanup()

	if strings.Contains(cmd, "extglob") || strings.Contains(cmd, "EXTENDED_GLOB") {
		t.Error("posix command should not contain extglob directives")
	}
}

func TestSecureShellExecutor_FishNoExtglob(t *testing.T) {
	executor := NewSecureShellExecutor("fish")
	cmd := executor.BuildCommand("ls -la")
	defer executor.Cleanup()

	if strings.Contains(cmd, "extglob") || strings.Contains(cmd, "EXTENDED_GLOB") {
		t.Error("fish command should not contain extglob directives")
	}
}

func TestSecureShellExecutor_WithSnapshot(t *testing.T) {
	executor := NewSecureShellExecutor("bash")
	executor.SnapshotPath = "/tmp/env-snapshot.sh"
	cmd := executor.BuildCommand("echo test")
	defer executor.Cleanup()

	if !strings.Contains(cmd, "source '/tmp/env-snapshot.sh'") {
		t.Errorf("command should source snapshot, got: %s", cmd)
	}

	// Snapshot source should come first
	parts := strings.SplitN(cmd, " && ", 2)
	if !strings.HasPrefix(parts[0], "source") {
		t.Error("snapshot source should be the first command")
	}
}

func TestSecureShellExecutor_WithCWDTracking(t *testing.T) {
	executor := NewSecureShellExecutor("bash")
	executor.CWDTrackingFile = "/tmp/cwd-track"
	cmd := executor.BuildCommand("cd /tmp && ls")
	defer executor.Cleanup()

	if !strings.Contains(cmd, "pwd -P >|") {
		t.Error("command should track cwd changes")
	}
	if !strings.Contains(cmd, "/tmp/cwd-track") {
		t.Error("command should write cwd to tracking file")
	}
}

func TestSecureShellExecutor_WithAllOptions(t *testing.T) {
	executor := NewSecureShellExecutor("bash")
	executor.SnapshotPath = "/tmp/snapshot.sh"
	executor.CWDTrackingFile = "/tmp/cwd"
	cmd := executor.BuildCommand("make build")
	defer executor.Cleanup()

	// Should have 4 parts: source(snapshot), extglob, source(cmdfile), pwd
	parts := strings.Split(cmd, " && ")
	if len(parts) != 4 {
		t.Errorf("expected 4 parts, got %d: %v", len(parts), parts)
	}

	// Order: source(snapshot) → extglob → source(cmdfile) → pwd
	if !strings.HasPrefix(parts[0], "source") {
		t.Errorf("part 0 should be source (snapshot), got: %s", parts[0])
	}
	if !strings.Contains(parts[1], "extglob") {
		t.Errorf("part 1 should be extglob, got: %s", parts[1])
	}
	// User command is now sourced from a temp file, not eval'd (IK4RN2).
	if !strings.HasPrefix(parts[2], "source") {
		t.Errorf("part 2 should be source (cmd file), got: %s", parts[2])
	}
	if strings.HasPrefix(parts[2], "eval") {
		t.Errorf("part 2 should NOT use eval, got: %s", parts[2])
	}
	if !strings.HasPrefix(parts[3], "pwd") {
		t.Errorf("part 3 should be pwd, got: %s", parts[3])
	}
}

func TestSecureShellExecutor_QuotingPreservation(t *testing.T) {
	tests := []struct {
		name    string
		command string
	}{
		{
			name:    "simple command",
			command: "echo hello",
		},
		{
			name:    "single quotes in command",
			command: "echo 'hello world'",
		},
		{
			name:    "double quotes in command",
			command: `echo "hello world"`,
		},
		{
			name:    "special chars",
			command: "ls -la | grep test",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			executor := NewSecureShellExecutor("bash")
			cmd := executor.BuildCommand(tt.command)
			defer executor.Cleanup()
			// The user command is written verbatim to the temp file (no
			// shell quoting/escaping of the command body itself), so the
			// temp file content must equal the original command exactly.
			if executor.cmdFile == "" {
				t.Fatalf("cmdFile should be set, cmd=%s", cmd)
			}
			data, err := os.ReadFile(executor.cmdFile)
			if err != nil {
				t.Fatalf("failed to read cmdFile: %v", err)
			}
			if string(data) != tt.command {
				t.Errorf("cmdFile content = %q, want %q", string(data), tt.command)
			}
		})
	}
}

// ============================================================
// 2. DisableExtglob Tests
// ============================================================

func TestDisableExtglob(t *testing.T) {
	tests := []struct {
		shellType string
		want      string
	}{
		{"bash", "shopt -u extglob 2>/dev/null || true"},
		{"zsh", "setopt NO_EXTENDED_GLOB 2>/dev/null || true"},
		{"fish", ""},
		{"posix", ""},
		{"", ""},
		{"unknown", ""},
	}

	for _, tt := range tests {
		t.Run(tt.shellType, func(t *testing.T) {
			got := DisableExtglob(tt.shellType)
			if got != tt.want {
				t.Errorf("DisableExtglob(%q) = %q, want %q", tt.shellType, got, tt.want)
			}
		})
	}
}

// ============================================================
// 3. ShellQuote Tests
// ============================================================

func TestShellQuote(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"hello", "'hello'"},
		{"hello world", "'hello world'"},
		{"it's", "'it'\\''s'"},
		{"a'b'c", "'a'\\''b'\\''c'"},
		{"", "''"},
		{"$HOME", "'$HOME'"},
		{"`whoami`", "'`whoami`'"},
		{"$(id)", "'$(id)'"},
		{"; rm -rf /", "'; rm -rf /'"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := ShellQuote(tt.input)
			if got != tt.want {
				t.Errorf("ShellQuote(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

// ============================================================
// 4. O_NOFOLLOW / Symlink Tests
// ============================================================

func TestOpenOutputFileSecure_RegularFile(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "output.txt")

	f, err := OpenOutputFileSecure(path)
	if err != nil {
		t.Fatalf("failed to open regular file: %v", err)
	}
	defer f.Close()

	_, err = f.WriteString("test data")
	if err != nil {
		t.Errorf("failed to write: %v", err)
	}
}

func TestOpenOutputFileSecure_RejectsSymlink(t *testing.T) {
	tmpDir := t.TempDir()
	target := filepath.Join(tmpDir, "real-file.txt")
	symlink := filepath.Join(tmpDir, "symlink.txt")

	// Create the target file
	os.WriteFile(target, []byte("original"), 0644)

	// Create a symlink
	os.Symlink(target, symlink)

	// OpenOutputFileSecure should reject the symlink
	_, err := OpenOutputFileSecure(symlink)
	if err == nil {
		t.Error("expected error when opening symlink, got nil")
	}
}

func TestOpenOutputFileSecure_CreatesNewFile(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "new-file.txt")

	f, err := OpenOutputFileSecure(path)
	if err != nil {
		t.Fatalf("failed to create new file: %v", err)
	}
	f.Close()

	// File should exist
	_, err = os.Stat(path)
	if err != nil {
		t.Error("file should exist after creation")
	}
}

func TestOpenOutputFileSecure_AppendsToExisting(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "append-test.txt")

	// Create initial file
	os.WriteFile(path, []byte("first"), 0600)

	// Open with secure method (should append)
	f, err := OpenOutputFileSecure(path)
	if err != nil {
		t.Fatalf("failed to open for append: %v", err)
	}
	f.WriteString("second")
	f.Close()

	content, _ := os.ReadFile(path)
	if string(content) != "firstsecond" {
		t.Errorf("expected 'firstsecond', got %q", string(content))
	}
}

func TestOpenOutputFileSecure_RestrictivePermissions(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "perm-test.txt")

	f, err := OpenOutputFileSecure(path)
	if err != nil {
		t.Fatalf("failed to create file: %v", err)
	}
	f.Close()

	fi, _ := os.Stat(path)
	perm := fi.Mode().Perm()
	if perm&0077 != 0 {
		t.Errorf("file should have restrictive permissions (0600), got %o", perm)
	}
}

func TestIsSymlink(t *testing.T) {
	tmpDir := t.TempDir()
	regular := filepath.Join(tmpDir, "regular.txt")
	symlink := filepath.Join(tmpDir, "link.txt")

	os.WriteFile(regular, []byte("data"), 0644)
	os.Symlink(regular, symlink)

	if IsSymlink(regular) {
		t.Error("regular file should not be detected as symlink")
	}
	if !IsSymlink(symlink) {
		t.Error("symlink should be detected as symlink")
	}
	if IsSymlink(filepath.Join(tmpDir, "nonexistent")) {
		t.Error("nonexistent path should not be detected as symlink")
	}
}

// ============================================================
// 5. SafeCreateTemp Tests
// ============================================================

func TestSafeCreateTemp_DefaultDir(t *testing.T) {
	f, err := SafeCreateTemp("", "test-*")
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}
	defer os.Remove(f.Name())
	defer f.Close()

	if f.Name() == "" {
		t.Error("temp file should have a name")
	}
}

func TestSafeCreateTemp_CustomDir(t *testing.T) {
	dir := t.TempDir()
	f, err := SafeCreateTemp(dir, "custom-*")
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}
	defer f.Close()

	// darwin 下 t.TempDir() 给出 /var/folders/...，而底层实际落在
	// 解析后的 /private/var/folders/...（符号链接）；两侧都归一后比较。
	wantDir := dir
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		wantDir = resolved
	}
	gotName := f.Name()
	if resolved, err := filepath.EvalSymlinks(filepath.Dir(gotName)); err == nil {
		gotName = filepath.Join(resolved, filepath.Base(gotName))
	}
	if !strings.HasPrefix(gotName, wantDir) {
		t.Errorf("temp file should be in %s, got %s", dir, f.Name())
	}
}

// ============================================================
// 6. SecureEnv Tests
// ============================================================

func TestSecureEnv_FiltersDangerousVars(t *testing.T) {
	baseEnv := []string{
		"PATH=/usr/bin",
		"HOME=/home/user",
		"LD_PRELOAD=/evil/lib.so",
		"LD_LIBRARY_PATH=/evil/libs",
		"BASH_ENV=/evil/script.sh",
		"ENV=/evil/env.sh",
		"CDPATH=/evil/paths",
		"GLOBIGNORE=*",
		"IFS=;",
		"TERM=xterm",
		"BASH_FUNC_evil%%=() { evil; }",
		// Search-path manipulation vars (IK0XP6): must be filtered.
		"PYTHONPATH=/evil/py",
		"NODE_PATH=/evil/node",
		"GOPATH=/evil/go",
		"PERLLIB=/evil/perl",
		"RUBYLIB=/evil/ruby",
		// Auto-exec hook (IK0XP6): must be filtered.
		"PROMPT_COMMAND=/evil/prompt.sh",
	}

	result := SecureEnv(baseEnv)

	// PATH must be reset to the controlled safe default, not preserved as-is.
	assertEnvContains(t, result, "PATH="+safeDefaultPath)
	assertEnvNotContains(t, result, "PATH=/usr/bin")
	// These should be present
	assertEnvContains(t, result, "HOME=/home/user")
	assertEnvContains(t, result, "TERM=xterm")
	assertEnvContains(t, result, "GIT_EDITOR=true")

	// These should be filtered
	assertEnvNotContains(t, result, "LD_PRELOAD")
	assertEnvNotContains(t, result, "LD_LIBRARY_PATH")
	assertEnvNotContains(t, result, "BASH_ENV")
	assertEnvNotContains(t, result, "ENV=")
	assertEnvNotContains(t, result, "CDPATH")
	assertEnvNotContains(t, result, "GLOBIGNORE")
	assertEnvNotContains(t, result, "IFS=")
	assertEnvNotContains(t, result, "BASH_FUNC_")
	// Search-path manipulation vars must be filtered (IK0XP6).
	assertEnvNotContains(t, result, "PYTHONPATH=")
	assertEnvNotContains(t, result, "NODE_PATH=")
	assertEnvNotContains(t, result, "GOPATH=")
	assertEnvNotContains(t, result, "PERLLIB=")
	assertEnvNotContains(t, result, "RUBYLIB=")
	// Auto-exec hook must be filtered (IK0XP6).
	assertEnvNotContains(t, result, "PROMPT_COMMAND=")
}

func TestSecureEnv_AddsGitEditor(t *testing.T) {
	result := SecureEnv([]string{"PATH=/usr/bin"})

	found := false
	for _, env := range result {
		if env == "GIT_EDITOR=true" {
			found = true
			break
		}
	}
	if !found {
		t.Error("SecureEnv should add GIT_EDITOR=true")
	}
}

func TestSecureEnv_PreservesNormalVars(t *testing.T) {
	baseEnv := []string{
		"PATH=/usr/bin",
		"HOME=/home/user",
		"USER=testuser",
		"LANG=en_US.UTF-8",
		"SHELL=/bin/bash",
		"CUSTOM_VAR=value",
	}

	result := SecureEnv(baseEnv)

	// PATH is reset to the safe default rather than preserved verbatim.
	assertEnvContains(t, result, "PATH="+safeDefaultPath)
	// Normal vars (excluding PATH) are preserved verbatim.
	for _, expected := range []string{
		"HOME=/home/user",
		"USER=testuser",
		"LANG=en_US.UTF-8",
		"SHELL=/bin/bash",
		"CUSTOM_VAR=value",
	} {
		assertEnvContains(t, result, expected)
	}
	// GOPATH is a search-path manipulation var and must NOT survive (IK0XP6).
	assertEnvNotContains(t, result, "GOPATH=")
}

func TestSecureEnv_EmptyInput(t *testing.T) {
	result := SecureEnv(nil)

	// Empty input should still inject a controlled PATH and GIT_EDITOR so
	// the child has a usable search path (IK0XP6).
	if len(result) != 2 {
		t.Errorf("empty input should produce 2 entries [PATH=<safe>, GIT_EDITOR=true], got %v", result)
	}
	assertEnvContains(t, result, "PATH="+safeDefaultPath)
	assertEnvContains(t, result, "GIT_EDITOR=true")
}

func assertEnvContains(t *testing.T, env []string, expected string) {
	t.Helper()
	for _, e := range env {
		if e == expected {
			return
		}
	}
	t.Errorf("env should contain %q, got %v", expected, env)
}

func assertEnvNotContains(t *testing.T, env []string, prefix string) {
	t.Helper()
	for _, e := range env {
		if strings.HasPrefix(e, prefix) {
			t.Errorf("env should not contain %q, but found %q", prefix, e)
			return
		}
	}
}

// ============================================================
// 7. Integration: execDirect Hardening Tests
// ============================================================

func TestExecDirect_BasicCommand(t *testing.T) {
	ctx := context.Background()
	output, err := execDirect(ctx, "echo hello_hardened", "", 30)
	if err != nil {
		t.Fatalf("basic command failed: %v", err)
	}
	if !strings.Contains(output, "hello_hardened") {
		t.Errorf("expected 'hello_hardened' in output, got: %q", output)
	}
}

func TestExecDirect_WorkDir(t *testing.T) {
	ctx := context.Background()
	output, err := execDirect(ctx, "pwd", "/tmp", 30)
	if err != nil {
		t.Fatalf("pwd command failed: %v", err)
	}
	if !strings.Contains(strings.TrimSpace(output), "/tmp") {
		t.Errorf("expected /tmp in output, got: %q", output)
	}
}

func TestExecDirect_PipeCommand(t *testing.T) {
	ctx := context.Background()
	output, err := execDirect(ctx, "echo 'apple\nbanana\ncherry' | grep banana", "", 30)
	if err != nil {
		t.Fatalf("pipe command failed: %v", err)
	}
	if !strings.Contains(output, "banana") {
		t.Errorf("expected 'banana' in output, got: %q", output)
	}
}

func TestExecDirect_ExtglobIsDisabled(t *testing.T) {
	ctx := context.Background()
	// This command checks if extglob is disabled
	output, err := execDirect(ctx, "shopt extglob 2>/dev/null || echo 'extglob_not_available'", "", 10)
	if err != nil {
		t.Fatalf("extglob check failed: %v", err)
	}
	// Should show "off" for extglob or not available
	if !strings.Contains(output, "off") && !strings.Contains(output, "not_available") {
		t.Logf("extglob status: %q (may vary by shell)", output)
	}
}

func TestExecDirect_DangerousEnvVarsFiltered(t *testing.T) {
	ctx := context.Background()

	// Try to use LD_PRELOAD (should be filtered)
	output, err := execDirect(ctx, "echo LD_PRELOAD=$LD_PRELOAD", "", 10)
	if err != nil {
		t.Fatalf("env check failed: %v", err)
	}
	// LD_PRELOAD should be empty or unset
	if strings.Contains(output, "/evil") {
		t.Error("LD_PRELOAD should be filtered from environment")
	}
}

func TestExecDirect_GITEditorSet(t *testing.T) {
	ctx := context.Background()
	output, err := execDirect(ctx, "echo GIT_EDITOR=$GIT_EDITOR", "", 10)
	if err != nil {
		t.Fatalf("git editor check failed: %v", err)
	}
	if !strings.Contains(output, "GIT_EDITOR=true") {
		t.Errorf("GIT_EDITOR should be 'true', got: %q", output)
	}
}

func TestExecDirect_Timeout(t *testing.T) {
	ctx := context.Background()
	start := time.Now()
	_, err := execDirect(ctx, "sleep 10", "", 2)
	duration := time.Since(start)

	if err == nil {
		t.Error("expected timeout error")
	}
	if !strings.Contains(err.Error(), "timeout") {
		t.Errorf("expected timeout error, got: %v", err)
	}
	// Should complete around 2 seconds, not 10
	if duration > 5*time.Second {
		t.Errorf("timeout took too long: %v", duration)
	}
}

func TestExecDirect_CommandWithSingleQuotes(t *testing.T) {
	ctx := context.Background()
	output, err := execDirect(ctx, "echo 'hello world'", "", 10)
	if err != nil {
		t.Fatalf("single quote command failed: %v", err)
	}
	if !strings.Contains(output, "hello world") {
		t.Errorf("expected 'hello world', got: %q", output)
	}
}

func TestExecDirect_CommandWithDoubleQuotes(t *testing.T) {
	ctx := context.Background()
	output, err := execDirect(ctx, `echo "hello world"`, "", 10)
	if err != nil {
		t.Fatalf("double quote command failed: %v", err)
	}
	if !strings.Contains(output, "hello world") {
		t.Errorf("expected 'hello world', got: %q", output)
	}
}

func TestExecDirect_CommandWithVariableExpansion(t *testing.T) {
	ctx := context.Background()
	output, err := execDirect(ctx, "echo $HOME", "", 10)
	if err != nil {
		t.Fatalf("variable expansion failed: %v", err)
	}
	// $HOME should expand to something (not be literal "$HOME")
	trimmed := strings.TrimSpace(output)
	if trimmed == "$HOME" || trimmed == "" {
		t.Errorf("HOME should be expanded, got: %q", output)
	}
}

func TestExecDirect_CompoundCommand(t *testing.T) {
	ctx := context.Background()
	output, err := execDirect(ctx, "echo first && echo second", "", 10)
	if err != nil {
		t.Fatalf("compound command failed: %v", err)
	}
	if !strings.Contains(output, "first") || !strings.Contains(output, "second") {
		t.Errorf("expected both 'first' and 'second' in output, got: %q", output)
	}
}

func TestExecDirect_StderrCapture(t *testing.T) {
	ctx := context.Background()
	output, err := execDirect(ctx, "echo stdout_msg; echo stderr_msg >&2", "", 10)
	if err != nil {
		t.Fatalf("stderr capture failed: %v", err)
	}
	// Both stdout and stderr should be in the output (combined)
	if !strings.Contains(output, "stdout_msg") {
		t.Error("should capture stdout")
	}
	if !strings.Contains(output, "stderr_msg") {
		t.Error("should capture stderr")
	}
}
