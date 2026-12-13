// ssh_diag.go —— 多主机终端诊断工具（issue #4）。
//
// 两个工具共用 internal/ssh 连接池与统一目标解析（ssh.ParseTarget 是
// 全仓库唯一解析路径）：
//
//	host_diag 只读诊断批：每条命令先过 internal/tools 既有只读验证器
//	          （IsReadOnlyCommand），任何非只读命令整批拒绝——因此
//	          分类为只读工具（neutral，不需要确认）。
//	host_exec 任意远程执行：默认变更类（remote exec 未经分类不得视为
//	          只读），由装配方将其加入 AlwaysConfirmTools——每次调用
//	          都走确认管线审批；未审批不执行（ConfirmableToolExecutor
//	          保证 handler 不会被调到）。
//
// 风险分级与确认管线三模式一致（issue #3 既有语义）：批准/拒绝/白名单
// 都由既有 AsyncConfirmationHandler 处理，本文件不引入第二条审批路径。
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/tuxbuddy/ai-agent/internal/ssh"
)

// SshDiagToolName / SshExecToolName 工具名集中定义（装配方把它加入
// AlwaysConfirmTools 时的口径单源）。
const (
	SshDiagToolName = "host_diag"
	SshExecToolName = "host_exec"
)

// RegisterSSHTools 注册多主机诊断工具。返回实际注册名（装配方日志与
// 测试断言用）。
func RegisterSSHTools(registry *Registry, pool *ssh.Pool) []string {
	if registry == nil || pool == nil {
		return nil
	}
	registry.Register(HostDiagTool(pool))
	registry.Register(HostExecTool(pool))
	return []string{SshDiagToolName, SshExecToolName}
}

// sshToolParams 解析两个工具共用的参数形态。
type sshToolParams struct {
	Targets  []string
	Commands []string
}

// parseSSHToolParams 提取并校验 targets/commands（targets 逐个经
// ssh.ParseTarget——统一解析路径，含跳板链形态）。
func parseSSHToolParams(params map[string]interface{}) (*sshToolParams, []ssh.SshTarget, error) {
	out := &sshToolParams{}
	rawTargets, ok := params["targets"].([]interface{})
	if !ok || len(rawTargets) == 0 {
		return nil, nil, fmt.Errorf("targets 必须为非空字符串数组（形态 user@host:port，跳板链逗号分隔 jump@jh:22,u@h:22）")
	}
	targets := make([]ssh.SshTarget, 0, len(rawTargets))
	for _, rt := range rawTargets {
		s, _ := rt.(string)
		t, err := ssh.ParseTarget(s)
		if err != nil {
			return nil, nil, fmt.Errorf("targets 解析失败: %w", err)
		}
		if err := t.Validate(); err != nil {
			return nil, nil, fmt.Errorf("targets 校验失败: %w", err)
		}
		targets = append(targets, t)
		out.Targets = append(out.Targets, t.String())
	}
	rawCmds, ok := params["commands"].([]interface{})
	if !ok || len(rawCmds) == 0 {
		return nil, nil, fmt.Errorf("commands 必须为非空字符串数组")
	}
	for _, rc := range rawCmds {
		s, _ := rc.(string)
		if s == "" {
			return nil, nil, fmt.Errorf("commands 含空命令")
		}
		out.Commands = append(out.Commands, s)
	}
	return out, targets, nil
}

// HostDiagTool 构造 host_diag（只读多主机诊断批）。
func HostDiagTool(pool *ssh.Pool) *Tool {
	return &Tool{
		Name: SshDiagToolName,
		Description: "在多台主机上并发执行只读诊断命令并汇总（如 uptime / df / free / systemctl status）。" +
			"每条命令必须通过只读命令校验：任何写操作、管道到 shell、重定向等都会被整批拒绝。" +
			"需要执行变更类远程命令时改用 host_exec（需用户审批）。" +
			"targets 形态 user@host:port；跳板机用逗号链 jump@jh:port,u@target:port（ProxyJump 语义）。",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"targets": map[string]interface{}{
					"type":        "array",
					"items":       map[string]interface{}{"type": "string"},
					"description": "目标主机列表（user@host:port）；跳板链用逗号分隔：jump@jh:port,u@target:port。",
				},
				"commands": map[string]interface{}{
					"type":        "array",
					"items":       map[string]interface{}{"type": "string"},
					"description": "只读诊断命令列表，按顺序逐台执行（如 [\"uptime\",\"df -h /\",\"free -m\"]）。",
				},
				"timeout_sec": map[string]interface{}{
					"type":        "integer",
					"description": "可选：整批超时秒数，默认 60。",
				},
			},
			"required": []string{"targets", "commands"},
		},
		Handler: func(ctx context.Context, params map[string]interface{}) (string, error) {
			parsed, targets, err := parseSSHToolParams(params)
			if err != nil {
				return "", err
			}
			commands := parsed.Commands

			// 只读分类：复用既有只读验证器（issue #4 的「除非命令被
			// 既有只读验证器分类为只读」口径）。任何一条不满足 → 整批
			// 拒绝并给出可执行改径（host_exec + 审批）。
			var offenders []string
			for _, cmd := range commands {
				if res := IsReadOnlyCommand(cmd); !res.IsReadOnly {
					offenders = append(offenders, fmt.Sprintf("%q（原因: %s）", cmd, res.Reason))
				}
			}
			if len(offenders) > 0 {
				return "", fmt.Errorf("host_diag 只接受只读命令，以下命令未通过只读校验: %v。"+
					"如确需执行变更类远程命令，请改用 host_exec（将请求用户审批）", offenders)
			}

			if d, ok := params["timeout_sec"].(float64); ok && d > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, time.Duration(d*float64(time.Second)))
				defer cancel()
			}

			summary, err := pool.RunDiagnosticBatch(ctx, targets, commands, 0)
			if err != nil {
				return "", err
			}
			out, merr := json.MarshalIndent(summary, "", "  ")
			if merr != nil {
				return "", merr
			}
			return string(out), nil
		},
	}
}

// HostExecTool 构造 host_exec（任意远程执行；默认变更类，需审批）。
func HostExecTool(pool *ssh.Pool) *Tool {
	return &Tool{
		Name: SshExecToolName,
		Description: "在多台主机上执行任意远程命令（变更类操作：重启服务、部署配置等）。" +
			"每次调用都需要用户审批后才会执行（未审批不执行）。" +
			"只读诊断请改用 host_diag（无需审批）。" +
			"targets 形态同 host_diag（user@host:port，跳板链逗号分隔）。",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"targets": map[string]interface{}{
					"type":        "array",
					"items":       map[string]interface{}{"type": "string"},
					"description": "目标主机列表（user@host:port）；跳板链用逗号分隔：jump@jh:port,u@target:port。",
				},
				"commands": map[string]interface{}{
					"type":        "array",
					"items":       map[string]interface{}{"type": "string"},
					"description": "远程命令列表，按顺序逐台执行。",
				},
				"timeout_sec": map[string]interface{}{
					"type":        "integer",
					"description": "可选：整批超时秒数，默认 60。",
				},
			},
			"required": []string{"targets", "commands"},
		},
		Handler: func(ctx context.Context, params map[string]interface{}) (string, error) {
			parsed, targets, err := parseSSHToolParams(params)
			if err != nil {
				return "", err
			}
			commands := parsed.Commands

			// 审批已由确认管线完成（AlwaysConfirmTools 强制 Ask；
			// ConfirmableToolExecutor 只有在 Approved 后才会调到这里）。
			if d, ok := params["timeout_sec"].(float64); ok && d > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, time.Duration(d*float64(time.Second)))
				defer cancel()
			}

			summary, err := pool.RunDiagnosticBatch(ctx, targets, commands, 0)
			if err != nil {
				return "", err
			}
			out, merr := json.MarshalIndent(summary, "", "  ")
			if merr != nil {
				return "", merr
			}
			return string(out), nil
		},
	}
}
