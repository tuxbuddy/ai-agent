package executor

// runtime_react_test.go — runtime agentloop 执行器测试（issue #1）。
//
// 脚本化 stub Client（零网络）端到端验证：工具回合 → 终答、流式事件
// 序、快照历史导出（无 system 头、双引擎互读形态）、Reset 换代。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	rtchat "github.com/yi-nology/goagent-runtime/chat"

	"github.com/tuxbuddy/ai-agent/internal/llm"
	"github.com/tuxbuddy/ai-agent/internal/tools"
)

// scriptClient 脚本化 llm.Client：按调用次序回放流式块。
type scriptClient struct {
	mu      sync.Mutex
	rounds  [][]llm.StreamEvent // 第 n 次 Chat 的流事件脚本
	calls   int
	history []llm.Content
	sysIns  []string // 每次 Chat 看到的 SystemInstruction
}

func (s *scriptClient) SendMessage(ctx context.Context, params *llm.SendMessageParams) (*llm.GenerateContentResponse, error) {
	return nil, errors.New("script: stream-only")
}

func (s *scriptClient) SendMessageStream(ctx context.Context, params *llm.SendMessageParams) (<-chan llm.StreamEvent, error) {
	s.mu.Lock()
	i := s.calls
	s.calls++
	if params.Config != nil {
		s.sysIns = append(s.sysIns, params.Config.SystemInstruction)
	}
	script := s.rounds[i]
	s.mu.Unlock()

	ch := make(chan llm.StreamEvent, len(script)+2)
	for _, ev := range script {
		ch <- ev
	}
	ch <- llm.StreamEvent{Type: llm.StreamEventDone}
	close(ch)
	return ch, nil
}

func (s *scriptClient) GetHistory(curated bool) []llm.Content {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]llm.Content, len(s.history))
	copy(out, s.history)
	return out
}

func (s *scriptClient) AddHistory(c llm.Content) {
	s.mu.Lock()
	s.history = append(s.history, c)
	s.mu.Unlock()
}
func (s *scriptClient) SetHistory(h []llm.Content)     { s.mu.Lock(); s.history = h; s.mu.Unlock() }
func (s *scriptClient) ClearHistory()                  { s.mu.Lock(); s.history = nil; s.mu.Unlock() }
func (s *scriptClient) SetTools(tools []llm.Tool)      {}
func (s *scriptClient) GetLastPromptTokenCount() int   { return 0 }
func (s *scriptClient) GetMetrics() *llm.ClientMetrics { return &llm.ClientMetrics{} }
func (s *scriptClient) Close() error                   { return nil }

// scriptExecutor 最小 LLMExecutor 桩：只暴露 GetClient/ClearHistory。
type scriptExecutor struct{ c llm.Client }

func (e *scriptExecutor) SendMessage(ctx context.Context, message string) (*llm.LLMResponse, error) {
	return nil, errors.New("script: unused")
}
func (e *scriptExecutor) SendMessageStream(ctx context.Context, message string, cb llm.LLMStreamCallback) (*llm.LLMResponse, error) {
	return nil, errors.New("script: unused")
}
func (e *scriptExecutor) SendToolResults(ctx context.Context, results []llm.ToolResult) (*llm.LLMResponse, error) {
	return nil, errors.New("script: unused")
}
func (e *scriptExecutor) SendToolResultsStream(ctx context.Context, results []llm.ToolResult, cb llm.LLMStreamCallback) (*llm.LLMResponse, error) {
	return nil, errors.New("script: unused")
}
func (e *scriptExecutor) ClearHistory()                         { e.c.ClearHistory() }
func (e *scriptExecutor) GetHistory(curated bool) []llm.Content { return e.c.GetHistory(curated) }
func (e *scriptExecutor) GetClient() llm.Client                 { return e.c }

// textChunk 构造一个文本增量块。
func textChunk(text string) llm.StreamEvent {
	return llm.StreamEvent{Type: llm.StreamEventChunk, Chunk: &llm.GenerateContentResponse{
		Candidates: []llm.Candidate{{Content: llm.Content{Parts: []llm.Part{{Text: text}}}}},
	}}
}

// toolCallChunk 构造一个完整工具调用块。
func toolCallChunk(id, name string, argsJSON string) llm.StreamEvent {
	return llm.StreamEvent{Type: llm.StreamEventChunk, Chunk: &llm.GenerateContentResponse{
		Candidates: []llm.Candidate{{Content: llm.Content{Parts: []llm.Part{{
			FunctionCall: &llm.FunctionCall{
				Name: name, ID: id,
				Args: map[string]interface{}{"_script": argsJSON},
			},
		}}}}},
	}}
}

func newTestRegistry(t *testing.T, executed *[]string) *tools.Registry {
	t.Helper()
	reg := tools.NewRegistry()
	reg.Register(&tools.Tool{
		Name:        "probe",
		Description: "test tool",
		Parameters:  map[string]interface{}{"type": "object"},
		Handler: func(ctx context.Context, params map[string]interface{}) (string, error) {
			*executed = append(*executed, "probe")
			return "probe-out", nil
		},
	})
	return reg
}

// TestRuntimeReActToolRoundAndFinal 工具回合 → 终答的端到端（脚本两轮）。
func TestRuntimeReActToolRoundAndFinal(t *testing.T) {
	var executed []string
	sc := &scriptClient{rounds: [][]llm.StreamEvent{
		{toolCallChunk("c1", "probe", "{}")},
		{textChunk("final answer here")},
	}}
	reg := newTestRegistry(t, &executed)

	e, err := NewRuntimeReActExecutor(ReActConfig{
		Executor:     &scriptExecutor{c: sc},
		ToolRegistry: reg,
		MaxSteps:     5,
	})
	if err != nil {
		t.Fatalf("NewRuntimeReActExecutor: %v", err)
	}

	ans, err := e.Execute(context.Background(), "run probe")
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if ans != "final answer here" {
		t.Errorf("answer=%q, want final answer here", ans)
	}
	if len(executed) != 1 || executed[0] != "probe" {
		t.Errorf("executed=%v, want [probe]", executed)
	}

	// Steps：1 个工具步 + 1 个终答步。
	steps := e.GetSteps()
	if len(steps) != 2 {
		t.Fatalf("steps=%d, want 2", len(steps))
	}
	if steps[0].Action == nil || steps[0].Action.Name != "probe" {
		t.Errorf("step0.Action=%+v", steps[0].Action)
	}
	if steps[0].Observation != "probe-out" {
		t.Errorf("step0.Observation=%q, want probe-out", steps[0].Observation)
	}
	if !steps[1].Final || steps[1].FinalAnswer != "final answer here" {
		t.Errorf("step1=%+v", steps[1])
	}

	// 历史导出：user / model(toolcall) / tool / model(final)，无 system 头。
	hist := e.GetHistory(false)
	if len(hist) != 4 {
		t.Fatalf("history=%d contents, want 4: %+v", len(hist), hist)
	}
	wantRoles := []string{"user", "model", "tool", "model"}
	for i, want := range wantRoles {
		if hist[i].Role != want {
			t.Errorf("history[%d].Role=%q, want %q", i, hist[i].Role, want)
		}
	}
	if hist[1].Parts[0].FunctionCall == nil || hist[1].Parts[0].FunctionCall.ID != "c1" {
		t.Errorf("history[1]=%+v, want function call c1", hist[1])
	}
	if hist[2].Parts[0].FunctionResponse == nil || hist[2].Parts[0].FunctionResponse.ID != "c1" {
		t.Errorf("history[2]=%+v, want function response c1", hist[2])
	}
	if hist[3].Parts[0].Text != "final answer here" {
		t.Errorf("history[3]=%+v, want final text", hist[3])
	}
}

// TestRuntimeReActExecuteStreamEvents 流式事件序：增量 → 动作 → 观察 → 完成。
func TestRuntimeReActExecuteStreamEvents(t *testing.T) {
	var executed []string
	sc := &scriptClient{rounds: [][]llm.StreamEvent{
		{textChunk("思考中 "), toolCallChunk("c1", "probe", "{}")},
		{textChunk("done")},
	}}
	reg := newTestRegistry(t, &executed)
	e, err := NewRuntimeReActExecutor(ReActConfig{
		Executor:     &scriptExecutor{c: sc},
		ToolRegistry: reg,
		MaxSteps:     5,
	})
	if err != nil {
		t.Fatalf("NewRuntimeReActExecutor: %v", err)
	}

	var mu sync.Mutex
	var kinds []StreamEventType
	_, err = e.ExecuteStream(context.Background(), "go", func(ev StreamEvent) error {
		mu.Lock()
		kinds = append(kinds, ev.Type)
		mu.Unlock()
		return nil
	})
	if err != nil {
		t.Fatalf("ExecuteStream: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	var gotThought, gotAction, gotObservation, gotComplete bool
	for _, k := range kinds {
		switch k {
		case StreamEventThoughtChunk:
			gotThought = true
		case StreamEventAction:
			gotAction = true
		case StreamEventObservation:
			gotObservation = true
		case StreamEventComplete:
			gotComplete = true
		}
	}
	if !gotThought || !gotAction || !gotObservation || !gotComplete {
		t.Errorf("missing stream events: kinds=%v (thought=%v action=%v obs=%v complete=%v)",
			kinds, gotThought, gotAction, gotObservation, gotComplete)
	}
}

// TestRuntimeReActSystemPromptPerRound system 提示每轮以当前值注入
// （legacy 每轮内存注入语义的 runtime 对应实现）。
func TestRuntimeReActSystemPromptPerRound(t *testing.T) {
	var executed []string
	sc := &scriptClient{rounds: [][]llm.StreamEvent{
		{toolCallChunk("c1", "probe", "{}")},
		{textChunk("ok")},
		{textChunk("final for q2")},
	}}
	reg := newTestRegistry(t, &executed)
	prompts := []string{"round0 system", "round1 system with memory"}
	turn := 0
	e, err := NewRuntimeReActExecutor(ReActConfig{
		Executor:     &scriptExecutor{c: sc},
		ToolRegistry: reg,
		MaxSteps:     5,
		SystemPrompt: func() string {
			p := prompts[turn]
			return p
		},
	})
	if err != nil {
		t.Fatalf("NewRuntimeReActExecutor: %v", err)
	}
	if _, err := e.Execute(context.Background(), "q1"); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	turn = 1
	// 同一会话第二轮：system 提示已变化 → 指纹变化重建 Loop（store 复用，
	// 会话历史必须跨重建延续）。
	if _, err := e.Execute(context.Background(), "q2"); err != nil {
		t.Fatalf("Execute round2: %v", err)
	}
	if len(sc.sysIns) < 3 {
		t.Fatalf("sysIns=%v, want >=3 model calls", sc.sysIns)
	}
	if sc.sysIns[0] != "round0 system" {
		t.Errorf("round0 SystemInstruction=%q", sc.sysIns[0])
	}
	// 第二轮的调用必须看到新 system（含工具回填调用）。
	if sc.sysIns[len(sc.sysIns)-1] != "round1 system with memory" {
		t.Errorf("round2 SystemInstruction=%q, want updated prompt", sc.sysIns[len(sc.sysIns)-1])
	}
	// 历史跨重建延续：q1 的对话（含工具回合）仍在。
	hist := e.GetHistory(false)
	if len(hist) < 5 {
		t.Fatalf("history after rebuild=%d contents, want >=5 (q1 round preserved)", len(hist))
	}
	if hist[0].Role != "user" || hist[0].Parts[0].Text != "q1" {
		t.Errorf("history[0]=%+v, want q1", hist[0])
	}
}

// TestRuntimeReActReset 换代后历史清空、会话可继续。
func TestRuntimeReActReset(t *testing.T) {
	var executed []string
	sc := &scriptClient{rounds: [][]llm.StreamEvent{
		{textChunk("a1")},
		{textChunk("a2")},
	}}
	reg := newTestRegistry(t, &executed)
	e, err := NewRuntimeReActExecutor(ReActConfig{
		Executor:     &scriptExecutor{c: sc},
		ToolRegistry: reg,
		MaxSteps:     5,
	})
	if err != nil {
		t.Fatalf("NewRuntimeReActExecutor: %v", err)
	}
	if _, err := e.Execute(context.Background(), "q1"); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(e.GetHistory(false)) == 0 {
		t.Fatal("history should not be empty before reset")
	}
	e.Reset()
	if got := e.GetHistory(false); len(got) != 0 {
		t.Errorf("history after reset=%d contents, want 0", len(got))
	}
	if _, err := e.Execute(context.Background(), "q2"); err != nil {
		t.Fatalf("Execute after reset: %v", err)
	}
	if len(e.GetHistory(false)) == 0 {
		t.Error("history after re-run should not be empty")
	}
}

// TestRuntimeHistoryToLLMPairsCalls 快照历史转换的配对完整性（verifyHistory 口径）：
// 每个 assistant 调用都有同 ID 的 tool 回填。
func TestRuntimeHistoryToLLMPairsCalls(t *testing.T) {
	msgs := []rtchat.Message{
		{Role: rtchat.RoleSystem, Content: "sys"},
		{Role: rtchat.RoleUser, Content: "q"},
		{Role: rtchat.RoleAssistant, ToolCalls: []rtchat.ToolCall{{ID: "c9", Name: "probe", Arguments: `{"a":1}`}}},
		{Role: rtchat.RoleTool, ToolCallID: "c9", Content: "r"},
		{Role: rtchat.RoleAssistant, Content: "final"},
	}
	got := runtimeHistoryToLLM(msgs)
	if len(got) != 4 {
		t.Fatalf("got %d contents, want 4 (system dropped)", len(got))
	}
	if got[0].Role != "user" || got[0].Parts[0].Text != "q" {
		t.Errorf("got[0]=%+v", got[0])
	}
	fc := got[1].Parts[0].FunctionCall
	if fc == nil || fc.ID != "c9" || fc.Name != "probe" {
		t.Errorf("got[1]=%+v", got[1])
	}
	if v, ok := fc.Args["a"].(float64); !ok || v != 1 {
		t.Errorf("args=%+v, want a=1", fc.Args)
	}
	fr := got[2].Parts[0].FunctionResponse
	if fr == nil || fr.ID != "c9" || fr.Name != "probe" {
		t.Errorf("got[2]=%+v, want response c9/probe", got[2])
	}
	if !strings.Contains(fmt.Sprint(fr.Response["result"]), "r") {
		t.Errorf("response=%+v, want result=r", fr.Response)
	}
}
