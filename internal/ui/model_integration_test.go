package ui

import (
	"os"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/tuxbuddy/tuxai-agent/internal/applog"
)

func TestModelInitialization(t *testing.T) {
	// Create temp log file
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "test.log")

	// Create model without agent config
	model, err := NewModel(logPath, "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer model.Cleanup()

	// Check initial state
	if model.agentMode {
		t.Error("Expected agentMode to be false initially")
	}

	if model.currentPrompt != "$ " {
		t.Errorf("Expected currentPrompt to be '$ ', got %q", model.currentPrompt)
	}

	// Without agent config, welcome block may or may not be present
	// (depends on GenerateWelcomeMessage returning non-empty string)
	// So we just check that blocks is not nil
	if model.blocks == nil {
		t.Error("Expected blocks to be initialized")
	}

	if model.currentBlock != nil {
		t.Error("Expected currentBlock to be nil initially")
	}
}

func TestModelWindowResize(t *testing.T) {
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "test.log")

	model, err := NewModel(logPath, "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer model.Cleanup()

	// Send window resize message
	resizeMsg := tea.WindowSizeMsg{
		Width:  100,
		Height: 40,
	}

	_, _ = model.Update(resizeMsg)

	// Check that sizes were updated
	if model.width != 100 {
		t.Errorf("Expected width 100, got %d", model.width)
	}

	if model.height != 40 {
		t.Errorf("Expected height 40, got %d", model.height)
	}

	// Viewport should be sized appropriately
	if model.viewport.Width == 0 {
		t.Error("Viewport width should be set")
	}

	if model.viewport.Height == 0 {
		t.Error("Viewport height should be set")
	}
}

func TestModelAgentModeToggle(t *testing.T) {
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "test.log")

	model, err := NewModel(logPath, "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer model.Cleanup()

	// Initialize window size
	resizeMsg := tea.WindowSizeMsg{Width: 100, Height: 40}
	_, _ = model.Update(resizeMsg)

	// Toggle to agent mode
	keyMsg := tea.KeyMsg{Type: tea.KeyCtrlA}
	_, _ = model.Update(keyMsg)

	if !model.agentMode {
		t.Error("Expected agentMode to be true after Ctrl+A")
	}

	if model.currentPrompt != "# " {
		t.Errorf("Expected currentPrompt to be '# ', got %q", model.currentPrompt)
	}

	// Toggle back to command mode
	_, _ = model.Update(keyMsg)

	if model.agentMode {
		t.Error("Expected agentMode to be false after second Ctrl+A")
	}

	if model.currentPrompt != "$ " {
		t.Errorf("Expected currentPrompt to be '$ ', got %q", model.currentPrompt)
	}
}

func TestModelBlockCreation(t *testing.T) {
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "test.log")

	model, err := NewModel(logPath, "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer model.Cleanup()

	// Initialize window size
	resizeMsg := tea.WindowSizeMsg{Width: 100, Height: 40}
	_, _ = model.Update(resizeMsg)

	// Record initial block count
	initialBlockCount := len(model.blocks)

	// Set input value
	model.input.SetValue("echo test")

	// Simulate enter key
	enterMsg := tea.KeyMsg{Type: tea.KeyEnter}
	_, _ = model.Update(enterMsg)

	// Should have initial blocks + 1 command block
	if len(model.blocks) != initialBlockCount+1 {
		t.Errorf("Expected %d blocks after command, got %d", initialBlockCount+1, len(model.blocks))
	}

	// Last block should be the command block
	block := model.blocks[len(model.blocks)-1]
	if block.Type != BlockTypeCommand {
		t.Errorf("Expected BlockTypeCommand, got %v", block.Type)
	}

	if block.Input != "echo test" {
		t.Errorf("Expected input 'echo test', got %q", block.Input)
	}
}

func TestModelAgentBlockCreation(t *testing.T) {
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "test.log")

	model, err := NewModel(logPath, "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer model.Cleanup()

	// Initialize window size
	resizeMsg := tea.WindowSizeMsg{Width: 100, Height: 40}
	_, _ = model.Update(resizeMsg)

	// Record initial block count
	initialBlockCount := len(model.blocks)

	// Set input with # prefix
	model.input.SetValue("# What is Docker?")

	// Simulate enter key
	enterMsg := tea.KeyMsg{Type: tea.KeyEnter}
	_, _ = model.Update(enterMsg)

	// Should have initial blocks + 1 agent block
	if len(model.blocks) != initialBlockCount+1 {
		t.Errorf("Expected %d blocks after agent query, got %d", initialBlockCount+1, len(model.blocks))
	}

	// Last block should be the agent block
	block := model.blocks[len(model.blocks)-1]
	if block.Type != BlockTypeAgent {
		t.Errorf("Expected BlockTypeAgent, got %v", block.Type)
	}

	if block.Input != "What is Docker?" {
		t.Errorf("Expected input 'What is Docker?', got %q", block.Input)
	}
}

func TestModelBlockLimit(t *testing.T) {
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "test.log")

	model, err := NewModel(logPath, "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer model.Cleanup()

	// Set lower max blocks for testing
	model.maxBlocks = 5

	// Clear the welcome block for this test
	model.blocks = make([]*Block, 0)
	model.nextBlockID = 1

	// Initialize window size
	resizeMsg := tea.WindowSizeMsg{Width: 100, Height: 40}
	_, _ = model.Update(resizeMsg)

	// Create more blocks than max
	for i := 0; i < 10; i++ {
		model.input.SetValue("echo test")
		enterMsg := tea.KeyMsg{Type: tea.KeyEnter}
		_, _ = model.Update(enterMsg)
	}

	// Should only keep maxBlocks
	if len(model.blocks) != model.maxBlocks {
		t.Errorf("Expected %d blocks (maxBlocks), got %d", model.maxBlocks, len(model.blocks))
	}
}

func TestModelView(t *testing.T) {
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "test.log")

	model, err := NewModel(logPath, "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}
	defer model.Cleanup()

	// Before window resize, should show "Loading..."
	view := model.View()
	if view != "Loading..." {
		t.Errorf("Expected 'Loading...' before resize, got %q", view)
	}

	// Initialize window size
	resizeMsg := tea.WindowSizeMsg{Width: 100, Height: 40}
	_, _ = model.Update(resizeMsg)

	// After resize, view should not be empty
	view = model.View()
	if view == "" {
		t.Error("View should not be empty after resize")
	}

	// Should contain help text
	if view == "Loading..." {
		t.Error("View should not show 'Loading...' after resize")
	}
}

func TestModelCleanup(t *testing.T) {
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "test.log")

	model, err := NewModel(logPath, "")
	if err != nil {
		t.Fatalf("Failed to create model: %v", err)
	}

	// Cleanup should not panic
	model.Cleanup()

	// applog 是进程级 sync.Once：本包内更早的测试可能已先 Init，
	// 实际生效的日志路径以 applog 为准——断言"该路径的日志文件存在"。
	effective := applog.Path()
	if effective == "" {
		t.Fatal("applog resolved path should be set after NewModel")
	}
	if _, err := os.Stat(effective); err != nil {
		t.Errorf("Log file should exist after cleanup at %s: %v", effective, err)
	}
	_ = logPath
}
