// ssh.go —— SSH 多主机诊断池的装配（issue #4）。
//
// 配置 `ssh.enabled=true` 时：建池（fail fast：认证缺失/known_hosts
// 不可读在装配期报错告警）→ 启动空闲回收与周期指标日志 → 注册
// host_diag / host_exec 工具。host_exec 默认变更类：在确认管线
// attached 时显式加入 AlwaysConfirmTools（未审批不执行由
// ConfirmableToolExecutor 保证——handler 在批准前不会被调到）。
package agent

import (
	"time"

	"github.com/tuxbuddy/ai-agent/internal/config"
	"github.com/tuxbuddy/ai-agent/internal/ssh"
	"github.com/tuxbuddy/ai-agent/internal/tools"
)

// initSSHPool 按配置装配 SSH 池并注册诊断工具。
// 未启用（nil / enabled=false）返回 nil——不注册工具、不建池，
// 行为与未引入该能力前一致。装配失败不致命：initWarning + 返回 nil。
func initSSHPool(ic *initContext, cfg *config.AgentConfig, toolRegistry *tools.Registry) (*ssh.Pool, func()) {
	if cfg.Ssh == nil || !cfg.Ssh.Enabled {
		return nil, nil
	}
	pool, err := ssh.NewPool(cfg.Ssh)
	if err != nil {
		ic.addWarning("SSH", "pool", err.Error(), true)
		return nil, nil
	}
	_ = pool.StartReaper()
	// 周期指标日志（issue #4：复用可观测）。30s 一行；停止函数交由
	// agent.Close 一并回收。
	stopMetrics := pool.StartMetricsLogger(30 * time.Second)

	registered := tools.RegisterSSHTools(toolRegistry, pool)
	if len(registered) == 0 {
		stopMetrics()
		ic.addWarning("SSH", "register", "SSH 工具注册失败（注册表为空）", true)
		return nil, nil
	}
	log.Info("[ssh] 多主机诊断工具已注册: %v（host_exec 为变更类，需审批）", registered)
	return pool, stopMetrics
}

// attachSSHPolicy 把 host_exec 标记为变更类（每次调用必审批）。
// 在 SetConfirmationHandler（确认管线 attached）时调用。
func attachSSHPolicy(handler *AsyncConfirmationHandler, pool *ssh.Pool) {
	if handler == nil || pool == nil {
		return
	}
	if policy := handler.GetPolicy(); policy != nil {
		policy.AlwaysConfirmTools[tools.SshExecToolName] = true
	}
}
