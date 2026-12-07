package config

import (
	"strings"
	"testing"
)

// TestGetDefaultLogPath_Unified verifies the default log path matches the value
// used in configs/ai_agent/config.json (agent_log_file) and the Makefile, so
// that `make run-agent` writes to the same file `make logs` tails (issue
// IK18MY).
func TestGetDefaultLogPath_Unified(t *testing.T) {
	got := GetDefaultLogPath()
	const want = "/tmp/tuxai-agent.log"
	if got != want {
		t.Fatalf("GetDefaultLogPath() = %q, want %q", got, want)
	}
	if strings.Contains(got, "-debug.log") {
		t.Fatalf("GetDefaultLogPath() still references -debug.log: %q", got)
	}
}
