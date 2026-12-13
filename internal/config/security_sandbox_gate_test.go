package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// security_sandbox_gate_test.go — issue #2 fail-closed 沙箱闸门的配置面：
//
//   - sandbox.allow_unsandboxed 必须从配置文件一路透传到 sandbox.Config
//     （agent.initSandboxManager 的接线契约）；
//   - 缺省时必须为 false（fail closed 是默认策略，绕过开关默认关闭是
//     验收硬性要求）。
func TestSandboxConfig_AllowUnsandboxedDefault(t *testing.T) {
	cfg := &AgentConfig{}
	if err := json.Unmarshal([]byte(`{"active_provider":"deepseek"}`), cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if cfg.Sandbox != nil && cfg.Sandbox.AllowUnsandboxed {
		t.Fatal("missing sandbox section must not enable allow_unsandboxed")
	}
	if (&SandboxConfig{}).AllowUnsandboxed {
		t.Fatal("zero value AllowUnsandboxed must be false (fail closed)")
	}
}

func TestSandboxConfig_AllowUnsandboxedFromConfigFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	content := `{
		"active_provider": "deepseek",
		"sandbox": {
			"mode": "enabled",
			"allow_unsandboxed": false,
			"exempt_commands": ["sudo journalctl"]
		}
	}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Sandbox == nil {
		t.Fatal("sandbox section lost")
	}
	if cfg.Sandbox.Mode != "enabled" {
		t.Errorf("mode = %q, want enabled", cfg.Sandbox.Mode)
	}
	if cfg.Sandbox.AllowUnsandboxed {
		t.Error("allow_unsandboxed=false was flipped to true")
	}

	// 开启绕过开关也能被正确解析（fail-open 是显式行为）。
	content = `{
		"active_provider": "deepseek",
		"sandbox": {"mode": "auto", "allow_unsandboxed": true}
	}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err = LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !cfg.Sandbox.AllowUnsandboxed {
		t.Error("allow_unsandboxed=true was not parsed")
	}
}
