package shell

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestNewStreamRenderer(t *testing.T) {
	var buf bytes.Buffer
	r := NewStreamRenderer(&buf)

	if r == nil {
		t.Fatal("expected non-nil stream renderer")
	}
	if r.stepCount != 0 {
		t.Error("stepCount should start at 0")
	}
	if r.toolCalls != 0 {
		t.Error("toolCalls should start at 0")
	}
}

func TestStreamRenderer_RenderHeader(t *testing.T) {
	var buf bytes.Buffer
	r := NewStreamRenderer(&buf)

	r.RenderHeader()

	output := buf.String()
	if !strings.Contains(output, "AI") {
		t.Error("header should contain 'AI'")
	}
	if !strings.Contains(output, boxHorizontal) {
		t.Error("header should contain horizontal box character")
	}
}

func TestStreamRenderer_RenderFooter(t *testing.T) {
	var buf bytes.Buffer
	r := NewStreamRenderer(&buf)

	r.RenderFooter(3, 2)

	output := buf.String()
	if !strings.Contains(output, "Done") {
		t.Error("footer should contain 'Done'")
	}
	if !strings.Contains(output, "3 steps") {
		t.Error("footer should contain step count")
	}
	if !strings.Contains(output, "2 tool calls") {
		t.Error("footer should contain tool call count")
	}
}

func TestStreamRenderer_RenderFooter_NoStepsTools(t *testing.T) {
	var buf bytes.Buffer
	r := NewStreamRenderer(&buf)

	r.RenderFooter(0, 0)

	output := buf.String()
	if !strings.Contains(output, "Done") {
		t.Error("footer should contain 'Done'")
	}
	if strings.Contains(output, "steps") {
		t.Error("footer should not contain 'steps' when 0")
	}
}

func TestStreamRenderer_RenderFooter_InternalCounts(t *testing.T) {
	var buf bytes.Buffer
	r := NewStreamRenderer(&buf)

	// Set internal counts
	r.stepCount = 5
	r.toolCalls = 3

	// When passing 0, should use internal counts
	r.RenderFooter(0, 0)

	output := buf.String()
	if !strings.Contains(output, "5 steps") {
		t.Error("should use internal stepCount")
	}
	if !strings.Contains(output, "3 tool calls") {
		t.Error("should use internal toolCalls")
	}
}

func TestStreamRenderer_RenderErrorFooter(t *testing.T) {
	var buf bytes.Buffer
	r := NewStreamRenderer(&buf)

	r.RenderErrorFooter(errors.New("connection timeout"))

	output := buf.String()
	if !strings.Contains(output, "Error") {
		t.Error("error footer should contain 'Error'")
	}
	if !strings.Contains(output, "connection timeout") {
		t.Error("error footer should contain error message")
	}
	if !strings.Contains(output, "Failed") {
		t.Error("error footer should contain 'Failed'")
	}
}

func TestStreamRenderer_RenderThought(t *testing.T) {
	var buf bytes.Buffer
	r := NewStreamRenderer(&buf)

	r.RenderThoughtStart()
	output := buf.String()
	if !strings.Contains(output, "Thinking") {
		t.Error("thought start should contain 'Thinking'")
	}

	buf.Reset()
	r.RenderThoughtChunk("I need to analyze the logs")
	output = buf.String()
	if !strings.Contains(output, "I need to analyze the logs") {
		t.Error("thought chunk should contain the content")
	}

	buf.Reset()
	r.RenderThoughtEnd()
	output = buf.String()
	if !strings.Contains(output, boxVertical) {
		t.Error("thought end should contain vertical box character")
	}
}

func TestStreamRenderer_RenderAction(t *testing.T) {
	var buf bytes.Buffer
	r := NewStreamRenderer(&buf)

	params := map[string]string{
		"command": "kubectl get pods",
		"timeout": "30s",
	}
	r.RenderActionStart("execute_command", params)

	output := buf.String()
	if !strings.Contains(output, "Step 1") {
		t.Error("action should contain step number")
	}
	if !strings.Contains(output, "execute_command") {
		t.Error("action should contain tool name")
	}
	if !strings.Contains(output, "kubectl get pods") {
		t.Error("action should contain parameter value")
	}

	if r.stepCount != 1 {
		t.Errorf("stepCount should be 1, got %d", r.stepCount)
	}
	if r.toolCalls != 1 {
		t.Errorf("toolCalls should be 1, got %d", r.toolCalls)
	}
}

func TestStreamRenderer_MultipleActions(t *testing.T) {
	var buf bytes.Buffer
	r := NewStreamRenderer(&buf)

	r.RenderActionStart("tool1", nil)
	r.RenderActionStart("tool2", nil)
	r.RenderActionStart("tool3", nil)

	if r.stepCount != 3 {
		t.Errorf("expected 3 steps, got %d", r.stepCount)
	}
	if r.toolCalls != 3 {
		t.Errorf("expected 3 tool calls, got %d", r.toolCalls)
	}

	output := buf.String()
	if !strings.Contains(output, "Step 3") {
		t.Error("should contain Step 3")
	}
}

func TestStreamRenderer_ActionComplete(t *testing.T) {
	var buf bytes.Buffer
	r := NewStreamRenderer(&buf)

	// Without spinner
	r.RenderActionComplete(true, "Success")
	output := buf.String()
	if !strings.Contains(output, "[v]") {
		t.Error("success should contain [v]")
	}

	buf.Reset()
	r.RenderActionComplete(false, "Failed")
	output = buf.String()
	if !strings.Contains(output, "[x]") {
		t.Error("failure should contain [x]")
	}
}

func TestStreamRenderer_ActionProgress(t *testing.T) {
	var buf bytes.Buffer
	r := NewStreamRenderer(&buf)

	r.RenderActionProgress("Executing command...")
	if r.spinner == nil {
		t.Error("spinner should be set after RenderActionProgress")
	}

	// Complete should stop the spinner
	r.RenderActionComplete(true, "Done")
	if r.spinner != nil {
		t.Error("spinner should be nil after RenderActionComplete")
	}
}

func TestStreamRenderer_FinalAnswer(t *testing.T) {
	var buf bytes.Buffer
	r := NewStreamRenderer(&buf)

	r.RenderFinalAnswerStart()
	output := buf.String()
	if !strings.Contains(output, "Answer") {
		t.Error("final answer start should contain 'Answer'")
	}

	buf.Reset()
	r.RenderFinalAnswerChunk("The pods are ")
	r.RenderFinalAnswerChunk("running normally.")
	output = buf.String()
	if !strings.Contains(output, "The pods are running normally.") {
		t.Error("should contain streamed content")
	}

	buf.Reset()
	r.RenderFinalAnswerEnd()
	output = buf.String()
	if output == "" {
		t.Error("final answer end should produce output (newline)")
	}
}

func TestStreamRenderer_StreamingCursor(t *testing.T) {
	var buf bytes.Buffer
	r := NewStreamRenderer(&buf)

	r.RenderStreamingCursor()
	output := buf.String()
	if !strings.Contains(output, "▍") {
		t.Error("streaming cursor should contain block cursor")
	}

	buf.Reset()
	r.EraseStreamingCursor()
	output = buf.String()
	if !strings.Contains(output, "\b") {
		t.Error("erase cursor should contain backspace")
	}
}

func TestStreamRenderer_FullFlow(t *testing.T) {
	var buf bytes.Buffer
	r := NewStreamRenderer(&buf)

	// Simulate a complete AI response flow
	r.RenderHeader()
	r.RenderThoughtStart()
	r.RenderThoughtChunk("Analyzing the request...")
	r.RenderThoughtEnd()
	r.RenderActionStart("list_pods", map[string]string{"namespace": "default"})
	r.RenderActionComplete(true, "Found 3 pods")
	r.RenderFinalAnswerStart()
	r.RenderFinalAnswerChunk("You have 3 pods running.")
	r.RenderFinalAnswerEnd()
	r.RenderFooter(0, 0)

	output := buf.String()
	if !strings.Contains(output, "AI") {
		t.Error("full flow should contain AI header")
	}
	if !strings.Contains(output, "Analyzing") {
		t.Error("full flow should contain thought")
	}
	if !strings.Contains(output, "list_pods") {
		t.Error("full flow should contain action")
	}
	if !strings.Contains(output, "3 pods") {
		t.Error("full flow should contain answer")
	}
	if !strings.Contains(output, "Done") {
		t.Error("full flow should contain footer")
	}
}
