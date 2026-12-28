package shell

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

// newIdleShell starts a process in a PTY the way Run() does and parks
// forwardPTYOutput on its master. An interactive shell with a blank PS1
// stays silent, so the forwarder is waiting rather than relaying output.
func newIdleShell(t *testing.T, args []string) (*PTYShell, chan error) {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available")
	}
	cmd := exec.Command(sh, args...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "TERM=dumb", "PS1= ", "HOME=" + t.TempDir(),
		"ENV=/dev/null", "BASH_ENV=/dev/null"}
	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatalf("failed to start PTY: %v", err)
	}
	t.Cleanup(func() {
		_ = ptmx.Close()
		_ = cmd.Process.Kill()
	})
	s := &PTYShell{ptyFile: ptmx, cmd: cmd.Process, done: make(chan struct{})}
	go s.forwardPTYOutput(int32(ptmx.Fd()))
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	// Let the process reach its prompt and the forwarder return to poll(2).
	time.Sleep(700 * time.Millisecond)
	return s, waited
}

// TestCleanupReleasesPTYMaster covers the first half of the signal path:
// cleanup alone has to close the master for real so the kernel hangs the
// shell up. A forwarder parked inside Read kept the descriptor open here.
func TestCleanupReleasesPTYMaster(t *testing.T) {
	s, waited := newIdleShell(t, []string{"-i"})
	s.cleanup()
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("shell outlived cleanup: the PTY master was not released")
	}
}

// TestHangupShellKillsStraggler covers the second half: a process that
// neither reads the terminal nor honours SIGHUP is killed after the grace
// period instead of keeping the terminal process alive.
func TestHangupShellKillsStraggler(t *testing.T) {
	old := shellExitGrace
	shellExitGrace = 150 * time.Millisecond
	defer func() { shellExitGrace = old }()
	s, waited := newIdleShell(t, []string{"-c", `trap '' HUP; exec sleep 30`})
	started := time.Now()
	s.cleanup()
	s.hangupShell()
	select {
	case err := <-waited:
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
			t.Fatalf("expected the straggler to be killed, got %v", err)
		}
		if elapsed := time.Since(started); elapsed > 3*time.Second {
			t.Fatalf("kill came too late: %v", elapsed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("straggler outlived hangupShell")
	}
}

// TestStdinEOFEndsShell covers a terminal that goes away without a SIGHUP,
// such as a closed exec stream or a pipe at EOF: the forwarder turns the end
// of stdin into Ctrl-D, so an interactive shell exits on its own instead of
// idling behind a dead terminal.
func TestStdinEOFEndsShell(t *testing.T) {
	s, waited := newIdleShell(t, []string{"-i"})
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available")
	}
	s.adapter = NewShellAdapter(sh)
	if s.adapter.InjectMethod() != InjectViaStdin {
		t.Skip("shell does not use stdin forwarding")
	}
	s.wakeR, s.wakeW, err = os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.wakeR.Close(); s.wakeW.Close() })
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldStdin := os.Stdin
	os.Stdin = r
	forwarded := make(chan struct{})
	go func() { defer close(forwarded); s.forwardStdinToPTY() }()
	w.Close()
	// Put stdin back only once the forwarder is gone: it reads the global.
	defer func() {
		select {
		case <-forwarded:
		case <-time.After(5 * time.Second):
			t.Error("stdin forwarder did not return")
		}
		os.Stdin = oldStdin
		r.Close()
	}()
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("shell idled after stdin ended")
	}
}
