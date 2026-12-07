package llm

import "testing"

func TestParseResponseSkipsUnexpectedChoiceType(t *testing.T) {
	body := []byte(`{
		"id": "chatcmpl-test",
		"model": "test-model",
		"choices": [
			"unexpected-choice",
			{
				"message": {
					"role": "assistant",
					"content": "ok"
				},
				"finish_reason": "stop"
			}
		]
	}`)

	c := &OpenAIClient{}
	resp, err := c.parseResponse(body)
	if err != nil {
		t.Fatalf("parseResponse returned error: %v", err)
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
