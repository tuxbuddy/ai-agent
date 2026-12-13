package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/tuxbuddy/ai-agent/internal/ssh"
	"github.com/tuxbuddy/ai-agent/internal/sshtest"
)

// newSSHTestPool 构造挂测试服务器的池（tools 层测试用）。
func newSSHTestPool(t *testing.T, srv *sshtest.Server) *ssh.Pool {
	t.Helper()
	cfg := &ssh.Config{
		Enabled:           true,
		User:              "root",
		Password:          srv.Password,
		CommandTimeoutSec: 5,
		ConnectTimeoutSec: 5,
	}
	cfg.HostKey.PinnedFingerprints = []string{srv.Fingerprint}
	pool, err := ssh.NewPool(cfg)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestRegisterSSHTools(t *testing.T) {
	srv := sshtest.NewServer(t)
	pool := newSSHTestPool(t, srv)
	registry := NewRegistry()
	names := RegisterSSHTools(registry, pool)
	if len(names) != 2 || names[0] != "host_diag" || names[1] != "host_exec" {
		t.Errorf("注册名 = %v", names)
	}
	if got := RegisterSSHTools(NewRegistry(), nil); got != nil {
		t.Errorf("nil 池应返回 nil，得到 %v", got)
	}
}

func TestHostDiagToolReadOnlyBatch(t *testing.T) {
	// 核心验收：一次会话内对多个节点发起诊断并汇总。
	srv := sshtest.NewServer(t)
	pool := newSSHTestPool(t, srv)
	tool := HostDiagTool(pool)

	out, err := tool.Handler(context.Background(), map[string]interface{}{
		"targets":  []interface{}{fmt.Sprintf("root@%s", srv.Addr)},
		"commands": []interface{}{"uptime", "df -h /"},
	})
	if err != nil {
		t.Fatalf("host_diag: %v", err)
	}
	var summary struct {
		TotalTargets int `json:"total_targets"`
		Succeeded    int `json:"succeeded"`
		Results      []struct {
			Output string `json:"output"`
			Reused bool   `json:"reused"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &summary); err != nil {
		t.Fatalf("汇总非法 JSON: %v", err)
	}
	if summary.TotalTargets != 1 || summary.Succeeded != 1 {
		t.Errorf("汇总 = %s", out)
	}
	if !strings.Contains(summary.Results[0].Output, "$ uptime") {
		t.Errorf("输出缺分段: %q", summary.Results[0].Output)
	}
	if len(srv.Execs()) != 2 {
		t.Errorf("exec 次数 = %d，期望 2", len(srv.Execs()))
	}

	// 第二轮 → 复用标记（诊断报告可见复用收益）。
	out2, err := tool.Handler(context.Background(), map[string]interface{}{
		"targets":  []interface{}{fmt.Sprintf("root@%s", srv.Addr)},
		"commands": []interface{}{"uptime"},
	})
	if err != nil {
		t.Fatalf("host_diag 第二轮: %v", err)
	}
	if !strings.Contains(out2, `"reused": true`) {
		t.Errorf("第二轮应标记复用: %s", out2)
	}
}

func TestHostDiagToolRefusesChangeClass(t *testing.T) {
	// 只读分类由既有只读验证器把关：非只读命令整批拒绝，且绝不执行。
	srv := sshtest.NewServer(t)
	pool := newSSHTestPool(t, srv)
	tool := HostDiagTool(pool)

	_, err := tool.Handler(context.Background(), map[string]interface{}{
		"targets":  []interface{}{fmt.Sprintf("root@%s", srv.Addr)},
		"commands": []interface{}{"uptime", "rm -rf /var/log/app"},
	})
	if err == nil {
		t.Fatal("变更类命令应被 host_diag 拒绝")
	}
	if !strings.Contains(err.Error(), "rm -rf") || !strings.Contains(err.Error(), "host_exec") {
		t.Errorf("拒绝信息应点名命令并给出改径: %v", err)
	}
	// 关键断言：拒绝发生在执行前——服务器上一条 exec 都没收到。
	if got := len(srv.Execs()); got != 0 {
		t.Errorf("拒绝路径不得执行任何命令，exec = %d", got)
	}
}

func TestHostExecToolExecutesArbitraryCommands(t *testing.T) {
	// host_exec 不做只读限制（变更类；执行前的审批由确认管线强制）。
	srv := sshtest.NewServer(t)
	pool := newSSHTestPool(t, srv)
	tool := HostExecTool(pool)

	out, err := tool.Handler(context.Background(), map[string]interface{}{
		"targets":  []interface{}{fmt.Sprintf("root@%s", srv.Addr)},
		"commands": []interface{}{"systemctl restart app"},
	})
	if err != nil {
		t.Fatalf("host_exec: %v", err)
	}
	if !strings.Contains(out, "systemctl restart app") {
		t.Errorf("输出应含命令: %s", out)
	}
	if got := len(srv.Execs()); got != 1 {
		t.Errorf("exec 次数 = %d，期望 1", got)
	}
}

func TestHostDiagTargetValidation(t *testing.T) {
	// 统一解析路径：targets 必须能过 ssh.ParseTarget + Validate。
	srv := sshtest.NewServer(t)
	pool := newSSHTestPool(t, srv)
	tool := HostDiagTool(pool)

	// 非法目标（空 host）。
	if _, err := tool.Handler(context.Background(), map[string]interface{}{
		"targets":  []interface{}{"root@:22"},
		"commands": []interface{}{"uptime"},
	}); err == nil {
		t.Error("非法目标应报错")
	}
	// 跳板链形态可解析（真实转发由 ssh 包链路测试覆盖）。
	jump := sshtest.NewServer(t)
	targetSpec := fmt.Sprintf("root@%s,root@%s", jump.Addr, srv.Addr)
	out, err := tool.Handler(context.Background(), map[string]interface{}{
		"targets":  []interface{}{targetSpec},
		"commands": []interface{}{"uptime"},
	})
	if err != nil {
		t.Fatalf("链路失败应体现在汇总而非工具错误: %v", err)
	}
	// 该池只钉扎了 srv 指纹，首跳校验应拒绝——这正是「跳板链路经目标校验」
	// 在工具输出处的体现：诊断汇总中目标失败且原因指向 host key 校验。
	var summary struct {
		Failed  int `json:"failed"`
		Results []struct {
			Err string `json:"err"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &summary); err != nil {
		t.Fatalf("汇总非法 JSON: %v", err)
	}
	if summary.Failed != 1 {
		t.Fatalf("链路应被 host key 校验拒绝: %s", out)
	}
	if !strings.Contains(summary.Results[0].Err, "host key") && !strings.Contains(summary.Results[0].Err, "握手失败") {
		t.Errorf("失败原因应指向 host key 校验: %s", summary.Results[0].Err)
	}
}

func TestSSHExecToolIsChangeClassByDefault(t *testing.T) {
	// 风险分级：host_exec 默认变更类——装配方把它加入 AlwaysConfirmTools
	// 后每次调用必审批（未审批不执行由 ConfirmableToolExecutor 保证，
	// 完整闭环见 internal/agent 的 managed 测试）。这里断言工具级事实：
	// 1) 注册名稳定（口径单源）；
	// 2) 默认确认策略不含它（由装配方显式加入——防止隐式放行）；
	// 3) 装配标记后必审批。
	policy := DefaultConfirmationPolicy()
	if policy.AlwaysConfirmTools[SshExecToolName] {
		t.Error("默认策略不应隐式包含 host_exec（应由装配方显式标记）")
	}
	policy.AlwaysConfirmTools[SshExecToolName] = true // 装配动作（agent.attachSSHPolicy 等价）
	if !policy.NeedsConfirmationForNonBash(SshExecToolName, "") {
		t.Error("标记后 host_exec 必须要求审批")
	}
	// 只读对照：host_diag 不需要审批。
	if policy.NeedsConfirmationForNonBash(SshDiagToolName, "") {
		t.Error("host_diag（只读）不应要求审批")
	}
}
