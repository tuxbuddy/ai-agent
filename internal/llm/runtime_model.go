// runtime_model.go — goagent-runtime 的 chat.Model 窄接口适配器（issue #1）。
//
// chat.Model 是 runtime 生态的**唯一模型接缝**（供应商中立、单方法 Chat），
// 本适配器把本地 Client（Gemini 风格 Content/Part + 流式 StreamEvent）
// 映射进去，映射方式与 ai-service 的 internal/app/llm/runtime.go 同构：
//
//	本地 Client（有状态历史）→ rtchat.Model（无状态全量消息列表）
//
// 关键差异点：本地 Client 自带会话历史（SendMessage 追加式），而接缝
// 每次调用传入完整消息列表。适配器因此采用「重灌历史」策略：每次 Chat
// 先 SetHistory(req.Messages 除末段)，再发送末段（用户输入或工具结果）。
// 副作用是 Client.GetHistory() 始终与接缝侧历史一致——会话持久化
// （internal/session 的 llm.Content JSON）无需改动即可继续工作。
//
// 已知损耗（有意为之，见 docs/kernel-runtime-convergence.md）：
//   - Thought / ThoughtSignature 部件在 Part↔msg.Message 往返中被丢弃
//     （rtchat.Message 无思考字段；与 curated history 的口径一致）；
//   - FunctionCall.Args(map) 与 ToolCall.Arguments(JSON 串) 经 JSON 往返，
//     键序不保证逐字一致（语义等价）。

package llm

import (
	"context"
	"encoding/json"
	"fmt"

	rtchat "github.com/yi-nology/goagent-runtime/chat"
)

// AsRuntimeModel 构造 chat.Model 视图（issue #1 的模型接缝收敛点）。
// system 提示由接缝侧（runtime loop）以首条 system 消息传入；
// 需要每轮动态注入（内存上下文重建）时用 AsRuntimeModelWithSystem。
func AsRuntimeModel(cl Client) rtchat.Model {
	return RuntimeModel{C: cl}
}

// RuntimeModel chat.Model 适配器（包装本地 Client）。
type RuntimeModel struct {
	// C 底层本地客户端。
	C Client
	// System 可选的当前 system 提示访问器：非 nil 时每次 Chat 以其返回值
	// 保证请求带 system 头——首条已是 system 消息则原位替换（legacy 的
	// 每轮内存注入语义），否则前插一条。快照侧历史不含 system（宿主
	// GetHistory 转换时剔除），因此替换不会污染持久化会话。
	System func() string
}

// runtimeModel 断言实现窄接口。
var _ rtchat.Model = RuntimeModel{}

// Chat 实现 chat.Model：内部走本地流式通道（text/usage 增量经 OnDelta
// 旁路），最终经 DeltaAggregator 聚合出 Content/ToolCalls/Usage。
func (m RuntimeModel) Chat(ctx context.Context, req rtchat.ChatRequest) (rtchat.ChatResponse, error) {
	if m.C == nil {
		return rtchat.ChatResponse{}, fmt.Errorf("runtime model: nil client")
	}
	msgs := req.Messages
	if len(msgs) == 0 {
		return rtchat.ChatResponse{}, fmt.Errorf("runtime model: empty messages")
	}

	// 1) system 头保证：动态访问器优先（每轮当前值），静态首条 system
	//    消息兜底。runtime loop 只在首跑插入 Config.System，恢复后的
	//    历史不带 system——前插保证供应商每轮都拿到系统提示。
	cfg := &GenerateContentConfig{}
	if m.System != nil {
		if cur := m.System(); cur != "" {
			if len(msgs) > 0 && msgs[0].Role == rtchat.RoleSystem {
				msgs = append([]rtchat.Message{{Role: rtchat.RoleSystem, Content: cur}}, msgs[1:]...)
			} else {
				msgs = append([]rtchat.Message{{Role: rtchat.RoleSystem, Content: cur}}, msgs...)
			}
		}
	}
	if msgs[0].Role == rtchat.RoleSystem {
		cfg.SystemInstruction = msgs[0].Content
		msgs = msgs[1:]
	}
	if len(msgs) == 0 {
		return rtchat.ChatResponse{}, fmt.Errorf("runtime model: only system message in request")
	}

	// 2) 工具面转换（ToolSpec → 本地 Tool 声明）。
	cfg.Tools = runtimeToolsToLLM(req.Tools)

	// 3) 末段拆分：trailing 的 tool 消息段 = 本次回填的工具结果（对应
	//    SendToolResults 形态，多条合并进一个 params.Message）；无 tool
	//    段时末条本身就是本次输入（user/assistant 文本）。
	tailStart := len(msgs)
	for tailStart > 0 && msgs[tailStart-1].Role == rtchat.RoleTool {
		tailStart--
	}
	if tailStart == len(msgs) {
		// 无 trailing tool 段：末条即本次输入，历史到倒数第二条为止。
		tailStart = len(msgs) - 1
	}

	// 4) 重灌历史：接缝全量列表除末段外都进 Client 历史（无状态↔有状态桥）。
	m.C.SetHistory(RuntimeMessagesToLLMContents(msgs[:tailStart]))

	params := &SendMessageParams{Config: cfg}
	// 末段发送：tool 段合并为 FunctionResponse 部件（SendToolResults 口径），
	// 普通消息按文本部件发送。
	for _, tm := range msgs[tailStart:] {
		params.Message = append(params.Message, runtimeMessageToParts(tm)...)
	}

	// 5) 流式调用 + DeltaAggregator 归并（与 ai-service 同款：不再手写聚合）。
	stream, err := m.C.SendMessageStream(ctx, params)
	if err != nil {
		return rtchat.ChatResponse{}, fmt.Errorf("runtime model: %w", err)
	}

	var agg rtchat.DeltaAggregator
	fragIdx := 0
	for ev := range stream {
		switch ev.Type {
		case StreamEventChunk:
			if ev.Chunk == nil {
				continue
			}
			if u := ev.Chunk.UsageMetadata; u != nil {
				agg.Add(rtchat.Delta{Kind: rtchat.DeltaKindUsage, Usage: &rtchat.Usage{
					PromptTokens:     u.PromptTokenCount,
					CompletionTokens: u.CandidatesTokenCount,
					TotalTokens:      u.TotalTokenCount,
				}})
			}
			if len(ev.Chunk.Candidates) == 0 {
				continue
			}
			for _, part := range ev.Chunk.Candidates[0].Content.Parts {
				switch {
				case part.Text != "":
					if req.OnDelta != nil {
						req.OnDelta(rtchat.Delta{Kind: rtchat.DeltaKindText, Text: part.Text})
					}
					agg.Add(rtchat.Delta{Kind: rtchat.DeltaKindText, Text: part.Text})
				case part.FunctionCall != nil:
					// 本地通道按完整调用给出（非字符级片段）——作为单片段喂给
					// runtime 归并器（局部递增 Index 即调用顺序），与 ai-service
					// 对上游 accumulator 的处理同款。
					argsJSON, merr := json.Marshal(part.FunctionCall.Args)
					if merr != nil {
						return rtchat.ChatResponse{}, fmt.Errorf("runtime model: marshal tool args: %w", merr)
					}
					agg.Add(rtchat.Delta{Kind: rtchat.DeltaKindToolCall, ToolCall: &rtchat.ToolCallFragment{
						Index: fragIdx, ID: part.FunctionCall.ID, Name: part.FunctionCall.Name,
						Arguments: string(argsJSON),
					}})
					fragIdx++
				}
			}
		case StreamEventError:
			return rtchat.ChatResponse{}, fmt.Errorf("runtime model: stream error: %w", ev.Error)
		case StreamEventDone:
			// 流结束，跳出后统一取归并结果。
		}
	}

	resp := agg.Response()
	if u := agg.Usage(); u.TotalTokens > 0 {
		resp.Usage = &rtchat.Usage{
			PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, TotalTokens: u.TotalTokens,
		}
	}
	return resp, nil
}

// RuntimeMessagesToLLMContents []rtchat.Message → []llm.Content
// （历史重灌与会话导出共用：assistant 的 ToolCalls → FunctionCall 部件
// （Arguments JSON 串 → Args map）；tool 消息 → FunctionResponse 部件
// （name 从前置 assistant 调用回查）。system 消息按 user 文本透传，
// 剔除与否由调用方决定。）
func RuntimeMessagesToLLMContents(in []rtchat.Message) []Content {
	out := make([]Content, 0, len(in))
	// pendingTools 记录最近一次 assistant 声明的调用 ID→名称，用于给
	// tool 消息的 FunctionResponse 补 Name（rtchat.Message 不携带工具名）。
	pendingTools := map[string]string{}
	for _, rm := range in {
		switch rm.Role {
		case rtchat.RoleUser, rtchat.RoleSystem:
			out = append(out, Content{Role: "user", Parts: []Part{{Text: rm.Content}}})
		case rtchat.RoleAssistant:
			c := Content{Role: "model"}
			if rm.Content != "" {
				c.Parts = append(c.Parts, Part{Text: rm.Content})
			}
			for _, tc := range rm.ToolCalls {
				args := map[string]interface{}{}
				if tc.Arguments != "" {
					if err := json.Unmarshal([]byte(tc.Arguments), &args); err != nil {
						// 参数不是 JSON 对象时降级为原样字符串，保住信息不丢。
						args = map[string]interface{}{"_raw": tc.Arguments}
					}
				}
				c.Parts = append(c.Parts, Part{FunctionCall: &FunctionCall{
					Name: tc.Name, Args: args, ID: tc.ID,
				}})
				if tc.ID != "" {
					pendingTools[tc.ID] = tc.Name
				}
			}
			out = append(out, c)
		case rtchat.RoleTool:
			responseData := map[string]interface{}{"result": rm.Content}
			out = append(out, Content{Role: "tool", Parts: []Part{{
				FunctionResponse: &FunctionResponse{
					Name:     pendingTools[rm.ToolCallID],
					Response: responseData,
					ID:       rm.ToolCallID,
				},
			}}})
		default:
			// 未知角色按 user 文本兜底，不静默丢弃。
			out = append(out, Content{Role: "user", Parts: []Part{{Text: rm.Content}}})
		}
	}
	return out
}

// runtimeMessageToParts 单条 rtchat.Message → 本地 Part 列表（末段发送用）。
func runtimeMessageToParts(m rtchat.Message) []Part {
	switch m.Role {
	case rtchat.RoleTool:
		responseData := map[string]interface{}{"result": m.Content}
		return []Part{{FunctionResponse: &FunctionResponse{
			Response: responseData, ID: m.ToolCallID,
		}}}
	default:
		if m.Content == "" {
			return nil
		}
		return []Part{{Text: m.Content}}
	}
}

// runtimeToolsToLLM []rtchat.ToolSpec → 本地 []Tool 声明。
// Parameters（JSON Schema 文本）反序列化回 map，与 convertRegistryToLLMTools
// 的声明形态对齐；空参数模式给空对象，避免供应商侧校验歧义。
func runtimeToolsToLLM(in []rtchat.ToolSpec) []Tool {
	if len(in) == 0 {
		return nil
	}
	decls := make([]FunctionDeclaration, 0, len(in))
	for _, t := range in {
		params := map[string]interface{}{}
		if t.Parameters != "" {
			if err := json.Unmarshal([]byte(t.Parameters), &params); err != nil {
				params = map[string]interface{}{}
			}
		}
		decls = append(decls, FunctionDeclaration{
			Name: t.Name, Description: t.Description, Parameters: params,
		})
	}
	return []Tool{{FunctionDeclarations: decls}}
}

// ToRuntimeToolSpecs 本地工具声明 → rtchat.ToolSpec（工具面出向转换，
// 供宿主把 tools.Registry 发布到 runtime pipeline 之外的场景复用）。
func ToRuntimeToolSpecs(in []ToolInfo) []rtchat.ToolSpec {
	out := make([]rtchat.ToolSpec, 0, len(in))
	for _, t := range in {
		paramsJSON, err := json.Marshal(t.Parameters)
		if err != nil {
			paramsJSON = []byte("{}")
		}
		out = append(out, rtchat.ToolSpec{
			Name: t.Name, Description: t.Description, Parameters: string(paramsJSON),
		})
	}
	return out
}

// LLMContentsToRuntimeMessages []llm.Content → []rtchat.Message
// （会话恢复入向转换：把本地持久化的 llm.Content 历史映射成接缝消息，
// 供 runtime loop 的快照恢复路径使用）。
func LLMContentsToRuntimeMessages(in []Content) []rtchat.Message {
	out := make([]rtchat.Message, 0, len(in))
	for _, c := range in {
		switch c.Role {
		case "model":
			m := rtchat.Message{Role: rtchat.RoleAssistant}
			for _, p := range c.Parts {
				if p.Text != "" {
					m.Content += p.Text
				}
				if p.FunctionCall != nil {
					argsJSON, err := json.Marshal(p.FunctionCall.Args)
					if err != nil {
						argsJSON = []byte("{}")
					}
					m.ToolCalls = append(m.ToolCalls, rtchat.ToolCall{
						ID: p.FunctionCall.ID, Name: p.FunctionCall.Name, Arguments: string(argsJSON),
					})
				}
			}
			out = append(out, m)
		case "tool":
			for _, p := range c.Parts {
				if p.FunctionResponse == nil {
					continue
				}
				content := ""
				if v, ok := p.FunctionResponse.Response["result"]; ok {
					content = fmt.Sprintf("%v", v)
				}
				out = append(out, rtchat.Message{
					Role: rtchat.RoleTool, Content: content, ToolCallID: p.FunctionResponse.ID,
				})
			}
		default:
			var texts []string
			for _, p := range c.Parts {
				if p.Text != "" {
					texts = append(texts, p.Text)
				}
			}
			content := ""
			for i, t := range texts {
				if i > 0 {
					content += "\n"
				}
				content += t
			}
			out = append(out, rtchat.Message{Role: rtchat.RoleUser, Content: content})
		}
	}
	return out
}
