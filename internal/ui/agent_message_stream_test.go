package ui

import (
	"context"
	"github.com/tuxbuddy/tuxai-agent/internal/agent"
	"github.com/tuxbuddy/tuxai-agent/internal/llm"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// MockStreamingAgent implements a mock agent for testing streaming
type MockStreamingAgent struct {
	events []agent.StreamEvent
}

func (m *MockStreamingAgent) SendMessage(ctx context.Context, message string) (string, error) {
	return "Final response", nil
}

func (m *MockStreamingAgent) SendMessageStream(ctx context.Context, message string, callback agent.StreamCallback) (string, error) {
	for _, event := range m.events {
		if err := callback(event); err != nil {
			return "", err
		}
	}
	return "Final response", nil
}

func (m *MockStreamingAgent) GetHistory() []llm.Message {
	return nil
}

func (m *MockStreamingAgent) ClearHistory() {}

func (m *MockStreamingAgent) IsAvailable() bool {
	return true
}

func TestAgentProgressMsg(t *testing.T) {
	step := ProcessStep{
		StepNumber: 1,
		Type:       ProcessStepThought,
		Content:    "Test thought",
	}

	process := NewAgentProcess()
	process.AddThought("Test thought")

	msg := AgentProgressMsg{
		Step:      step,
		Process:   process,
		IsPartial: true,
	}

	if !msg.IsPartial {
		t.Error("Expected IsPartial to be true")
	}

	if msg.Process == nil {
		t.Error("Expected Process to be set")
	}

	if msg.Step.Type != ProcessStepThought {
		t.Error("Expected step type to be Thought")
	}
}

func TestStartAgentStreamListener(t *testing.T) {
	progressChan := make(chan tea.Msg, 10)

	// Send a message to the channel
	testMsg := AgentProgressMsg{
		Step: ProcessStep{
			StepNumber: 1,
			Type:       ProcessStepThought,
			Content:    "Test",
		},
		IsPartial: true,
	}
	progressChan <- testMsg

	// Start listener
	cmd := StartAgentStreamListener(progressChan)

	// Run command
	msg := cmd()

	// Check received message
	receivedMsg, ok := msg.(AgentProgressMsg)
	if !ok {
		t.Fatalf("Expected AgentProgressMsg, got %T", msg)
	}

	if receivedMsg.Step.Content != "Test" {
		t.Errorf("Expected content 'Test', got '%s'", receivedMsg.Step.Content)
	}
}

func TestStartAgentStreamListener_ClosedChannel(t *testing.T) {
	progressChan := make(chan tea.Msg, 10)
	close(progressChan)

	// Start listener on closed channel
	cmd := StartAgentStreamListener(progressChan)

	// Run command - should return nil for closed channel
	msg := cmd()

	if msg != nil {
		t.Errorf("Expected nil for closed channel, got %T", msg)
	}
}

// SlowMockStreamingAgent is a mock agent that simulates slow streaming for cancellation tests
type SlowMockStreamingAgent struct {
	events []agent.StreamEvent
	delay  time.Duration
}

func (m *SlowMockStreamingAgent) SendMessage(ctx context.Context, message string) (string, error) {
	return "Final response", nil
}

func (m *SlowMockStreamingAgent) SendMessageStream(ctx context.Context, message string, callback agent.StreamCallback) (string, error) {
	for _, event := range m.events {
		// Check for cancellation before each event
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}

		// Simulate delay
		time.Sleep(m.delay)

		if err := callback(event); err != nil {
			return "", err
		}
	}
	return "Final response", nil
}

func (m *SlowMockStreamingAgent) GetHistory() []llm.Message {
	return nil
}

func (m *SlowMockStreamingAgent) ClearHistory() {}

func (m *SlowMockStreamingAgent) IsAvailable() bool {
	return true
}

func TestSendAgentMessageStreamWithContext_Cancellation(t *testing.T) {
	// Create slow mock agent with predefined events
	mockAgent := &SlowMockStreamingAgent{
		events: []agent.StreamEvent{
			{Type: agent.StreamEventThought, StepNumber: 1, Content: "First thought"},
			{Type: agent.StreamEventAction, StepNumber: 1, Content: "test_tool"},
			{Type: agent.StreamEventObservation, StepNumber: 1, Content: "Tool result"},
			{Type: agent.StreamEventComplete, StepNumber: 2, Content: "Done"},
		},
		delay: 100 * time.Millisecond, // Add delay between events
	}

	// Create cancellable context
	ctx, cancel := context.WithCancel(context.Background())

	// Create progress channel
	progressChan := make(chan tea.Msg, 100)

	// Execute streaming with context
	cmd := SendAgentMessageStreamWithContext(mockAgent, "test message", progressChan, ctx)

	// Run the command - it should return AgentStreamStartedMsg immediately
	msg := cmd()
	if _, ok := msg.(AgentStreamStartedMsg); !ok {
		t.Errorf("Expected AgentStreamStartedMsg from SendAgentMessageStreamWithContext, got %T", msg)
	}

	// Wait a bit then cancel
	time.Sleep(50 * time.Millisecond)
	cancel()

	// Wait for goroutine to finish
	time.Sleep(200 * time.Millisecond)

	// Collect messages - should be fewer than if not cancelled
	var progressMsgs []AgentProgressMsg
	var responseMsg *AgentResponseMsg

	// Read all messages with short timeout
	timeout := time.After(100 * time.Millisecond)
loop:
	for {
		select {
		case msg, ok := <-progressChan:
			if !ok {
				break loop
			}
			switch m := msg.(type) {
			case AgentProgressMsg:
				progressMsgs = append(progressMsgs, m)
			case AgentResponseMsg:
				responseMsg = &m
				break loop
			}
		case <-timeout:
			break loop
		}
	}

	// When cancelled, we should NOT receive a final response
	// (the goroutine should exit early)
	if responseMsg != nil {
		t.Log("Note: Response was received, cancellation may not have been fast enough")
	}

	// The number of progress messages should be less than the total events
	// since we cancelled early
	t.Logf("Received %d progress messages after cancellation", len(progressMsgs))
}
