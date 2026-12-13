package llm

// runtime_model_test.go — chat.Model 接缝适配器测试（issue #1）。
//
// 用脚本化 stub Client（零网络）验证：消息/工具面双向映射、历史重灌
// 语义、system 头提取、trailing tool 结果合并、DeltaAggregator 归并。

import (
	"context"
	"errors"
	"strings"
	"testing"

	rtchat "github.com/yi-nology/goagent-runtime/chat"
)

// stubClient 最小 Client 桩：记录 SetHistory 与发送参数，回放脚本流。
type stubClient struct {
	BaseClient // 复用历史管理等通用实现（不触网）

	setHistoryCalls [][]Content
	sentParams      *SendMessageParams
	streamEvents    []StreamEvent // SendMessageStream 依次回放
	streamErr       error
}

func newStubClient() *stubClient {
	return &stubClient{BaseClient: *NewBaseClient(&GenerateContentConfig{})}
}

func (s *stubClient) SetHistory(history []Content) {
	s.setHistoryCalls = append(s.setHistoryCalls, history)
	s.BaseClient.SetHistory(history)
}

func (s *stubClient) SendMessage(ctx context.Context, params *SendMessageParams) (*GenerateContentResponse, error) {
	s.sentParams = params
	return &GenerateContentResponse{}, errors.New("stub: use stream path")
}

func (s *stubClient) SendMessageStream(ctx context.Context, params *SendMessageParams) (<-chan StreamEvent, error) {
	s.sentParams = params
	ch := make(chan StreamEvent, len(s.streamEvents)+2)
	for _, ev := range s.streamEvents {
		ch <- ev
	}
	if s.streamErr != nil {
		ch <- StreamEvent{Type: StreamEventError, Error: s.streamErr}
	}
	ch <- StreamEvent{Type: StreamEventDone}
	close(ch)
	return ch, nil
}

// TestRuntimeModelFinalAnswer 纯文本两片 + usage → 聚合 Content、OnDelta 旁路。
func TestRuntimeModelFinalAnswer(t *testing.T) {
	sc := newStubClient()
	sc.streamEvents = []StreamEvent{
		{Type: StreamEventChunk, Chunk: &GenerateContentResponse{Candidates: []Candidate{{
			Content: Content{Parts: []Part{{Text: "你好"}}},
		}}}},
		{Type: StreamEventChunk, Chunk: &GenerateContentResponse{
			Candidates: []Candidate{{
				Content: Content{Parts: []Part{{Text: "，世界"}}},
			}},
			UsageMetadata: &UsageMetadata{PromptTokenCount: 10, CandidatesTokenCount: 5, TotalTokenCount: 15},
		}},
	}
	var deltas []rtchat.Delta
	resp, err := AsRuntimeModel(sc).Chat(context.Background(), rtchat.ChatRequest{
		Messages: []rtchat.Message{
			{Role: rtchat.RoleSystem, Content: "sys"},
			{Role: rtchat.RoleUser, Content: "hi"},
		},
		OnDelta: func(d rtchat.Delta) { deltas = append(deltas, d) },
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Content != "你好，世界" {
		t.Errorf("Content=%q, want 你好，世界", resp.Content)
	}
	if resp.Usage == nil || resp.Usage.TotalTokens != 15 {
		t.Errorf("Usage=%+v, want TotalTokens=15", resp.Usage)
	}
	if len(deltas) != 2 || deltas[0].Text != "你好" {
		t.Errorf("OnDelta deltas=%+v", deltas)
	}
	// system 头应抽出为 SystemInstruction，末条 user 作为本次输入。
	if sc.sentParams.Config.SystemInstruction != "sys" {
		t.Errorf("SystemInstruction=%q, want sys", sc.sentParams.Config.SystemInstruction)
	}
	if len(sc.sentParams.Message) != 1 || sc.sentParams.Message[0].Text != "hi" {
		t.Errorf("Message=%+v, want [hi]", sc.sentParams.Message)
	}
	// 历史重灌：system 头不在历史里（已转 SystemInstruction）。
	if len(sc.setHistoryCalls) != 1 || len(sc.setHistoryCalls[0]) != 0 {
		t.Errorf("SetHistory calls=%+v, want one empty prior", sc.setHistoryCalls)
	}
}

// TestRuntimeModelToolCall 流式 FunctionCall → ToolCalls（Arguments JSON 串）。
func TestRuntimeModelToolCall(t *testing.T) {
	sc := newStubClient()
	sc.streamEvents = []StreamEvent{
		{Type: StreamEventChunk, Chunk: &GenerateContentResponse{Candidates: []Candidate{{
			Content: Content{Parts: []Part{{FunctionCall: &FunctionCall{
				Name: "bash", Args: map[string]interface{}{"command": "ls"}, ID: "c1",
			}}}},
		}}}},
	}
	resp, err := AsRuntimeModel(sc).Chat(context.Background(), rtchat.ChatRequest{
		Messages: []rtchat.Message{{Role: rtchat.RoleUser, Content: "ls"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if len(resp.ToolCalls) != 1 {
		t.Fatalf("ToolCalls=%+v, want 1", resp.ToolCalls)
	}
	tc := resp.ToolCalls[0]
	if tc.ID != "c1" || tc.Name != "bash" {
		t.Errorf("ToolCall=%+v", tc)
	}
	if !strings.Contains(tc.Arguments, `"command"`) || !strings.Contains(tc.Arguments, `"ls"`) {
		t.Errorf("Arguments=%q, want JSON of {command: ls}", tc.Arguments)
	}
}

// TestRuntimeModelHistoryReseeding 多轮请求：SetHistory 收到除末段外的全量历史。
func TestRuntimeModelHistoryReseeding(t *testing.T) {
	sc := newStubClient()
	sc.streamEvents = []StreamEvent{{Type: StreamEventChunk, Chunk: &GenerateContentResponse{Candidates: []Candidate{{
		Content: Content{Parts: []Part{{Text: "ok"}}},
	}}}}}
	_, err := AsRuntimeModel(sc).Chat(context.Background(), rtchat.ChatRequest{
		Messages: []rtchat.Message{
			{Role: rtchat.RoleSystem, Content: "sys"},
			{Role: rtchat.RoleUser, Content: "q1"},
			{Role: rtchat.RoleAssistant, Content: "a1"},
			{Role: rtchat.RoleUser, Content: "q2"},
		},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	prior := sc.setHistoryCalls[0]
	if len(prior) != 2 {
		t.Fatalf("prior history=%+v, want 2 contents (q1/a1)", prior)
	}
	if prior[0].Role != "user" || prior[0].Parts[0].Text != "q1" {
		t.Errorf("prior[0]=%+v", prior[0])
	}
	if prior[1].Role != "model" || prior[1].Parts[0].Text != "a1" {
		t.Errorf("prior[1]=%+v, want assistant→model", prior[1])
	}
	if sc.sentParams.Message[0].Text != "q2" {
		t.Errorf("sent message=%+v, want q2", sc.sentParams.Message)
	}
}

// TestRuntimeModelToolResultTail trailing tool 消息合并为 FunctionResponse 部件。
func TestRuntimeModelToolResultTail(t *testing.T) {
	sc := newStubClient()
	sc.streamEvents = []StreamEvent{{Type: StreamEventDone}}
	_, err := AsRuntimeModel(sc).Chat(context.Background(), rtchat.ChatRequest{
		Messages: []rtchat.Message{
			{Role: rtchat.RoleUser, Content: "run"},
			{Role: rtchat.RoleAssistant, ToolCalls: []rtchat.ToolCall{{ID: "c1", Name: "bash", Arguments: "{}"}}},
			{Role: rtchat.RoleTool, ToolCallID: "c1", Content: "out"},
		},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	parts := sc.sentParams.Message
	if len(parts) != 1 || parts[0].FunctionResponse == nil {
		t.Fatalf("sent parts=%+v, want one FunctionResponse", parts)
	}
	fr := parts[0].FunctionResponse
	if fr.ID != "c1" {
		t.Errorf("FunctionResponse.ID=%q, want c1", fr.ID)
	}
	if v, ok := fr.Response["result"].(string); !ok || v != "out" {
		t.Errorf("FunctionResponse.Response=%+v, want result=out", fr.Response)
	}
	// 历史 = user + assistant（tool 结果不算历史）。
	if got := sc.setHistoryCalls[0]; len(got) != 2 {
		t.Errorf("prior history len=%d, want 2", len(got))
	}
}

// TestLLMContentsToRuntimeMessagesPairing 恢复入向转换：assistant 调用与
// tool 回填必须按 ID 配对（满足 agentloop verifyHistory 的完整性口径）。
func TestLLMContentsToRuntimeMessagesPairing(t *testing.T) {
	contents := []Content{
		{Role: "user", Parts: []Part{{Text: "run"}}},
		{Role: "model", Parts: []Part{{FunctionCall: &FunctionCall{Name: "bash", Args: map[string]interface{}{"command": "ls"}, ID: "c1"}}}},
		{Role: "tool", Parts: []Part{{FunctionResponse: &FunctionResponse{Name: "bash", Response: map[string]interface{}{"result": "out"}, ID: "c1"}}}},
	}
	msgs := LLMContentsToRuntimeMessages(contents)
	if len(msgs) != 3 {
		t.Fatalf("msgs=%+v, want 3", msgs)
	}
	if msgs[1].Role != rtchat.RoleAssistant || len(msgs[1].ToolCalls) != 1 || msgs[1].ToolCalls[0].ID != "c1" {
		t.Errorf("assistant msg=%+v", msgs[1])
	}
	if msgs[2].Role != rtchat.RoleTool || msgs[2].ToolCallID != "c1" || msgs[2].Content != "out" {
		t.Errorf("tool msg=%+v", msgs[2])
	}
	if !strings.Contains(msgs[1].ToolCalls[0].Arguments, "ls") {
		t.Errorf("arguments=%q, want ls", msgs[1].ToolCalls[0].Arguments)
	}
}

// TestRuntimeToolsToLLM 工具面出/入向转换保真。
func TestRuntimeToolsToLLM(t *testing.T) {
	specs := []rtchat.ToolSpec{{
		Name: "bash", Description: "run shell",
		Parameters: `{"type":"object","properties":{"command":{"type":"string"}}}`,
	}}
	tools := runtimeToolsToLLM(specs)
	if len(tools) != 1 || len(tools[0].FunctionDeclarations) != 1 {
		t.Fatalf("tools=%+v", tools)
	}
	fd := tools[0].FunctionDeclarations[0]
	if fd.Name != "bash" || fd.Parameters["type"] != "object" {
		t.Errorf("decl=%+v", fd)
	}
	if runtimeToolsToLLM(nil) != nil {
		t.Error("empty specs should map to nil tools")
	}
}
