package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/tuxbuddy/ai-agent/internal/mode"
	"github.com/tuxbuddy/ai-agent/internal/platform"
	"github.com/tuxbuddy/ai-agent/internal/ssh"
)

func boolPtr(v bool) *bool { return &v }

func TestLoadConfig_TemplateYAML(t *testing.T) {
	t.Setenv("DEEPSEEK_API_KEY", "sk-template-env")

	path := filepath.Join("..", "..", "etc", "ai_agent", "config.yaml")
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig(%s): %v", path, err)
	}

	if cfg.ActiveProvider != ProviderDeepSeek {
		t.Errorf("ActiveProvider = %q, want %q", cfg.ActiveProvider, ProviderDeepSeek)
	}
	deepseek, ok := cfg.Providers[ProviderDeepSeek]
	if !ok {
		t.Fatalf("deepseek provider missing: %+v", cfg.Providers)
	}
	if deepseek.APIKey != "sk-template-env" {
		t.Errorf("APIKey = %q, want expanded env value", deepseek.APIKey)
	}
	if deepseek.BaseURL != "https://api.deepseek.com/v1" {
		t.Errorf("BaseURL = %q", deepseek.BaseURL)
	}
	if deepseek.Model != "deepseek-chat" {
		t.Errorf("Model = %q", deepseek.Model)
	}
	if deepseek.MaxTokens != 4096 {
		t.Errorf("MaxTokens = %d, want 4096", deepseek.MaxTokens)
	}
	if deepseek.Temperature != 0.7 {
		t.Errorf("Temperature = %v, want 0.7", deepseek.Temperature)
	}
	if deepseek.SupportToolCall == nil || !*deepseek.SupportToolCall {
		t.Errorf("SupportToolCall = %v, want true", deepseek.SupportToolCall)
	}
	if !deepseek.EnableReasoningContent {
		t.Error("EnableReasoningContent = false, want true")
	}
	if cfg.MCPServers == nil || len(cfg.MCPServers) != 0 {
		t.Errorf("MCPServers = %#v, want empty non-nil slice", cfg.MCPServers)
	}
	if cfg.Sandbox == nil {
		t.Fatal("Sandbox = nil")
	}
	if cfg.Sandbox.Mode != "auto" || cfg.Sandbox.PreferredBackend != "bwrap" {
		t.Errorf("Sandbox = %+v", cfg.Sandbox)
	}
	if cfg.Sandbox.AllowUnsandboxed {
		t.Error("Sandbox.AllowUnsandboxed should default false")
	}
	if cfg.Sandbox.AuditLogPath != "/tmp/ai-agent-sandbox-audit.log" {
		t.Errorf("Sandbox.AuditLogPath = %q", cfg.Sandbox.AuditLogPath)
	}
	if cfg.MaxReActSteps != 20 {
		t.Errorf("MaxReActSteps = %d, want 20", cfg.MaxReActSteps)
	}
	if !cfg.EnableAgentLogging || cfg.AgentLogLevel != "info" || cfg.AgentLogFile != "/tmp/ai-agent.log" {
		t.Errorf("logging config = %v/%q/%q", cfg.EnableAgentLogging, cfg.AgentLogLevel, cfg.AgentLogFile)
	}
}

func TestLoadConfig_LegacyJSONReadable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	content := `{
		"_comment": "legacy json config",
		"active_provider": "deepseek",
		"providers": {
			"deepseek": {
				"api_key": "sk-legacy",
				"base_url": "https://api.deepseek.com/v1",
				"model": "deepseek-chat",
				"max_tokens": 2048,
				"temperature": 0.3
			}
		},
		"mcpServers": {
			"enabled_server": {
				"url": "http://localhost:8080/sse",
				"type": "sse"
			},
			"disabled_server": {
				"command": "npx",
				"args": ["-y", "server"],
				"disabled": true
			}
		},
		"sandbox": {"mode": "enabled", "allow_unsandboxed": true},
		"mode": {
			"name": "managed",
			"ai_service": {"base_url": "https://ai.example.com", "token": "t", "session_prefix": "p"},
			"manage": {"base_url": "https://manage.example.com", "token": "m"}
		},
		"ssh": {
			"enabled": true,
			"user": "root",
			"host_key": {
				"known_hosts_files": ["/root/.ssh/known_hosts"],
				"pinned_fingerprints": ["SHA256:abc"],
				"accept_new_host_keys": true
			},
			"idle_ttl_sec": 90
		},
		"max_react_steps": 15
	}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig legacy JSON: %v", err)
	}
	if cfg.ActiveProvider != ProviderDeepSeek || cfg.MaxReActSteps != 15 {
		t.Errorf("basic fields not loaded: %+v", cfg)
	}
	if got := cfg.Providers[ProviderDeepSeek].APIKey; got != "sk-legacy" {
		t.Errorf("APIKey = %q", got)
	}
	if len(cfg.MCPServers) != 2 {
		t.Fatalf("MCPServers len = %d, want 2 (disabled preserved)", len(cfg.MCPServers))
	}
	servers := map[string]MCPServerConfig{}
	for _, s := range cfg.MCPServers {
		servers[s.Name] = s
	}
	if s, ok := servers["enabled_server"]; !ok || s.Disabled || s.URL != "http://localhost:8080/sse" {
		t.Errorf("enabled_server = %+v (ok=%v)", s, ok)
	}
	if s, ok := servers["disabled_server"]; !ok || !s.Disabled || s.Command != "npx" {
		t.Errorf("disabled_server = %+v (ok=%v)", s, ok)
	}
	if cfg.Sandbox == nil || cfg.Sandbox.Mode != "enabled" || !cfg.Sandbox.AllowUnsandboxed {
		t.Errorf("Sandbox = %+v", cfg.Sandbox)
	}
	if cfg.Mode == nil || cfg.Mode.Name != "managed" ||
		cfg.Mode.AIService.BaseURL != "https://ai.example.com" ||
		cfg.Mode.AIService.SessionPrefix != "p" ||
		cfg.Mode.Manage.Token != "m" {
		t.Errorf("Mode = %+v", cfg.Mode)
	}
	if cfg.Ssh == nil || !cfg.Ssh.Enabled || cfg.Ssh.User != "root" ||
		cfg.Ssh.IdleTTLSec != 90 ||
		!cfg.Ssh.HostKey.AcceptNew ||
		len(cfg.Ssh.HostKey.PinnedFingerprints) != 1 {
		t.Errorf("Ssh = %+v", cfg.Ssh)
	}
}

func TestLoadConfig_YAMLMCPDisabledPreserved(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	content := `active_provider: openai
providers:
  openai:
    api_key: "test-key"
    model: "gpt-4"
mcpServers:
  enabled_server:
    type: sse
    url: "http://localhost:8080/sse"
  disabled_server:
    type: stdio
    command: npx
    args:
      - "-y"
      - server
    env:
      TOKEN: abc
    disabled: true
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if len(cfg.MCPServers) != 2 {
		t.Fatalf("MCPServers len = %d, want 2", len(cfg.MCPServers))
	}
	servers := map[string]MCPServerConfig{}
	for _, s := range cfg.MCPServers {
		servers[s.Name] = s
	}
	if s := servers["enabled_server"]; s.Disabled || s.Type != "sse" || s.URL == "" {
		t.Errorf("enabled_server = %+v", s)
	}
	if s := servers["disabled_server"]; !s.Disabled || s.Type != "stdio" || s.Command != "npx" ||
		len(s.Args) != 2 || s.Env["TOKEN"] != "abc" {
		t.Errorf("disabled_server = %+v", s)
	}
}

func TestLoadConfig_YAMLInvalidMCPServerName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	content := `active_provider: openai
providers:
  openai:
    api_key: "test-key"
mcpServers:
  "bad.name":
    url: "http://localhost:8080/sse"
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("expected error for invalid MCP server name")
	} else if !strings.Contains(err.Error(), "invalid MCP server name") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestAgentConfig_YAMLRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")

	cfg := DefaultConfig()
	cfg.ActiveProvider = ProviderDeepSeek
	cfg.Providers[ProviderDeepSeek] = LLMConfig{
		Provider:               ProviderDeepSeek,
		APIKey:                 "sk-roundtrip",
		BaseURL:                "https://api.deepseek.com/v1",
		Model:                  "deepseek-chat",
		MaxTokens:              4096,
		Temperature:            0.7,
		SupportToolCall:        boolPtr(true),
		SkipAPIKeyValidation:   true,
		EnableReasoningContent: true,
		RequestTimeoutSec:      60,
	}
	cfg.UserRules = "be concise"
	cfg.ProjectRulesPath = "/tmp/rules.md"
	cfg.MaxReActSteps = 12
	cfg.UseRuntimeLoop = true
	cfg.EnableAgentLogging = true
	cfg.AgentLogLevel = "debug"
	cfg.AgentLogFile = "/tmp/agent.log"
	cfg.MCPServers = []MCPServerConfig{
		{
			Name:    "enabled_server",
			Type:    "sse",
			URL:     "http://localhost:8080/sse",
			Headers: map[string]string{"Authorization": "Bearer x"},
		},
		{
			Name:     "disabled_server",
			Type:     "stdio",
			Command:  "npx",
			Args:     []string{"-y", "server"},
			Env:      map[string]string{"TOKEN": "abc"},
			Disabled: true,
		},
	}
	cfg.Sandbox = &SandboxConfig{
		Mode:             "enabled",
		PreferredBackend: "bwrap",
		DefaultPolicy:    "strict",
		ExtraReadPaths:   []string{"/etc"},
		ExemptCommands:   []string{"ls"},
		IsolatePID:       boolPtr(false),
		AllowUnsandboxed: true,
		AuditLogPath:     "/tmp/audit.log",
	}
	cfg.Security = &SecurityConfig{
		Mode:                 "new",
		AutoAllowIfSandboxed: boolPtr(false),
		AuditLog:             "/tmp/perm.log",
		WorkspaceRoot:        "/workspace",
		SSRFGuard: &SSRFGuardConfig{
			Enabled:         boolPtr(true),
			AllowLoopback:   boolPtr(true),
			AllowPrivate:    true,
			ExtraAllowHosts: []string{"proxy.internal"},
		},
	}
	cfg.Mode = &mode.Config{
		Name: "managed",
		AIService: mode.AIServiceConfig{
			BaseURL:       "https://ai.example.com",
			Token:         "ai-token",
			SessionPrefix: "aiagent-",
			TimeoutSec:    300,
		},
		Manage: mode.ManageConfig{
			BaseURL:    "https://manage.example.com",
			Token:      "manage-token",
			TimeoutSec: 30,
		},
	}
	cfg.Ssh = &ssh.Config{
		Enabled:        true,
		User:           "root",
		PrivateKeyPath: "/root/.ssh/id_ed25519",
		Password:       "secret",
		HostKey: ssh.HostKeyPolicyJSON{
			KnownHostsFiles:    []string{"/root/.ssh/known_hosts"},
			PinnedFingerprints: []string{"SHA256:abc"},
			AcceptNew:          true,
		},
		IdleTTLSec:        120,
		ConnectTimeoutSec: 10,
		Concurrency:       4,
		CommandTimeoutSec: 30,
	}

	if err := cfg.SaveConfig(path); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) == "" || strings.HasPrefix(strings.TrimSpace(string(data)), "{") {
		t.Fatalf("SaveConfig did not write YAML:\n%s", data)
	}
	for _, want := range []string{"active_provider:", "mode:", "ssh:", "mcpServers:"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("saved YAML missing %q:\n%s", want, data)
		}
	}

	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.ActiveProvider != cfg.ActiveProvider ||
		!reflect.DeepEqual(loaded.Providers, cfg.Providers) ||
		loaded.UserRules != cfg.UserRules ||
		loaded.ProjectRulesPath != cfg.ProjectRulesPath ||
		loaded.MaxReActSteps != cfg.MaxReActSteps ||
		loaded.UseRuntimeLoop != cfg.UseRuntimeLoop ||
		loaded.EnableAgentLogging != cfg.EnableAgentLogging ||
		loaded.AgentLogLevel != cfg.AgentLogLevel ||
		loaded.AgentLogFile != cfg.AgentLogFile {
		t.Errorf("top-level round-trip mismatch:\n got=%+v\nwant=%+v", loaded, cfg)
	}
	if !reflect.DeepEqual(loaded.Sandbox, cfg.Sandbox) {
		t.Errorf("Sandbox round-trip mismatch:\n got=%+v\nwant=%+v", loaded.Sandbox, cfg.Sandbox)
	}
	if !reflect.DeepEqual(loaded.Security, cfg.Security) {
		t.Errorf("Security round-trip mismatch:\n got=%+v\nwant=%+v", loaded.Security, cfg.Security)
	}
	if !reflect.DeepEqual(loaded.Mode, cfg.Mode) {
		t.Errorf("Mode round-trip mismatch:\n got=%+v\nwant=%+v", loaded.Mode, cfg.Mode)
	}
	if !reflect.DeepEqual(loaded.Ssh, cfg.Ssh) {
		t.Errorf("Ssh round-trip mismatch:\n got=%+v\nwant=%+v", loaded.Ssh, cfg.Ssh)
	}
	if len(loaded.MCPServers) != len(cfg.MCPServers) {
		t.Fatalf("MCPServers len = %d, want %d", len(loaded.MCPServers), len(cfg.MCPServers))
	}
	gotServers := map[string]MCPServerConfig{}
	for _, s := range loaded.MCPServers {
		gotServers[s.Name] = s
	}
	for _, want := range cfg.MCPServers {
		if !reflect.DeepEqual(gotServers[want.Name], want) {
			t.Errorf("MCP server %q round-trip mismatch:\n got=%+v\nwant=%+v", want.Name, gotServers[want.Name], want)
		}
	}
}

func TestSubAgentConfig_YAMLRoundTrip(t *testing.T) {
	in := SubAgentConfig{
		Name:         "sse_agent",
		DisplayName:  "SSE Agent",
		Description:  "Agent with MCP servers",
		SystemPrompt: "line1\nline2",
		BuiltinTools: []string{"read_file", "glob"},
		MCPServers: []MCPServerConfig{
			{
				Name:    "mcp_release_pre",
				Type:    "sse",
				URL:     "http://api.example.com/mcp/sse",
				Headers: map[string]string{"Authorization": "Bearer token123"},
			},
			{
				Name:     "disabled_srv",
				Command:  "npx",
				Disabled: true,
			},
		},
		MaxSteps: 5,
		Model:    "gpt-4",
	}

	data, err := yaml.Marshal(in)
	if err != nil {
		t.Fatalf("yaml.Marshal: %v", err)
	}
	if !strings.Contains(string(data), "mcpServers:") {
		t.Errorf("marshaled YAML missing mcpServers object:\n%s", data)
	}
	if !strings.Contains(string(data), "disabled_srv:") {
		t.Errorf("disabled MCP server dropped:\n%s", data)
	}

	var out SubAgentConfig
	if err := yaml.Unmarshal(data, &out); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	outServers := map[string]MCPServerConfig{}
	for _, s := range out.MCPServers {
		outServers[s.Name] = s
	}
	if out.Name != in.Name || out.DisplayName != in.DisplayName || out.Description != in.Description ||
		out.SystemPrompt != in.SystemPrompt || !reflect.DeepEqual(out.BuiltinTools, in.BuiltinTools) ||
		out.MaxSteps != in.MaxSteps || out.Model != in.Model {
		t.Errorf("scalar round-trip mismatch: got=%+v want=%+v", out, in)
	}
	for _, want := range in.MCPServers {
		if !reflect.DeepEqual(outServers[want.Name], want) {
			t.Errorf("MCP server %q round-trip mismatch: got=%+v want=%+v", want.Name, outServers[want.Name], want)
		}
	}
}

func TestLoadBuiltinSubAgents_TemplateYAML(t *testing.T) {
	path := filepath.Join("..", "..", "etc", "ai_agent", "subagents.yaml")
	agents, err := LoadBuiltinSubAgents(path)
	if err != nil {
		t.Fatalf("LoadBuiltinSubAgents(%s): %v", path, err)
	}
	if len(agents) != 1 {
		t.Fatalf("len(agents) = %d, want 1", len(agents))
	}
	got := agents[0]
	want := getDefaultSubAgents()[0]
	if got.Name != want.Name || got.DisplayName != want.DisplayName ||
		got.Description != want.Description || got.SystemPrompt != want.SystemPrompt ||
		!reflect.DeepEqual(got.BuiltinTools, want.BuiltinTools) ||
		got.MaxSteps != want.MaxSteps {
		t.Errorf("template subagent mismatch:\n got=%+v\nwant=%+v", got, want)
	}
	if len(got.MCPServers) != 0 {
		t.Errorf("MCPServers = %+v, want empty", got.MCPServers)
	}
}

func TestLoadBuiltinSubAgents_LegacyJSONArray(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "subagents.json")
	content := `[
		{
			"name": "custom_agent",
			"display_name": "Custom Agent",
			"description": "A custom agent",
			"system_prompt": "You are custom.",
			"builtin_tools": ["read_file"],
			"mcpServers": {
				"custom_mcp": {"command": "npx", "disabled": true}
			},
			"max_steps": 3
		}
	]`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	agents, err := LoadBuiltinSubAgents(path)
	if err != nil {
		t.Fatalf("LoadBuiltinSubAgents legacy JSON: %v", err)
	}
	if len(agents) != 1 || agents[0].Name != "custom_agent" || agents[0].MaxSteps != 3 {
		t.Fatalf("agents = %+v", agents)
	}
	if len(agents[0].MCPServers) != 1 || agents[0].MCPServers[0].Name != "custom_mcp" || !agents[0].MCPServers[0].Disabled {
		t.Errorf("MCPServers = %+v", agents[0].MCPServers)
	}
}

func TestLoadConfig_MissingFileReturnsDefault(t *testing.T) {
	dir := t.TempDir()
	cfg, err := LoadConfig(filepath.Join(dir, "missing.yaml"))
	if err != nil {
		t.Fatalf("LoadConfig missing file: %v", err)
	}
	if cfg.MaxReActSteps != DefaultMaxReActSteps {
		t.Errorf("MaxReActSteps = %d, want %d", cfg.MaxReActSteps, DefaultMaxReActSteps)
	}
	if cfg.MCPServers == nil {
		t.Error("MCPServers should be non-nil empty slice")
	}
}

func TestGetDefaultSubAgentsConfigPath_LegacyFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, "."+platform.ConfigDirName)

	if got, want := GetDefaultSubAgentsConfigPath(), filepath.Join(dir, "subagents.yaml"); got != want {
		t.Errorf("default path = %q, want %q", got, want)
	}

	legacy := filepath.Join(dir, "subagents.json")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte(`[]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := GetDefaultSubAgentsConfigPath(); got != legacy {
		t.Errorf("legacy fallback path = %q, want %q", got, legacy)
	}

	yamlPath := filepath.Join(dir, "subagents.yaml")
	if err := os.WriteFile(yamlPath, []byte("[]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := GetDefaultSubAgentsConfigPath(); got != yamlPath {
		t.Errorf("yaml-preferred path = %q, want %q", got, yamlPath)
	}
}

// TestAgentConfig_SaveConfigJSONExtensionWritesJSON 覆盖 issue #16：
// SaveConfig 对 .json 路径必须写 JSON 内容（此前无论扩展名都写 YAML）。
func TestAgentConfig_SaveConfigJSONExtensionWritesJSON(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ActiveProvider = "deepseek"
	cfg.Providers = map[ProviderType]LLMConfig{
		"deepseek": {APIKey: "sk-test", BaseURL: "https://api.example.com", Model: "m"},
	}

	jsonPath := filepath.Join(t.TempDir(), "config.json")
	if err := cfg.SaveConfig(jsonPath); err != nil {
		t.Fatalf("SaveConfig(.json): %v", err)
	}
	data, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	// 内容必须是合法 JSON（能被 encoding/json 解析）且以对象开头。
	var probe map[string]interface{}
	if err := json.Unmarshal(data, &probe); err != nil {
		t.Fatalf(".json 路径写出的内容不是合法 JSON: %v\n%s", err, data)
	}
	if strings.HasPrefix(strings.TrimSpace(string(data)), "active_provider:") {
		t.Fatalf(".json 路径写出了 YAML 内容:\n%s", data)
	}

	// .yml 扩展名走 YAML 分支。
	ymlPath := filepath.Join(t.TempDir(), "config.yml")
	if err := cfg.SaveConfig(ymlPath); err != nil {
		t.Fatalf("SaveConfig(.yml): %v", err)
	}
	ymlData, err := os.ReadFile(ymlPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(strings.TrimSpace(string(ymlData)), "{") {
		t.Fatalf(".yml 路径写出了 JSON 内容:\n%s", ymlData)
	}

	// 两种格式保存后均可 LoadConfig 回读（LoadConfig 按 YAML 解析兼容 JSON 子集）。
	for _, p := range []string{jsonPath, ymlPath} {
		loaded, err := LoadConfig(p)
		if err != nil {
			t.Fatalf("LoadConfig(%s): %v", p, err)
		}
		if loaded.ActiveProvider != "deepseek" {
			t.Errorf("LoadConfig(%s).ActiveProvider = %q, want deepseek", p, loaded.ActiveProvider)
		}
	}
}
