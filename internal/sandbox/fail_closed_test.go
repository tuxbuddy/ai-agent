package sandbox

// fail_closed_test.go — the test matrix demanded by issue #2:
//
//	无后端 / 后端运行中失效 / 显式豁免 / 高危命令 / 降级执行的审计记录
//
// These tests pin the fail-closed contract: 高危命令在沙箱不可用时 100% 不执行,
// and the rejection is distinguishable (errors.Is + [SANDBOX_UNAVAILABLE] marker)
// from ordinary command failures.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stubBackend lets the package-internal tests drive every availability state
// deterministically, independent of the host's real sandbox capabilities
// (darwin has none; Linux CI may have bwrap — both must pass).
type stubBackend struct {
	alive bool
}

func (b *stubBackend) Type() BackendType { return BackendBwrap }
func (b *stubBackend) Available() bool   { return b.alive }
func (b *stubBackend) Capabilities() BackendCapabilities {
	return BackendCapabilities{FSIsolation: true}
}

// stubManager builds a Manager around a stub backend. cfg may be nil
// (DefaultConfig); backend may be nil (no backend at all).
func stubManager(t *testing.T, cfg *Config, backend *stubBackend) *Manager {
	t.Helper()
	if cfg == nil {
		cfg = DefaultConfig()
	}
	mgr, err := NewManager(nil, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if backend != nil {
		mgr.backend = backend
	}
	t.Cleanup(func() { _ = mgr.Close() })
	return mgr
}

// unavailableManager returns a manager whose sandbox layer is definitively
// unavailable on every host: enabled mode, no backend, no seccomp. On Linux
// hosts where seccomp IS available the manager is rebuilt with seccomp-only
// preference so the tests still exercise the unavailable path.
func unavailableManager(t *testing.T) *Manager {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Mode = "enabled"
	cfg.PreferredBackend = "seccomp-only" // backend stays nil
	mgr := stubManager(t, cfg, nil)
	if mgr.SeccompAvailable() {
		// seccomp-only means seccomp isolation is still active; for the
		// gate that counts as "no real (filesystem-isolating) backend" —
		// IsSandboxAvailable is false, which is what these tests pin.
		t.Logf("host has seccomp; tests pin the no-FS-backend policy path")
	}
	return mgr
}

// ============================================================
// ShouldSandboxDecision.CapabilityUnavailable (issue #2 item 2)
// ============================================================

func TestShouldSandbox_CapabilityUnavailableFlag(t *testing.T) {
	// nil manager → capability unavailable
	if d := ShouldSandbox(nil, "ls"); !d.CapabilityUnavailable {
		t.Errorf("nil manager: CapabilityUnavailable = false, want true (%+v)", d)
	}

	// disabled manager → capability unavailable (a global opt-out, NOT an exemption)
	mgr := stubManager(t, &Config{Mode: "disabled"}, nil)
	if d := ShouldSandbox(mgr, "ls"); !d.CapabilityUnavailable {
		t.Errorf("disabled manager: CapabilityUnavailable = false, want true (%+v)", d)
	}

	// no backend → capability unavailable
	mgr = unavailableManager(t)
	if d := ShouldSandbox(mgr, "ls"); !d.CapabilityUnavailable || d.UseSandbox {
		t.Errorf("no backend: got %+v, want UseSandbox=false CapabilityUnavailable=true", d)
	}

	// explicit exemption → NOT capability unavailable (needs a live backend to reach the exempt branch)
	live := stubManager(t, DefaultConfig(), &stubBackend{alive: true})
	live.config.ExemptCommands = []string{"sudo journalctl"}
	d := ShouldSandbox(live, "sudo journalctl -f")
	if d.UseSandbox || d.CapabilityUnavailable {
		t.Errorf("exempt: got %+v, want UseSandbox=false CapabilityUnavailable=false", d)
	}
}

// ============================================================
// IsSandboxAvailable — including mid-session backend loss
// ============================================================

func TestIsSandboxAvailable_Matrix(t *testing.T) {
	if IsSandboxAvailable(nil) {
		t.Error("nil manager should be unavailable")
	}

	dead := stubManager(t, DefaultConfig(), &stubBackend{alive: false})
	if IsSandboxAvailable(dead) {
		t.Error("dead backend should be unavailable")
	}

	live := stubManager(t, DefaultConfig(), &stubBackend{alive: true})
	if !IsSandboxAvailable(live) {
		t.Error("live stub backend should be available")
	}

	disabled := stubManager(t, &Config{Mode: "disabled"}, &stubBackend{alive: true})
	if IsSandboxAvailable(disabled) {
		t.Error("disabled manager should be unavailable even with a backend")
	}

	noBackend := unavailableManager(t)
	if IsSandboxAvailable(noBackend) {
		t.Error("no-backend manager should be unavailable")
	}
}

// ============================================================
// GuardUnsandboxedExecution — the fail-closed decision matrix
// ============================================================

func TestGuardUnsandboxedExecution_Matrix(t *testing.T) {
	high := "sudo rm -rf /data/tmp-guard"
	low := "ls -la"

	t.Run("available sandbox allows everything", func(t *testing.T) {
		mgr := stubManager(t, DefaultConfig(), &stubBackend{alive: true})
		if err := GuardUnsandboxedExecution(mgr, high, RiskHigh, false); err != nil {
			t.Errorf("high-risk with live sandbox should pass the gate, got: %v", err)
		}
		if err := GuardUnsandboxedExecution(mgr, low, RiskLow, false); err != nil {
			t.Errorf("low-risk with live sandbox should pass the gate, got: %v", err)
		}
	})

	t.Run("unavailable sandbox rejects high-risk (fail closed)", func(t *testing.T) {
		mgr := unavailableManager(t)
		err := GuardUnsandboxedExecution(mgr, high, RiskHigh, false)
		if err == nil {
			t.Fatal("high-risk command must be REJECTED when sandbox unavailable")
		}
		if !errors.Is(err, ErrSandboxUnavailable) {
			t.Errorf("error must wrap ErrSandboxUnavailable, got: %v", err)
		}
		if !strings.Contains(err.Error(), SandboxUnavailableMarker) {
			t.Errorf("error must carry %s marker, got: %v", SandboxUnavailableMarker, err)
		}
		var sue *SandboxUnavailableError
		if !errors.As(err, &sue) || sue.Command != high {
			t.Errorf("error should be *SandboxUnavailableError carrying the command, got: %v", err)
		}
	})

	t.Run("unavailable sandbox degrades low-risk with audit record", func(t *testing.T) {
		logPath := filepath.Join(t.TempDir(), "audit.log")
		cfg := DefaultConfig()
		cfg.Mode = "enabled"
		cfg.PreferredBackend = "seccomp-only"
		cfg.AuditLogPath = logPath
		mgr := stubManager(t, cfg, nil)

		if err := GuardUnsandboxedExecution(mgr, low, RiskLow, false); err != nil {
			t.Fatalf("low-risk command should degrade, not reject: %v", err)
		}
		data, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("read audit log: %v", err)
		}
		if !strings.Contains(string(data), "degraded_unsandboxed") {
			t.Errorf("audit log must record degraded_unsandboxed execution, got:\n%s", data)
		}
		if !strings.Contains(string(data), low) {
			t.Errorf("audit log must name the degraded command, got:\n%s", data)
		}
	})

	t.Run("explicit exemption bypasses with audit record", func(t *testing.T) {
		logPath := filepath.Join(t.TempDir(), "audit.log")
		cfg := DefaultConfig()
		cfg.Mode = "enabled"
		cfg.PreferredBackend = "seccomp-only"
		cfg.AuditLogPath = logPath
		mgr := stubManager(t, cfg, nil)

		if err := GuardUnsandboxedExecution(mgr, high, RiskHigh, true); err != nil {
			t.Fatalf("explicitly exempt command should be allowed: %v", err)
		}
		data, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("read audit log: %v", err)
		}
		if !strings.Contains(string(data), "bypassed") {
			t.Errorf("audit log must record the bypass, got:\n%s", data)
		}
	})

	t.Run("mode=disabled is an explicit opt-out for high-risk", func(t *testing.T) {
		mgr := stubManager(t, &Config{Mode: "disabled"}, nil)
		if err := GuardUnsandboxedExecution(mgr, high, RiskHigh, false); err != nil {
			t.Errorf("mode=disabled should allow high-risk (explicit opt-out), got: %v", err)
		}
	})

	t.Run("allow_unsandboxed_exec=true is an explicit opt-out", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.Mode = "enabled"
		cfg.PreferredBackend = "seccomp-only"
		cfg.AllowUnsandboxedExec = true
		mgr := stubManager(t, cfg, nil)
		if err := GuardUnsandboxedExecution(mgr, high, RiskHigh, false); err != nil {
			t.Errorf("allow_unsandboxed_exec=true should allow high-risk, got: %v", err)
		}
	})

	t.Run("backend lost mid-session rejects high-risk", func(t *testing.T) {
		mgr := stubManager(t, DefaultConfig(), &stubBackend{alive: false})
		err := GuardUnsandboxedExecution(mgr, high, RiskHigh, false)
		if err == nil || !errors.Is(err, ErrSandboxUnavailable) {
			t.Fatalf("mid-session backend loss must fail closed, got: %v", err)
		}
		var sue *SandboxUnavailableError
		if !errors.As(err, &sue) || !strings.Contains(sue.Reason, "mid-session") {
			t.Errorf("reason should name mid-session loss, got: %v", err)
		}
	})

	t.Run("nil manager rejects high-risk and allows low-risk", func(t *testing.T) {
		if err := GuardUnsandboxedExecution(nil, high, RiskHigh, false); !errors.Is(err, ErrSandboxUnavailable) {
			t.Errorf("nil manager + high-risk must reject, got: %v", err)
		}
		if err := GuardUnsandboxedExecution(nil, low, RiskLow, false); err != nil {
			t.Errorf("nil manager + low-risk should degrade, got: %v", err)
		}
	})

	t.Run("rejection is audited", func(t *testing.T) {
		logPath := filepath.Join(t.TempDir(), "audit.log")
		cfg := DefaultConfig()
		cfg.Mode = "enabled"
		cfg.PreferredBackend = "seccomp-only"
		cfg.AuditLogPath = logPath
		mgr := stubManager(t, cfg, nil)

		_ = GuardUnsandboxedExecution(mgr, high, RiskHigh, false)
		data, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("read audit log: %v", err)
		}
		if !strings.Contains(string(data), "result=denied") || !strings.Contains(string(data), "fail_closed") {
			t.Errorf("audit log must record the fail-closed denial, got:\n%s", data)
		}
	})
}

// ============================================================
// Process.CombinedOutput fail-closed paths
// ============================================================

func TestProcess_CombinedOutput_FailClosed_NoBackend(t *testing.T) {
	mgr := unavailableManager(t)
	if mgr.SeccompAvailable() {
		t.Skip("host has seccomp: the fully-no-isolation branch is unreachable here")
	}

	// The command would create a file; the rejection must mean it never runs.
	marker := filepath.Join(t.TempDir(), "must_not_exist")
	proc := mgr.NewProcess(t.Context(), &SandboxPolicy{Name: "t"}, "touch", marker)
	_, err := proc.CombinedOutput()
	if err == nil || !errors.Is(err, ErrSandboxUnavailable) {
		t.Fatalf("no-backend enabled-mode execution must fail closed, got: %v", err)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatal("command must NOT have executed")
	}
}

func TestProcess_CombinedOutput_FailClosed_BackendLostMidSession(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Mode = "enabled"
	mgr := stubManager(t, cfg, &stubBackend{alive: false}) // backend died after startup

	proc := mgr.NewProcess(t.Context(), &SandboxPolicy{Name: "t"}, "echo", "should-not-run")
	_, err := proc.CombinedOutput()
	if err == nil || !errors.Is(err, ErrSandboxUnavailable) {
		t.Fatalf("mid-session backend loss must fail closed, got: %v", err)
	}
}

// ============================================================
// UserFriendlyStatus reflects the fail-closed semantics
// ============================================================

func TestUserFriendlyStatus_FailClosedWording(t *testing.T) {
	var mgr *Manager
	msg, warn := mgr.UserFriendlyStatus()
	if !warn || !strings.Contains(msg, "拒绝执行") {
		t.Errorf("nil manager status should warn about rejections, got %q", msg)
	}

	noBackend := unavailableManager(t)
	msg, warn = noBackend.UserFriendlyStatus()
	if !warn || !strings.Contains(msg, "拒绝执行") || !strings.Contains(msg, "降级") {
		t.Errorf("no-backend status should state fail-closed semantics, got %q", msg)
	}
}
