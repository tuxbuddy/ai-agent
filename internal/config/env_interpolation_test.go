package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfig_APIKeyEnvInterpolation(t *testing.T) {
	t.Setenv("TUXAI_TEST_MODEL_KEY", "sk-from-env")

	cfgJSON := `{
		"active_provider": "custom",
		"providers": {
			"custom": {
				"api_key": "${TUXAI_TEST_MODEL_KEY}",
				"base_url": "http://127.0.0.1:1/v1",
				"model": "m"
			},
			"unset": {
				"api_key": "${TUXAI_TEST_MISSING_KEY}",
				"base_url": "http://127.0.0.1:1/v1",
				"model": "m"
			}
		}
	}`
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Providers["custom"].APIKey; got != "sk-from-env" {
		t.Errorf("set env should interpolate, got %q", got)
	}
	// 未设置的环境变量保持字面量，不静默清空。
	if got := cfg.Providers["unset"].APIKey; got != "${TUXAI_TEST_MISSING_KEY}" {
		t.Errorf("unset env should stay literal, got %q", got)
	}
}

func TestExpandAPIKey_SkipsPlainKeys(t *testing.T) {
	p := LLMConfig{APIKey: "sk-plain"}
	if got := expandAPIKey(p); got.APIKey != "sk-plain" {
		t.Errorf("plain key should be untouched, got %q", got.APIKey)
	}
	var _ = json.Marshal // keep encoding/json import if unused elsewhere
}
