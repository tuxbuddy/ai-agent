package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/llm"
	"github.com/tuxbuddy/tuxai-agent/pkg/logger"
)

func TestNewHistoryAgentBlock(t *testing.T) {
	block := NewHistoryAgentBlock(1, "test question")

	if block.ID != 1 {
		t.Errorf("Expected ID 1, got %d", block.ID)
	}
	if block.Type != BlockTypeAgent {
		t.Errorf("Expected BlockTypeAgent, got %v", block.Type)
	}
	if block.Input != "test question" {
		t.Errorf("Expected input 'test question', got %q", block.Input)
	}
	if block.Prompt != "# " {
		t.Errorf("Expected prompt '# ', got %q", block.Prompt)
	}
	if block.Status != "completed" {
		t.Errorf("Expected status 'completed', got %q", block.Status)
	}
	if block.AgentProcess != nil {
		t.Errorf("Expected AgentProcess to be nil")
	}
}

func TestHistoryAgentBlockRender(t *testing.T) {
	block := NewHistoryAgentBlock(1, "What is Go?")
	block.SetOutput("Go is a statically typed, compiled programming language.")

	rendered := block.Render(80)

	// Check that rendered output contains expected elements
	if rendered == "" {
		t.Error("Expected non-empty rendered output")
	}

	// Should contain the input
	if !containsString(rendered, "What is Go?") {
		t.Error("Rendered output should contain the input question")
	}

	// Should contain the output
	if !containsString(rendered, "Go is a statically typed") {
		t.Error("Rendered output should contain the response")
	}
}

func TestRenderSessionMessages(t *testing.T) {
	// Initialize logger for testing
	testLogger := logger.Default().WithModule("test")

	// Create a minimal model for testing
	m := &Model{
		blocks:      make([]*Block, 0),
		nextBlockID: 1,
		logger:      testLogger,
	}

	// Create test messages simulating a conversation
	messages := []llm.Content{
		{
			Role: "user",
			Parts: []llm.Part{
				{Text: "What is 2+2?"},
			},
		},
		{
			Role: "model",
			Parts: []llm.Part{
				{Text: "2+2 equals 4."},
			},
		},
		{
			Role: "user",
			Parts: []llm.Part{
				{Text: "What about 3+3?"},
			},
		},
		{
			Role: "model",
			Parts: []llm.Part{
				{Text: "3+3 equals 6."},
			},
		},
	}

	m.renderSessionMessages(messages)

	// Should have created 2 blocks (one for each Q&A pair)
	if len(m.blocks) != 2 {
		t.Errorf("Expected 2 blocks, got %d", len(m.blocks))
	}

	// Check first block
	if len(m.blocks) > 0 {
		block := m.blocks[0]
		if block.Input != "What is 2+2?" {
			t.Errorf("Expected first block input 'What is 2+2?', got %q", block.Input)
		}
		if block.Output != "2+2 equals 4." {
			t.Errorf("Expected first block output '2+2 equals 4.', got %q", block.Output)
		}
		if block.Status != "completed" {
			t.Errorf("Expected first block status 'completed', got %q", block.Status)
		}
	}

	// Check second block
	if len(m.blocks) > 1 {
		block := m.blocks[1]
		if block.Input != "What about 3+3?" {
			t.Errorf("Expected second block input 'What about 3+3?', got %q", block.Input)
		}
		if block.Output != "3+3 equals 6." {
			t.Errorf("Expected second block output '3+3 equals 6.', got %q", block.Output)
		}
	}
}

func TestRenderSessionMessagesWithToolCalls(t *testing.T) {
	testLogger := logger.Default().WithModule("test")

	m := &Model{
		blocks:      make([]*Block, 0),
		nextBlockID: 1,
		logger:      testLogger,
	}

	// Simulate a conversation with tool calls
	messages := []llm.Content{
		{
			Role: "user",
			Parts: []llm.Part{
				{Text: "List files in current directory"},
			},
		},
		{
			Role: "model",
			Parts: []llm.Part{
				{
					FunctionCall: &llm.FunctionCall{
						Name: "list_directory",
						Args: map[string]interface{}{"path": "."},
					},
				},
			},
		},
		{
			Role: "tool",
			Parts: []llm.Part{
				{
					FunctionResponse: &llm.FunctionResponse{
						Name:     "list_directory",
						Response: map[string]interface{}{"result": "file1.go, file2.go"},
					},
				},
			},
		},
		{
			Role: "model",
			Parts: []llm.Part{
				{Text: "The current directory contains: file1.go, file2.go"},
			},
		},
	}

	m.renderSessionMessages(messages)

	// Should have 1 block
	if len(m.blocks) != 1 {
		t.Errorf("Expected 1 block, got %d", len(m.blocks))
	}

	if len(m.blocks) > 0 {
		block := m.blocks[0]
		if block.Input != "List files in current directory" {
			t.Errorf("Expected input 'List files in current directory', got %q", block.Input)
		}
		if block.Output != "The current directory contains: file1.go, file2.go" {
			t.Errorf("Unexpected output: %q", block.Output)
		}
		// Verify AgentProcess is set with tool call info
		if block.AgentProcess == nil {
			t.Error("Expected AgentProcess to be set")
		} else {
			if !block.AgentProcess.IsComplete {
				t.Error("Expected AgentProcess to be marked as complete")
			}
			if !block.AgentProcess.Collapsed {
				t.Error("Expected AgentProcess to be collapsed")
			}
			// Should have action and observation steps
			hasAction := false
			hasObservation := false
			for _, step := range block.AgentProcess.Steps {
				if step.Type == ProcessStepAction && step.Content == "list_directory" {
					hasAction = true
				}
				if step.Type == ProcessStepObservation {
					hasObservation = true
				}
			}
			if !hasAction {
				t.Error("Expected action step for tool call")
			}
			if !hasObservation {
				t.Error("Expected observation step for tool result")
			}
		}
	}
}

func TestRenderSessionMessagesWithThinking(t *testing.T) {
	testLogger := logger.Default().WithModule("test")

	m := &Model{
		blocks:      make([]*Block, 0),
		nextBlockID: 1,
		logger:      testLogger,
	}

	// Simulate a conversation with thinking
	messages := []llm.Content{
		{
			Role: "user",
			Parts: []llm.Part{
				{Text: "What is 2+2?"},
			},
		},
		{
			Role: "model",
			Parts: []llm.Part{
				{Thought: "Let me calculate 2+2"},
				{Text: "2+2 equals 4"},
			},
		},
	}

	m.renderSessionMessages(messages)

	if len(m.blocks) != 1 {
		t.Errorf("Expected 1 block, got %d", len(m.blocks))
	}

	if len(m.blocks) > 0 {
		block := m.blocks[0]
		if block.AgentProcess == nil {
			t.Error("Expected AgentProcess to be set")
		} else {
			// Should have thinking step
			hasThought := false
			for _, step := range block.AgentProcess.Steps {
				if step.Type == ProcessStepThought && step.Content == "Let me calculate 2+2" {
					hasThought = true
				}
			}
			if !hasThought {
				t.Error("Expected thought step")
			}
			if block.AgentProcess.FinalAnswer != "2+2 equals 4" {
				t.Errorf("Expected final answer '2+2 equals 4', got %q", block.AgentProcess.FinalAnswer)
			}
		}
	}
}

func TestRenderSessionMessagesEmpty(t *testing.T) {
	testLogger := logger.Default().WithModule("test")

	m := &Model{
		blocks:      make([]*Block, 0),
		nextBlockID: 1,
		logger:      testLogger,
	}

	m.renderSessionMessages(nil)

	if len(m.blocks) != 0 {
		t.Errorf("Expected 0 blocks for empty messages, got %d", len(m.blocks))
	}

	m.renderSessionMessages([]llm.Content{})

	if len(m.blocks) != 0 {
		t.Errorf("Expected 0 blocks for empty slice, got %d", len(m.blocks))
	}
}

// TestRenderSessionMessagesWithAssistantRole tests that "assistant" role is handled correctly
func TestRenderSessionMessagesWithAssistantRole(t *testing.T) {
	testLogger := logger.Default().WithModule("test")

	m := &Model{
		blocks:      make([]*Block, 0),
		nextBlockID: 1,
		logger:      testLogger,
	}

	// Use "assistant" role instead of "model"
	messages := []llm.Content{
		{
			Role: "user",
			Parts: []llm.Part{
				{Text: "Hello"},
			},
		},
		{
			Role: "assistant",
			Parts: []llm.Part{
				{Text: "Hi there!"},
			},
		},
	}

	m.renderSessionMessages(messages)

	if len(m.blocks) != 1 {
		t.Errorf("Expected 1 block, got %d", len(m.blocks))
	}

	if len(m.blocks) > 0 {
		block := m.blocks[0]
		if block.Input != "Hello" {
			t.Errorf("Expected input 'Hello', got %q", block.Input)
		}
		if block.Output != "Hi there!" {
			t.Errorf("Expected output 'Hi there!', got %q", block.Output)
		}
	}
}

// TestRenderSessionMessagesMultipleResponses tests that multiple model responses are handled
func TestRenderSessionMessagesMultipleResponses(t *testing.T) {
	testLogger := logger.Default().WithModule("test")

	m := &Model{
		blocks:      make([]*Block, 0),
		nextBlockID: 1,
		logger:      testLogger,
	}

	// Simulate multiple model responses for one user question (like with tool calls)
	messages := []llm.Content{
		{
			Role: "user",
			Parts: []llm.Part{
				{Text: "Check git version"},
			},
		},
		{
			Role: "model",
			Parts: []llm.Part{
				{Text: "Let me check the git version."},
			},
		},
		{
			Role: "model",
			Parts: []llm.Part{
				{Text: "Git version is 2.35.1"},
			},
		},
	}

	m.renderSessionMessages(messages)

	if len(m.blocks) != 1 {
		t.Errorf("Expected 1 block, got %d", len(m.blocks))
	}

	if len(m.blocks) > 0 {
		block := m.blocks[0]
		// Should use the last response
		if !strings.Contains(block.Output, "2.35.1") {
			t.Errorf("Expected output to contain '2.35.1', got %q", block.Output)
		}
	}
}

// TestRenderSessionMessagesSkipsEmptyUserMessages tests that empty user messages are skipped
func TestRenderSessionMessagesSkipsEmptyUserMessages(t *testing.T) {
	testLogger := logger.Default().WithModule("test")

	m := &Model{
		blocks:      make([]*Block, 0),
		nextBlockID: 1,
		logger:      testLogger,
	}

	// Simulate session with empty user messages (tool call placeholders)
	messages := []llm.Content{
		{
			Role: "user",
			Parts: []llm.Part{
				{Text: "What is the version?"},
			},
		},
		{
			Role: "assistant",
			Parts: []llm.Part{
				{Text: "Let me check."},
			},
		},
		{
			Role: "user",
			Parts: []llm.Part{
				{}, // Empty part - tool call placeholder
			},
		},
		{
			Role: "assistant",
			Parts: []llm.Part{
				{Text: "The version is 1.0.0"},
			},
		},
		{
			Role: "user",
			Parts: []llm.Part{
				{Text: ""}, // Empty text
			},
		},
		{
			Role: "assistant",
			Parts: []llm.Part{
				{Text: "Final answer"},
			},
		},
	}

	m.renderSessionMessages(messages)

	// Should only create 1 block (one real user question with all responses)
	if len(m.blocks) != 1 {
		t.Errorf("Expected 1 block, got %d", len(m.blocks))
	}

	if len(m.blocks) > 0 {
		block := m.blocks[0]
		if block.Input != "What is the version?" {
			t.Errorf("Expected input 'What is the version?', got %q", block.Input)
		}
		// Should use the last response
		if block.Output != "Final answer" {
			t.Errorf("Expected output 'Final answer', got %q", block.Output)
		}
	}
}

// TestRenderSessionMessagesStepCountWithMultipleToolCalls tests that step count is correct
// when there are multiple tool calls without thinking steps
func TestRenderSessionMessagesStepCountWithMultipleToolCalls(t *testing.T) {
	testLogger := logger.Default().WithModule("test")

	m := &Model{
		blocks:      make([]*Block, 0),
		nextBlockID: 1,
		logger:      testLogger,
	}

	// Simulate multiple tool calls like in the screenshot: 4 execute_command calls
	// Using OpenAI format where FunctionResponse is in user message
	messages := []llm.Content{
		{
			Role: "user",
			Parts: []llm.Part{
				{Text: "简单看一下 ai 这个进程的cpu使用率"},
			},
		},
		{
			Role: "model",
			Parts: []llm.Part{
				{Text: "我来帮您查看 ai 进程的 CPU 使用率。"},
				{
					FunctionCall: &llm.FunctionCall{
						Name: "execute_command",
						Args: map[string]interface{}{"command": "ps aux | grep -i ai | grep -v grep"},
					},
				},
			},
		},
		{
			Role: "user",
			Parts: []llm.Part{
				{
					FunctionResponse: &llm.FunctionResponse{
						Name:     "execute_command",
						Response: map[string]interface{}{"result": "root 12345 0.5 0.1 ..."},
					},
				},
			},
		},
		{
			Role: "model",
			Parts: []llm.Part{
				{Text: "很好，找到了进程。让我继续查看："},
				{
					FunctionCall: &llm.FunctionCall{
						Name: "execute_command",
						Args: map[string]interface{}{"command": "top -bn1 | grep -i ai"},
					},
				},
			},
		},
		{
			Role: "user",
			Parts: []llm.Part{
				{
					FunctionResponse: &llm.FunctionResponse{
						Name:     "execute_command",
						Response: map[string]interface{}{"result": "12345 root ..."},
					},
				},
			},
		},
		{
			Role: "model",
			Parts: []llm.Part{
				{Text: "让我获取更详细的信息："},
				{
					FunctionCall: &llm.FunctionCall{
						Name: "execute_command",
						Args: map[string]interface{}{"command": "ps -eo pid,user,pcpu,pmem,cmd --sort=-pcpu | grep -i ai"},
					},
				},
			},
		},
		{
			Role: "user",
			Parts: []llm.Part{
				{
					FunctionResponse: &llm.FunctionResponse{
						Name:     "execute_command",
						Response: map[string]interface{}{"result": "cpu usage info"},
					},
				},
			},
		},
		{
			Role: "model",
			Parts: []llm.Part{
				{Text: "最后查看系统整体情况："},
				{
					FunctionCall: &llm.FunctionCall{
						Name: "execute_command",
						Args: map[string]interface{}{"command": "top -bn1 | head -20"},
					},
				},
			},
		},
		{
			Role: "user",
			Parts: []llm.Part{
				{
					FunctionResponse: &llm.FunctionResponse{
						Name:     "execute_command",
						Response: map[string]interface{}{"result": "top output"},
					},
				},
			},
		},
		{
			Role: "model",
			Parts: []llm.Part{
				{Text: "基于以上信息，我来为您总结 ai 进程的 CPU 使用情况：..."},
			},
		},
	}

	m.renderSessionMessages(messages)

	// Should have 1 block
	if len(m.blocks) != 1 {
		t.Errorf("Expected 1 block, got %d", len(m.blocks))
	}

	if len(m.blocks) > 0 {
		block := m.blocks[0]
		if block.AgentProcess == nil {
			t.Error("Expected AgentProcess to be set")
		} else {
			// Should have 4 thinking steps, 4 action steps and 4 observation steps
			thoughtCount := 0
			actionCount := 0
			observationCount := 0
			for _, step := range block.AgentProcess.Steps {
				switch step.Type {
				case ProcessStepThought:
					thoughtCount++
				case ProcessStepAction:
					actionCount++
				case ProcessStepObservation:
					observationCount++
				}
			}
			if thoughtCount != 4 {
				t.Errorf("Expected 4 thought steps (text before tool calls), got %d", thoughtCount)
			}
			if actionCount != 4 {
				t.Errorf("Expected 4 action steps, got %d", actionCount)
			}
			if observationCount != 4 {
				t.Errorf("Expected 4 observation steps, got %d", observationCount)
			}

			// Step count should be 4
			stepCount := block.AgentProcess.GetReActStepCount()
			if stepCount != 4 {
				t.Errorf("Expected step count 4, got %d", stepCount)
			}

			// Final answer should be set
			if !strings.Contains(block.AgentProcess.FinalAnswer, "CPU 使用情况") {
				t.Errorf("Expected final answer to contain CPU info, got %q", block.AgentProcess.FinalAnswer)
			}
		}
	}
}

// TestRenderSessionMessagesWithThinkingAndToolCalls tests mixed thinking and tool calls
func TestRenderSessionMessagesWithThinkingAndToolCalls(t *testing.T) {
	testLogger := logger.Default().WithModule("test")

	m := &Model{
		blocks:      make([]*Block, 0),
		nextBlockID: 1,
		logger:      testLogger,
	}

	// Simulate a conversation with thinking AND tool calls (using OpenAI format)
	messages := []llm.Content{
		{
			Role: "user",
			Parts: []llm.Part{
				{Text: "List files and check disk"},
			},
		},
		{
			Role: "model",
			Parts: []llm.Part{
				{Thought: "I need to list files first"},
				{Text: "Let me list files first."},
				{
					FunctionCall: &llm.FunctionCall{
						Name: "list_directory",
						Args: map[string]interface{}{"path": "."},
					},
				},
			},
		},
		{
			Role: "user",
			Parts: []llm.Part{
				{
					FunctionResponse: &llm.FunctionResponse{
						Name:     "list_directory",
						Response: map[string]interface{}{"result": "file1.go, file2.go"},
					},
				},
			},
		},
		{
			Role: "model",
			Parts: []llm.Part{
				{Thought: "Now let me check disk usage"},
				{Text: "Now checking disk."},
				{
					FunctionCall: &llm.FunctionCall{
						Name: "execute_command",
						Args: map[string]interface{}{"command": "df -h"},
					},
				},
			},
		},
		{
			Role: "user",
			Parts: []llm.Part{
				{
					FunctionResponse: &llm.FunctionResponse{
						Name:     "execute_command",
						Response: map[string]interface{}{"result": "Filesystem Size Used"},
					},
				},
			},
		},
		{
			Role: "model",
			Parts: []llm.Part{
				{Text: "Here are the files and disk usage."},
			},
		},
	}

	m.renderSessionMessages(messages)

	if len(m.blocks) != 1 {
		t.Errorf("Expected 1 block, got %d", len(m.blocks))
	}

	if len(m.blocks) > 0 {
		block := m.blocks[0]
		if block.AgentProcess == nil {
			t.Error("Expected AgentProcess to be set")
		} else {
			// Should have thought steps (from Thought + Text), action steps, observation steps
			thoughtCount := 0
			actionCount := 0
			observationCount := 0
			for _, step := range block.AgentProcess.Steps {
				switch step.Type {
				case ProcessStepThought:
					thoughtCount++
				case ProcessStepAction:
					actionCount++
				case ProcessStepObservation:
					observationCount++
				}
			}
			// 2 Thought parts + 2 Text parts (before tool calls) = 4 thoughts
			if thoughtCount != 4 {
				t.Errorf("Expected 4 thought steps (2 Thought + 2 Text), got %d", thoughtCount)
			}
			if actionCount != 2 {
				t.Errorf("Expected 2 action steps, got %d", actionCount)
			}
			if observationCount != 2 {
				t.Errorf("Expected 2 observation steps, got %d", observationCount)
			}

			// Step count should be 2 (two tool call rounds)
			stepCount := block.AgentProcess.GetReActStepCount()
			if stepCount != 2 {
				t.Errorf("Expected step count 2, got %d", stepCount)
			}
		}
	}
}

// TestRenderSessionMessagesOpenAIFormat tests the actual OpenAI/GLM format where
// tool responses come as user messages with FunctionResponse parts
func TestRenderSessionMessagesOpenAIFormat(t *testing.T) {
	testLogger := logger.Default().WithModule("test")

	m := &Model{
		blocks:      make([]*Block, 0),
		nextBlockID: 1,
		logger:      testLogger,
	}

	// This mimics the actual format saved in session files
	messages := []llm.Content{
		{
			Role: "user",
			Parts: []llm.Part{
				{Text: "Check the time"},
			},
		},
		{
			Role: "model",
			Parts: []llm.Part{
				{Text: "Let me check the current time for you."},
				{
					FunctionCall: &llm.FunctionCall{
						Name: "execute_command",
						Args: map[string]interface{}{"command": "date"},
						ID:   "call_123",
					},
				},
			},
		},
		{
			Role: "user", // OpenAI format: tool response comes as user message
			Parts: []llm.Part{
				{
					FunctionResponse: &llm.FunctionResponse{
						Name:     "execute_command",
						Response: map[string]interface{}{"result": "Thu Jan 30 15:00:00 CST 2026"},
						ID:       "call_123",
					},
				},
			},
		},
		{
			Role: "model",
			Parts: []llm.Part{
				{Text: "The current time is Thursday, January 30, 2026, 3:00 PM CST."},
			},
		},
	}

	m.renderSessionMessages(messages)

	if len(m.blocks) != 1 {
		t.Errorf("Expected 1 block, got %d", len(m.blocks))
	}

	if len(m.blocks) > 0 {
		block := m.blocks[0]
		if block.Input != "Check the time" {
			t.Errorf("Expected input 'Check the time', got %q", block.Input)
		}
		if !strings.Contains(block.Output, "3:00 PM") {
			t.Errorf("Expected output to contain time, got %q", block.Output)
		}

		if block.AgentProcess == nil {
			t.Error("Expected AgentProcess to be set")
		} else {
			// Verify we have: 1 thought (text before tool call), 1 action, 1 observation
			thoughtCount := 0
			actionCount := 0
			observationCount := 0
			for _, step := range block.AgentProcess.Steps {
				switch step.Type {
				case ProcessStepThought:
					thoughtCount++
					if !strings.Contains(step.Content, "check the current time") {
						t.Errorf("Expected thought content about checking time, got %q", step.Content)
					}
				case ProcessStepAction:
					actionCount++
					if step.Content != "execute_command" {
						t.Errorf("Expected action 'execute_command', got %q", step.Content)
					}
				case ProcessStepObservation:
					observationCount++
					if !strings.Contains(step.Content, "Jan 30") {
						t.Errorf("Expected observation with date, got %q", step.Content)
					}
				}
			}
			if thoughtCount != 1 {
				t.Errorf("Expected 1 thought step, got %d", thoughtCount)
			}
			if actionCount != 1 {
				t.Errorf("Expected 1 action step, got %d", actionCount)
			}
			if observationCount != 1 {
				t.Errorf("Expected 1 observation step, got %d", observationCount)
			}
		}
	}
}

// Ensure time package is used
var _ = time.Now
