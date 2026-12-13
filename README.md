# AI Agent

> A terminal-native AI agent for Linux distributions, built in Go.
>
> 产品定位：**AI 原生 Linux 终端助手**（TuxBuddy AI 产品线）。组织定位：AI-Native Linux System Observability & Diagnostics Ecosystem（[TuxBuddy#8](https://github.com/TuxBuddy/TuxBuddy/issues/8)）。

`ai-agent` ships a terminal (TUI) that embeds an LLM-powered agent able to plan
tasks, run shell commands inside a sandbox, manage long-running sessions, and
orchestrate sub-agents and skills.

| Platform            | Binary  | Config dir        |
| ------------------- | ------- | ----------------- |
| Linux (amd64/arm64) | `ai-agent` | `~/.ai_agent/` |

支持 Ubuntu / Debian / CentOS / Rocky / OpenCloudOS 等发行版：运行时按
`/etc/os-release` 自动识别发行族并切换包管理器提示（apt / dnf / yum）。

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
configs/        config templates and shipped skills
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

# Run with the agent enabled (creates ~/.ai_agent/config.json on first run)
make run-agent
```

On first launch, edit `~/.ai_agent/config.json` and fill in your LLM API key.

## Configuration

Config templates live under `configs/`:

- `configs/ai_agent/config.json`     – LLM / agent / UI settings
- `configs/ai_agent/subagents.json`  – sub-agent definitions
- `configs/ai_agent/skills/`         – built-in skills

Don't commit real API keys – `.env` and any populated `config.json` are git-ignored.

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
