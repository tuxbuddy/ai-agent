// managed.go —— 显式运行模式的装配与 managed 对话回合（issue #3）。
//
// local（默认）：本文件不改变任何既有路径——工具/引擎/会话全部维持原状。
// managed：对话回合路由到 ai-service POST /api/v2/ai/chat（SSE），
//
//	会话真相在远端（本地只做只读镜像，供 :history 持久化），
//	本地 LLM 客户端不参与对话回合。
//
// hybrid：本地执行（模型/会话/ReAct 引擎不变）+ 远端主机资产只读工具。
//
// 安全基线（三种模式一致）：确认管线、沙箱 fail-closed 门禁、SSRF 防护
// 全部沿用既有设施；managed 回合中服务端自有确认流（user_confirm 事件）
// 负责远端变更类动作的审批，本文件只做呈现，绝不代答。
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tuxbuddy/ai-agent/internal/config"
	"github.com/tuxbuddy/ai-agent/internal/llm"
	"github.com/tuxbuddy/ai-agent/internal/mode"
	"github.com/tuxbuddy/ai-agent/internal/tools"
)

// modeRuntime 是 agent 进程内的模式运行时：生效配置 + 远端客户端。
// mode==local 时 ai/manage 均为 nil，行为与未引入模式前一致。
type modeRuntime struct {
	res    *mode.Resolved
	ai     *mode.AIServiceClient
	manage *mode.ManageClient
}

// initModeRuntime 解析模式配置并按需装配远端客户端与主机资产工具。
// 装配失败不致命：记录 initWarning（会呈现给用户）并降级 local，
// 避免模式配置错误把整个 shell 变成不可用（与 MCP 加载失败同策略）。
func initModeRuntime(ic *initContext, cfg *config.AgentConfig, toolRegistry *tools.Registry) *modeRuntime {
	resolved, err := cfg.ResolveMode()
	if err != nil {
		ic.addWarning("Mode", "resolve", err.Error(), true)
		return &modeRuntime{res: &mode.Resolved{Mode: mode.ModeLocal}}
	}
	if err := resolved.Validate(); err != nil {
		ic.addWarning("Mode", resolved.Mode.String(), err.Error(), true)
		log.Warn("[mode=%s] 配置校验失败，降级 local: %v", resolved.Mode, err)
		return &modeRuntime{res: &mode.Resolved{Mode: mode.ModeLocal}}
	}

	rt := &modeRuntime{res: resolved}
	guard := config.BuildSSRFGuardConfig(cfg.Security)

	if resolved.Mode.UsesRemoteModel() {
		ai, err := mode.NewAIServiceClient(resolved.AIService, guard)
		if err != nil {
			ic.addWarning("Mode", "ai_service", err.Error(), true)
			log.Warn("[mode=managed] ai-service 客户端装配失败，降级 local: %v", err)
			return &modeRuntime{res: &mode.Resolved{Mode: mode.ModeLocal}}
		}
		rt.ai = ai
	}

	if resolved.Mode.UsesHostAssets() {
		if resolved.NeedsManage() {
			ic.addWarning("Mode", "manage",
				fmt.Sprintf("mode=%s 需要 mode.manage.base_url（或环境变量 %s）；主机资产工具未注册",
					resolved.Mode, mode.EnvManageBaseURL), false)
			log.Warn("[mode=%s] 未配置 manage-service，主机资产工具不可用", resolved.Mode)
		} else {
			manage := ic.manageSession
			if manage == nil {
				manage, err = mode.NewManageClient(resolved.Manage, guard)
			} else if manage.BaseURL() != strings.TrimRight(strings.TrimSpace(resolved.Manage.BaseURL), "/") {
				err = fmt.Errorf("Manage session endpoint changed")
			}
			if err != nil {
				ic.addWarning("Mode", "manage", err.Error(), true)
			} else {
				rt.manage = manage
				registered := tools.RegisterHostAssetTools(toolRegistry, &tools.HostAssetClients{Manage: manage})
				log.Info("[mode=%s] 主机资产只读工具已注册: %v", resolved.Mode, registered)
			}
		}
	}

	log.Info("[mode=%s] 运行模式就绪（sessions=%s model=%s host_assets=%v）",
		resolved.Mode,
		remoteOrLocal(resolved.Mode.UsesRemoteSessions()),
		remoteOrLocal(resolved.Mode.UsesRemoteModel()),
		rt.manage != nil)
	return rt
}

func remoteOrLocal(remote bool) string {
	if remote {
		return "remote"
	}
	return "local"
}

// isManaged 报告对话回合是否应路由到 ai-service。
func (a *SmartOpsAgent) isManaged() bool {
	return a.mode != nil && a.mode.ai != nil && a.mode.res.Mode.UsesRemoteModel()
}

// remoteSessionID 返回当前远端会话 ID（懒生成：首个 managed 回合时创建）。
func (a *SmartOpsAgent) remoteSessionID() string {
	a.remoteMu.Lock()
	defer a.remoteMu.Unlock()
	if a.managedSessionID == "" {
		a.managedSessionID = a.mode.res.NewSessionID()
	}
	return a.managedSessionID
}

// managedTurn 执行一次 managed 对话回合：远端 SSE 流 → 本地流事件映射。
//
// 事件映射（单源 ai-service chat/events.go）：
//
//	thinking     → ThoughtChunk（思考增量）
//	text         → ThoughtChunk（回答增量，累计为最终答案）
//	tool_call    → Action（远端工具调用呈现；执行与审批都在服务端）
//	tool_result  → Observation
//	user_confirm → Thought（远端变更类动作等待审批的显式提示；本端不代答）
//	error        → Error
//	done         → Complete（累计回答文本）
//
// 本地镜像：回合结束后把 user/assistant 消息追加到 managedHistory，
// 使 :history 持久化与 GetRawHistory 在 managed 模式下仍有内容。
// 远端会话真相在 ai-service（含服务端工具轨迹），镜像刻意只保留
// 问答主干——这是本地镜像，不是会话系统的第二真相源。
func (a *SmartOpsAgent) managedTurn(ctx context.Context, message string, cb StreamCallback) (string, error) {
	rt := a.mode
	req := mode.ChatRequest{
		SessionID: a.remoteSessionID(),
		Messages:  []mode.ChatMessage{{Role: "user", Content: message}},
	}

	// 诊断上下文注入：把当前可见的主机资产摘要挂到 chat context，
	// 服务端编排可据此圈定目标资源集合（现有端点实现，见 manage_client.go）。
	if rt.manage != nil {
		dctx, err := rt.manage.BuildDiagContext(ctx, mode.ListNodesParams{PageSize: 20})
		if err != nil {
			// 上下文注入失败不阻断对话——降级为无上下文回合并告警。
			log.Warn("[mode=managed] 主机资产上下文拉取失败（降级为无上下文回合）: %v", err)
		} else if s, jerr := mode.MarshalDiagContextJSON(dctx); jerr == nil {
			req.Context = map[string]any{"host_assets": json.RawMessage(s)}
		}
	}

	var (
		finalText  string
		cancelled  error
		stepNumber int
	)
	sessionID, err := rt.ai.ChatStream(ctx, req, func(ev mode.StreamEvent) error {
		if cb != nil {
			switch ev.Event {
			case "thinking":
				if d := sseDeltaField(ev.Data); d != "" {
					cancelled = cb(StreamEvent{Type: StreamEventThoughtChunk, Content: d})
				}
			case "text":
				if d := sseDeltaField(ev.Data); d != "" {
					finalText += d
					cancelled = cb(StreamEvent{Type: StreamEventThoughtChunk, Content: d})
				}
			case "tool_call":
				stepNumber++
				call := parseRemoteToolCall(ev.Data)
				cancelled = cb(StreamEvent{
					Type:       StreamEventAction,
					StepNumber: stepNumber,
					Content:    call.Name,
					Action:     call,
				})
			case "tool_result":
				stepNumber++
				cancelled = cb(StreamEvent{
					Type:       StreamEventObservation,
					StepNumber: stepNumber,
					Content:    sseStringField(ev.Data, "result", "content"),
				})
			case "user_confirm":
				// 远端确认卡片：变更类动作在 ai-service 侧等待用户审批
				// （其确认管线 / /api/v2/ai/confirm）。本端只呈现，不代答。
				payload := map[string]any{}
				_ = json.Unmarshal(ev.Data, &payload)
				notice := fmt.Sprintf("[managed-confirm] 远端工具 %v 等待审批（confirm_id=%v）；在 ai-service 控制台确认后回合继续",
					payload["tool_name"], payload["confirm_id"])
				cancelled = cb(StreamEvent{Type: StreamEventThought, Content: notice})
			case "error":
				msg := sseStringField(ev.Data, "message", "error", "detail")
				if msg == "" {
					msg = "远端回合错误"
				}
				cancelled = cb(StreamEvent{Type: StreamEventError, Error: fmt.Errorf("%s", msg), Content: msg})
			case "done", "cancel", "stalled":
				// 终态事件：在 ChatStream 返回后统一收尾。
			}
		}
		return cancelled
	})

	if sessionID != "" {
		a.remoteMu.Lock()
		a.managedSessionID = sessionID
		a.remoteMu.Unlock()
	}
	if err != nil {
		return finalText, err
	}
	a.appendManagedHistory(message, finalText)
	if cb != nil {
		_ = cb(StreamEvent{Type: StreamEventComplete, Content: finalText})
	}
	return finalText, nil
}

// appendManagedHistory 把 managed 回合的问答主干追加到本地镜像历史。
func (a *SmartOpsAgent) appendManagedHistory(userMessage, assistantText string) {
	a.remoteMu.Lock()
	defer a.remoteMu.Unlock()
	a.managedHistory = append(a.managedHistory,
		llm.Content{Role: "user", Parts: []llm.Part{{Text: userMessage}}},
		llm.Content{Role: "model", Parts: []llm.Part{{Text: assistantText}}},
	)
}

// managedRawHistory 返回 managed 模式的本地镜像历史（供 :history 持久化）。
func (a *SmartOpsAgent) managedRawHistory() []llm.Content {
	a.remoteMu.Lock()
	defer a.remoteMu.Unlock()
	out := make([]llm.Content, len(a.managedHistory))
	copy(out, a.managedHistory)
	return out
}

// clearManagedHistory 清空 managed 本地镜像（:new / :clear 路径）。
func (a *SmartOpsAgent) clearManagedHistory() {
	a.remoteMu.Lock()
	defer a.remoteMu.Unlock()
	a.managedHistory = nil
	// 新对话 → 下一个回合生成新的远端会话（旧行为等价于 :new）。
	a.managedSessionID = ""
}

// sseDeltaField 提取 ai-service 增量事件（thinking/text）的 delta 文本。
func sseDeltaField(data json.RawMessage) string {
	var payload struct {
		Delta string `json:"delta"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return ""
	}
	return payload.Delta
}

// sseStringField 依次尝试多个字段名，返回第一个非空字符串。
func sseStringField(data json.RawMessage, keys ...string) string {
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		return ""
	}
	for _, k := range keys {
		if v, ok := payload[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

// parseRemoteToolCall 解析远端 tool_call 事件为本地 ToolCall 呈现形态。
// 远端事件字段对齐 ai-service ToolResultData 之前的调用侧载荷
// （id/name/arguments）；解析失败时退化为仅含名字的调用。
func parseRemoteToolCall(data json.RawMessage) *tools.ToolCall {
	call := &tools.ToolCall{Name: "remote_tool"}
	var payload struct {
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Args      json.RawMessage `json:"args"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return call
	}
	if payload.Name != "" {
		call.Name = payload.Name
	}
	call.ID = payload.ID
	raw := payload.Arguments
	if len(raw) == 0 {
		raw = payload.Args
	}
	if len(raw) > 0 {
		var args map[string]interface{}
		if json.Unmarshal(raw, &args) == nil {
			call.Parameters = args
		}
	}
	return call
}

// HostPage uses the same authenticated SDK client as the diagnostic tools.
// This operation never sends inventory to a model.
func (a *SmartOpsAgent) HostPage(ctx context.Context, p mode.ListNodesParams) (*mode.NodeListPage, error) {
	if a == nil || a.mode == nil || a.mode.manage == nil {
		return nil, fmt.Errorf("Manage host inventory unavailable")
	}
	return a.mode.manage.ListNodes(ctx, p)
}
