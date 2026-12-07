package llm

import (
	"strings"
	"testing"
)

func TestProcessStreamSkipsUnexpectedChoiceType(t *testing.T) {
	badChunk := `{"choices":["unexpected-choice"]}`
	goodChunk := `{"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`
	stream := "data: " + badChunk + "\n\n" +
		"data: " + goodChunk + "\n\n" +
		"data: [DONE]\n\n"

	ch := make(chan StreamEvent, 16)
	c := &OpenAIClient{}
	resp, err := c.processStreamResponse(strings.NewReader(stream), ch)
	close(ch)
	if err != nil {
		t.Fatalf("processStreamResponse returned error: %v", err)
	}
	if resp == nil {
		t.Fatal("expected non-nil response")
	}
	if got := len(resp.Candidates); got != 1 {
		t.Fatalf("len(Candidates) = %d, want 1", got)
	}
	if got := resp.Candidates[0].Content.Parts[0].Text; got != "ok" {
		t.Fatalf("candidate text = %q, want ok", got)
	}
}
