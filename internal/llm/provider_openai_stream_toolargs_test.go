package llm

import (
	"strings"
	"testing"
)

// Tests for the IK0XP4 fix in processStreamResponse.
//
// Bug being guarded against:
//   - 流式路径中，工具调用累积参数的 json.Unmarshal 错误被直接丢弃，
//     模型返回非法 JSON 参数时会以空参数静默继续，难以排查。
//
// Fix:
//   - 检查 json.Unmarshal 错误并 log.Warn（与非流式路径一致），
//     工具调用仍以 nil Args 投递，但不再静默忽略。
//
// 该测试固定“非法 JSON 参数不崩溃、Args 为 nil”这一不变量。

// TestProcessStream_InvalidToolCallArgs verifies that a streamed tool call
// whose accumulated arguments are invalid JSON does NOT crash and is emitted
// with nil Args (previously the unmarshal error was silently ignored).
func TestProcessStream_InvalidToolCallArgs(t *testing.T) {
	// 单个 tool_call delta，arguments 为非法 JSON 片段
	chunk := `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"get_weather","arguments":"{invalid"}}]}}]}`
	stream := "data: " + chunk + "\n\n" + "data: [DONE]\n\n"

	ch := make(chan StreamEvent, 16)
	c := &OpenAIClient{}
	resp, err := c.processStreamResponse(strings.NewReader(stream), ch)
	close(ch)
	if err != nil {
		t.Fatalf("expected no error on invalid tool args, got: %v", err)
	}
	if resp == nil {
		t.Fatal("expected non-nil response")
	}
	if len(resp.Candidates) == 0 {
		t.Fatal("expected at least one candidate")
	}
	var fc *FunctionCall
	for _, p := range resp.Candidates[0].Content.Parts {
		if p.FunctionCall != nil {
			fc = p.FunctionCall
			break
		}
	}
	if fc == nil {
		t.Fatal("expected a function call part in the response")
	}
	if fc.Name != "get_weather" {
		t.Errorf("function name = %q, want get_weather", fc.Name)
	}
	if len(fc.Args) != 0 {
		t.Errorf("expected nil/empty Args for invalid JSON, got: %v", fc.Args)
	}
}

// TestProcessStream_ValidToolCallArgs verifies the happy path: valid JSON
// arguments are parsed into the FunctionCall.Args map.
func TestProcessStream_ValidToolCallArgs(t *testing.T) {
	chunk := `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_2","function":{"name":"get_weather","arguments":"{\"city\":\"北京\"}"}}]}}]}`
	stream := "data: " + chunk + "\n\n" + "data: [DONE]\n\n"

	ch := make(chan StreamEvent, 16)
	c := &OpenAIClient{}
	resp, err := c.processStreamResponse(strings.NewReader(stream), ch)
	close(ch)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if resp == nil || len(resp.Candidates) == 0 {
		t.Fatal("expected non-nil response with candidates")
	}
	var fc *FunctionCall
	for _, p := range resp.Candidates[0].Content.Parts {
		if p.FunctionCall != nil {
			fc = p.FunctionCall
			break
		}
	}
	if fc == nil {
		t.Fatal("expected a function call part")
	}
	if fc.Name != "get_weather" {
		t.Errorf("name = %q, want get_weather", fc.Name)
	}
	if v, ok := fc.Args["city"].(string); !ok || v != "北京" {
		t.Errorf("Args[city] = %v, want 北京", fc.Args["city"])
	}
}
