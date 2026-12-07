package agent

// extract_tool_content_test.go covers extractToolContent, the helper
// the confirmation handler uses to pull out a "primary content"
// string for rule engine matching. Pre-existing tests only hit the
// execute_command / write_file branches transitively; this file
// exercises the nil guard, the `path` fallback for read_file, and
// the unknown-tool default.

import (
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/tools"
)

func TestExtractToolContent_NilToolCall(t *testing.T) {
	if got := extractToolContent(nil); got != "" {
		t.Fatalf("nil → %q, want empty", got)
	}
}

func TestExtractToolContent_Branches(t *testing.T) {
	cases := []struct {
		name string
		tool string
		args map[string]interface{}
		want string
	}{
		{"execute_command.command", "execute_command", map[string]interface{}{"command": "ls -la"}, "ls -la"},
		{"execute_command.missing", "execute_command", map[string]interface{}{"other": "x"}, ""},
		{"execute_command.wrong_type", "execute_command", map[string]interface{}{"command": 123}, ""},

		{"write_file.file_path", "write_file", map[string]interface{}{"file_path": "/tmp/a.txt"}, "/tmp/a.txt"},
		{"smart_edit.file_path", "smart_edit", map[string]interface{}{"file_path": "/tmp/b.txt"}, "/tmp/b.txt"},
		{"read_file.file_path", "read_file", map[string]interface{}{"file_path": "/tmp/c.txt"}, "/tmp/c.txt"},

		// `path` is the fallback key — some callers pass it instead of file_path.
		// This locks in that the helper tolerates both.
		{"read_file.path_fallback", "read_file", map[string]interface{}{"path": "/tmp/d.txt"}, "/tmp/d.txt"},
		{"write_file.path_fallback", "write_file", map[string]interface{}{"path": "/tmp/e.txt"}, "/tmp/e.txt"},

		// file_path takes precedence over path when both are present.
		{"both_keys_file_path_wins", "write_file",
			map[string]interface{}{"file_path": "/tmp/f.txt", "path": "/tmp/SHOULD_NOT_WIN.txt"},
			"/tmp/f.txt"},

		// No recognized key: empty — the rule engine will then skip
		// rule evaluation (content=="" guard in NeedsConfirmationForNonBash).
		{"write_file.no_keys", "write_file", map[string]interface{}{"content": "hello"}, ""},
		{"unknown_mcp_tool", "my_mcp_tool", map[string]interface{}{"anything": "x"}, ""},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got := extractToolContent(&tools.ToolCall{Name: tc.tool, Parameters: tc.args})
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
