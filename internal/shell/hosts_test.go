package shell

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tuxbuddy/ai-agent/internal/config"
	"github.com/tuxbuddy/ai-agent/internal/mode"
)

func TestHostParams(t *testing.T) {
	for _, tc := range []struct {
		raw              string
		project, cluster uint64
		page             int
	}{
		{"", 0, 0, 1}, {"1", 1, 0, 1}, {"7 8", 7, 8, 1}, {"7 8 3", 7, 8, 3}, {"- - 2", 0, 0, 2}, {"- 8", 0, 8, 1},
	} {
		p, ok := hostParams(tc.raw)
		if !ok || p.ProjectID != tc.project || p.ClusterID != tc.cluster || p.Page != tc.page || p.PageSize != 50 {
			t.Fatalf("bad params for %q: %+v", tc.raw, p)
		}
	}
	for _, raw := range []string{"7 1 0", "0", "01", "-2", "1 x", "1 2 -", "1 2 3 4", "18446744073709551616", "1 2 9999999999"} {
		if _, ok := hostParams(raw); ok {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestHostRowsEscapesUntrustedLabels(t *testing.T) {
	x := hostRows(&mode.NodeListPage{Total: 1, Page: 1, Nodes: []mode.Node{{ID: 5, ProjectID: 9, ClusterID: 8, Hostname: "node\x1b[2J\nbad\r", Arch: "aarch64", Online: "online\tfake"}}})
	if !strings.Contains(x, "5\t9\t8\t") || strings.ContainsAny(strings.ReplaceAll(x, "\r\n", ""), "\x1b\n\r") || strings.Contains(x, "online\tfake") {
		t.Fatalf("unsafe rows %q", x)
	}
}

func TestModelFreeTerminalUsesPersonalClient(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AI_AGENT_MODE", "hybrid")
	t.Setenv("MANAGE_SERVICE_BASE_URL", "https://manage.example")
	t.Setenv("MANAGE_SERVICE_TOKEN", "")
	path := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(path, []byte("mode:\n  name: hybrid\n  manage:\n    base_url: https://manage.example\n"), 0600); err != nil {
		t.Fatal(err)
	}
	client, err := mode.NewManageClient(mode.ManageConfig{BaseURL: "https://manage.example", Token: "test-personal"}, config.BuildSSRFGuardConfig(nil))
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewPTYShellWithManage(path, "/bin/sh", client)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.agent != nil || s.inventory != client {
		t.Fatal("expected independent Manage client without a local model")
	}
}
