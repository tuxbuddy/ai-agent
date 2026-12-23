# 安全策略

## 支持的版本

请以仓库默认分支与最近发布的 tag 为「建议部署版本」。旧版本可能不再接收修复，视维护资源而定。当前版本见 [`VERSION`](VERSION)。

## 报告漏洞

如你认为发现了 **安全问题**（例如沙箱逃逸、未授权命令执行、敏感数据泄露），请 **不要** 在公开的 Issue 讨论中披露细节。

请通过以下方式之一联系维护者（请任选仓库 Settings 中配置的私密报告渠道，或由项目维护方提供的安全联系邮箱）：

- 使用托管平台提供的 **Private vulnerability reporting**（若已开启）；或
- 向维护团队发送邮件，主题包含 `[security] ai-agent`。

建议在报告中包含：

- 受影响的大致组件（如 `cmd/terminal`、`internal/sandbox`、`internal/tools`）
- 复现步骤或概念验证（可打码）
- 版本或 commit（`VERSION` 文件或 `git rev-parse HEAD`）
- 你认为的影响范围

我们将在合理时间内评估并回复；在修复可用前，请协助对细节保密。

## 范围

在范围内：

- `ai-agent` 二进制及 `cmd/`、`internal/`、`pkg/` 下全部代码
- `etc/` 下随发行版附带的沙箱与权限配置
- `Makefile`、`scripts/` 下的构建与打包脚本

不在范围内：

- 第三方 LLM 提供商、MCP 服务或其他外部依赖
- 用户自行安装、未随本仓库发布的 Skills 与子 Agent

## 一般安全实践

部署与使用时请务必：

- 勿将真实 API Key 提交到版本库；`~/.ai_agent/config.yaml`（含 legacy `config.json`）与 `.env` 应仅保存在本机；
- 在启用沙箱与权限确认的前提下运行 Agent，避免在无隔离环境中执行不可信任务；
- 定期更新依赖并关注本仓库安全相关公告。
