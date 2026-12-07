package sandbox

import "testing"

func TestShouldSandbox_NilManager(t *testing.T) {
	d := ShouldSandbox(nil, "ls")
	if d.UseSandbox {
		t.Fatalf("expected UseSandbox=false for nil manager, got %+v", d)
	}
}

func TestShouldSandbox_DisabledManager(t *testing.T) {
	mgr, err := NewManager(nil, &Config{Mode: "disabled"})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	d := ShouldSandbox(mgr, "ls")
	if d.UseSandbox {
		t.Fatalf("expected UseSandbox=false when manager disabled, got %+v", d)
	}
}

func TestShouldSandbox_ExemptCommand(t *testing.T) {
	mgr, err := NewManager(nil, &Config{
		Mode:           "enabled",
		ExemptCommands: []string{"systemctl status"},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	// If the test host has no backend, the first branch will short-circuit
	// before we ever test the exempt list — that's fine, the function is
	// still correct. Only assert the exempt path when a backend IS active.
	if mgr.ActiveBackend() == BackendNone {
		t.Skip("no sandbox backend on this host; exempt branch not reachable")
	}
	d := ShouldSandbox(mgr, "systemctl status nginx")
	if d.UseSandbox {
		t.Fatalf("expected UseSandbox=false for exempt command, got %+v", d)
	}
}

func TestShouldSandbox_EmptyCommand(t *testing.T) {
	mgr, _ := NewManager(nil, &Config{Mode: "enabled"})
	d := ShouldSandbox(mgr, "   ")
	if d.UseSandbox {
		t.Fatalf("expected UseSandbox=false for empty command, got %+v", d)
	}
}
