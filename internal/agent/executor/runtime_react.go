package executor

// runtime_react.go — 基于 goagent-runtime agentloop 的 ReAct 执行器
// （issue #1 第二阶段：回合循环编排收敛）。
//
// 与传统 ReActExecutor（react.go，自研 Agent Loop）实现同一个 Executor
// 接口，但把「模型↔工具回合循环」收敛到 runtime，采用宿主装配形态：
//
//	chat.Model（internal/llm 的 rtchat.Model 接缝适配器）
//	  ⇄ agentloop.Loop（runtime 回合循环：额度闸 / 快照 / 事件面）
//	  ⇄ pipeline.Pipeline（工具施加面，Handler 委托确认感知 ToolExecutorFunc）
//	  ⇄ storage.Mem（kernel checkpoint/sideeffect 契约的内存实现）
//
// 宿主自装配（而非 runtime facade）的原因：Emitter 与 DeltaSink 是
// **同步**调用面——PTY 流式体验要求事件序与传统路径一致（工具卡创建
// → 结果 → 终答不得乱序/滞后），事件总线广播是异步且允许丢帧的观测面，
// 不满足该产品约束。
//
// 产品面保持不变：
//   - PTY 流式体验：模型 text 增量经 DeltaSink 映射为
//     StreamEventThoughtChunk；工具调用/结果事件经 Emitter 映射为
//     Action/Observation——全部同步，序与 loop 执行序一致；
//   - 权限与确认：工具执行仍走注入的 ToolExecutorFunc /
//     ToolStreamExecutorFunc（含 fail-closed 沙箱闸、确认管线），
//     runtime 不感知确认细节；
//   - 会话持久化：快照历史（Fields["history"] 的 []msg.Message）转换为
//     llm.Content 返回（剔除 system 头），本地 session 文件格式不变，
//     与传统路径可互读；
//   - 额度语义：MaxSteps → roundguard.Budget.MaxRounds（默认
//     PolicyForceFinal，与传统「超步请求总结」同形）。
//
// 迁移期双跑（issue #1 建议方案 3）：本执行器由 agent.use_runtime_loop
// 开关启用（默认 false = 传统 ReActExecutor），逐会话灰度；每次执行
// 输出引擎使用量指标（engine/rounds/tool_calls），供旧 Loop 下线评估。
//
// 已知差异（有意接受，详见 docs/kernel-runtime-convergence.md）：
//   - system 提示经适配器每轮以当前值注入（含内存上下文），快照内不落
//     system 消息（与传统持久化形状一致）；system/工具面变化时重建
//     Loop（store 复用，历史不丢）；
//   - 预算用尽的强制收尾提示词用 runtime 缺省文案（Loop.Config 的
//     ForceFinalPrompt 未随会话变化对外暴露，缺省即健康文案）；
//   - 超长观察在工具 Handler 内截断（传统路径是回填前截断，UI 因此看到
//     截断后内容）。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/oagentkit/agent/roundguard"
	"github.com/oekit/authx/uidgen"
	kernelcheckpoint "github.com/yi-nology/goagent-kernel/checkpoint"
	"github.com/yi-nology/goagent-kernel/contract"
	"github.com/yi-nology/goagent-runtime/agentloop"
	rtchat "github.com/yi-nology/goagent-runtime/chat"
	"github.com/yi-nology/goagent-runtime/pipeline"
	"github.com/yi-nology/goagent-runtime/storage"

	"github.com/tuxbuddy/ai-agent/internal/llm"
	"github.com/tuxbuddy/ai-agent/internal/tools"
)

// checkpointSnapshot 是 kernel checkpoint.Snapshot 的窄别名（包名长，
// 且与本地「快照」词汇多次并用时阅读负担更小）。
type checkpointSnapshot = kernelcheckpoint.Snapshot

// 引擎标识（使用量指标/日志用，issue #1 验收第 3 项的口径分母）。
const (
	// RuntimeLoopName runtime agentloop 引擎。
	RuntimeLoopName = "runtime"
	// LegacyLoopName 传统自研 ReAct 循环引擎。
	LegacyLoopName = "legacy"
)

// sideEffectTTL 与 runtime facade 的 DefaultSideEffectTTL 同值：
// 工具副作用租约有效期（pipeline 施加闸的持有上限）。
const sideEffectTTL = 30 * time.Second

// RuntimeReActExecutor 用 runtime agentloop 实现的 Executor。
type RuntimeReActExecutor struct {
	cfg    ReActConfig
	client llm.Client

	mu          sync.Mutex
	store       *storage.Mem
	loop        *agentloop.Loop
	sessionID   string
	fingerprint string // 工具面 + system 提示变化指纹
	steps       []Step // 由同步事件面累积（GetSteps 消费）
	streamCb    StreamCallback
}

// NewRuntimeReActExecutor 创建 runtime 回合循环执行器。
// cfg.Executor 必须非 nil（取底层 Client 装配 rtchat.Model 接缝）。
func NewRuntimeReActExecutor(cfg ReActConfig) (*RuntimeReActExecutor, error) {
	if cfg.Executor == nil {
		return nil, fmt.Errorf("runtime executor: cfg.Executor is nil")
	}
	client := cfg.Executor.GetClient()
	if client == nil {
		return nil, fmt.Errorf("runtime executor: underlying llm client is nil")
	}
	maxSteps := cfg.MaxSteps
	if maxSteps <= 0 {
		maxSteps = DefaultConfig().MaxSteps
	}
	cfg.MaxSteps = maxSteps
	e := &RuntimeReActExecutor{cfg: cfg, client: client}
	e.rebuildLoopLocked(true)
	return e, nil
}

// currentSystemPrompt 取当前 system 提示（含内存/技能上下文的每轮重建值）。
func (e *RuntimeReActExecutor) currentSystemPrompt() string {
	if e.cfg.SystemPrompt == nil {
		return ""
	}
	return e.cfg.SystemPrompt()
}

// rebuildLoop 按（工具面, system 提示）指纹重建 Loop 装配。
// fresh=true 时换代（新 store + 新 sessionID，Reset 语义）；
// 否则复用 store：历史在快照里，重建不丢会话。调用方须持锁。
func (e *RuntimeReActExecutor) rebuildLoopLocked(fresh bool) {
	if fresh || e.store == nil {
		e.store = storage.NewMem()
		e.sessionID = uidgen.UUIDWithHyphen()
	}

	names := make([]string, 0, 16)
	var pipeTools []pipeline.Tool
	if e.cfg.ToolRegistry != nil {
		for _, t := range e.cfg.ToolRegistry.List() {
			names = append(names, t.Name)
			pipeTools = append(pipeTools, e.buildPipelineTool(t))
		}
	}
	system := e.currentSystemPrompt()
	e.fingerprint = system + "|" + strings.Join(names, ",")

	pipe, err := pipeline.New(e.store.Effects(), sideEffectTTL, pipeTools)
	if err != nil {
		// 装配失败是编程错误（工具重名等）；降级为无工具循环会在产品面
		// 静默改变行为，因此 fail-fast——与 runtime 装配纪律一致。
		panic(fmt.Sprintf("runtime executor: pipeline assemble failed: %v", err))
	}

	loop, err := agentloop.New(agentloop.Config{
		Model: llm.RuntimeModel{
			C:      e.client,
			System: e.currentSystemPrompt,
		},
		Tools: pipe,
		// Store：快照（历史/恢复点）落 storage.Mem 的 checkpoint 面
		// （kernel checkpoint.StoreCAS 契约）。
		Store: e.store.Checkpoints(),
		// Emitter/DeltaSink 均为同步调用面（见文件头注释）。
		Emitter:   &loopEmitter{e: e},
		DeltaSink: e.deltaSink,
		Budget:    roundguard.Budget{MaxRounds: e.cfg.MaxSteps},
		System:    system,
	})
	if err != nil {
		panic(fmt.Sprintf("runtime executor: agentloop assemble failed: %v", err))
	}
	e.loop = loop
}

// ensureLoop 在工具面或 system 提示变化时重建 Loop。
// system 提示每轮随内存上下文重建（legacy 语义），故每轮都可能触发重建；
// store 复用保证会话历史不丢。
func (e *RuntimeReActExecutor) ensureLoop() {
	names := make([]string, 0, 16)
	if e.cfg.ToolRegistry != nil {
		for _, t := range e.cfg.ToolRegistry.List() {
			names = append(names, t.Name)
		}
	}
	fp := e.currentSystemPrompt() + "|" + strings.Join(names, ",")
	if e.loop != nil && fp == e.fingerprint {
		return
	}
	e.rebuildLoopLocked(false)
}

// buildPipelineTool 把注册表工具声明包装成 pipeline.Tool。
// Handler 委托注入的确认感知执行函数（权限管线在其中有完整发言权）。
func (e *RuntimeReActExecutor) buildPipelineTool(t *tools.Tool) pipeline.Tool {
	var params json.RawMessage
	if t.Parameters != nil {
		if b, err := json.Marshal(t.Parameters); err == nil {
			params = b
		}
	}
	return pipeline.Tool{
		Name:        t.Name,
		Description: t.Description,
		Parameters:  params,
		// Safe=false：本地工具的副作用安全性由确认/沙箱闸保证，
		// 不向 runtime 声明幂等（声明错了就是重复施加）。
		Handler: func(ctx context.Context, args []byte) (string, error) {
			return e.execTool(ctx, t.Name, args)
		},
	}
}

// execTool 是 pipeline.Handler 的执行体：解析参数 → 组 ToolCall → 走
// 确认感知执行函数（流式回调按当前 Execute/ExecuteStream 状态透传）。
func (e *RuntimeReActExecutor) execTool(ctx context.Context, name string, args []byte) (string, error) {
	e.mu.Lock()
	stepNum := len(e.steps) + 1
	cb := e.streamCb
	e.mu.Unlock()

	parameters := map[string]interface{}{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &parameters); err != nil {
			// 非 JSON 对象参数按原样字符串透传，不静默丢弃。
			parameters = map[string]interface{}{"_raw": string(args)}
		}
	}
	call := tools.ToolCall{ID: uidgen.UUIDWithHyphen(), Name: name, Parameters: parameters}

	if cb != nil && e.cfg.ToolStreamExecutor != nil {
		out, err := e.cfg.ToolStreamExecutor(ctx, call, stepNum, cb)
		return clampObservation(out, err)
	}
	if e.cfg.ToolExecutor != nil {
		out, err := e.cfg.ToolExecutor(ctx, call, stepNum)
		return clampObservation(out, err)
	}
	// 兜底：无注入执行函数时直接走注册表（与传统默认执行器一致）。
	if e.cfg.ToolRegistry == nil {
		return "", fmt.Errorf("tool %s: no executor configured", name)
	}
	result := e.cfg.ToolRegistry.Execute(ctx, call)
	if result.Error != "" {
		return "", fmt.Errorf("tool execution error: %s", result.Error)
	}
	return clampObservation(result.Content, nil)
}

// clampObservation 与传统路径同口径：错误上抛；超长观察截断后回喂模型。
func clampObservation(out string, err error) (string, error) {
	if err != nil {
		return "", err
	}
	return truncateObservation(out, ""), nil
}

// loopEmitter 把 agentloop 事件翻译成传统 StreamCallback 事件并累积
// Steps。Publish 是 loop 执行路径上的**同步**调用——事件序与执行序一致。
type loopEmitter struct{ e *RuntimeReActExecutor }

// Publish 实现 agentloop.Emitter。事件发射失败不阻塞执行（返回 nil，
// loop 侧 EmitFailed 计数不受影响——本地不发往外部，不会失败）。
func (l *loopEmitter) Publish(ctx context.Context, sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) error {
	l.e.mu.Lock()
	sid := l.e.sessionID
	if sessionID != sid {
		l.e.mu.Unlock()
		return nil
	}
	var outEvent *StreamEvent
	switch typ {
	case agentloop.EventToolCall:
		name, _ := payload["tool"].(string)
		callID, _ := payload["call_id"].(string)
		params := map[string]interface{}{}
		if raw, _ := payload["args"].(string); raw != "" {
			_ = json.Unmarshal([]byte(raw), &params)
		}
		l.e.steps = append(l.e.steps, Step{
			Metadata: map[string]interface{}{},
			Action:   &tools.ToolCall{ID: callID, Name: name, Parameters: params},
		})
		if l.e.streamCb != nil {
			outEvent = &StreamEvent{
				Type:       StreamEventAction,
				StepNumber: len(l.e.steps),
				Content:    name,
				Action:     l.e.steps[len(l.e.steps)-1].Action,
			}
		}
	case agentloop.EventToolResult:
		content, _ := payload["content"].(string)
		outcome, _ := payload["outcome"].(string)
		if len(l.e.steps) > 0 {
			last := &l.e.steps[len(l.e.steps)-1]
			if last.Observation == "" {
				last.Observation = content
				if outcome != "" && outcome != "applied" && outcome != "replayed" {
					last.Metadata["tool_outcome"] = outcome
				}
			}
		}
		if l.e.streamCb != nil {
			outEvent = &StreamEvent{
				Type:       StreamEventObservation,
				StepNumber: len(l.e.steps),
				Content:    content,
			}
		}
	case agentloop.EventRoundStart, agentloop.EventRoundEnd, agentloop.EventSessionState, agentloop.EventContentDelta:
		// content_delta 走 DeltaSink（同步增量通道）；其余为状态面事件，
		// 传统 UI 无对应回调，仅日志消费。
	}
	cb := l.e.streamCb
	l.e.mu.Unlock()

	// 锁外回调：UI 回调可能反入本执行器（GetSteps 等），持锁回调会自锁。
	if outEvent != nil && cb != nil {
		if err := cb(*outEvent); err != nil {
			l.e.mu.Lock()
			l.e.streamCb = nil
			l.e.mu.Unlock()
		}
	}
	return nil
}

// deltaSink 是流式增量同步通道（agentloop.Config.DeltaSink）：把模型
// text 增量映射为传统 ThoughtChunk 事件。
func (e *RuntimeReActExecutor) deltaSink(ctx context.Context, sessionID string, payload map[string]any) {
	e.mu.Lock()
	sid := e.sessionID
	kind, _ := payload["kind"].(string)
	text, _ := payload["text"].(string)
	var outEvent *StreamEvent
	if sessionID == sid && kind == string(rtchat.DeltaKindText) && text != "" && e.streamCb != nil {
		outEvent = &StreamEvent{
			Type:       StreamEventThoughtChunk,
			StepNumber: len(e.steps) + 1,
			Content:    text,
		}
	}
	cb := e.streamCb
	e.mu.Unlock()
	if outEvent != nil && cb != nil {
		_ = cb(*outEvent) // 增量是观测面：回调中断不中断模型流
	}
}

// executeCore 是 Execute/ExecuteStream 的共同入口。
func (e *RuntimeReActExecutor) executeCore(ctx context.Context, query string, callback StreamCallback) (string, error) {
	e.mu.Lock()
	e.streamCb = callback
	e.ensureLoop()
	sid := e.sessionID
	e.mu.Unlock()

	res, err := e.loop.Run(ctx, sid, query)

	e.mu.Lock()
	e.streamCb = nil
	e.mu.Unlock()

	if err != nil {
		log.Error("[engine=%s] session=%s run error: %v", RuntimeLoopName, sid, err)
		if callback != nil {
			_ = callback(StreamEvent{Type: StreamEventError, StepNumber: len(e.GetSteps()), Error: err})
		}
		return "", fmt.Errorf("agent error: %w", err)
	}

	// 引擎使用量指标（issue #1：旧 Loop 下线评估的 runtime 侧口径；
	// 传统引擎在 react.go 同位置输出 engine=legacy 口径）。
	log.Info("[engine=%s] session=%s status=%s rounds=%d tool_calls=%d final_len=%d",
		RuntimeLoopName, sid, res.Status, res.Rounds, res.ToolCalls, len(res.Final))

	final := res.Final
	if res.Status != contract.StatusSucceeded && final == "" {
		return "", fmt.Errorf("agent run ended with status %s", res.Status)
	}

	// 终答步骤入账（GetSteps 消费），并发 Complete 事件。
	e.mu.Lock()
	e.steps = append(e.steps, Step{Final: true, FinalAnswer: final})
	e.mu.Unlock()
	if callback != nil {
		if err := callback(StreamEvent{
			Type:       StreamEventComplete,
			StepNumber: len(e.GetSteps()),
			Content:    final,
		}); err != nil {
			return "", fmt.Errorf("callback aborted: %w", err)
		}
	}
	return final, nil
}

// Execute 实现 Executor：非流式跑一轮对话。
func (e *RuntimeReActExecutor) Execute(ctx context.Context, query string) (string, error) {
	return e.executeCore(ctx, query, nil)
}

// ExecuteStream 实现 Executor：流式跑一轮对话（增量经 DeltaSink 同步回传）。
func (e *RuntimeReActExecutor) ExecuteStream(ctx context.Context, query string, callback StreamCallback) (string, error) {
	return e.executeCore(ctx, query, callback)
}

// GetSteps 返回本轮会话累积的执行步骤（同步事件面投影）。
func (e *RuntimeReActExecutor) GetSteps() []Step {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Step, len(e.steps))
	copy(out, e.steps)
	return out
}

// Reset 清空执行状态并开启新会话（新 store + 新 sessionID）。
func (e *RuntimeReActExecutor) Reset() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.steps = make([]Step, 0)
	e.rebuildLoopLocked(true)
	if e.cfg.Executor != nil {
		e.cfg.Executor.ClearHistory()
	}
}

// GetHistory 返回会话历史（llm.Content 形态，剔除 system 头）。
// 数据源是 runtime 快照的 Fields["history"]——与传统路径共享 session
// 文件格式（不含 system 消息），持久化与恢复逻辑零改动。
func (e *RuntimeReActExecutor) GetHistory(curated bool) []llm.Content {
	e.mu.Lock()
	sid, store := e.sessionID, e.store
	e.mu.Unlock()

	snap, err := store.Checkpoints().Load(context.Background(), sid)
	if err != nil {
		// 尚无快照（首轮前）＝ 空历史，不是错误。
		return nil
	}
	raw := snap.Fields["history"]
	if raw == "" {
		return nil
	}
	var msgs []rtchat.Message
	if err := json.Unmarshal([]byte(raw), &msgs); err != nil {
		log.Error("[engine=%s] snapshot history unmarshal: %v", RuntimeLoopName, err)
		return nil
	}
	return runtimeHistoryToLLM(msgs)
}

// ClearHistory 等价 Reset（runtime 引擎的历史在快照里，只能整体换代）。
func (e *RuntimeReActExecutor) ClearHistory() {
	e.Reset()
}

// GetClient 返回底层 LLM 客户端（可用性检查用，与传统一致）。
func (e *RuntimeReActExecutor) GetClient() llm.Client {
	return e.client
}

// SetToolExecutor 注入确认感知执行函数（agent.SetConfirmationHandler
// 在装配完成后调用——与传统 ReActExecutor 同一生命周期）。
func (e *RuntimeReActExecutor) SetToolExecutor(fn ToolExecutorFunc) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg.ToolExecutor = fn
}

// SetToolStreamExecutor 注入流式确认感知执行函数。
func (e *RuntimeReActExecutor) SetToolStreamExecutor(fn ToolStreamExecutorFunc) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg.ToolStreamExecutor = fn
}

// SeedHistory 把已保存会话写进快照（agent.SetHistory 的 runtime 引擎
// 恢复入口）：[]llm.Content → []msg.Message（ID 配对校验由 loop 侧
// verifyHistory 兜底）→ SaveIfNewer 落快照，下一次 Run 从此续跑。
func (e *RuntimeReActExecutor) SeedHistory(history []llm.Content) error {
	msgs := llm.LLMContentsToRuntimeMessages(history)
	raw, err := json.Marshal(msgs)
	if err != nil {
		return fmt.Errorf("seed history: %w", err)
	}
	e.mu.Lock()
	sid, store := e.sessionID, e.store
	e.mu.Unlock()

	snap := checkpointSnapshot{
		RunID: sid,
		Seq:   1,
		// 终态快照：下一次 Run 直接续跑（loop 只对 awaiting 特判）。
		Status: contract.StatusSucceeded,
		Fields: map[string]string{"history": string(raw)},
	}
	return store.Checkpoints().SaveIfNewer(context.Background(), snap)
}

// SanitizeHistory 清理不完整工具调用（agent.SanitizeHistory 的 runtime
// 引擎入口）：经 client 的既有 sanitize 逻辑过滤后重落快照。
func (e *RuntimeReActExecutor) SanitizeHistory() {
	hist := e.GetHistory(false)
	if e.client != nil {
		e.client.SetHistory(hist)
		hist = e.client.GetHistory(false)
	}
	if err := e.SeedHistory(hist); err != nil {
		log.Error("[engine=%s] sanitize history: %v", RuntimeLoopName, err)
	}
}

// runtimeHistoryToLLM 快照历史 → llm.Content（剔除 system 头，
// assistant 调用与 tool 回填按 ID 配对，满足会话文件的双引擎互读）。
func runtimeHistoryToLLM(msgs []rtchat.Message) []llm.Content {
	filtered := make([]rtchat.Message, 0, len(msgs))
	for _, m := range msgs {
		if m.Role == rtchat.RoleSystem {
			// system 头不进会话历史（与传统持久化形状一致）。
			continue
		}
		filtered = append(filtered, m)
	}
	return llm.RuntimeMessagesToLLMContents(filtered)
}

// 编译期断言：实现 Executor 接口。
var _ Executor = (*RuntimeReActExecutor)(nil)
