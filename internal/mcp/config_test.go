package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/tuxbuddy/ai-agent/internal/platform"
)

func TestMCPConfigYAMLRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.yaml")
	want := &MCPConfig{Servers: []ServerConfig{
		{Name: "local", Type: TransportStdio, Command: "npx", Args: []string{"-y", "demo"}, Env: map[string]string{"A": "b"}},
		{Name: "remote", Type: TransportHTTP, URL: "https://example.org/mcp", Headers: map[string]string{"Authorization": "Bearer x"}, Disabled: true},
	}}
	if err := want.SaveConfig(path); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	got, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip mismatch:\n got=%+v\nwant=%+v", got, want)
	}
}

func TestMCPConfigLoadsLegacyJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	data := `{"servers":[{"name":"legacy","type":"stdio","command":"echo","args":["hi"]}]}`
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if len(got.Servers) != 1 || got.Servers[0].Name != "legacy" || got.Servers[0].Type != TransportStdio {
		t.Fatalf("legacy JSON not decoded: %+v", got)
	}
}

func TestMCPConfigMissingFileReturnsEmpty(t *testing.T) {
	got, err := LoadConfig(filepath.Join(t.TempDir(), "missing.yaml"))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got == nil || len(got.Servers) != 0 {
		t.Fatalf("want empty config, got %+v", got)
	}
}

func TestMCPDefaultConfigPathPrefersYAMLThenLegacyJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, "."+platform.ConfigDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := DefaultConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(p) != "mcp.yaml" {
		t.Fatalf("default path = %s, want mcp.yaml", p)
	}
	jsonPath := filepath.Join(dir, "mcp.json")
	if err := os.WriteFile(jsonPath, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if p, err = DefaultConfigPath(); err != nil || p != jsonPath {
		t.Fatalf("legacy fallback = %q (%v), want %s", p, err, jsonPath)
	}
	yamlPath := filepath.Join(dir, "mcp.yaml")
	if err := os.WriteFile(yamlPath, []byte("servers: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if p, err = DefaultConfigPath(); err != nil || p != yamlPath {
		t.Fatalf("yaml preferred = %q (%v), want %s", p, err, yamlPath)
	}
}

// TestMCPConfig_SaveConfigJSONExtensionWritesJSON 覆盖 issue #16：
// MCPConfig.SaveConfig 对 .json 路径必须写 JSON 内容（legacy mcp.json
// 用户重新保存后仍是合法 JSON），.yaml/.yml 仍写 YAML。
func TestMCPConfig_SaveConfigJSONExtensionWritesJSON(t *testing.T) {
	want := &MCPConfig{Servers: []ServerConfig{
		{Name: "local", Type: TransportStdio, Command: "npx", Args: []string{"-y", "demo"}, Env: map[string]string{"A": "b"}},
	}}

	jsonPath := filepath.Join(t.TempDir(), "mcp.json")
	if err := want.SaveConfig(jsonPath); err != nil {
		t.Fatalf("SaveConfig(.json): %v", err)
	}
	data, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	var probe struct {
		Servers []ServerConfig `json:"servers"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		t.Fatalf(".json 路径写出的内容不是合法 JSON: %v\n%s", err, data)
	}
	if len(probe.Servers) != 1 || probe.Servers[0].Name != "local" || probe.Servers[0].Command != "npx" {
		t.Errorf("JSON 内容不对: %s", data)
	}
	if strings.HasPrefix(strings.TrimSpace(string(data)), "servers:") {
		t.Fatalf(".json 路径写出了 YAML 内容:\n%s", data)
	}

	// 回读等价。
	got, err := LoadConfig(jsonPath)
	if err != nil {
		t.Fatalf("LoadConfig(mcp.json): %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip mismatch:\n got=%+v\nwant=%+v", got, want)
	}

	// .yml 扩展名走 YAML 分支。
	ymlPath := filepath.Join(t.TempDir(), "mcp.yml")
	if err := want.SaveConfig(ymlPath); err != nil {
		t.Fatalf("SaveConfig(.yml): %v", err)
	}
	ymlData, err := os.ReadFile(ymlPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(strings.TrimSpace(string(ymlData)), "{") {
		t.Fatalf(".yml 路径写出了 JSON 内容:\n%s", ymlData)
	}
}
