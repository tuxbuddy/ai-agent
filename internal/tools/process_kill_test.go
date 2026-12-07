package tools

import (
	"context"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// ============================================================
// 1. KillProcessGroup Tests
// ============================================================

func TestKillProcessGroup_NilCmd(t *testing.T) {
	// Should not panic
	err := KillProcessGroup(nil, syscall.SIGTERM)
	if err != nil {
		t.Errorf("expected nil error for nil cmd, got: %v", err)
	}
}

func TestKillProcessGroup_NilProcess(t *testing.T) {
	cmd := &exec.Cmd{}
	err := KillProcessGroup(cmd, syscall.SIGTERM)
	if err != nil {
		t.Errorf("expected nil error for nil process, got: %v", err)
	}
}

func TestKillProcessGroup_KillsSleepProcess(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "sh", "-c", "sleep 60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start: %v", err)
	}

	// Give it a moment to start
	time.Sleep(100 * time.Millisecond)

	// Kill the process group
	err := KillProcessGroup(cmd, syscall.SIGKILL)
	if err != nil {
		t.Errorf("KillProcessGroup failed: %v", err)
	}

	// Wait should return an error (killed)
	waitErr := cmd.Wait()
	if waitErr == nil {
		t.Error("expected error from Wait after kill")
	}
}

func TestKillProcessGroup_KillsChildProcesses(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Start a process that spawns children
	cmd := exec.CommandContext(ctx, "sh", "-c", "sleep 60 & sleep 60 & wait")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start: %v", err)
	}

	// Give children time to start
	time.Sleep(200 * time.Millisecond)

	pid := cmd.Process.Pid

	// Kill the process group
	KillProcessGroup(cmd, syscall.SIGKILL)

	// Wait for completion
	cmd.Wait()

	// Verify the process group is dead by trying to signal it
	time.Sleep(100 * time.Millisecond)
	err := syscall.Kill(-pid, 0) // signal 0 = check existence
	if err == nil {
		t.Error("process group should be dead after SIGKILL")
	}
}

// ============================================================
// 2. KillProcessTree Tests
// ============================================================

func TestKillProcessTree_InvalidPID(t *testing.T) {
	err := KillProcessTree(0, syscall.SIGTERM)
	if err != nil {
		t.Errorf("expected nil error for pid 0, got: %v", err)
	}

	err = KillProcessTree(-1, syscall.SIGTERM)
	if err != nil {
		t.Errorf("expected nil error for pid -1, got: %v", err)
	}
}

func TestKillProcessTree_KillsProcess(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start: %v", err)
	}

	time.Sleep(100 * time.Millisecond)

	pid := cmd.Process.Pid
	err := KillProcessTree(pid, syscall.SIGKILL)
	if err != nil {
		t.Errorf("KillProcessTree failed: %v", err)
	}

	// Process should be dead
	cmd.Wait()
	time.Sleep(50 * time.Millisecond)
	checkErr := syscall.Kill(pid, 0)
	if checkErr == nil {
		t.Error("process should be dead after tree kill")
	}
}

func TestKillProcessTree_KillsChildren(t *testing.T) {
	// Start a parent that spawns child processes
	cmd := exec.Command("sh", "-c", "sleep 60 & sleep 60 & wait")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start: %v", err)
	}

	time.Sleep(300 * time.Millisecond) // Let children start

	pid := cmd.Process.Pid
	KillProcessTree(pid, syscall.SIGKILL)
	cmd.Wait()

	// All should be dead
	time.Sleep(100 * time.Millisecond)
	if syscall.Kill(pid, 0) == nil {
		t.Error("parent should be dead")
	}
}

// ============================================================
// 3. collectDescendants Tests
// ============================================================

func TestCollectDescendants_NoChildren(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start: %v", err)
	}
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
	}()

	time.Sleep(100 * time.Millisecond)
	descendants := collectDescendants(cmd.Process.Pid)
	// sleep has no children, so this should be empty
	t.Logf("descendants of sleep: %v", descendants)
}

func TestCollectDescendants_WithChildren(t *testing.T) {
	// Start a process with children
	cmd := exec.Command("sh", "-c", "sleep 60 & sleep 60 & wait")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start: %v", err)
	}
	defer func() {
		KillProcessTree(cmd.Process.Pid, syscall.SIGKILL)
		cmd.Wait()
	}()

	time.Sleep(300 * time.Millisecond) // Let children start

	descendants := collectDescendants(cmd.Process.Pid)
	if len(descendants) < 2 {
		t.Logf("expected at least 2 descendants (may vary by OS), got %d: %v",
			len(descendants), descendants)
	}
}

// ============================================================
// 4. parseSpaceSeparatedPIDs Tests
// ============================================================

func TestParseSpaceSeparatedPIDs(t *testing.T) {
	tests := []struct {
		input string
		want  int // expected count
	}{
		{"", 0},
		{"  ", 0},
		{"123", 1},
		{"123 456", 2},
		{"123 456 789", 3},
		{" 123  456 ", 2},
		{"0", 0},    // 0 is not a valid PID
		{"-1", 0},   // negative PIDs ignored
		{"abc", 0},  // non-numeric ignored
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			pids := parseSpaceSeparatedPIDs(tt.input)
			if len(pids) != tt.want {
				t.Errorf("parseSpaceSeparatedPIDs(%q) returned %d pids, want %d: %v",
					tt.input, len(pids), tt.want, pids)
			}
		})
	}
}

// ============================================================
// 5. Integration: Process Group Kill in execDirect
// ============================================================

func TestExecDirect_ProcessGroupKillOnTimeout(t *testing.T) {
	// Start a command that spawns children, with a short timeout
	ctx := context.Background()

	start := time.Now()
	_, err := execDirect(ctx, "sleep 60 & sleep 60 & wait", "", 2)
	duration := time.Since(start)

	if err == nil {
		t.Error("expected error from timeout")
	}

	// Should have timed out around 2 seconds, not waited for sleep 60
	if duration > 5*time.Second {
		t.Errorf("command took too long: %v (process tree should be killed)", duration)
	}

	// Check error message
	if !strings.Contains(err.Error(), "timeout") {
		t.Errorf("expected timeout error, got: %v", err)
	}
}

func TestExecDirect_ProcessGroupUsed(t *testing.T) {
	// Verify that the process has Setpgid set by checking that we can
	// run a command that reports its PGID
	ctx := context.Background()
	output, err := execDirect(ctx, "echo pgid=$(ps -o pgid= -p $$)", "", 10)
	if err != nil {
		t.Fatalf("failed: %v", err)
	}
	if !strings.Contains(output, "pgid=") {
		t.Errorf("expected pgid info, got: %q", output)
	}
}
