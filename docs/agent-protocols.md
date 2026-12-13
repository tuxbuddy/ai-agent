# 外部 Agent 协议评估记录：ACP / A2A（issue #4，仅评估，不承诺实现）

> 状态：**evaluation record only**。本文档记录评审方向「ACP / A2A 等外部
> Agent 协议适配评估」的调研结论与建议，**不构成任何实现承诺**，也没有
> 关联的实现代码。任何落地动作需要先另立 issue 并重新评估。

## 背景

ai-agent 当前的对外边界是：终端交互（PTY shell）+ 服务端协作（managed
模式的 ai-service SSE 会话）。评审提出的后续方向之一是接入外部 Agent
协议，使 ai-agent 能被其他 Agent 编排（或反过来编排别的 Agent）。

## 候选协议

### A2A（Agent-to-Agent Protocol，Google 发起，Linux Foundation 托管）

- **定位**：跨组织、跨厂商的 Agent 间协作协议。REST/JSON-RPC 形态，
  核心抽象为 Agent Card（能力发现）、Task（有生命周期的工作单元）、
  消息/制品交换。
- **传输**：HTTPS + JSON；SSE 用于流式任务更新。
- **与本仓库现状的契合点**：
  - managed 模式已具备 SSE 客户端经验（internal/mode/ai_client.go 的
    解析/重连骨架可类比）；
  - Agent Card 的「能力发现」与本仓库 tools registry 的心智模型接近；
  - Task 生命周期与既有会话/回合概念可映射。
- **疑虑 / 成本**：
  - 协议仍在演进（版本间不兼容改动风险）；规范的强制性部分
    （身份、认证链）与企业内网部署的鉴权现状（静态 JWT）衔接成本未知；
  - 需要 HTTPS + 公网可达的 Agent Card 端点假设，与 ai-agent「本地
    终端工具」的默认形态有张力。

### ACP（Agent Communication Protocol，IBM/BeeAI 系）

- **定位**：进程级/本地优先的 Agent 间通信。核心抽象为通过 stdio/HTTP
  的 JSON-RPC 消息传递，强调「任何 runtime、任何框架的 Agent 都能互相对话」。
- **与本仓库现状的契合点**：
  - stdio 形态与本仓库 MCP client（internal/mcp，stdio/SSE/HTTP 三传输）
    的实现经验高度可迁移；
  - 本地优先（无需公网端点）贴合 ai-agent 的终端形态。
- **疑虑 / 成本**：
  - 生态规模小于 MCP；协议治理与版本节奏不确定；
  - 与 MCP 职责有重叠（工具调用 vs Agent 对话），引入第三套并发协议
    会增加心智负担。

### 参照物：MCP（已内置）

ai-agent 已作为 MCP **client** 运行（internal/mcp）。MCP 解决「Agent ↔
工具」问题；A2A/ACP 解决「Agent ↔ Agent」问题。两者互补而非替代。

## 评估结论与建议

1. **不承诺实现**（本记录的全部结论都不构成 roadmap 项）。
2. 若未来必须二选一：**建议优先评估 ACP（本地优先形态）**——与
   ai-agent 的终端形态、stdio 经验、企业内网部署模型最契合；A2A 更适合
   「多组织服务化编排」场景，与当前产品定位距离更远。
3. 若未来接入，实现形态建议为**独立 transport 层**（internal/a2a 或
   internal/acp），复用 internal/mode 的 SSE/信封解析与
   internal/net/ssrfguard 出站防护，不与 agent 主循环耦合；并保持
   「变更类动作必经确认管线」的既有语义。
4. 重新评估触发条件（满足任一）：
   - 上游任一协议进入稳定 1.0 且出现企业级生产采用案例；
   - ai-service / manage-service 侧出现明确的 Agent 互操作需求；
   - 组织级评审把 Agent 互操作列为硬性验收项。

## 明确不做的事

- 本仓库当前不引入 A2A/ACP 的任何依赖、传输实现、配置项或工具。
- 本文档不作为兼容性承诺：协议形态、字段、端点在任何落地 issue 之前
  都可能推翻重写。
