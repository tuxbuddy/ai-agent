# Changelog

格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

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
