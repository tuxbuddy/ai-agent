# 运行模式：Local / Managed / Hybrid（issue #3）

ai-agent 支持三种显式运行模式。模式决定三件事：**会话存储、模型来源、
可访问资源边界**。安全基线（确认管线、沙箱 fail-closed 门禁、SSRF 防护）
在三种模式下完全一致——模式不改变任何审批语义。

## 行为差异表

| 维度 | local（默认） | managed | hybrid |
| --- | --- | --- | --- |
| 对话模型 | 本地配置的 LLM（直连） | **ai-service 服务端模型**（`POST /api/v2/ai/chat` SSE）；本地 LLM 客户端不参与对话回合 | 本地配置的 LLM（不变） |
| 会话存储 | 本地文件（`~/.local/share/ai_agent/sessions/`） | **远端 ai-service 会话**（真相在服务端；本地保留问答主干只读镜像供 `:history` 持久化） | 本地文件（不变） |
| 主机资产工具（list_nodes / get_node / get_node_metrics_latest） | 不注册、不出网 | 注册（数据源 manage-service） | 注册（数据源 manage-service） |
| 诊断上下文 | 仅本机 | 每回合把主机资产摘要注入 `chat.context.host_assets` | 工具按需拉取（模型主动调用） |
| 变更类动作审批 | 确认管线（6 步） | 本地工具同一条确认管线；**远端工具由 ai-service 侧确认流把关**（`user_confirm` 事件呈现，本端不代答） | 确认管线（6 步） |
| 沙箱 fail-closed（issue #2） | 生效 | 生效（本地工具路径不变） | 生效 |
| 出站 SSRF 防护 | （无新出站） | ai-service / manage-service 客户端经 `internal/net/ssrfguard` | manage-service 客户端经 `internal/net/ssrfguard` |
| 断网/远端不可用 | 不受影响 | 回合失败（错误透传给 UI；重连策略见下） | 工具调用失败（模型可见错误，不阻断本地对话） |

## 配置

`config.yaml` 新增 `mode` 段（缺省即 local，与既有配置完全兼容）：

```yaml
mode:
  name: managed
  ai_service:
    base_url: "https://ai.internal.example.com"
    token: "${AI_SERVICE_TOKEN}"
    session_prefix: "aiagent-"
    timeout_sec: 300
  manage:
    base_url: "https://manage.internal.example.com"
    token: "${MANAGE_SERVICE_TOKEN}"
    timeout_sec: 30
```

环境变量覆盖（优先于配置文件，灰度不改文件）：

| 环境变量 | 覆盖字段 |
| --- | --- |
| `AI_AGENT_MODE` | `mode.name`（local / managed / hybrid） |
| `AI_SERVICE_BASE_URL` | `mode.ai_service.base_url` |
| `AI_SERVICE_TOKEN` | `mode.ai_service.token` |
| `AI_SERVICE_SESSION_PREFIX` | `mode.ai_service.session_prefix` |
| `MANAGE_SERVICE_BASE_URL` | `mode.manage.base_url` |
| `MANAGE_SERVICE_TOKEN` | `mode.manage.token` |

校验规则：

- `managed` 必须配置 `ai_service.base_url`，否则启动时**显式告警并降级
  local**（不会静默地跑一个名不副实的 managed）。
- `managed` / `hybrid` 未配置 `manage.base_url` 时主机资产工具不注册
  （告警提示，其余能力不受影响）。
- 语法错误（未知模式名）同样降级 local + 告警。

## 远端接入细节

### ai-service（managed）

- 对话：`POST /api/v2/ai/chat`（SSE）。事件映射：
  `thinking`/`text` → 流式增量；`tool_call`/`tool_result` → 动作/观察呈现；
  `user_confirm` → 远端审批提示（**呈现，不代答**）；`done` → 完成。
  客户端实现在 `internal/mode/ai_client.go`。
- 重连：仅在**收到任何事件之前**断流才自动重连（指数退避，≤3 次，
  带退避上限）；已收事件后的断流不自动重放（重放 = 回合重复执行），
  错误透传给调用方，会话状态由 ai-service 服务端保留。
- `Last-Event-ID`：客户端跟踪 SSE `id:` 帧并在重连时携带。当前
  ai-service 不发送 `id:` 帧，该路径为协议前向兼容预留。
- 会话：`GET /api/v2/ai/sessions`、`GET /api/v2/ai/sessions/detail`、
  `POST /api/v2/ai/chat/cancel`。本地生成的新会话 ID 带
  `session_prefix` 前缀（便于服务端按来源区分）。
- 鉴权：`Authorization: Bearer <token>`（对齐 ai-service JWTFilter
  的 Authorization 头提取路径）。

### manage-service（managed / hybrid）

- 节点列表：`GET /api/v1/agents`（服务端支持 `page` / `page_size` /
  `status` / `keyword`）；**`project_id` / `cluster_id` 过滤目前为客户端
  侧实现**（服务端 `ListAgentsReq` 暂无这两个查询参数，待
  manage-service#9 一并补齐）。过滤场景下 ai-agent 先逐页拉全量、
  过滤、再按请求页切片返回（`filtered=true`，`total` 为过滤后匹配总数），
  不会因服务端分页漏掉其他页的匹配节点（issue #13）；页数上限
  200 页（`maxFilterFetchPages`）防御服务端异常。
- 节点详情：`GET /api/v1/agents/:agent_id`。
- 指标 latest/query：**manage-service 现有端点暂未提供**（#9 建设中）。
  `get_node_metrics_latest` 工具因此显式返回 `metrics_available=false`
  并附带静态资产上下文——绝不伪造指标。#9 端点就绪后在该工具内接入，
  工具契约不变。
- 鉴权：`Authorization: Bearer <token>`；token 为 `/api/v1/auth/login`
  颁发的 JWT 用户 token（由配置/环境变量提供，客户端不做自动登录）。

## SSRF 防护

managed / hybrid 引入了两条新的出站方向（ai-service、manage-service）。
两者共用既有 `internal/net/ssrfguard`（`config.Security.SSRFGuard` 配置，
DNS 解析层复检防 rebinding）。注意默认策略**禁私网网段**：企业内网部署
（ai-service / manage-service 通常在 RFC1918）需要显式放行，例如：

```json
{
  "security": {
    "ssrf_guard": {
      "allow_private": true
    }
  }
}
```

或按主机精确放行 `extra_allow_hosts: ["ai.internal.example.com"]`
（推荐：比放开整段私网更收敛）。

## 已知边界（诚实清单）

- managed 回合中的 `user_confirm`（远端审批）在本端只呈现文字提示，
  本增量不提供远端确认卡的交互 UI；审批在 ai-service 侧控制台完成。
- managed 模式的本地 `:history` 只含问答主干镜像；远端工具轨迹以
  ai-service 会话详情为准。
- 主机资产的项目/集群过滤为客户端侧实现（见上）：ai-agent 侧通过
  「先拉全量再过滤后分页」保证结果完整（issue #13），但该路径的请求
  次数与节点总量成正比；服务端过滤随 manage-service#9 补齐后切换为
  单次请求。
- `get_node_metrics_latest` 当前为诚实降级形态（见上）。
- 断线重连只覆盖「首事件前」；中途断流不重放（有意为之）。

## system-monitor MCP 接入（深度诊断）

system-monitor 以 stdio MCP 暴露 33 个工具与 3 个诊断工作流 prompt
（`system-monitor mcp`，换行分隔 JSON-RPC 2.0 / MCP `2025-06-18`）。
ai-agent 经既有 `mcpServers` 配置把它接入任意模式（local/managed/hybrid
行为一致，工具经统一确认管线与沙箱闸门）：

```json
{
  "mcpServers": {
    "system-monitor": {
      "transport": "stdio",
      "command": "system-monitor",
      "args": ["mcp"]
    }
  }
}
```

- 远端节点深度诊断：local 模式直接读本机 `system-monitor mcp`；managed/
  hybrid 模式可先经 `host_diag`/`host_exec`（#4）在目标节点以 SSH 执行
  `system-monitor mcp` 侧的等价查询命令，或经 ai-service 侧编排
  （ai-service 的诊断工具组面向 manage-service 资产）。
- 事件契约共享：内核事件/直方图走 `bpf-event/v1`（system-monitor 为
  契约权威仓），manage-agent `ebpf-sensor` 产事件 → manage-service 摄取
  → ai-service 证据消费。
