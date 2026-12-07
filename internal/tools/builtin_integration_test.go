package tools

import (
	"context"
	"strings"
	"testing"
)

// TestCommandExecTool_RealWorldScenarios tests command execution with real-world examples
func TestCommandExecTool_RealWorldScenarios(t *testing.T) {
	tool := CommandExecTool()
	ctx := context.Background()

	t.Run("GitVersion", func(t *testing.T) {
		// This is the actual scenario reported in the issue
		// LLM might pass "git --version" as a single command string
		params := map[string]interface{}{
			"command": "git --version",
		}

		result, err := tool.Handler(ctx, params)
		if err != nil {
			t.Fatalf("Failed to execute 'git --version': %v", err)
		}

		if !strings.Contains(strings.ToLower(result), "git version") {
			t.Errorf("Expected git version output, got: %s", result)
		}
		t.Logf("Git version: %s", strings.TrimSpace(result))
	})

	t.Run("LsWithFlags", func(t *testing.T) {
		// Another common scenario: ls -la
		params := map[string]interface{}{
			"command": "ls -la /tmp",
		}

		result, err := tool.Handler(ctx, params)
		if err != nil {
			t.Fatalf("Failed to execute 'ls -la /tmp': %v", err)
		}

		// Should list files in /tmp
		if result == "" {
			t.Error("Expected non-empty output from ls")
		}
		t.Logf("Output length: %d bytes", len(result))
	})

	t.Run("EchoMultipleArgs", func(t *testing.T) {
		// Test with multiple arguments in command string
		params := map[string]interface{}{
			"command": "echo hello world from test",
		}

		result, err := tool.Handler(ctx, params)
		if err != nil {
			t.Fatalf("Failed to execute echo: %v", err)
		}

		expected := "hello world from test"
		actual := strings.TrimSpace(result)
		if actual != expected {
			t.Errorf("Expected '%s', got '%s'", expected, actual)
		}
	})

	t.Run("WhichCommand", func(t *testing.T) {
		// Test 'which git' - another common use case
		params := map[string]interface{}{
			"command": "which git",
		}

		result, err := tool.Handler(ctx, params)
		if err != nil {
			t.Fatalf("Failed to execute 'which git': %v", err)
		}

		result = strings.TrimSpace(result)
		if !strings.Contains(result, "git") && !strings.Contains(result, "/") {
			t.Errorf("Expected path to git, got: %s", result)
		}
		t.Logf("Git location: %s", result)
	})
}

// TestCommandExecTool_BackwardCompatibility ensures that the old way still works
func TestCommandExecTool_BackwardCompatibility(t *testing.T) {
	tool := CommandExecTool()
	ctx := context.Background()

	t.Run("CommandWithArgs", func(t *testing.T) {
		// Command with arguments in a single string
		params := map[string]interface{}{
			"command": "echo hello world",
		}

		result, err := tool.Handler(ctx, params)
		if err != nil {
			t.Fatalf("Failed: %v", err)
		}

		expected := "hello world"
		actual := strings.TrimSpace(result)
		if actual != expected {
			t.Errorf("Expected '%s', got '%s'", expected, actual)
		}
	})

	t.Run("SimpleCommand", func(t *testing.T) {
		// Simple command without args
		params := map[string]interface{}{
			"command": "pwd",
		}

		result, err := tool.Handler(ctx, params)
		if err != nil {
			t.Fatalf("Failed: %v", err)
		}

		// Should return a valid path
		result = strings.TrimSpace(result)
		if !strings.HasPrefix(result, "/") {
			t.Errorf("Expected absolute path, got: %s", result)
		}
	})
}

// TestCommandExecTool_EdgeCases tests edge cases and special scenarios
func TestCommandExecTool_EdgeCases(t *testing.T) {
	tool := CommandExecTool()
	ctx := context.Background()

	t.Run("CommandWithQuotes", func(t *testing.T) {
		// Command with quoted arguments
		params := map[string]interface{}{
			"command": "echo 'hello world'",
		}

		result, err := tool.Handler(ctx, params)
		if err != nil {
			t.Fatalf("Failed with quoted args: %v", err)
		}

		// The shell won't interpret quotes when using exec.Command
		// so we expect 'hello and world' as separate words
		t.Logf("Output with quotes: %s", result)
	})

	t.Run("CommandWithMultipleSpaces", func(t *testing.T) {
		// Command with multiple spaces between args
		params := map[string]interface{}{
			"command": "echo   hello    world",
		}

		result, err := tool.Handler(ctx, params)
		if err != nil {
			t.Fatalf("Failed with multiple spaces: %v", err)
		}

		// strings.Fields handles multiple spaces correctly
		actual := strings.TrimSpace(result)
		if !strings.Contains(actual, "hello") || !strings.Contains(actual, "world") {
			t.Errorf("Expected 'hello' and 'world' in output, got: %s", actual)
		}
	})

	t.Run("SingleWordCommand", func(t *testing.T) {
		// Single command without any arguments
		params := map[string]interface{}{
			"command": "pwd",
		}

		result, err := tool.Handler(ctx, params)
		if err != nil {
			t.Fatalf("Failed with single word command: %v", err)
		}

		result = strings.TrimSpace(result)
		if result == "" {
			t.Error("Expected non-empty output")
		}
	})
}
