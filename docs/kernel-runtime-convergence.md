# harness 收敛到 goagent-kernel / goagent-runtime —— 映射表与迁移计划（issue #1）

底座版本：`github.com/yi-nology/goagent-kernel v0.99.4`、
`github.com/yi-nology/goagent-runtime v0.21.1`（与 ai-service 同源底座）。
本文件回答 issue #1 的三个验收项：层级映射与差异对照（验收 2）、旧 Loop
下线时间表与使用量指标（验收 3）、诊断全流程的入口（验收 1）。

## 一、层级映射表（采纳 vs 保留）

| ai-agent 内部层 | kernel/runtime 对应物 | 状态 | 说明 |
| --- | --- | --- | --- |
| `internal/llm` 模型调用面 | `runtime/chat.Model` 窄接缝 | **已采纳** | `llm.AsRuntimeModel` / `llm.RuntimeModel`：本地流式通道 → 接缝；`DeltaAggregator` 归并（与 ai-service `internal/app/llm/runtime.go` 同构）。本地 Client（供应商适配/重试/SSRF 防护/日志脱敏）保留为接缝的底层实现 |
| `internal/agent/executor`（自研 ReAct Loop） | `agentloop.Loop` + `pipeline.Pipeline` + `roundguard.Budget` | **已采纳（开关灰度）** | `RuntimeReActExecutor`（`agent.use_runtime_loop` / `AI_USE_RUNTIME_LOOP` 切换）：宿主自装配（同步 Emitter/DeltaSink，保 UI 事件序）；工具施加仍走确认感知执行函数 |
| 自研历史/会话管理 | `kernel/checkpoint.StoreCAS` + `storage.Mem` | **已采纳** | runtime 引擎的历史承载；`GetHistory/SeedHistory` 与本地 session 文件（`llm.Content` JSON）双向转换，旧会话文件不损坏、双引擎互读 |
| `internal/llm/retry.go` 重试 | `kernel/retryplan` | **暂缓** | retryplan 的三问结论面向工具副作用重放（PathReplayed 等）；本地重试面向 LLM 请求（429/5xx 退避），语义不同层。待 loop 稳定后评估在工具施加面接入 |
| 权限确认管线（`internal/permissions`、确认处理器） | `agentloop.ApprovalGate` | **有意未采用** | 本地确认是同步交互式（PTY 内四选项弹窗 + 永久规则落盘），ApprovalGate 的挂起/恢复形态面向离线审批；本地闸门保持在 pipeline.Handler 内，安全语义（fail-closed 沙箱闸）不变 |
| 生命周期：deadline / steer / drain（ai-service 已用） | `kernel/deadline` `kernel/steer` `kernel/drain`（经 `oekit/concurrency/drain`） | **暂缓（下一切片）** | 本地 PTY 形态已有 SIGTERM/SIGHUP 落盘收尾（grace period）；会话墙钟与运行中接管（steer）为产品新能力，接入点在 RuntimeReActExecutor 的 Control/ctx 装配，见「下线时间表」 |
| `internal/mcp` | kernel/runtime 无对应包 | **保留（pending-kernel-parity）** | v0.99.4/v0.21.1 包清单无 MCP 客户端；`internal/mcp/mcp.go` 已注记 |
| `internal/memory` | kernel/runtime 无对应包 | **保留（pending-kernel-parity）** | 无会话记忆层；`internal/memory/memory.go` 已注记 |
| `internal/sandbox`、`internal/tools`、`internal/shell`(PTY) | 无对应（本地差异化能力） | **保留** | issue #1 明确保留：PTY、终端交互、本地沙箱、SSH 会话 |
| `internal/session` 文件持久化 | `sqliteadapter`/`pgstore` | **保留（格式兼容）** | runtime 引擎历史仍在快照内，导出仍为本地 session 文件格式；是否换 SQLite 存储待定，不在本切片 |

## 二、本地 vs Managed（连 ai-service）行为对照表

| 维度 | 本地形态（ai-agent 独立运行） | Managed 形态（ai-service 服务端） |
| --- | --- | --- |
| 循环引擎 | 自研 ReAct（默认）或 runtime agentloop（`use_runtime_loop`）；单进程、内存快照 | runtime agentloop（cluster/standalone 装配，PG/SQLite 持久快照） |
| 模型接缝 | `chat.Model`（本地 Client：GLM/OpenAI/Gemini 兼容适配 + SSRF 防护） | `chat.Model`（服务端网关） |
| 工具执行 | 本地注册表 + 确认管线 + 本地沙箱（bwrap/Landlock/seccomp，fail-closed） | 服务端工具面（沙箱语义由 ai-service 决定） |
| 会话持久化 | 本地 `~/.ai_agent/sessions`（llm.Content JSON） | 服务端快照库（跨副本共享） |
| 生命周期 | 进程内：SIGTERM 落盘收尾；无会话墙钟 | kernel deadline 墙钟 / steer 接管 / drain 排水 |
| 记忆 | 本地 `internal/memory`（条目提取/检索 + 记忆工具注入 system 提示） | 服务端检索面 |
| 升级面 | 安全修复需随 ai-agent 发版 | 服务端先行为（两形态共享 kernel/runtime 底座后，判据类修复单源生效） |

## 三、旧 Loop 下线时间表与使用量指标

**使用量指标口径**（两引擎各一行结构化日志，字段对齐，可按行聚合）：

- 传统引擎：`[engine=legacy] op=final|max_steps_summary steps=N tool_steps=M final_len=L elapsed_ms=T`
  （`internal/agent/executor/react.go` `logEngineMetrics`）
- runtime 引擎：`[engine=runtime] session=S status=succeeded rounds=N tool_calls=M final_len=L`
  （`internal/agent/executor/runtime_react.go` `executeCore`）

**下线时间表**（按会话灰度，指标一致后删旧代码；日期从开关合入起算）：

1. **第 1 阶段（本次合入）**：默认仍为 legacy；`use_runtime_loop: true` 或
   `AI_USE_RUNTIME_LOOP=1` 按会话启用 runtime 引擎。两引擎指标分别落日志。
2. **第 2 阶段（约 2-4 周）**：本地高频使用场景（ptyshell 交互、skills、
   MCP 工具、子代理暂缓）双跑对比——对话连续性（跨轮历史）、确认 UX、
   流式事件序、token 用量与轮次无回归后，默认值翻转为 runtime 引擎
   （legacy 转显式 opt-in：`use_runtime_loop: false`）。
3. **第 3 阶段（默认翻转后再 2-4 周）**：legacy 引擎无使用量增长
   （`engine=legacy` 日志行连续两周零增长）即删除 `react.go` 主循环
   （保留事件类型与 Step 结构等公共词汇）；子代理（subagent）同批迁移。
4. **前置未达项**（任一未达不翻转默认值）：deadline/steer 生命周期接入、
   ForceFinalPrompt 提示词接缝确认、runtime 引擎在 GOOS=darwin CI 稳定绿。

## 四、runtime 引擎已接受的差异（不阻塞灰度）

1. **ForceFinalPrompt 缺省文案**：预算用尽的强制收尾提示词使用 runtime
   缺省文案（agentloop.Config 有接缝，runtime facade 未透出；宿主自装配
   形态可直接注入，待第 2 阶段对齐文案后接入）。
2. **超长观察在 Handler 内截断**：传统路径是回填前截断（UI 可见全文）；
   runtime 路径 UI 看到截断后内容（模型所见与 UI 一致）。
3. **回调中断不中断循环**：传统路径 UI 回调报错会中止整轮；runtime
   引擎继续执行到终答（UI 侧仅停止接收后续事件）。
4. **system 提示不落快照**：每轮以当前值注入（含内存上下文），快照历史
   不含 system 消息——与传统 session 文件形状一致，双引擎互读无损。
5. **子代理暂未迁移**：`internal/agent/subagent` 仍用传统
   ReActExecutor（第 3 阶段同批迁移）。

## 五、诊断入口

- 单测：`GOWORK=off go test ./internal/llm/ ./internal/agent/executor/ -count=1 -v`
  （接缝映射、配对完整性、工具回合端到端、system 每轮注入、快照换代）。
- 全链路：`AI_USE_RUNTIME_LOOP=1 make run-agent`，交互后查日志
  `/tmp/ai-agent.log` 中的 `[engine=runtime]` 行与 `[UNSUPPORTED:*]` 能力标记。
