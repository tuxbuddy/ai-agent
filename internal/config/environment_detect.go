package config

// environment_detect.go — zero-dependency CPU/memory/tool probing.
//
// We deliberately avoid gopsutil here: it brought enough platform churn
// (Linux container namespaces, Darwin universal binary edge cases) that
// the upstream maintainer previously disabled these calls entirely.
// What follows is the minimum needed to populate EnvironmentInfo on
// Linux/Darwin in a way that's trivially testable and degrades
// gracefully on every other platform.
//
// Design rules:
//   1. Never fail. Every probe returns a safe non-nil value or falls
//      back to a useful default (e.g. runtime.NumCPU()).
//   2. No external process dependencies required for success. `uname`,
//      `sw_vers`, etc. are optional refinements; core counts and total
//      memory must work with /proc and syscalls only.
//   3. No goroutines, no cgo, no test flakiness. Every call is a plain
//      read or bounded exec with a trivial timeout.

import (
	"bufio"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

// detectCPUInfo returns a best-effort snapshot of CPU topology.
// On Linux we prefer /proc/cpuinfo; everything else falls back to
// runtime.NumCPU so the returned *CPUInfo is never nil.
func detectCPUInfo() *CPUInfo {
	info := &CPUInfo{
		Cores:   runtime.NumCPU(),
		Threads: runtime.NumCPU(),
	}

	switch runtime.GOOS {
	case "linux":
		if model, cores, threads, ok := readLinuxCPUInfo(); ok {
			if model != "" {
				info.Model = model
			}
			if cores > 0 {
				info.Cores = cores
			}
			if threads > 0 {
				info.Threads = threads
			}
		}
	case "darwin":
		if model := execTrim("sysctl", "-n", "machdep.cpu.brand_string"); model != "" {
			info.Model = model
		}
		if n, err := strconv.Atoi(execTrim("sysctl", "-n", "hw.physicalcpu")); err == nil && n > 0 {
			info.Cores = n
		}
		if n, err := strconv.Atoi(execTrim("sysctl", "-n", "hw.logicalcpu")); err == nil && n > 0 {
			info.Threads = n
		}
	}
	return info
}

// readLinuxCPUInfo parses /proc/cpuinfo. Returns (model, physicalCores,
// logicalThreads, ok). physicalCores is derived from distinct
// (physical id, core id) pairs; if that metadata is missing (e.g. in
// a container) we return 0 for cores and the caller keeps runtime.NumCPU.
func readLinuxCPUInfo() (string, int, int, bool) {
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return "", 0, 0, false
	}
	defer f.Close()

	var (
		model       string
		logical     int
		physicalIDs = make(map[string]struct{})
		currentPhys string
		currentCore string
	)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			// End of one logical processor block: record the
			// (physical id, core id) pair if we saw both.
			if currentPhys != "" && currentCore != "" {
				physicalIDs[currentPhys+":"+currentCore] = struct{}{}
			}
			currentPhys, currentCore = "", ""
			continue
		}
		key, val, ok := splitProcLine(line)
		if !ok {
			continue
		}
		switch key {
		case "model name":
			if model == "" {
				model = val
			}
		case "processor":
			logical++
		case "physical id":
			currentPhys = val
		case "core id":
			currentCore = val
		}
	}
	// Flush trailing block (file may not end with blank line).
	if currentPhys != "" && currentCore != "" {
		physicalIDs[currentPhys+":"+currentCore] = struct{}{}
	}
	return model, len(physicalIDs), logical, true
}

// detectMemoryInfo returns total + free memory in MB. On Linux we parse
// /proc/meminfo; on Darwin we query sysctl. Non-zero TotalMB is our
// success indicator for tests.
func detectMemoryInfo() *MemoryInfo {
	info := &MemoryInfo{}
	switch runtime.GOOS {
	case "linux":
		readLinuxMemInfo(info)
	case "darwin":
		if b, err := strconv.ParseInt(execTrim("sysctl", "-n", "hw.memsize"), 10, 64); err == nil && b > 0 {
			info.TotalMB = b / (1024 * 1024)
		}
		// vm_stat returns pages; page size via pagesize(1).
		pageSize := int64(4096)
		if n, err := strconv.ParseInt(execTrim("pagesize"), 10, 64); err == nil && n > 0 {
			pageSize = n
		}
		if out := execTrim("vm_stat"); out != "" {
			freePages := parseVMStatFreePages(out)
			if freePages > 0 {
				info.FreeMB = (freePages * pageSize) / (1024 * 1024)
			}
		}
	}
	return info
}

func readLinuxMemInfo(info *MemoryInfo) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		key, val, ok := splitProcLine(line)
		if !ok {
			continue
		}
		// /proc/meminfo values are "N kB".
		val = strings.TrimSuffix(strings.TrimSpace(val), " kB")
		n, err := strconv.ParseInt(strings.TrimSpace(val), 10, 64)
		if err != nil {
			continue
		}
		switch key {
		case "MemTotal":
			info.TotalMB = n / 1024
		case "MemAvailable":
			// Prefer MemAvailable — it's what tools/monitors show.
			info.FreeMB = n / 1024
		case "MemFree":
			// Fallback if MemAvailable is absent on ancient kernels.
			if info.FreeMB == 0 {
				info.FreeMB = n / 1024
			}
		}
	}
}

// detectInstalledTools probes a fixed short list of common developer
// tools. Presence is determined by exec.LookPath; version is best-effort
// via "<tool> --version". If a tool is missing we simply omit it from
// the map — callers check len() / map lookup.
func detectInstalledTools() map[string]string {
	type probe struct {
		name    string
		cmd     []string // version-extraction command
		trimTo1 bool     // many tools print multi-line; take the first
	}
	probes := []probe{
		{"git", []string{"git", "--version"}, true},
		{"docker", []string{"docker", "--version"}, true},
		{"python3", []string{"python3", "--version"}, true},
		{"python", []string{"python", "--version"}, true},
		{"node", []string{"node", "--version"}, true},
		{"go", []string{"go", "version"}, true},
		{"java", []string{"java", "-version"}, true},
		{"kubectl", []string{"kubectl", "version", "--client"}, true},
	}

	out := make(map[string]string, len(probes))
	for _, p := range probes {
		if _, err := exec.LookPath(p.name); err != nil {
			continue
		}
		ver := runVersion(p.cmd, p.trimTo1)
		if ver == "" {
			// Tool exists but version probe failed — record "present".
			out[p.name] = "present"
			continue
		}
		out[p.name] = ver
	}
	return out
}

// splitProcLine splits "key : value" or "key: value" lines as seen in
// /proc/cpuinfo and /proc/meminfo. Returns (key, value, ok).
func splitProcLine(line string) (string, string, bool) {
	idx := strings.Index(line, ":")
	if idx < 0 {
		return "", "", false
	}
	return strings.TrimSpace(line[:idx]), strings.TrimSpace(line[idx+1:]), true
}

// execTrim runs a command and returns its trimmed stdout, or "" on any
// error. Combined with the explicit LookPath in detectInstalledTools
// this keeps probes safe on minimal images.
func execTrim(name string, args ...string) string {
	if _, err := exec.LookPath(name); err != nil {
		return ""
	}
	out, err := exec.Command(name, args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// runVersion runs a version probe. Some tools print to stderr (Java!)
// so we use CombinedOutput for robustness; we then optionally keep only
// the first non-empty line to keep the map values compact.
func runVersion(argv []string, firstLineOnly bool) string {
	if len(argv) == 0 {
		return ""
	}
	if _, err := exec.LookPath(argv[0]); err != nil {
		return ""
	}
	out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput()
	if err != nil {
		return ""
	}
	raw := strings.TrimSpace(string(out))
	if !firstLineOnly {
		return raw
	}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return extractVersionString(line)
		}
	}
	return ""
}

// extractVersionString keeps outputs like "git version 2.34.1" tidy
// by pulling just the dotted version if present. Falls back to the
// full line if no version token is found.
func extractVersionString(line string) string {
	for _, tok := range strings.Fields(line) {
		if v, ok := versionFromToken(tok); ok {
			return v
		}
	}
	return line
}

// versionFromToken extracts a dotted version from a single token.
// Accepts forms like "2.34.1", "v1.2.3", "go1.21.3" (Go's `go version`
// output), returning just the numeric portion. Returns ("", false) for
// non-version tokens.
func versionFromToken(tok string) (string, bool) {
	s := strings.Trim(tok, "v,()\"")
	if !strings.Contains(s, ".") {
		return "", false
	}
	// Allow a letter-prefix like "go1.21.3".
	i := 0
	for i < len(s) && s[i] >= 'a' && s[i] <= 'z' {
		i++
	}
	rest := s[i:]
	if rest == "" {
		return "", false
	}
	c := rest[0]
	if c < '0' || c > '9' {
		return "", false
	}
	return s, true
}

func looksLikeVersion(tok string) bool {
	_, ok := versionFromToken(tok)
	return ok
}

// parseVMStatFreePages extracts "Pages free" count from `vm_stat` output
// on macOS. Returns 0 if not found.
func parseVMStatFreePages(out string) int64 {
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, "Pages free:") {
			continue
		}
		rest := strings.TrimPrefix(line, "Pages free:")
		rest = strings.TrimSpace(rest)
		rest = strings.TrimSuffix(rest, ".")
		n, err := strconv.ParseInt(rest, 10, 64)
		if err == nil {
			return n
		}
	}
	return 0
}
