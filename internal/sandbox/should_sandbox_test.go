package sandbox

import (
	"strings"
	"testing"
)

// stubBackend lets in-package tests construct a Manager with a live (or
// mid-session-dead) backend without depending on the host actually having
// bwrap/Landlock. Used by the fail-closed matrix tests (issue #2).
type stubBackend struct {
	typ       BackendType
	available bool
}

func (b *stubBackend) Type() BackendType { return b.typ }
func (b *stubBackend) Available() bool   { return b.available }
func (b *stubBackend) Capabilities() BackendCapabilities {
	return BackendCapabilities{FSIsolation: true, PIDIsolation: true}
}

// newStubbedManager builds a manager from cfg and, when backend != nil,
// injects the stub as the active backend (simulating "bwrap installed and
// working").
func newStubbedManager(t *testing.T, cfg *Config, backend *stubBackend) *Manager {
	t.Helper()
	mgr, err := NewManager(nil, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if backend != nil {
		mgr.backend = backend
	}
	return mgr
}

func TestShouldSandbox_NilManager(t *testing.T) {
	d := ShouldSandbox(nil, "ls")
	if d.UseSandbox {
		t.Fatalf("expected UseSandbox=false for nil manager, got %+v", d)
	}
	if d.Kind != DecisionDegrade {
		t.Errorf("expected Kind=%s (low-risk degrade) for nil manager, got %s", DecisionDegrade, d.Kind)
	}
}

func TestShouldSandbox_DisabledManager(t *testing.T) {
	mgr, err := NewManager(nil, &Config{Mode: ModeDisabled})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	d := ShouldSandbox(mgr, "ls")
	if d.UseSandbox {
		t.Fatalf("expected UseSandbox=false when manager disabled, got %+v", d)
	}
	if d.Kind != DecisionDisabled {
		t.Errorf("expected Kind=%s for mode=disabled, got %s", DecisionDisabled, d.Kind)
	}
}

func TestShouldSandbox_ExemptCommand(t *testing.T) {
	// issue #2：显式豁免与「能力不可用」是两种不同的 false。豁免判断在
	// 可用性判断之前，因此即使宿主机没有任何后端（darwin 桩、Linux 无
	// bwrap），豁免命令也必须被表达为 exempt 而不是 unavailable。
	mgr, err := NewManager(nil, &Config{
		Mode:           ModeEnabled,
		ExemptCommands: []string{"systemctl status"},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	d := ShouldSandbox(mgr, "systemctl status nginx")
	if d.UseSandbox {
		t.Fatalf("expected UseSandbox=false for exempt command, got %+v", d)
	}
	if d.Kind != DecisionExempt {
		t.Errorf("expected Kind=%s for exempt command, got %s (%s)", DecisionExempt, d.Kind, d.Reason)
	}
}

func TestShouldSandbox_EmptyCommand(t *testing.T) {
	mgr, _ := NewManager(nil, &Config{Mode: ModeEnabled})
	d := ShouldSandbox(mgr, "   ")
	if d.UseSandbox {
		t.Fatalf("expected UseSandbox=false for empty command, got %+v", d)
	}
	if d.Kind != DecisionExempt {
		t.Errorf("expected Kind=%s for empty command, got %s", DecisionExempt, d.Kind)
	}
}

// TestDecideSandbox_FailClosedMatrix 是 issue #2 的核心决策矩阵：
// mode × 能力可用性 × 命令风险 × AllowUnsandboxed → 类别。
// 「能力缺失」用 PreferredBackend="seccomp-only"（确定性 backend==nil）
// 叠加 mgr.seccompOK=false 构造，与宿主是否安装 bwrap / 内核版本无关，
// 在 darwin/Linux/CI 容器上行为一致。
func TestDecideSandbox_FailClosedMatrix(t *testing.T) {
	noBackend := func(cfg *Config) *Manager {
		cfg.PreferredBackend = "seccomp-only" // deterministically: backend == nil
		mgr := newStubbedManager(t, cfg, nil)
		mgr.seccompOK = false // force "no isolation capability" on any host
		return mgr
	}
	withBackend := func(cfg *Config) *Manager {
		cfg.PreferredBackend = "seccomp-only" // overwritten by the stub below
		return newStubbedManager(t, cfg, &stubBackend{typ: BackendBwrap, available: true})
	}

	cases := []struct {
		name     string
		mgr      *Manager
		command  string
		highRisk bool
		wantKind DecisionKind
		wantUse  bool
		// wantReasonPart, when non-empty, must appear in the decision reason.
		wantReasonPart string
	}{
		// ---- mgr == nil：能力完全缺失，与「无后端」同一策略 ----
		{"nil-mgr high-risk refuses", nil, "curl http://x", true, DecisionRefuse, false, "no sandbox manager"},
		{"nil-mgr low-risk degrades", nil, "ls", false, DecisionDegrade, false, "no sandbox manager"},

		// ---- mode=auto（默认）：高危拒绝、低危降级 ----
		{"auto no-backend high-risk refuses", noBackend(&Config{Mode: ModeAuto}), "curl http://x", true, DecisionRefuse, false, "fail closed: high-risk"},
		{"auto no-backend low-risk degrades", noBackend(&Config{Mode: ModeAuto}), "ls -la", false, DecisionDegrade, false, "no sandbox backend available"},
		{"auto no-backend high-risk + allow_unsandboxed degrades",
			noBackend(&Config{Mode: ModeAuto, AllowUnsandboxed: true}), "curl http://x", true, DecisionDegrade, false, "allow_unsandboxed=true"},

		// ---- mode=enabled：无后端一律拒绝（fail closed），豁免除外 ----
		{"enabled no-backend high-risk refuses", noBackend(&Config{Mode: ModeEnabled}), "curl http://x", true, DecisionRefuse, false, "mode=enabled"},
		{"enabled no-backend low-risk refuses too", noBackend(&Config{Mode: ModeEnabled}), "ls -la", false, DecisionRefuse, false, "fail closed"},
		{"enabled no-backend + allow_unsandboxed degrades",
			noBackend(&Config{Mode: ModeEnabled, AllowUnsandboxed: true}), "ls -la", false, DecisionDegrade, false, "allow_unsandboxed=true"},

		// ---- 后端可用：照常进沙箱，风险分类不参与决策 ----
		{"auto backend low-risk sandboxed", withBackend(&Config{Mode: ModeAuto}), "ls -la", false, DecisionSandbox, true, ""},
		{"auto backend high-risk sandboxed", withBackend(&Config{Mode: ModeAuto}), "curl http://x", true, DecisionSandbox, true, ""},
		{"enabled backend high-risk sandboxed", withBackend(&Config{Mode: ModeEnabled}), "curl http://x", true, DecisionSandbox, true, ""},

		// ---- 显式豁免：优先于可用性判断，绝不因能力缺失被拒绝 ----
		{"exempt not refused when backend missing", noBackend(&Config{Mode: ModeEnabled, ExemptCommands: []string{"docker"}}), "docker ps", false, DecisionExempt, false, "explicitly exempt"},

		// ---- mode=disabled：显式关闭，维持旧行为 ----
		{"disabled never refuses", noBackend(&Config{Mode: ModeDisabled}), "curl http://x", true, DecisionDisabled, false, ""},

		// ---- 空命令 ----
		{"empty command exempt", noBackend(&Config{Mode: ModeEnabled}), "   ", false, DecisionExempt, false, "empty command"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DecideSandbox(tc.mgr, tc.command, tc.highRisk)
			if got.Kind != tc.wantKind {
				t.Fatalf("Kind = %s (%s), want %s", got.Kind, got.Reason, tc.wantKind)
			}
			if got.UseSandbox != tc.wantUse {
				t.Fatalf("UseSandbox = %t, want %t", got.UseSandbox, tc.wantUse)
			}
			if tc.wantReasonPart != "" && !strings.Contains(got.Reason, tc.wantReasonPart) {
				t.Fatalf("Reason = %q, want it to contain %q", got.Reason, tc.wantReasonPart)
			}
			if got.Refused() != (tc.wantKind == DecisionRefuse) {
				t.Fatalf("Refused() = %t for Kind=%s", got.Refused(), got.Kind)
			}
		})
	}
}

// TestDecideSandbox_MidSessionBackendLoss covers issue #2 item 3: the
// execution path must re-probe backend availability per execution
// (IsBackendAvailable), so a backend that dies mid-session flips the
// decision from "sandbox" to refuse/degrade under the same policy.
func TestDecideSandbox_MidSessionBackendLoss(t *testing.T) {
	backend := &stubBackend{typ: BackendBwrap, available: true}
	mgr := newStubbedManager(t, &Config{Mode: ModeEnabled}, backend)
	mgr.seccompOK = false // 无 seccomp 兜底的宿主：后端死亡 = 能力完全缺失

	if got := DecideSandbox(mgr, "ls -la", false); got.Kind != DecisionSandbox {
		t.Fatalf("backend alive: Kind = %s (%s), want sandbox", got.Kind, got.Reason)
	}

	// bwrap 被卸载 / 后端进程消失 —— Available() 翻转为 false。
	backend.available = false

	if got := DecideSandbox(mgr, "ls -la", false); got.Kind != DecisionRefuse {
		t.Fatalf("backend dead (enabled): Kind = %s (%s), want refuse", got.Kind, got.Reason)
	}

	// auto 模式同场景：低危降级、高危拒绝。
	auto := newStubbedManager(t, &Config{Mode: ModeAuto}, backend)
	auto.seccompOK = false
	if got := DecideSandbox(auto, "ls -la", false); got.Kind != DecisionDegrade {
		t.Fatalf("backend dead (auto, low-risk): Kind = %s (%s), want degrade", got.Kind, got.Reason)
	}
	if got := DecideSandbox(auto, "sudo ls", true); got.Kind != DecisionRefuse {
		t.Fatalf("backend dead (auto, high-risk): Kind = %s (%s), want refuse", got.Kind, got.Reason)
	}

	// 对照：有 seccomp 兜底时，后端死亡降级到 sandbox-apply 路径，
	// 决策仍是 sandbox（wrap），不进入 refuse/degrade。
	fallback := newStubbedManager(t, &Config{Mode: ModeEnabled}, backend)
	fallback.seccompOK = true
	if got := DecideSandbox(fallback, "ls -la", false); got.Kind != DecisionSandbox {
		t.Fatalf("backend dead but seccomp fallback alive: Kind = %s (%s), want sandbox", got.Kind, got.Reason)
	}
}

// TestShouldSandbox_LegacyContract locks in the binary contract kept for
// legacy callers (pty_shell display, chat UI): UseSandbox mirrors backend
// availability, and the Kind field is always populated.
func TestShouldSandbox_LegacyContract(t *testing.T) {
	noBackend := newStubbedManager(t, &Config{Mode: ModeAuto}, nil)
	noBackend.seccompOK = false // force "no isolation capability" on any host
	if d := ShouldSandbox(noBackend, "ls"); d.UseSandbox {
		t.Fatalf("no backend: UseSandbox = true, want false (%s)", d.Reason)
	}
	if d := ShouldSandbox(noBackend, "ls"); d.Kind == "" {
		t.Fatalf("Kind must always be set, got empty")
	}

	withBackend := newStubbedManager(t, &Config{Mode: ModeAuto},
		&stubBackend{typ: BackendBwrap, available: true})
	if d := ShouldSandbox(withBackend, "ls"); !d.UseSandbox || d.Kind != DecisionSandbox {
		t.Fatalf("backend alive: got (%t, %s, %s), want (true, sandbox)", d.UseSandbox, d.Kind, d.Reason)
	}
}
