package mcp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMCPConfigSaveConfigUsesPrivatePermissions(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "private", "mcp.json")
	cfg := &MCPConfig{Servers: []ServerConfig{{
		Name:    "remote",
		Type:    TransportHTTP,
		URL:     "https://example.com/mcp",
		Headers: map[string]string{"Authorization": "Bearer secret"},
	}}}

	if err := cfg.SaveConfig(path); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	assertConfigMode(t, filepath.Dir(path), 0o700)
	assertConfigMode(t, path, 0o600)

	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SaveConfig(path); err != nil {
		t.Fatalf("SaveConfig over existing file: %v", err)
	}
	assertConfigMode(t, path, 0o600)
}

func assertConfigMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s mode = %#o, want %#o", path, got, want)
	}
}
