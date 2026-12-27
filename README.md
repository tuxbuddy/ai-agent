# AI Agent

> A terminal-native AI agent for Linux distributions, built in Go.
>
> **产品定位**：**AI 原生 Linux 终端助手**（TuxBuddy AI 产品线）。组织定位：AI-Native Linux System Observability & Diagnostics Ecosystem（[TuxBuddy#8](https://github.com/tuxbuddy/TuxBuddy/issues/8)）。

`ai-agent` ships a terminal (TUI) that embeds an LLM-powered agent able to plan
tasks, run shell commands inside a sandbox, manage long-running sessions, and
orchestrate sub-agents and skills.

| Platform            | Binary  | Config dir        |
| ------------------- | ------- | ----------------- |
| Linux (amd64/arm64) | `ai-agent` | `~/.ai_agent/` |

### 平台能力边界（issue #5）

上表只列出经过验证的平台。macOS（darwin）目前处于**受限运行**形态，
仅通过 `GOOS=darwin` 编译与单测 CI 验证，**不在此声明完整支持**：

- **可用**：PTY 终端交互、SIGTERM/SIGHUP/SIGWINCH 信号处理（退出前落盘会话）、
  全部纯逻辑安全检查（命令风险分类、路径守卫、权限规则）。
- **不可用（显式 unsupported）**：沙箱后端 bwrap / Landlock / seccomp 均为
  Linux 专有机制，darwin 上没有文件系统隔离边界。
- **后果**：沙箱不可用时走 fail-closed 策略（issue #2）——高危命令
  （特权提升 / 系统路径写入 / 凭证访问 / 外联）直接**拒绝执行**；
  低危命令降级为无沙箱执行并记审计；`sandbox.allow_unsandboxed: true`
  可显式放宽（每次降级均记录）。
- **可查询**：平台能力清单见 `internal/platform`（`Inventory()` /
  `FormatUnsupported()`）；缺失能力以 `[UNSUPPORTED:<capability>]` 标记
  出现在启动日志（一行摘要）与命令拒绝错误消息中。
- Linux 发行版上，沙箱后端缺 bwrap 时同样走上述 fail-closed 策略，
  能力清单会以探针结果精化 `sandbox.bwrap` 等条目的可用性。

支持 Ubuntu / Debian / CentOS / Rocky / OpenCloudOS 等发行版：运行时按
`/etc/os-release` 自动识别发行族并切换包管理器提示（apt / dnf / yum）。

### 运行模式（issue #3）

`ai-agent` 支持三种显式运行模式，由 `config.yaml` 的 `mode` 段（或环境
变量 `AI_AGENT_MODE`）选择：

- **local**（默认）— 独立运行，诊断本机，模型直连，本地会话。行为与
  未引入模式语义之前完全一致。
- **managed** — 连接 ai-service：对话回合由服务端模型执行（SSE 远端
  会话，含断线重连），主机资产来自 manage-service。
- **hybrid** — 本地执行 + 远端上下文：本地模型/本地会话不变，叠加
  manage-service 主机资产只读工具（`list_nodes` / `get_node` /
  `get_node_metrics_latest`）作为诊断上下文。

#### 独立终端的个人登录

在 `hybrid` 或 `managed` 模式中设置可信的 `mode.manage.base_url`（HTTPS）。私有部署只在 `security.ssrf_guard.extra_allow_hosts` 中填写确切主机名，并提供该端点的受信 CA。保持 `mode.manage.token` 和 `MANAGE_SERVICE_TOKEN` 为空。

- `ai-agent -manage-session` 在终端隐藏输入个人 Manage 登录令牌，校验资产读取权限后进入 Shell。使用 `:hosts` 查看第一页，`:hosts 7 2` 按项目 7 和集群 2 筛选，`:hosts 7 - 2` 查看项目 7 的第二页。每页最多 50 台。这个命令使用与 `list_nodes` 相同的 SDK 客户端，查询时不调用模型。`hybrid` 未配置模型时仍可使用 `:hosts` 和普通 Shell，此时不提供模型对话。
- `ai-agent -check-manage` 通过同一个入口验证个人令牌，仅输出地址与资产总数，随即退出。无终端时从标准输入读取到 EOF，不能在命令行中传递令牌。
- 令牌仅用于本进程的 Manage 客户端，不写配置、不传给子 Shell，也不接受服务密钥。退出后原登录态的有效期由 Manage 控制。过期时请使用新的个人令牌重新进入。

行为差异表、配置形态、鉴权/SSRF 防护要求与已知边界见
[`docs/modes.md`](./docs/modes.md)。安全基线（变更类动作确认管线、
沙箱 fail-closed、SSRF 防护）在三种模式下完全一致。

> 迁移自 https://gitee.com/OpenCloudOS/ocai-agent（GPL-2.0），原名为 ocai-agent。

## Features

- **TUI terminal** built on Bubble Tea with PTY backing, scrollback, in-app
  selection/copy and a chat-style agent panel.
- **Agent loop** with planning, tool use, sub-agent delegation and structured memory.
- **Sandbox** for shell execution (bubblewrap / landlock / seccomp), with a
  pluggable permission model.
- **Skills** system: drop-in directories of Markdown + executable scripts the agent
  can discover and call.
- **MCP** (Model Context Protocol) client built in.
- **Multi-host diagnostics** (optional, `ssh.enabled`): connection pool with
  reuse metrics, ProxyJump chains, and read-only `host_diag` / approval-gated
  `host_exec` tools over a unified `SshTarget` parse path (issue #4).
- **Multi-distro packaging**: Makefile produces the `ai-agent` binary; deb/rpm
  packaging and install script for Ubuntu / Debian / CentOS / OpenCloudOS.

## Repository layout

```
README.md
LICENSE / NOTICE / SECURITY.md
CONTRIBUTING.md / CHANGELOG.md / CODE_OF_CONDUCT.md
cmd/            entrypoints (ai-agent terminal)
internal/       agent, llm, mcp, sandbox, shell, skills, ui, tools, ...
pkg/            reusable libraries (logger, ...)
etc/            config templates and shipped skills
```

## Quick start

Requires Go 1.26+.

```bash
# Get the source
cd ai-agent

# Build the development binary
make build

# Or build a release binary
make build-release        # produces bin/ai-agent
make build-linux          # alias of build-release

# Run with the agent enabled (creates ~/.ai_agent/config.yaml on first run)
make run-agent
```

On first launch, edit `~/.ai_agent/config.yaml` and fill in your LLM API key
(existing `~/.ai_agent/config.json` files remain readable for backward
compatibility).

## Configuration

Config templates live under `etc/ai_agent/`:

- `etc/ai_agent/config.yaml`     – LLM / agent / UI settings
- `etc/ai_agent/subagents.yaml`  – sub-agent definitions
- `etc/ai_agent/skills/`         – built-in skills

`config.yaml` / `subagents.yaml` use YAML; `${VAR}` placeholders (e.g.
`${DEEPSEEK_API_KEY}`) are expanded at load time by oekit configuration
loading. Don't commit real API keys – `.env` and any populated
`config.yaml`/`config.json` are git-ignored.

## Development

```bash
make deps              # go mod download && tidy
make test              # unit tests
make fmt
make lint              # requires golangci-lint
```

## Status

Early release. APIs and on-disk layouts may still change between minor versions;
check [`CHANGELOG.md`](./CHANGELOG.md) before upgrading.

## Contributing

| Document | Description |
|----------|-------------|
| [CONTRIBUTING.md](./CONTRIBUTING.md) | Contribution workflow |
| [CODE_OF_CONDUCT.md](./CODE_OF_CONDUCT.md) | Community guidelines |
| [CHANGELOG.md](./CHANGELOG.md) | Release history |

Contributions are welcome. Please read the documents above before opening issues or
pull requests. For security-sensitive reports please follow [`SECURITY.md`](./SECURITY.md)
instead of filing a public issue.

## License

This project is licensed under **GNU General Public License v2.0** (see
[`LICENSE`](./LICENSE)), consistent with upstream ocai-agent. Third-party
dependencies are declared in [`NOTICE`](./NOTICE).

## Security

If you discover a security issue, please report it privately as described in
[`SECURITY.md`](./SECURITY.md). Do not disclose details in public issues.
