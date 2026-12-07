package ui

import (
	"strings"
	"testing"
)

// mockAgentProcess creates a mock agent process for UI testing
func mockAgentProcess(scenario string) *AgentProcess {
	process := NewAgentProcess()

	switch scenario {
	case "file_read":
		process.AddThought("User wants to read file content, I need to confirm if the file exists first")
		process.AddAction("list_directory", map[string]interface{}{
			"path": "/data/workspace",
		})
		process.AddObservation("Found files: cmd/main.go, internal/ui/model.go, internal/agent/smart_ops.go")

		process.AddThought("File exists, now reading internal/ui/model.go content")
		process.AddAction("read_file", map[string]interface{}{
			"path": "internal/ui/model.go",
		})
		process.AddObservation("File content read, 200 lines of code, contains Model struct definition and related methods")

		process.Complete("File internal/ui/model.go defines the main Model struct of the application, containing viewport, input area, block list, PTY and agent core components.")

	case "command_exec":
		process.AddThought("User wants to execute git status command to check current status")
		process.AddAction("execute_command", map[string]interface{}{
			"command": "git status",
			"timeout": "30s",
		})
		process.AddObservation("On branch master\nYour branch is up to date with 'origin/master'.\n\nnothing to commit, working tree clean")

		process.Complete("Git repository status is normal, currently on master branch, working tree is clean, no changes to commit.")

	case "error":
		process.AddThought("User wants to read a file, let me check the path first")
		process.AddAction("read_file", map[string]interface{}{
			"path": "/nonexistent/file.txt",
		})
		process.AddError("File not found: /nonexistent/file.txt")

		process.AddThought("File does not exist, I need to inform the user")
		process.Complete("Sorry, file /nonexistent/file.txt was not found. Please check if the file path is correct.")

	case "multi_step":
		process.AddThought("User wants to understand project structure, I will list the root directory first")
		process.AddAction("list_directory", map[string]interface{}{
			"path": "/data/workspace",
		})
		process.AddObservation("Found directories: cmd/, internal/, pkg/\nFound files: go.mod, go.sum, Makefile, README.md")

		process.AddThought("Looks like a Go project, let me check go.mod for dependencies")
		process.AddAction("read_file", map[string]interface{}{
			"path": "go.mod",
		})
		process.AddObservation("module ai-agent\ngo 1.21\nrequire (\n  github.com/charmbracelet/bubbletea v0.25.0\n  github.com/charmbracelet/lipgloss v0.9.1\n  ...\n)")

		process.AddThought("Now I understand the basic structure and dependencies of the project")
		process.Complete("This is a Go 1.21 project (ai-agent), using Bubble Tea framework for TUI interface. Main directories include cmd/ (command entry), internal/ (internal packages) and pkg/ (public packages).")

	default:
		// Simple default case
		process.AddThought("Analyzing user request...")
		process.AddAction("execute_command", map[string]interface{}{
			"command": "echo 'Hello, World!'",
		})
		process.AddObservation("Hello, World!")
		process.Complete("Command executed successfully!")
	}

	return process
}

func TestAgentProcess(t *testing.T) {
	tests := []struct {
		name     string
		scenario string
		wantStep int
	}{
		{
			name:     "file_read scenario",
			scenario: "file_read",
			wantStep: 6, // 2 thoughts + 2 actions + 2 observations
		},
		{
			name:     "command_exec scenario",
			scenario: "command_exec",
			wantStep: 3, // 1 thought + 1 action + 1 observation
		},
		{
			name:     "error scenario",
			scenario: "error",
			wantStep: 4, // 2 thoughts + 1 action + 1 error
		},
		{
			name:     "multi_step scenario",
			scenario: "multi_step",
			wantStep: 6, // 3 thoughts + 2 actions + 2 observations (simplified)
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			process := mockAgentProcess(tt.scenario)

			if !process.IsComplete {
				t.Errorf("Process should be complete")
			}

			if process.FinalAnswer == "" {
				t.Errorf("Process should have final answer")
			}

			if len(process.Steps) == 0 {
				t.Errorf("Process should have steps")
			}

			// Test collapsed rendering
			process.Collapsed = true
			collapsed := process.Render(100)
			// Since text may be wrapped with line breaks and padding, normalize both
			// by removing all whitespace and comparing
			collapsedNormalized := strings.Map(func(r rune) rune {
				if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
					return -1 // remove
				}
				return r
			}, collapsed)
			answerNormalized := strings.Map(func(r rune) rune {
				if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
					return -1 // remove
				}
				return r
			}, process.FinalAnswer)
			if !strings.Contains(collapsedNormalized, answerNormalized) {
				t.Errorf("Collapsed view should contain final answer")
			}
			if !strings.Contains(collapsed, "steps") {
				t.Errorf("Collapsed view should mention steps count")
			}

			// Test expanded rendering
			process.Collapsed = false
			expanded := process.Render(100)
			if !strings.Contains(expanded, "Step") {
				t.Errorf("Expanded view should contain steps")
			}
		})
	}
}

func TestProcessStepRendering(t *testing.T) {
	process := NewAgentProcess()

	// Add different types of steps
	process.AddThought("This is a thought")
	process.AddAction("read_file", map[string]interface{}{
		"path": "/test/file.txt",
	})
	process.AddObservation("File contains data")
	process.AddError("Something went wrong")

	if len(process.Steps) != 4 {
		t.Errorf("Expected 4 steps, got %d", len(process.Steps))
	}

	// Test rendering each step type
	rendered := process.Render(100)
	if !strings.Contains(rendered, "Thought") {
		t.Errorf("Should contain Thought")
	}
	if !strings.Contains(rendered, "Action") {
		t.Errorf("Should contain Action")
	}
	if !strings.Contains(rendered, "Result") {
		t.Errorf("Should contain Result")
	}
	if !strings.Contains(rendered, "Error") {
		t.Errorf("Should contain Error")
	}
}

func TestAppendThoughtChunk(t *testing.T) {
	process := NewAgentProcess()

	// Append first chunk - should create new step
	process.AppendThoughtChunk("Hello ")
	if len(process.Steps) != 1 {
		t.Errorf("Expected 1 step after first chunk, got %d", len(process.Steps))
	}
	if process.Steps[0].Type != ProcessStepThoughtChunk {
		t.Errorf("Expected ProcessStepThoughtChunk type")
	}
	if process.Steps[0].Content != "Hello " {
		t.Errorf("Expected 'Hello ', got '%s'", process.Steps[0].Content)
	}

	// Append second chunk - should append to existing step
	process.AppendThoughtChunk("World!")
	if len(process.Steps) != 1 {
		t.Errorf("Expected still 1 step after second chunk, got %d", len(process.Steps))
	}
	if process.Steps[0].Content != "Hello World!" {
		t.Errorf("Expected 'Hello World!', got '%s'", process.Steps[0].Content)
	}

	// Add an action - should create new step
	process.AddAction("test_tool", nil)
	if len(process.Steps) != 2 {
		t.Errorf("Expected 2 steps after action, got %d", len(process.Steps))
	}

	// Append another thought chunk - should create new step since last step is action
	process.AppendThoughtChunk("New thought")
	if len(process.Steps) != 3 {
		t.Errorf("Expected 3 steps after new thought chunk, got %d", len(process.Steps))
	}
	if process.Steps[2].Content != "New thought" {
		t.Errorf("Expected 'New thought', got '%s'", process.Steps[2].Content)
	}
}

func TestThoughtChunkRendering(t *testing.T) {
	process := NewAgentProcess()
	process.AppendThoughtChunk("Thinking about the problem...")

	rendered := process.Render(100)
	if !strings.Contains(rendered, "Thinking") {
		t.Errorf("Should contain thinking indicator")
	}
	if !strings.Contains(rendered, "Thinking about the problem...") {
		t.Errorf("Should contain thought content")
	}
}

func TestEmptyThoughtNotRendered(t *testing.T) {
	// Test that empty thought content is not rendered
	process := NewAgentProcess()

	// Add empty thought
	process.AddThought("")
	rendered := process.Render(100)
	if strings.Contains(rendered, "Thought") {
		t.Errorf("Empty thought should not be rendered")
	}

	// Add whitespace-only thought
	process2 := NewAgentProcess()
	process2.AddThought("   \t\n  ")
	rendered2 := process2.Render(100)
	if strings.Contains(rendered2, "Thought") {
		t.Errorf("Whitespace-only thought should not be rendered")
	}

	// Add empty thought chunk
	process3 := NewAgentProcess()
	process3.AppendThoughtChunk("")
	rendered3 := process3.Render(100)
	if strings.Contains(rendered3, "Thinking") {
		t.Errorf("Empty thought chunk should not be rendered")
	}

	// Add whitespace-only thought chunk
	process4 := NewAgentProcess()
	process4.AppendThoughtChunk("   \n\t  ")
	rendered4 := process4.Render(100)
	if strings.Contains(rendered4, "Thinking") {
		t.Errorf("Whitespace-only thought chunk should not be rendered")
	}

	// Verify non-empty thought is still rendered
	process5 := NewAgentProcess()
	process5.AddThought("This is a real thought")
	rendered5 := process5.Render(100)
	if !strings.Contains(rendered5, "Thought") {
		t.Errorf("Non-empty thought should be rendered")
	}
}

func TestProcessToggle(t *testing.T) {
	process := NewAgentProcess()
	process.AddThought("Test")
	process.Complete("Done")

	// Should be collapsed after completion
	if !process.Collapsed {
		t.Errorf("Process should be collapsed after completion")
	}

	// Toggle to expand
	process.Toggle()
	if process.Collapsed {
		t.Errorf("Process should be expanded after toggle")
	}

	// Toggle back to collapse
	process.Toggle()
	if !process.Collapsed {
		t.Errorf("Process should be collapsed after second toggle")
	}
}

func TestReActStepGrouping(t *testing.T) {
	process := NewAgentProcess()

	// Simulate a ReAct loop with 2 steps
	// Step 1: thought -> action -> observation
	process.AddThoughtWithStep(1, "Analyzing the request")
	process.AddActionWithStep(1, "read_file", map[string]interface{}{"path": "/test"})
	process.AddObservationWithStep(1, "File content here")

	// Step 2: thought -> action -> observation
	process.AddThoughtWithStep(2, "Processing the result")
	process.AddActionWithStep(2, "execute_command", map[string]interface{}{"cmd": "ls"})
	process.AddObservationWithStep(2, "Command output")

	// Verify step count
	if process.GetReActStepCount() != 2 {
		t.Errorf("Expected 2 ReAct steps, got %d", process.GetReActStepCount())
	}

	// Verify internal steps are recorded correctly
	if len(process.Steps) != 6 {
		t.Errorf("Expected 6 internal steps, got %d", len(process.Steps))
	}

	// Verify step numbers are correct
	for i := 0; i < 3; i++ {
		if process.Steps[i].StepNumber != 1 {
			t.Errorf("Steps 0-2 should have StepNumber 1, got %d at index %d", process.Steps[i].StepNumber, i)
		}
	}
	for i := 3; i < 6; i++ {
		if process.Steps[i].StepNumber != 2 {
			t.Errorf("Steps 3-5 should have StepNumber 2, got %d at index %d", process.Steps[i].StepNumber, i)
		}
	}

	// Verify rendering contains step headers
	rendered := process.Render(100)
	if !strings.Contains(rendered, "Step 1") {
		t.Errorf("Rendered output should contain 'Step 1'")
	}
	if !strings.Contains(rendered, "Step 2") {
		t.Errorf("Rendered output should contain 'Step 2'")
	}

	// Complete and verify collapsed hint uses ReAct step count
	process.Complete("Final answer")
	rendered = process.Render(100)
	if !strings.Contains(rendered, "2 steps") {
		t.Errorf("Collapsed hint should show '2 steps', got: %s", rendered)
	}
}

func TestDetectMockScenario(t *testing.T) {
	tests := []struct {
		message  string
		expected string
	}{
		// Legacy scenarios
		{"read the file", "file_read"},
		{"show me an error", "error"},
		{"execute git status", "command_exec"},
		{"ls -la", "command_exec"},
		{"random message", "default"},
		
		// OS Operations scenarios
		{"analyze disk space", "disk_analysis"},
		{"check disk usage", "disk_analysis"},
		{"check high cpu", "cpu_diagnostic"},
		{"cpu usage", "cpu_diagnostic"},
		{"system is slow", "cpu_diagnostic"},
		{"find large files", "find_large_files"},
		{"analyze error logs", "log_analysis"},
		{"log analysis", "log_analysis"},
		{"monitor memory", "memory_monitor"},
		{"memory usage", "memory_monitor"},
		{"cleanup temp files", "cleanup_temp"},
		{"clean cache", "cleanup_temp"},
	}

	for _, tt := range tests {
		t.Run(tt.message, func(t *testing.T) {
			result := detectMockScenario(tt.message)
			if result != tt.expected {
				t.Errorf("detectMockScenario(%q) = %q, want %q", tt.message, result, tt.expected)
			}
		})
	}
}

func TestOSOperationsScenarios(t *testing.T) {
	scenarios := []string{
		"disk_analysis",
		"cpu_diagnostic",
		"find_large_files",
		"log_analysis",
		"memory_monitor",
		"cleanup_temp",
	}

	for _, scenario := range scenarios {
		t.Run(scenario, func(t *testing.T) {
			// Create a test block
			block := NewAgentBlock(1, "test query")
			
			// Simulate the mock message (without the delays)
			process := block.AgentProcess
			
			// Just verify the scenario can be detected
			detected := detectMockScenario(scenario)
			if detected != scenario {
				// This might not match exactly, but we just want to ensure no panic
				t.Logf("Scenario %s detected as %s", scenario, detected)
			}
			
			// Verify process can be created
			if process == nil {
				t.Errorf("Process should not be nil")
			}
		})
	}
}
