package tools

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// KillProcessGroup kills an entire process group (the process and all its
// children). This is critical for shell command execution because:
//   - A shell command like "sleep 100 | cat" spawns multiple child processes
//   - Killing only the parent shell leaves orphaned children running
//
// The process must have been started with SysProcAttr.Setpgid = true
// for process group killing to work correctly.
func KillProcessGroup(cmd *exec.Cmd, signal syscall.Signal) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}

	pid := cmd.Process.Pid
	if pid <= 0 {
		return nil
	}

	// Try killing the entire process group (negative PID)
	pgid, err := syscall.Getpgid(pid)
	if err == nil && pgid > 0 {
		// Kill the process group
		if killErr := syscall.Kill(-pgid, signal); killErr != nil {
			// Process group may already be dead — try killing just the process
			return cmd.Process.Signal(signal)
		}
		return nil
	}

	// Fallback: kill only the process
	return cmd.Process.Signal(signal)
}

// KillProcessTree attempts to kill a process and all its descendant processes.
// It uses /proc filesystem to find children, then kills them bottom-up.
// This is a more robust alternative to KillProcessGroup for cases where
// process group IDs don't align (e.g., when children create new process groups).
func KillProcessTree(pid int, signal syscall.Signal) error {
	if pid <= 0 {
		return nil
	}

	// Collect all descendant PIDs first (depth-first)
	descendants := collectDescendants(pid)

	// Kill children first (bottom-up), then the parent
	for i := len(descendants) - 1; i >= 0; i-- {
		syscall.Kill(descendants[i], signal)
	}

	// Finally kill the target process itself
	return syscall.Kill(pid, signal)
}

// collectDescendants finds all descendant processes of the given PID
// by reading /proc/<pid>/task/<tid>/children (Linux-specific).
func collectDescendants(pid int) []int {
	var result []int
	var collect func(p int)

	collect = func(p int) {
		children := getChildPIDs(p)
		for _, child := range children {
			result = append(result, child)
			collect(child) // recurse
		}
	}

	collect(pid)
	return result
}

// getChildPIDs reads the child PIDs of a process from /proc.
func getChildPIDs(pid int) []int {
	// Method 1: Read /proc/<pid>/task/<tid>/children (fast, Linux 3.5+)
	childrenPath := fmt.Sprintf("/proc/%d/task/%d/children", pid, pid)
	data, err := os.ReadFile(childrenPath)
	if err == nil {
		return parseSpaceSeparatedPIDs(string(data))
	}

	// Method 2: Scan /proc for processes whose PPID matches (slower, universal)
	return scanProcForChildren(pid)
}

// parseSpaceSeparatedPIDs parses a space-separated list of PIDs.
func parseSpaceSeparatedPIDs(s string) []int {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}

	fields := strings.Fields(s)
	pids := make([]int, 0, len(fields))
	for _, f := range fields {
		if pid, err := strconv.Atoi(f); err == nil && pid > 0 {
			pids = append(pids, pid)
		}
	}
	return pids
}

// scanProcForChildren scans /proc to find processes whose PPID matches.
func scanProcForChildren(ppid int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}

	ppidStr := strconv.Itoa(ppid)
	var children []int

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}

		// Read /proc/<pid>/stat to get PPID (field 4)
		statPath := fmt.Sprintf("/proc/%d/stat", pid)
		data, err := os.ReadFile(statPath)
		if err != nil {
			continue
		}

		// Format: <pid> (<comm>) <state> <ppid> ...
		// We need to skip past the comm field which can contain spaces and parens
		stat := string(data)
		closeParenIdx := strings.LastIndex(stat, ")")
		if closeParenIdx < 0 || closeParenIdx+2 >= len(stat) {
			continue
		}

		// After ") " comes: state ppid ...
		rest := stat[closeParenIdx+2:]
		fields := strings.Fields(rest)
		if len(fields) < 2 {
			continue
		}

		if fields[1] == ppidStr {
			children = append(children, pid)
		}
	}

	return children
}
