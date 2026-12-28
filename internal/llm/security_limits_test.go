package llm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/tuxbuddy/ai-agent/internal/httpbody"
	"github.com/tuxbuddy/ai-agent/pkg/logger"
)

func TestOpenAIDebugLogsDoNotExposePayloads(t *testing.T) {
	const promptSecret = "PROMPT_SECRET_7c3f1a"
	const responseSecret = "RESPONSE_SECRET_91d2be"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), promptSecret) {
			t.Errorf("request body did not contain test prompt")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, responseSecret)
	}))
	defer server.Close()

	var logs bytes.Buffer
	restore := captureLLMDebugLogs(&logs)
	defer restore()

	client := newClient(t, server.URL)
	_, err := client.SendMessage(context.Background(), &SendMessageParams{
		Message: []Part{{Text: promptSecret}},
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}

	output := logs.String()
	if strings.Contains(output, promptSecret) || strings.Contains(output, responseSecret) {
		t.Fatalf("debug log leaked model payload:\n%s", output)
	}
	if !strings.Contains(output, "sha256=") {
		t.Fatalf("debug log did not record payload fingerprints:\n%s", output)
	}
}

func TestOpenAIStreamDebugLogsDoNotExposePayloads(t *testing.T) {
	const promptSecret = "STREAM_PROMPT_SECRET_51b3"
	const responseSecret = "STREAM_RESPONSE_SECRET_9e17"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), promptSecret) {
			t.Errorf("request body did not contain test prompt")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}]}\n\n", responseSecret)
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	var logs bytes.Buffer
	restore := captureLLMDebugLogs(&logs)
	defer restore()

	client := newClient(t, server.URL)
	ch, err := client.SendMessageStream(context.Background(), &SendMessageParams{
		Message: []Part{{Text: promptSecret}},
	})
	if err != nil {
		t.Fatalf("SendMessageStream: %v", err)
	}
	for event := range ch {
		if event.Type == StreamEventError {
			t.Fatalf("stream error: %v", event.Error)
		}
	}

	output := logs.String()
	if strings.Contains(output, promptSecret) || strings.Contains(output, responseSecret) {
		t.Fatalf("debug log leaked streaming payload:\n%s", output)
	}
}

func TestOpenAIErrorResponsesAreRedactedAndLimited(t *testing.T) {
	t.Run("redacted", func(t *testing.T) {
		const secret = "ERROR_SECRET_6b98"
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"error":%q}`, secret)
		}))
		defer server.Close()

		var logs bytes.Buffer
		restore := captureLLMDebugLogs(&logs)
		defer restore()

		_, err := newClient(t, server.URL).SendMessage(context.Background(), &SendMessageParams{Message: []Part{{Text: "hi"}}})
		if err == nil {
			t.Fatal("SendMessage succeeded, want API error")
		}
		if strings.Contains(err.Error(), secret) || strings.Contains(logs.String(), secret) {
			t.Fatalf("error path leaked response body: err=%v logs=%s", err, logs.String())
		}
		if !strings.Contains(err.Error(), "sha256=") {
			t.Fatalf("error = %v, want payload fingerprint", err)
		}
	})

	t.Run("oversized", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprint(w, "secret"+strings.Repeat("x", int(httpbody.MaxErrorBytes)))
		}))
		defer server.Close()

		_, err := newClient(t, server.URL).SendMessage(context.Background(), &SendMessageParams{Message: []Part{{Text: "hi"}}})
		if err == nil || !strings.Contains(err.Error(), "response body exceeds limit") {
			t.Fatalf("err = %v, want explicit oversized error", err)
		}
		if strings.Contains(err.Error(), "secret") {
			t.Fatalf("error leaked body: %v", err)
		}
	})
}

func TestOpenAIRejectsOversizedSuccessResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.FormatInt(httpbody.MaxResponseBytes+1, 10))
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	_, err := newClient(t, server.URL).SendMessage(context.Background(), &SendMessageParams{Message: []Part{{Text: "hi"}}})
	var tooLarge *httpbody.TooLargeError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("err = %v, want *httpbody.TooLargeError", err)
	}
}

func captureLLMDebugLogs(dst io.Writer) func() {
	previous := log
	log = logger.NewWithWriter(dst, logger.LevelDebug, "llm-test")
	return func() { log = previous }
}
