# Changelog

格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

## [2.2.1] - 2027-01-01

### 依赖
- oekit 升级：BOM v0.18.15 兼容快照 + 各模块 latest 补丁（pkg v0.94.4 / core v0.25.6 / logx v0.20.2 / authx v0.26.3 / concurrency v0.55.8）

## [2.2.0] - 2026-12-18

### 新增
- 显式 Local / Managed / Hybrid 运行模式与远端会话、主机资产接入（#3）
- 多主机诊断工具接线：`host_diag` / `host_exec`、统一目标校验与 ACP/A2A 评估记录（#4）
- macOS 平台能力探测与 CI 矩阵（#5）
- 模型接缝与回合循环收敛到 goagent-runtime（#1）
- system-monitor MCP（stdio mcpServers）接入说明

### 重构与依赖
- 手写基础逻辑改用 oekit/oagentkit 原语：SSRF guard 委托 `pkg/urlguard`，ID/哈希/截断改用 `authx/uidgen`、`pkg/encoding`、`pkg/stringx`，SSE 重连/接收退避/查询退避改用 `concurrency/retry`，SSH 批量并发改用 `concurrency/fanout`，shell 引用/glob/JSON 提取改用 `pkg/shellx`、`textx/textutil`、`pkg/jsonrepair`
- 依赖地板追到矩阵钉版（`oekit/pkg` v0.83.0，goagent-kernel v0.101.0 / goagent-runtime v0.21.2）

### 安全
- **沙箱不可用时的拒绝策略改为 fail closed（issue #2）**：沙箱无可用后端（含会话中途失效，每次执行前实时探测）时，高危命令（特权提升 / 系统路径写 / 凭证读取 / 外联）100% 拒绝执行，错误以 `sandbox.ErrSandboxUnavailable` 哨兵 + `[SANDBOX_UNAVAILABLE]` 标记与普通命令失败区分；权限管线以 `sandbox_unavailable_deny` 路径拒绝，无需打扰用户
- `sandbox.mode=enabled` 语义落地：无可用后端时拒绝一切非豁免命令（原先 auto/enabled 行为完全相同）
- `mode=auto`（默认）低危命令允许降级为无沙箱执行，但必须显式记入审计：新增沙箱审计 `DEGRADE`（降级执行）、`REFUSE`（拒绝执行）事件，豁免命令每次执行记 `BYPASS`
- 新增绕过开关 `sandbox.allow_unsandboxed`（默认 false）：置 true 时拒绝放宽为降级执行，init 与每次降级均显著告警并记审计；`sandbox.exempt_commands` 豁免命令不再与「能力不可用降级」混用（决策新增 `DecideSandbox` 五类判定 sandbox/exempt/degrade/refuse/disabled）

## [2.1.0] - 2026-12-08

tuxbuddy 衍生版首个发布（原 OpenCloudOS ocai-agent 2.0.1 移植 + 多发行版适配）。

### 改名
- 仓库/模块 `github.com/tuxbuddy/ai-agent`；二进制 `tuxai`→`ai-agent`（cmd/ai-agent）
- 配置目录 `~/.ai_agent/`；环境变量前缀 `OCAI_`→`AI_`；OSC 事件 `ocai-cmd`→`ai-cmd`；项目级目录 `.ocai`→`.ai`

### 多发行版
- platform 运行时按 /etc/os-release 识别发行族（apt/dnf/yum），系统提示与环境指引随发行族分支（Ubuntu/Debian 补齐）
- nfpm deb/rpm 打包 + scripts/install.sh + CI 矩阵（ubuntu 22.04/24.04 + debian 12/13 + rocky9 容器 + linux amd64/arm64 release 构建）
- sandbox 环境指引按发行族分支；api_key 支持 ${VAR} 环境变量插值

### 兼容性修复
- darwin 首次可构建/测试（bwrap 桩、termios ioctl、/var/folders 危险路径清单；PTY/UI 的 /proc 依赖测试 Linux-only）
- seccomp allowlist 按架构拆分 legacy 系统调用（arm64/riscv64/s390x 可交叉编译）

## [2.0.1] - 2026-06-14

首个公开开源版本。
