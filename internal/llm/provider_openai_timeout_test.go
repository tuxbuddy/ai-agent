package llm

import (
	"context"
	"testing"
	"time"
)

// Tests for the IK2CN6 hardening: the LLM HTTP client keeps Timeout==0 for
// streaming, but every Generate/Stream call is guaranteed an upper deadline
// so a bare context.Background() cannot hang forever.

func TestNewOpenAIClient_DefaultRequestTimeout(t *testing.T) {
	c, err := NewOpenAIClient(&OpenAIConfig{
		APIKey:  "test-key",
		BaseURL: "https://api.openai.com/v1",
		Model:   "gpt-4-turbo",
	})
	if err != nil {
		t.Fatalf("NewOpenAIClient: %v", err)
	}
	if c.requestTimeout != DefaultRequestTimeout {
		t.Fatalf("default requestTimeout = %v, want %v", c.requestTimeout, DefaultRequestTimeout)
	}
}

func TestNewOpenAIClient_CustomRequestTimeout(t *testing.T) {
	custom := 90 * time.Second
	c, err := NewOpenAIClient(&OpenAIConfig{
		APIKey:         "test-key",
		BaseURL:        "https://api.openai.com/v1",
		Model:          "gpt-4-turbo",
		RequestTimeout: custom,
	})
	if err != nil {
		t.Fatalf("NewOpenAIClient: %v", err)
	}
	if c.requestTimeout != custom {
		t.Fatalf("requestTimeout = %v, want %v", c.requestTimeout, custom)
	}
}

func TestWithRequestDeadline_AppliesDeadlineToBareContext(t *testing.T) {
	c, err := NewOpenAIClient(&OpenAIConfig{
		APIKey:         "test-key",
		BaseURL:        "https://api.openai.com/v1",
		Model:          "gpt-4-turbo",
		RequestTimeout: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewOpenAIClient: %v", err)
	}

	ctx, cancel := c.withRequestDeadline(context.Background())
	defer cancel()

	_, ok := ctx.Deadline()
	if !ok {
		t.Fatal("bare context.Background() must receive a deadline via withRequestDeadline")
	}
}

func TestWithRequestDeadline_PreservesCallerDeadline(t *testing.T) {
	c, err := NewOpenAIClient(&OpenAIConfig{
		APIKey:         "test-key",
		BaseURL:        "https://api.openai.com/v1",
		Model:          "gpt-4-turbo",
		RequestTimeout: 5 * time.Minute, // client default is looser
	})
	if err != nil {
		t.Fatalf("NewOpenAIClient: %v", err)
	}

	// Caller supplies a tighter 2s deadline; the client must NOT override it
	// with its own 5m deadline.
	callerCtx, callerCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer callerCancel()
	callerDeadline, _ := callerCtx.Deadline()

	ctx, cancel := c.withRequestDeadline(callerCtx)
	defer cancel()

	got, ok := ctx.Deadline()
	if !ok {
		t.Fatal("context should still carry a deadline")
	}
	if !got.Equal(callerDeadline) {
		t.Fatalf("client overrode caller deadline: got %v, want %v", got, callerDeadline)
	}
}

func TestResolveRequestTimeout_Precedence(t *testing.T) {
	// env wins over config and default.
	t.Setenv("TUXAI_LLM_REQUEST_TIMEOUT_SEC", "42")
	if d := resolveRequestTimeout(10); d != 42*time.Second {
		t.Fatalf("env precedence: got %v, want 42s", d)
	}

	// env cleared -> config wins.
	t.Setenv("TUXAI_LLM_REQUEST_TIMEOUT_SEC", "")
	if d := resolveRequestTimeout(15); d != 15*time.Second {
		t.Fatalf("config fallback: got %v, want 15s", d)
	}

	// env invalid -> ignored, config wins.
	t.Setenv("TUXAI_LLM_REQUEST_TIMEOUT_SEC", "not-a-number")
	if d := resolveRequestTimeout(20); d != 20*time.Second {
		t.Fatalf("invalid env should be ignored: got %v, want 20s", d)
	}

	// neither env nor config -> default.
	t.Setenv("TUXAI_LLM_REQUEST_TIMEOUT_SEC", "")
	if d := resolveRequestTimeout(0); d != DefaultRequestTimeout {
		t.Fatalf("default fallback: got %v, want %v", d, DefaultRequestTimeout)
	}
}
