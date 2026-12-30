//go:build linux || darwin

package shell

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"
)

const (
	ctrlCHelperEnv = "AI_AGENT_TEST_CTRL_C_HELPER"
)

func TestPTYShellCtrlCProcessHelper(t *testing.T) {
	if os.Getenv(ctrlCHelperEnv) != "1" {
		return
	}
	// A PTY signal test needs no agent or discovery of installed tools.
	shell, err := NewPTYShell("", os.Getenv("SHELL"))
	if err != nil {
		t.Fatalf("NewPTYShell: %v", err)
	}
	if err := shell.Run(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

func TestPTYShellRunForwardsCtrlCToInnerShell(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestPTYShellCtrlCProcessHelper$")
	cmd.Env = append(os.Environ(),
		ctrlCHelperEnv+"=1",
		"HOME="+t.TempDir(),
		"SHELL="+bash,
		"TERM=xterm-256color",
		"BASH_ENV=/dev/null",
	)

	terminal, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("start PTY shell: %v", err)
	}
	exited := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(exited)
	}()
	defer func() {
		_ = terminal.Close()
		select {
		case <-exited:
		default:
			_ = cmd.Process.Kill()
			<-exited
		}
	}()

	output := &lockedPTYOutput{}
	go func() { _, _ = io.Copy(output, terminal) }()
	waitForPTYText(t, output, "Shell: bash", 5*time.Second)

	// Check the signal in the inner shell. Bash 3.2 on macOS can redraw its
	// prompt on SIGINT without echoing ^C. Split both markers across printf
	// arguments so the terminal echo cannot satisfy either wait.
	const arm = `trap 'printf "INT_%s\n" RECEIVED' INT; printf 'INITIAL_%s\n' READY`
	if _, err := io.WriteString(terminal, arm+"\r"); err != nil {
		t.Fatalf("write initial command: %v", err)
	}
	waitForPTYText(t, output, "INITIAL_READY", 3*time.Second)

	// ISIG on the outer terminal turns this byte into SIGINT for the
	// ai-agent process. The proxy must forward it into the inner PTY.
	output.Reset()
	if _, err := terminal.Write([]byte{interruptChar}); err != nil {
		t.Fatalf("write Ctrl+C: %v", err)
	}
	waitForPTYText(t, output, "INT_RECEIVED", 3*time.Second)

	select {
	case <-exited:
		t.Fatalf("ai-agent exited on Ctrl+C: %v", waitErr)
	default:
	}

	output.Reset()
	if _, err := io.WriteString(terminal, "printf 'AFTER_CTRL_C_%s\\n' OK\r"); err != nil {
		t.Fatalf("write follow-up command: %v", err)
	}
	waitForPTYText(t, output, "AFTER_CTRL_C_OK", 3*time.Second)

	if _, err := io.WriteString(terminal, "exit\r"); err != nil {
		t.Fatalf("write exit: %v", err)
	}
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("inner shell did not exit")
	}
}

type lockedPTYOutput struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *lockedPTYOutput) Write(data []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(data)
}

func (o *lockedPTYOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

func (o *lockedPTYOutput) Reset() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.buf.Reset()
}

func waitForPTYText(t *testing.T, output *lockedPTYOutput, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if strings.Contains(output.String(), want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q; output:\n%s", want, fmt.Sprintf("%q", output.String()))
}
