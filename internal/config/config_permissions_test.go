package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAgentConfigSaveConfigUsesPrivatePermissions(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "private", "config.yaml")
	cfg := DefaultConfig()
	cfg.ActiveProvider = ProviderOpenAI
	cfg.Providers = map[ProviderType]LLMConfig{
		ProviderOpenAI: {APIKey: "sk-secret", BaseURL: "https://example.com/v1", Model: "test"},
	}

	if err := cfg.SaveConfig(path); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	assertFileMode(t, filepath.Dir(path), 0o700)
	assertFileMode(t, path, 0o600)

	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SaveConfig(path); err != nil {
		t.Fatalf("SaveConfig over existing file: %v", err)
	}
	assertFileMode(t, path, 0o600)
}

func assertFileMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s mode = %#o, want %#o", path, got, want)
	}
}
