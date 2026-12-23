package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tuxbuddy/ai-agent/internal/platform"
)

func TestHandleDeprecatedCommand(t *testing.T) {
	tests := []struct {
		name         string
		args         []string
		wantHandled  bool
		wantExitCode int
	}{
		{
			name:         "empty args",
			args:         []string{},
			wantHandled:  false,
			wantExitCode: 0,
		},
		{
			name:         "not_found with command",
			args:         []string{"not_found", "docker"},
			wantHandled:  true,
			wantExitCode: 127,
		},
		{
			name:         "not_found without command",
			args:         []string{"not_found"},
			wantHandled:  true,
			wantExitCode: 127,
		},
		{
			name:         "_fix command",
			args:         []string{"_fix"},
			wantHandled:  true,
			wantExitCode: 127,
		},
		{
			name:         "_fix with args",
			args:         []string{"_fix", "some", "args"},
			wantHandled:  true,
			wantExitCode: 127,
		},
		{
			name:         "chat command",
			args:         []string{"chat"},
			wantHandled:  true,
			wantExitCode: 1,
		},
		{
			name:         "chat with message",
			args:         []string{"chat", "hello"},
			wantHandled:  true,
			wantExitCode: 1,
		},
		{
			name:         "cmd command",
			args:         []string{"cmd"},
			wantHandled:  true,
			wantExitCode: 1,
		},
		{
			name:         "code command",
			args:         []string{"code"},
			wantHandled:  true,
			wantExitCode: 1,
		},
		{
			name:         "unknown command",
			args:         []string{"unknown"},
			wantHandled:  false,
			wantExitCode: 0,
		},
		{
			name:         "config flag",
			args:         []string{"-config", "/path/to/config"},
			wantHandled:  false,
			wantExitCode: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handled, exitCode := handleDeprecatedCommand(tt.args)
			if handled != tt.wantHandled {
				t.Errorf("handleDeprecatedCommand() handled = %v, want %v", handled, tt.wantHandled)
			}
			if exitCode != tt.wantExitCode {
				t.Errorf("handleDeprecatedCommand() exitCode = %v, want %v", exitCode, tt.wantExitCode)
			}
		})
	}
}

func TestGetDefaultConfigPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	path := getDefaultConfigPath()
	want := filepath.Join(home, "."+platform.ConfigDirName, "config.yaml")
	if path != want {
		t.Errorf("getDefaultConfigPath() = %q, want %q", path, want)
	}
}

func TestGetDefaultConfigPath_LegacyJSONFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, "."+platform.ConfigDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	legacyPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(legacyPath, []byte(`{"active_provider":"deepseek"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := getDefaultConfigPath(); got != legacyPath {
		t.Errorf("legacy fallback path = %q, want %q", got, legacyPath)
	}

	yamlPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(yamlPath, []byte("active_provider: deepseek\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := getDefaultConfigPath(); got != yamlPath {
		t.Errorf("yaml-preferred path = %q, want %q", got, yamlPath)
	}
}

func TestVersion(t *testing.T) {
	// Version should be set (either "dev" or actual version)
	if Version == "" {
		t.Error("Version should not be empty")
	}
}
