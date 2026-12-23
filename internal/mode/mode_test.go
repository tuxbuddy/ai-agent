package mode

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseMode(t *testing.T) {
	cases := []struct {
		in      string
		want    Mode
		wantErr bool
	}{
		{"", ModeLocal, false},
		{"local", ModeLocal, false},
		{" managed ", ModeManaged, false},
		{"HYBRID", ModeHybrid, false},
		{"cloud", "", true},
		{"managed hybrid", "", true},
	}
	for _, tc := range cases {
		got, err := ParseMode(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseMode(%q) 期望报错，实际得到 %q", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseMode(%q) 意外报错: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseMode(%q) = %q，期望 %q", tc.in, got, tc.want)
		}
	}
}

func TestModeSemantics(t *testing.T) {
	// 三种模式的会话/模型/主机资产边界必须与 docs/modes.md 行为差异表一致。
	cases := []struct {
		m              Mode
		remoteSessions bool
		remoteModel    bool
		hostAssets     bool
	}{
		{ModeLocal, false, false, false},
		{ModeManaged, true, true, true},
		{ModeHybrid, false, false, true},
	}
	for _, tc := range cases {
		if got := tc.m.UsesRemoteSessions(); got != tc.remoteSessions {
			t.Errorf("%s.UsesRemoteSessions() = %v，期望 %v", tc.m, got, tc.remoteSessions)
		}
		if got := tc.m.UsesRemoteModel(); got != tc.remoteModel {
			t.Errorf("%s.UsesRemoteModel() = %v，期望 %v", tc.m, got, tc.remoteModel)
		}
		if got := tc.m.UsesHostAssets(); got != tc.hostAssets {
			t.Errorf("%s.UsesHostAssets() = %v，期望 %v", tc.m, got, tc.hostAssets)
		}
	}
}

func TestResolveEnvOverrides(t *testing.T) {
	t.Setenv(EnvMode, "hybrid")
	t.Setenv(EnvAIBaseURL, "http://ai.example.test")
	t.Setenv(EnvAIToken, "jwt-ai")
	t.Setenv(EnvAISessionPrefix, "aiagent-")
	t.Setenv(EnvManageBaseURL, "http://manage.example.test")
	t.Setenv(EnvManageToken, "jwt-manage")

	cfg := &Config{} // 配置文件全空 → 环境变量全量接管
	resolved, err := cfg.Resolve()
	if err != nil {
		t.Fatalf("Resolve 意外报错: %v", err)
	}
	if resolved.Mode != ModeHybrid {
		t.Errorf("Mode = %q，期望 hybrid（AI_AGENT_MODE 覆盖生效）", resolved.Mode)
	}
	if resolved.AIService.BaseURL != "http://ai.example.test" || resolved.AIService.Token != "jwt-ai" {
		t.Errorf("ai_service 覆盖未生效: %+v", resolved.AIService)
	}
	if resolved.Manage.BaseURL != "http://manage.example.test" || resolved.Manage.Token != "jwt-manage" {
		t.Errorf("manage 覆盖未生效: %+v", resolved.Manage)
	}
	if got := resolved.NewSessionID(); !strings.HasPrefix(got, "aiagent-") {
		t.Errorf("NewSessionID() = %q，期望带 aiagent- 前缀", got)
	}
	if err := resolved.Validate(); err != nil {
		t.Errorf("Validate 意外报错: %v", err)
	}
}

func TestResolveConfigFileFallback(t *testing.T) {
	// 无环境变量 → 配置文件兜底。
	t.Setenv(EnvMode, "")
	cfg := &Config{
		Name:      "managed",
		AIService: AIServiceConfig{BaseURL: "https://ai.corp", Token: "t1"},
	}
	resolved, err := cfg.Resolve()
	if err != nil {
		t.Fatalf("Resolve 意外报错: %v", err)
	}
	if resolved.Mode != ModeManaged || resolved.AIService.BaseURL != "https://ai.corp" {
		t.Errorf("配置文件兜底未生效: %+v", resolved)
	}
	if err := resolved.Validate(); err != nil {
		t.Errorf("Validate 意外报错: %v", err)
	}
}

func TestValidate(t *testing.T) {
	// managed 缺 ai_service.base_url → 必须报错。
	bad := &Resolved{Mode: ModeManaged}
	if err := bad.Validate(); err == nil {
		t.Error("managed 缺 ai_service.base_url 应报错")
	}
	// 非法 scheme。
	badScheme := &Resolved{Mode: ModeManaged, AIService: AIServiceConfig{BaseURL: "ftp://x"}}
	if err := badScheme.Validate(); err == nil {
		t.Error("非 http(s) base_url 应报错")
	}
	// hybrid 无 ai_service 也合法（本地模型）。
	okHybrid := &Resolved{Mode: ModeHybrid}
	if err := okHybrid.Validate(); err != nil {
		t.Errorf("hybrid 无 ai_service 不应报错: %v", err)
	}
	if !okHybrid.NeedsManage() {
		t.Error("hybrid 未配置 manage 应报告 NeedsManage=true（告警而非致命）")
	}
	// 非法模式名。
	if err := (&Resolved{Mode: "cloud"}).Validate(); err == nil {
		t.Error("非法模式应报错")
	}
}

func TestConfigRoundTripJSON(t *testing.T) {
	// config.yaml 的 mode 段必须能无损 round-trip（AgentConfig 嵌入路径）。
	in := `{"name":"managed","ai_service":{"base_url":"https://ai","token":"t","session_prefix":"p"},"manage":{"base_url":"https://m","token":"m"}}`
	var cfg Config
	if err := json.Unmarshal([]byte(in), &cfg); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	out, err := json.Marshal(&cfg)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var again Config
	if err := json.Unmarshal(out, &again); err != nil {
		t.Fatalf("二次 Unmarshal: %v", err)
	}
	if again.Name != cfg.Name || again.AIService != cfg.AIService || again.Manage != cfg.Manage {
		t.Errorf("round-trip 失配:\n in=%+v\nout=%+v", cfg, again)
	}
}
