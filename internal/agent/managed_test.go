package agent

// managed_test.go —— 显式模式装配、managed 回合映射与「变更类动作未审批
// 不执行」验证（issue #3）。全部走进程内 httptest 假服务，不出外网。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tuxbuddy/ai-agent/internal/config"
	"github.com/tuxbuddy/ai-agent/internal/mode"
	"github.com/tuxbuddy/ai-agent/internal/net/ssrfguard"
	"github.com/tuxbuddy/ai-agent/internal/tools"
)

// newFakeAIService 起一个对齐 ai-service /api/v2/ai/chat SSE 协议的假服务。
// 记录收到的请求体（供上下文注入断言）。
type fakeAIService struct {
	srv      *httptest.Server
	lastBody ChatProbe
	mu       sync.Mutex
}

// ChatProbe 记录一次 /chat 请求的关键字段。
type ChatProbe struct {
	SessionID string           `json:"session_id"`
	Context   map[string]any   `json:"context"`
	Messages  []map[string]any `json:"messages"`
}

func newFakeAIService(t *testing.T) *fakeAIService {
	t.Helper()
	fake := &fakeAIService{}
	fake.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/ai/chat" {
			t.Errorf("意外路径: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fake.mu.Lock()
		_ = json.NewDecoder(r.Body).Decode(&fake.lastBody)
		fake.mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Session-Id", "remote-sess-1")
		fmt.Fprint(w,
			"event: data\n"+`data: {"session_id":"remote-sess-1"}`+"\n\n"+
				"event: thinking\n"+`data: {"delta":"思考中"}`+"\n\n"+
				"event: tool_call\n"+`data: {"id":"c1","name":"list_nodes","arguments":{"project_id":100}}`+"\n\n"+
				"event: tool_result\n"+`data: {"tool_call_id":"c1","result":"2 nodes"}`+"\n\n"+
				"event: user_confirm\n"+`data: {"confirm_id":"cf1","tool_name":"restart_service","arguments":{"name":"nginx"}}`+"\n\n"+
				"event: text\n"+`data: {"delta":"诊断完成"}`+"\n\n"+
				"event: done\n"+`data: {"finish_reason":"stop"}`+"\n\n")
	}))
	t.Cleanup(fake.srv.Close)
	return fake
}

// newFakeManage 起一个最小 manage-service 假服务（单页节点表）。
func newFakeManage(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"code":0,"message":"ok","data":{"list":[`+
			`{"id":1,"agent_uuid":"u1","hostname":"web-01","ip":"10.1.1.1","os_name":"Ubuntu","os_version_id":"22.04","arch":"amd64","status":"active","online":"true","project_id":100}`+
			`],"total":1,"page":1,"page_size":%s}}`, r.URL.Query().Get("page_size"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// newManagedAgent 组装一个 mode=managed 的最小 agent（不走完整
// NewSmartOpsAgent：LLM 客户端在 managed 回合里不参与，避免测试依赖
// 真实模型配置）。
func newManagedAgent(t *testing.T, fake *fakeAIService, manageURL string) *SmartOpsAgent {
	t.Helper()
	manage, err := mode.NewManageClient(mode.ManageConfig{BaseURL: manageURL}, ssrfguard.DefaultConfig())
	if err != nil {
		t.Fatalf("NewManageClient: %v", err)
	}
	ai, err := mode.NewAIServiceClient(mode.AIServiceConfig{BaseURL: fake.srv.URL, Token: "jwt"}, ssrfguard.DefaultConfig())
	if err != nil {
		t.Fatalf("NewAIServiceClient: %v", err)
	}
	return &SmartOpsAgent{
		mode: &modeRuntime{
			res:    &mode.Resolved{Mode: mode.ModeManaged},
			ai:     ai,
			manage: manage,
		},
	}
}

func TestInitModeRuntimeLocal(t *testing.T) {
	// 未配置 mode 段 → local，零远端客户端，行为与既有版本完全一致。
	ic := &initContext{cfg: config.DefaultConfig()}
	cfg := config.DefaultConfig()
	rt := initModeRuntime(ic, cfg, tools.NewRegistry())
	if rt.res.Mode != mode.ModeLocal || rt.ai != nil || rt.manage != nil {
		t.Errorf("local 装配结果: mode=%s ai=%v manage=%v", rt.res.Mode, rt.ai != nil, rt.manage != nil)
	}
	if len(ic.warnings) != 0 {
		t.Errorf("local 模式不应产生告警: %+v", ic.warnings)
	}
}

func TestInitModeRuntimeManagedRegistersHostTools(t *testing.T) {
	registry := tools.NewRegistry()
	ic := &initContext{}
	cfg := config.DefaultConfig()
	cfg.Mode = &mode.Config{
		Name:      "managed",
		AIService: mode.AIServiceConfig{BaseURL: "http://127.0.0.1:1"},
		Manage:    mode.ManageConfig{BaseURL: newFakeManage(t).URL, Token: "mt"},
	}
	rt := initModeRuntime(ic, cfg, registry)
	if rt.res.Mode != mode.ModeManaged {
		t.Fatalf("mode = %s，期望 managed", rt.res.Mode)
	}
	if rt.ai == nil {
		t.Fatal("managed 模式必须装配 ai-service 客户端")
	}
	for _, name := range []string{"list_nodes", "get_node", "get_node_metrics_latest"} {
		if _, ok := registry.Get(name); !ok {
			t.Errorf("managed 模式下工具 %s 未注册", name)
		}
	}
}

func TestInitModeRuntimeManagedMissingAIServiceDegrades(t *testing.T) {
	// managed 缺 ai_service.base_url：校验失败 → 显式告警 + 降级 local。
	registry := tools.NewRegistry()
	ic := &initContext{}
	cfg := config.DefaultConfig()
	cfg.Mode = &mode.Config{Name: "managed"}
	rt := initModeRuntime(ic, cfg, registry)
	if rt.res.Mode != mode.ModeLocal {
		t.Errorf("缺 ai_service 时应降级 local，得到 %s", rt.res.Mode)
	}
	found := false
	for _, w := range ic.warnings {
		if w.IsError && strings.Contains(w.Message, "ai_service.base_url") {
			found = true
		}
	}
	if !found {
		t.Errorf("应记录降级告警: %+v", ic.warnings)
	}
}

func TestInitModeRuntimeInvalidModeNameDegrades(t *testing.T) {
	ic := &initContext{}
	cfg := config.DefaultConfig()
	cfg.Mode = &mode.Config{Name: "cloud"}
	rt := initModeRuntime(ic, cfg, tools.NewRegistry())
	if rt.res.Mode != mode.ModeLocal {
		t.Errorf("非法模式名应降级 local，得到 %s", rt.res.Mode)
	}
	if len(ic.warnings) == 0 {
		t.Error("非法模式名应记录告警")
	}
}

func TestManagedTurnEventMappingAndContextInjection(t *testing.T) {
	fake := newFakeAIService(t)
	agent := newManagedAgent(t, fake, newFakeManage(t).URL)

	var got []StreamEvent
	_, err := agent.managedTurn(context.Background(), "检查 prod 节点", func(ev StreamEvent) error {
		got = append(got, ev)
		return nil
	})
	if err != nil {
		t.Fatalf("managedTurn: %v", err)
	}

	// 会话 ID 已从服务端回传并固定（下一回合复用远端会话）。
	if agent.GetRemoteSessionID() != "remote-sess-1" {
		t.Errorf("remoteSessionID = %q", agent.GetRemoteSessionID())
	}

	// 事件映射断言。
	var sawThinking, sawAction, sawObservation, sawConfirm, sawComplete bool
	var finalText string
	for _, ev := range got {
		switch ev.Type {
		case StreamEventThoughtChunk:
			sawThinking = true
		case StreamEventAction:
			if ev.Action == nil || ev.Action.Name != "list_nodes" {
				t.Errorf("Action 映射错误: %+v", ev.Action)
			}
			sawAction = true
		case StreamEventObservation:
			if ev.Content != "2 nodes" {
				t.Errorf("Observation = %q", ev.Content)
			}
			sawObservation = true
		case StreamEventThought:
			if strings.Contains(ev.Content, "managed-confirm") && strings.Contains(ev.Content, "restart_service") {
				sawConfirm = true
			}
		case StreamEventComplete:
			finalText = ev.Content
			sawComplete = true
		}
	}
	expect := map[string]bool{
		"thinking": sawThinking, "action": sawAction, "observation": sawObservation,
		"user_confirm": sawConfirm, "complete": sawComplete,
	}
	for name, ok := range expect {
		if !ok {
			t.Errorf("缺少 %s 事件（收到 %d 条）", name, len(got))
		}
	}
	if finalText != "诊断完成" {
		t.Errorf("Complete 文本 = %q", finalText)
	}

	// 诊断上下文注入：远端请求应携带 host_assets 摘要（现有端点拉取）。
	fake.mu.Lock()
	probe := fake.lastBody
	fake.mu.Unlock()
	raw, err := json.Marshal(probe.Context["host_assets"])
	if err != nil {
		t.Fatalf("host_assets 上下文非 JSON: %v", err)
	}
	if !strings.Contains(string(raw), "web-01") {
		t.Errorf("host_assets 应含节点主机名: %s", raw)
	}

	// 本地镜像：问答主干进 :history 持久化路径（GetRawHistory）。
	history := agent.GetRawHistory()
	if len(history) != 2 || history[0].Role != "user" || history[1].Role != "model" {
		t.Errorf("managed 镜像历史 = %+v", history)
	}
	if history[0].Parts[0].Text != "检查 prod 节点" || history[1].Parts[0].Text != "诊断完成" {
		t.Errorf("managed 镜像内容 = %+v", history)
	}

	// :new 路径（ClearHistory）→ 镜像清空 + 下一回合新远端会话。
	agent.ClearHistory()
	if len(agent.GetRawHistory()) != 0 || agent.GetRemoteSessionID() != "" {
		t.Error("ClearHistory 应清空 managed 镜像与会话 ID")
	}
}

func TestManagedModeChangeActionRequiresApproval(t *testing.T) {
	// 核心验收：managed 模式下变更类动作未审批不执行。
	//
	// 管线事实：managed/hybrid 不引入第二条工具执行路径——本地工具
	// （含主机资产只读工具）与 local 模式共用同一条
	// ConfirmableToolExecutor → AsyncConfirmationHandler 管线；
	// 远端回合中的服务端变更类动作由 ai-service 侧确认流把关
	// （managedTurn 的 user_confirm 事件只呈现不代答）。
	// 本测试模拟「模型发起变更类工具调用」的完整审批闭环：
	// 未批准 → handler 不执行；批准 → 执行。
	registry := tools.NewRegistry()
	executed := false
	registry.Register(&tools.Tool{
		Name:        "deploy_config",
		Description: "变更类工具（下发配置）",
		Parameters:  map[string]interface{}{},
		Handler: func(ctx context.Context, params map[string]interface{}) (string, error) {
			executed = true
			return "deployed", nil
		},
	})
	// 只读对照：主机资产工具（managed 模式注册形态）——不应触发确认。
	registry.Register(&tools.Tool{
		Name:        "list_nodes",
		Description: "只读主机资产清单",
		Parameters:  map[string]interface{}{},
		Handler: func(ctx context.Context, params map[string]interface{}) (string, error) {
			return "nodes", nil
		},
	})

	// 审批回调的正确形态：goroutine 里收到请求后经 Respond() 回填决策
	// （RequestConfirmation 阻塞等待 Respond）。三个模拟 handler 分别
	// 模拟「拒绝」「批准」「bash 询问后拒绝」的完整闭环。
	var handler *AsyncConfirmationHandler
	handler = NewAsyncConfirmationHandler(func(req ConfirmationRequest) ConfirmationResponse {
		// 模拟用户拒绝（未审批）。
		_ = handler.Respond(req.ID, ConfirmationResponse{RequestID: req.ID, Approved: false, RejectReason: "未获审批"})
		return ConfirmationResponse{RequestID: req.ID, Approved: false, RejectReason: "未获审批"}
	})
	handler.SetTimeout(3 * time.Second)
	policy := handler.GetPolicy()
	policy.AlwaysConfirmTools["deploy_config"] = true // 变更类显式进确认集

	exec := NewConfirmableToolExecutor(registry, handler)

	// 1) 未审批：变更类调用必须被拒绝，handler 不得执行。
	res, _ := exec.Execute(context.Background(),
		tools.ToolCall{ID: "t1", Name: "deploy_config", Parameters: map[string]interface{}{}}, 1)
	if executed {
		t.Fatal("变更类动作在未获审批时被执行——违反验收标准")
	}
	if res.Error != "user_cancelled" {
		t.Errorf("拒绝结果 = %+v，期望 user_cancelled", res)
	}

	// 2) 只读工具：同管线自动放行（不弹确认），可执行。
	res, _ = exec.Execute(context.Background(),
		tools.ToolCall{ID: "t2", Name: "list_nodes"}, 2)
	if res.Error != "" {
		t.Errorf("只读工具不应被拒: %+v", res)
	}

	// 3) 审批通过：变更类调用方可执行。
	var approved *AsyncConfirmationHandler
	approved = NewAsyncConfirmationHandler(func(req ConfirmationRequest) ConfirmationResponse {
		_ = approved.Respond(req.ID, ConfirmationResponse{RequestID: req.ID, Approved: true})
		return ConfirmationResponse{RequestID: req.ID, Approved: true}
	})
	approved.SetTimeout(3 * time.Second)
	approved.GetPolicy().AlwaysConfirmTools["deploy_config"] = true
	approvedExec := NewConfirmableToolExecutor(registry, approved)
	res, _ = approvedExec.Execute(context.Background(),
		tools.ToolCall{ID: "t3", Name: "deploy_config"}, 3)
	if !executed {
		t.Fatal("获审批后变更类动作应执行")
	}
	if res.Error != "" || res.Content != "deployed" {
		t.Errorf("审批通过后执行结果 = %+v", res)
	}

	// 4) bash 变更类命令：同管线 6 步决策要求审批（Ask → 询问 → 拒绝）。
	asked := false
	var bashHandler *AsyncConfirmationHandler
	bashHandler = NewAsyncConfirmationHandler(func(req ConfirmationRequest) ConfirmationResponse {
		asked = true
		_ = bashHandler.Respond(req.ID, ConfirmationResponse{RequestID: req.ID, Approved: false})
		return ConfirmationResponse{RequestID: req.ID, Approved: false}
	})
	bashHandler.SetTimeout(3 * time.Second)
	bashRes, err := bashHandler.RequestConfirmation(context.Background(),
		&tools.ToolCall{Name: "execute_command", Parameters: map[string]interface{}{
			"command": "rm -rf /tmp/managed-e2e-probe",
		}}, 1)
	if err != nil {
		t.Fatalf("RequestConfirmation: %v", err)
	}
	if !asked || bashRes.Approved {
		t.Errorf("变更类 bash 命令必须经审批（asked=%v approved=%v）", asked, bashRes.Approved)
	}
}

func TestManagedAgentModeAccessors(t *testing.T) {
	agent := newManagedAgent(t, newFakeAIService(t), newFakeManage(t).URL)
	if agent.GetMode() != "managed" {
		t.Errorf("GetMode = %q", agent.GetMode())
	}
	// 未装配 mode 的裸 agent → local（与历史行为一致）。
	bare := &SmartOpsAgent{}
	if bare.GetMode() != "local" {
		t.Errorf("裸 agent GetMode = %q，期望 local", bare.GetMode())
	}
}
