package agent

// ssh_test.go —— SSH 池装配与变更类标记（issue #4）。

import (
	"testing"

	"github.com/tuxbuddy/ai-agent/internal/config"
	"github.com/tuxbuddy/ai-agent/internal/ssh"
	"github.com/tuxbuddy/ai-agent/internal/tools"
)

func TestInitSSHPoolDisabledByDefault(t *testing.T) {
	// 未配置 / enabled=false：不建池、不注册工具（与既有行为一致）。
	registry := tools.NewRegistry()
	ic := &initContext{}
	cfg := config.DefaultConfig()
	if pool, _ := initSSHPool(ic, cfg, registry); pool != nil {
		t.Error("未配置 ssh 时不应建池")
	}
	cfg.Ssh = &ssh.Config{}
	if pool, _ := initSSHPool(ic, cfg, registry); pool != nil {
		t.Error("enabled=false 不应建池")
	}
	for _, name := range []string{"host_diag", "host_exec"} {
		if _, ok := registry.Get(name); ok {
			t.Errorf("未启用时工具 %s 不应注册", name)
		}
	}
}

func TestInitSSHPoolMissingAuthWarns(t *testing.T) {
	// enabled 但没有任何认证材料：装配失败 → 显式告警 + nil（不阻断启动）。
	registry := tools.NewRegistry()
	ic := &initContext{}
	cfg := config.DefaultConfig()
	cfg.Ssh = &ssh.Config{Enabled: true}
	if pool, _ := initSSHPool(ic, cfg, registry); pool != nil {
		t.Error("缺认证材料不应建池成功")
	}
	found := false
	for _, w := range ic.warnings {
		if w.IsError && w.Component == "SSH" {
			found = true
		}
	}
	if !found {
		t.Errorf("应有装配告警: %+v", ic.warnings)
	}
}

func TestInitSSHPoolRegistersTools(t *testing.T) {
	// 配置齐全（认证材料 + 指纹钉扎）：建池 + 注册两个工具。
	// NewPool 只做配置校验不拨号，因此进程内可安全构建。
	registry := tools.NewRegistry()
	ic := &initContext{}
	cfg := config.DefaultConfig()
	cfg.Ssh = &ssh.Config{Enabled: true, Password: "unused"}
	cfg.Ssh.HostKey.PinnedFingerprints = []string{"SHA256:unused"}
	pool, _ := initSSHPool(ic, cfg, registry)
	if pool == nil {
		t.Fatal("配置齐全应建池成功")
	}
	defer pool.Close()
	for _, name := range []string{"host_diag", "host_exec"} {
		if _, ok := registry.Get(name); !ok {
			t.Errorf("工具 %s 未注册", name)
		}
	}
	if len(ic.warnings) != 0 {
		t.Errorf("正常装配不应有告警: %+v", ic.warnings)
	}
}

func TestAttachSSHPolicyMarksExecAsChangeClass(t *testing.T) {
	// host_exec 装配后必须被标记为变更类（每次调用必审批）；
	// 未装配 SSH 池时不得标记。
	handler := NewAsyncConfirmationHandler(func(req ConfirmationRequest) ConfirmationResponse {
		return ConfirmationResponse{RequestID: req.ID}
	})
	attachSSHPolicy(handler, nil) // nil 池 → 不标记
	if handler.GetPolicy().AlwaysConfirmTools[tools.SshExecToolName] {
		t.Error("nil 池不应标记 host_exec")
	}
	// 用一个真实（未连接任何服务器的）池对象验证标记路径。
	pool, err := ssh.NewPool(&ssh.Config{Enabled: true, Password: "unused"})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	attachSSHPolicy(handler, pool)
	if !handler.GetPolicy().AlwaysConfirmTools[tools.SshExecToolName] {
		t.Error("SSH 池在线时 host_exec 必须标记为变更类")
	}
}
