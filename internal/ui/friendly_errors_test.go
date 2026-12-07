package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/config"
)

func TestFriendlyError_JSONSyntaxError(t *testing.T) {
	// Direct json.SyntaxError
	raw := []byte("{not valid json")
	var v interface{}
	err := json.Unmarshal(raw, &v)
	if err == nil {
		t.Fatal("expected unmarshal error")
	}
	msg := friendlyError(err)
	if !strings.Contains(msg, "JSON") {
		t.Errorf("expected JSON-friendly message, got: %q", msg)
	}
	// Must not leak raw Go error text like "invalid character".
	if strings.Contains(msg, "invalid character") {
		t.Errorf("friendly message leaked raw error text: %q", msg)
	}
}

func TestFriendlyError_JSONSyntaxErrorWrapped(t *testing.T) {
	// Error wrapped via fmt.Errorf("...: %w", err) — friendlyError
	// should still detect the JSON nature via the substring fallback.
	raw := []byte(`{"a":}`)
	var v interface{}
	err := json.Unmarshal(raw, &v)
	if err == nil {
		t.Fatal("expected unmarshal error")
	}
	wrapped := fmt.Errorf("invalid JSON: %w", err)
	msg := friendlyError(wrapped)
	if !strings.Contains(msg, "JSON") {
		t.Errorf("expected JSON-friendly message for wrapped error, got: %q", msg)
	}
}

func TestFriendlyError_UnexpectedEOF(t *testing.T) {
	// "unexpected end of JSON input" is a common json error.
	raw := []byte(`{"mcpServers":`)
	var v interface{}
	err := json.Unmarshal(raw, &v)
	if err == nil {
		t.Fatal("expected unmarshal error")
	}
	msg := friendlyError(err)
	if !strings.Contains(msg, "JSON") {
		t.Errorf("expected JSON-friendly message, got: %q", msg)
	}
}

func TestFriendlyError_PermissionDenied(t *testing.T) {
	err := os.ErrPermission
	msg := friendlyError(err)
	if !strings.Contains(msg, "权限") {
		t.Errorf("expected permission-friendly message, got: %q", msg)
	}
}

func TestFriendlyError_NotExist(t *testing.T) {
	err := os.ErrNotExist
	msg := friendlyError(err)
	if !strings.Contains(msg, "不存在") {
		t.Errorf("expected not-exist-friendly message, got: %q", msg)
	}
}

func TestFriendlyError_AlreadyExist(t *testing.T) {
	err := os.ErrExist
	msg := friendlyError(err)
	if !strings.Contains(msg, "已存在") {
		t.Errorf("expected already-exist-friendly message, got: %q", msg)
	}
}

func TestFriendlyError_NetworkTimeout(t *testing.T) {
	err := errors.New("dial tcp 10.0.0.1:443: i/o timeout")
	msg := friendlyError(err)
	if !strings.Contains(msg, "网络") {
		t.Errorf("expected network-friendly message, got: %q", msg)
	}
}

func TestFriendlyError_ConnectionRefused(t *testing.T) {
	err := errors.New("dial tcp 127.0.0.1:8080: connect: connection refused")
	msg := friendlyError(err)
	if !strings.Contains(msg, "网络") {
		t.Errorf("expected network-friendly message, got: %q", msg)
	}
}

func TestFriendlyError_UnknownErrorDoesNotLeak(t *testing.T) {
	// An arbitrary unknown error should NOT be echoed verbatim.
	secret := "SECRET_INTERNAL_PATH_/etc/super/secret"
	err := errors.New(secret)
	msg := friendlyError(err)
	if strings.Contains(msg, secret) {
		t.Errorf("friendly message leaked raw error text: %q", msg)
	}
	if msg == "" {
		t.Errorf("expected non-empty fallback message")
	}
}

func TestFriendlyError_Nil(t *testing.T) {
	if got := friendlyError(nil); got != "" {
		t.Errorf("expected empty string for nil error, got: %q", got)
	}
}

func TestSimplifyPath_HomePrefix(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no home directory available")
	}
	in := filepath.Join(home, ".tuxai", "mcp.json")
	got := simplifyPath(in)
	want := filepath.Join("~", ".tuxai", "mcp.json")
	if got != want {
		t.Errorf("simplifyPath(%q) = %q, want %q", in, got, want)
	}
}

func TestSimplifyPath_NoHomeLeak(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no home directory available")
	}
	in := filepath.Join(home, ".tuxai", "mcp.json")
	got := simplifyPath(in)
	if strings.Contains(got, home) {
		t.Errorf("simplifyPath leaked home directory: %q contains %q", got, home)
	}
}

func TestSimplifyPath_OutsideHome(t *testing.T) {
	// Path outside home should be left alone (not partially trimmed).
	in := "/etc/some/config.json"
	got := simplifyPath(in)
	if got != in {
		t.Errorf("simplifyPath(%q) = %q, want unchanged", in, got)
	}
}

func TestSimplifyPath_Empty(t *testing.T) {
	if got := simplifyPath(""); got != "" {
		t.Errorf("simplifyPath(\"\") = %q, want empty", got)
	}
}

// TestMCPEditor_SaveFriendlyError verifies that when the editor is
// asked to save invalid JSON, the user-visible errorMsg is the friendly
// message (not the raw Go error).
func TestMCPEditor_SaveFriendlyError(t *testing.T) {
	e := NewMCPEditor()
	e.configPath = "" // avoid touching the filesystem
	e.editor.SetValue("{invalid json}")
	e.originalContent = "{invalid json}"

	cfg := newMinimalAgentConfigForTest()
	err := e.Save(cfg)
	if err == nil {
		t.Fatal("expected Save to fail for invalid JSON")
	}
	if e.errorMsg == "" {
		t.Fatal("expected errorMsg to be set")
	}
	// Should be the friendly message, not raw "invalid character" text.
	if strings.Contains(e.errorMsg, "invalid character") {
		t.Errorf("errorMsg leaked raw Go error: %q", e.errorMsg)
	}
	if !strings.Contains(e.errorMsg, "JSON") {
		t.Errorf("expected JSON-friendly message, got: %q", e.errorMsg)
	}
}

// TestMCPEditor_ValidateJSON_FriendlyError checks ValidateJSON sets a
// friendly errorMsg without leaking raw error strings.
func TestMCPEditor_ValidateJSON_FriendlyError(t *testing.T) {
	e := NewMCPEditor()
	e.editor.SetValue(`{"mcpServers": {"a": {}}}`) // missing command/url
	err := e.ValidateJSON()
	if err == nil {
		t.Fatal("expected ValidateJSON to fail")
	}
	// errorMsg should be user-friendly (mention 'command' or 'url' or
	// 缺少) and NOT contain raw Go wording like "must have either".
	if strings.Contains(e.errorMsg, "must have either") {
		t.Errorf("errorMsg leaked raw Go wording: %q", e.errorMsg)
	}
}

// TestMCPEditor_Render_SimplifiedPath verifies the rendered output uses
// the simplified (~) path rather than the full home path.
func TestMCPEditor_Render_SimplifiedPath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no home directory available")
	}
	e := NewMCPEditor()
	e.visible = true
	e.configPath = filepath.Join(home, ".tuxai", "mcp.json")
	out := e.Render()
	if strings.Contains(out, home) {
		t.Errorf("render leaked full home path: %q contains %q", out, home)
	}
	if !strings.Contains(out, "~") {
		t.Errorf("render should contain ~, got: %q", out)
	}
}

// newMinimalAgentConfigForTest builds an empty AgentConfig suitable for
// the MCPEditor Save path. We avoid importing the full config factory
// to keep the test hermetic.
func newMinimalAgentConfigForTest() *config.AgentConfig {
	return &config.AgentConfig{}
}
