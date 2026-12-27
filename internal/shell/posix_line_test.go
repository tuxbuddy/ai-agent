package shell

import (
	"strings"
	"testing"

	"github.com/tuxbuddy/ai-agent/internal/platform"
)

func TestPOSIXLineDoesNotReplayOrForwardAgentInput(t *testing.T) {
	for _, tc := range []struct{ input, forward, cmd string }{
		{"exit\r", "exit\r", ""},
		{":hosts 1 1\rprintf ok\n", "printf ok\n", ":hosts 1 1"},
		{"a\nabc\r", "a\nabc\r", ""},
		{":hostt\bs 1\nexit\n", "exit\n", ":hosts 1"},
		{":ask 中\177a\n", "", ":ask a"},
		{platform.BinaryName + " hosts 1\nls\n", "ls\n", platform.BinaryName + " hosts 1"},
		{platform.BinaryName + "-test\n", platform.BinaryName + "-test\n", ""},
		{":abc\x03pwd\r", "\x03pwd\r", ""},
	} {
		var l posixLine
		var send, commands strings.Builder
		for _, ch := range []byte(tc.input) {
			p, _, cmd := l.route(ch)
			send.Write(p)
			commands.WriteString(cmd)
		}
		if send.String() != tc.forward || commands.String() != tc.cmd {
			t.Errorf("input %q: PTY %q, command %q", tc.input, send.String(), commands.String())
		}
	}
}
