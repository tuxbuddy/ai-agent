# 多主机终端与故障诊断（issue #4）

`config.json` 的 `ssh` 段启用多主机诊断能力（缺省关闭，行为与未引入该
能力前完全一致）：

```json
{
  "ssh": {
    "enabled": true,
    "user": "root",
    "private_key_path": "~/.ssh/id_ed25519",
    "host_key": {
      "known_hosts_files": ["~/.ssh/known_hosts"],
      "pinned_fingerprints": ["SHA256:AAAA..."],
      "accept_new_host_keys": false
    },
    "idle_ttl_sec": 120,
    "connect_timeout_sec": 10,
    "command_timeout_sec": 30,
    "concurrency": 4
  }
}
```

## 启用后注册的工具

| 工具 | 风险分级 | 说明 |
| --- | --- | --- |
| `host_diag` | 只读 | 多主机并发执行**只读**命令批并汇总。每条命令先过既有只读验证器（`IsReadOnlyCommand`），任何非只读命令整批拒绝（不执行任何一条），并提示改用 `host_exec`。 |
| `host_exec` | 变更类（默认） | 多主机任意远程命令。装配时显式加入 `AlwaysConfirmTools`——**每次调用必须用户审批，未审批不执行**（由既有 `ConfirmableToolExecutor` → 确认管线保证，与三运行模式共用同一条管线）。 |

两个工具共用同一连接池与统一目标解析。

## 统一目标语义（`SshTarget` / `ParseTarget`）

`internal/ssh.ParseTarget` 是全仓库**唯一**的 SSH 目标解析入口（工具参数、
连接池、跳板校验一律先经它，无第二条解析路径）：

- `user@host:port`（port 缺省 22；host 支持 `[IPv6]`）
- 跳板链（ProxyJump 语义）：`jump@jh:port[,jump2@jh2:port],user@target:port`
  ——逗号分隔，最后一段是真实目标

目标校验（`Validate`）覆盖整条链：host 非空、端口 1-65535、链上无自环。

## 连接池与复用指标

- 池键 = 目标 + 完整跳板链（链不同不复用）。
- 复用语义：认证连接整链缓存（跳板隧道一并持有），引用计数 +1/-1，
  空闲超过 `idle_ttl_sec` 由后台回收器整链关闭。
- 指标（`internal/ssh.Pool.Snapshot()`）：
  - `dial_count` 建立次数 / `dial_failures` 失败次数
  - `reuse_count` 复用次数
  - `active` 活跃 / `idle` 空闲 / `closed_count` 已回收
  - 分目标明细（含每目标 dial/reuse）
- 每 30 秒一行池指标日志（`ssh 池指标: dial=... reuse=... ...`）。
- `host_diag` / `host_exec` 的诊断汇总里每个目标带 `reused` 标记，
  一次诊断即可看出复用收益。

## 跳板机（ProxyJump）

- 链路拨号：首跳直连 → 中间跳逐层经 `direct-tcpip` 通道转发 → 末端。
- **每一跳都过 host key 校验**（跳板与末端同策略）：指纹钉扎优先 →
  known_hosts → 首见钥匙默认拒绝（`accept_new_host_keys: true` 显式放宽，
  且**钥匙变更永远拒绝**）。
- 因此「跳板场景下的目标校验」与直连目标走同一套校验与同一套解析，
  测试覆盖 accept/deny/两跳链（见 `internal/ssh` 测试）。

## 安全基线

- 认证：私钥（PEM）优先，密码兜底；本包不做 agent 侧 known_hosts 自动
  写回（首见放行仅当显式 `accept_new_host_keys`）。
- 远端命令的只读性判定复用 `internal/tools` 既有只读验证器；`host_diag`
  在执行前整批校验，任何一条不满足即拒绝。
- 命令超时通过关闭会话实现；批诊断 bounded 并发（`concurrency`，默认 4）。

## 已知边界（诚实清单）

- 不支持交互式命令（无 TTY 分配 / stdin 注入）；需要交互的运维动作请
  走登录终端。
- 未与 manage-service 主机资产打通自动目标解析（节点 → SshTarget 需要
  凭据映射策略，待后续 issue；当前 targets 为显式 `user@host:port`）。
- 不支持 agent 转发 / X11 / 端口反代。
