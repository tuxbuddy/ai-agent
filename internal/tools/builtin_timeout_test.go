package tools

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestCommandExecTool_Timeout tests command timeout functionality
func TestCommandExecTool_Timeout(t *testing.T) {
	tool := CommandExecTool()
	ctx := context.Background()

	tests := []struct {
		name           string
		params         map[string]interface{}
		expectTimeout  bool
		expectError    bool
		minDuration    time.Duration
		maxDuration    time.Duration
	}{
		{
			name: "Command completes within default timeout",
			params: map[string]interface{}{
				"command": "echo hello",
			},
			expectTimeout: false,
			expectError:   false,
			maxDuration:   2 * time.Second,
		},
		// Note: we deliberately do NOT test "hits the default timeout" here —
		// the default is 120s (Phase 6), so doing so
		// would make the suite take >2 minutes. Custom-timeout cases below
		// exercise the same code path with a small value.
		{
			name: "Command times out with custom 2s timeout",
			params: map[string]interface{}{
				"command": "sleep 5",
				"timeout": 2,
			},
			expectTimeout: true,
			expectError:   true,
			minDuration:   1 * time.Second,
			maxDuration:   3 * time.Second,
		},
		{
			name: "Custom timeout allows longer execution",
			params: map[string]interface{}{
				"command": "sleep 3",
				"timeout": 10,
			},
			expectTimeout: false,
			expectError:   false,
			minDuration:   3 * time.Second,
			maxDuration:   4 * time.Second,
		},
		{
			name: "Timeout capped at the hard maximum",
			params: map[string]interface{}{
				"command": "echo test",
				"timeout": 100000, // Way above cap; should be clamped silently
			},
			expectTimeout: false,
			expectError:   false,
			maxDuration:   2 * time.Second, // Echo is fast
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start := time.Now()
			result, err := tool.Handler(ctx, tt.params)
			duration := time.Since(start)

			// Check error expectation
			if tt.expectError && err == nil {
				t.Error("Expected error, got nil")
			}
			if !tt.expectError && err != nil {
				t.Errorf("Expected no error, got: %v", err)
			}

			// Check timeout-specific error
			if tt.expectTimeout {
				if err == nil {
					t.Error("Expected timeout error, got nil")
				} else if !strings.Contains(err.Error(), "timeout") {
					t.Errorf("Expected timeout error, got: %v", err)
				}
			}

			// Check duration bounds
			if tt.minDuration > 0 && duration < tt.minDuration {
				t.Errorf("Command completed too quickly: %v < %v", duration, tt.minDuration)
			}
			if tt.maxDuration > 0 && duration > tt.maxDuration {
				t.Errorf("Command took too long: %v > %v", duration, tt.maxDuration)
			}

			// For successful commands, check result (except sleep which has no output)
			if !tt.expectError && !strings.Contains(tt.params["command"].(string), "sleep") && result == "" {
				t.Error("Expected non-empty result for successful command")
			}

			t.Logf("Duration: %v, Result: %q, Error: %v", duration, result, err)
		})
	}
}

// TestCommandExecTool_ContextCancellation tests that command respects context cancellation
func TestCommandExecTool_ContextCancellation(t *testing.T) {
	tool := CommandExecTool()

	// Create a context that we'll cancel after 1 second
	ctx, cancel := context.WithCancel(context.Background())
	
	// Cancel after 1 second
	go func() {
		time.Sleep(1 * time.Second)
		cancel()
	}()

	params := map[string]interface{}{
		"command": "sleep 10",
		"timeout": 30, // Set high timeout, but context will cancel first
	}

	start := time.Now()
	_, err := tool.Handler(ctx, params)
	duration := time.Since(start)

	if err == nil {
		t.Error("Expected error from context cancellation")
	}

	// Should complete close to 1 second (when context was cancelled)
	if duration < 900*time.Millisecond || duration > 1500*time.Millisecond {
		t.Errorf("Expected duration around 1s, got: %v", duration)
	}

	t.Logf("Command cancelled after %v", duration)
}

// TestCommandExecTool_ZeroTimeout tests that zero/negative timeout uses default
func TestCommandExecTool_ZeroTimeout(t *testing.T) {
	tool := CommandExecTool()
	ctx := context.Background()

	tests := []struct {
		name    string
		timeout int
	}{
		{"Zero timeout", 0},
		{"Negative timeout", -5},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]interface{}{
				"command": "echo test",
				"timeout": tt.timeout,
			}

			// Should succeed with default timeout
			result, err := tool.Handler(ctx, params)
			if err != nil {
				t.Errorf("Expected success with default timeout, got error: %v", err)
			}
			if result == "" {
				t.Error("Expected non-empty result")
			}
		})
	}
}

// TestCommandExecTool_QuickCommands tests that common quick commands work
func TestCommandExecTool_QuickCommands(t *testing.T) {
	tool := CommandExecTool()
	ctx := context.Background()

	tests := []struct {
		name    string
		command string
	}{
		{"Echo", "echo hello"},
		{"PWD", "pwd"},
		{"Date", "date"},
		{"Which", "which sh"},
		{"Env var", "echo $HOME"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]interface{}{
				"command": tt.command,
			}

			start := time.Now()
			result, err := tool.Handler(ctx, params)
			duration := time.Since(start)

			if err != nil {
				t.Errorf("Command failed: %v", err)
			}
			if result == "" {
				t.Error("Expected non-empty result")
			}

			// All these commands should complete within 2 seconds
			if duration > 2*time.Second {
				t.Errorf("Command took too long: %v", duration)
			}

			t.Logf("Command: %s, Duration: %v, Result length: %d", tt.command, duration, len(result))
		})
	}
}
