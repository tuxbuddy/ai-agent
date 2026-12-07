package prompt

import (
	"strings"
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/tools"
)

func TestBuildReActPrompt_WithTools(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(&tools.Tool{
		Name:        "test_tool",
		Description: "A test tool",
	})

	prompt := BuildReActPrompt(registry)

	if !strings.Contains(prompt, "ReAct") {
		t.Error("prompt should mention ReAct")
	}

	if !strings.Contains(prompt, "test_tool") {
		t.Error("prompt should list test_tool")
	}

	if !strings.Contains(prompt, "function calling") {
		t.Error("prompt should mention function calling")
	}

	if !strings.Contains(prompt, "final answer") {
		t.Error("prompt should mention final answer")
	}
}

func TestBuildReActPrompt_NilRegistry(t *testing.T) {
	prompt := BuildReActPrompt(nil)

	if !strings.Contains(prompt, "ReAct") {
		t.Error("prompt should mention ReAct even without tools")
	}

	if strings.Contains(prompt, "Available tools:") {
		t.Error("prompt should not have Available tools section when registry is nil")
	}
}

func TestBuilder_WriteRoleDescription(t *testing.T) {
	builder := NewBuilder(nil, nil, nil)
	var sb strings.Builder
	builder.writeRoleDescription(&sb)

	result := sb.String()

	if !strings.Contains(result, "Smart Operations Assistant") {
		t.Error("should contain Smart Operations Assistant header")
	}

	if !strings.Contains(result, "Safety First") {
		t.Error("should mention safety")
	}
}

func TestBuilder_WriteSafetyRules(t *testing.T) {
	builder := NewBuilder(nil, nil, nil)
	var sb strings.Builder
	builder.writeSafetyRules(&sb)

	result := sb.String()

	if !strings.Contains(result, "PROHIBITED") {
		t.Error("should contain prohibited section")
	}

	if !strings.Contains(result, "ALLOWED") {
		t.Error("should contain allowed section")
	}

	if !strings.Contains(result, "rm -rf") {
		t.Error("should mention rm -rf as prohibited")
	}
}
