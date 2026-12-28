package shell

import (
	"io"
	"os"
	"testing"
)

func TestForwardInterruptWritesCtrlCToShell(t *testing.T) {
	path := t.TempDir() + "/pty-input"
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	shell := &PTYShell{ptyFile: file}

	shell.forwardInterrupt()

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string([]byte{interruptChar}) {
		t.Fatalf("PTY input = %q, want Ctrl+C", data)
	}
}

func TestForwardInterruptLeavesSignalForActiveAIQuery(t *testing.T) {
	path := t.TempDir() + "/pty-input"
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	shell := &PTYShell{ptyFile: file, agentCancel: func() {}}

	shell.forwardInterrupt()

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 0 {
		t.Fatalf("active AI query forwarded %q to shell", data)
	}
}

func TestForwardInterruptQueuesForPOSIXLineRouter(t *testing.T) {
	path := t.TempDir() + "/pty-input"
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	wakeR, wakeW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = wakeR.Close() }()
	defer func() { _ = wakeW.Close() }()
	shell := &PTYShell{
		ptyFile:     file,
		adapter:     &POSIXAdapter{Path: "sh"},
		interruptCh: make(chan struct{}, 1),
		wakeW:       wakeW,
	}

	shell.forwardInterrupt()

	if len(shell.interruptCh) != 1 {
		t.Fatal("Ctrl+C was not queued for the POSIX input router")
	}
	wake := make([]byte, 1)
	if _, err := wakeR.Read(wake); err != nil {
		t.Fatalf("wake pipe was not signaled: %v", err)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 0 {
		t.Fatalf("POSIX Ctrl+C bypassed the input router: %q", data)
	}
}

func TestProcessInterruptResetsPOSIXInput(t *testing.T) {
	path := t.TempDir() + "/pty-input"
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	shell := &PTYShell{ptyFile: file, interruptCh: make(chan struct{}, 1)}
	line := posixLine{buf: []byte(":he"), intercept: true}
	shell.interruptCh <- struct{}{}

	if !shell.processInterrupt(&line) {
		t.Fatal("queued interrupt was not processed")
	}
	if len(line.buf) != 0 || line.intercept || line.passthrough {
		t.Fatalf("POSIX input state was not reset: %+v", line)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string([]byte{interruptChar}) {
		t.Fatalf("PTY input = %q, want Ctrl+C", data)
	}
}
