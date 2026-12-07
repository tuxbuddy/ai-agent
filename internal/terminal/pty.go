package terminal

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"

	"github.com/tuxbuddy/tuxai-agent/pkg/logger"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/creack/pty"
)

// ErrBashNotFound is returned when bash is not found on the system
var ErrBashNotFound = errors.New("bash not found: this application requires bash to run")

// Package-level logger for terminal module
var log *logger.Logger

// SetLogger sets the package-level logger
func SetLogger(l *logger.Logger) {
	if l != nil {
		log = l.WithModule("terminal")
	}
}

// logDebug logs a debug message if logger is set
func logDebug(format string, args ...interface{}) {
	if log != nil {
		log.Debug(format, args...)
	}
}

// logWarn logs a warning message if logger is set
func logWarn(format string, args ...interface{}) {
	if log != nil {
		log.Warn(format, args...)
	}
}

// logError logs an error message if logger is set
func logError(format string, args ...interface{}) {
	if log != nil {
		log.Error(format, args...)
	}
}

// PTY wraps the pseudo-terminal functionality
type PTY struct {
	File     *os.File
	Cmd      *exec.Cmd
	Emulator *TerminalEmulator
}

// PtyOutputMsg represents output from the PTY
type PtyOutputMsg string

// New creates a new PTY instance with bash shell
// Returns ErrBashNotFound if bash is not available on the system
func New() (*PTY, error) {
	// Find bash - try common paths
	bashPath, err := findBash()
	if err != nil {
		logError("Failed to find bash: %v", err)
		return nil, ErrBashNotFound
	}

	logDebug("Creating PTY with bash: %s", bashPath)

	// Use -l (login) flag to make it clear this is a local interactive session
	cmd := exec.Command(bashPath, "-l")
	// Set proper TERM to enable ANSI control sequences
	cmd.Env = append(os.Environ(),
		"TERM=xterm-256color", // Enable full terminal control sequences
	)

	ptyFile, err := pty.Start(cmd)
	if err != nil {
		logError("Failed to start PTY: %v", err)
		return nil, fmt.Errorf("failed to start PTY: %w", err)
	}
	logDebug("PTY started successfully, fd=%d", ptyFile.Fd())

	// NOTE: We do NOT modify the PTY's termios settings here.
	// The shell will use its default settings (ECHO, ICANON enabled).
	// Full-screen programs (vim, top) will set their own terminal modes.
	// REPL programs (python, node) rely on the default PTY echo.
	//
	// Previously we tried to force ICANON mode which caused issues:
	// - Output was line-buffered, delaying hook signals
	// - Commands like 'ls' had their output not displayed properly
	logDebug("PTY using default terminal settings (shell will configure as needed)")

	// Set initial PTY window size
	winSize := &pty.Winsize{
		Rows: 24,
		Cols: 80,
	}
	if err := pty.Setsize(ptyFile, winSize); err != nil {
		logWarn("Failed to set PTY size: %v", err)
	} else {
		logDebug("PTY window size set: %dx%d", winSize.Cols, winSize.Rows)
	}

	// Create terminal emulator
	emulator := NewTerminalEmulator(int(winSize.Cols), int(winSize.Rows))
	logDebug("Terminal emulator created: %dx%d", winSize.Cols, winSize.Rows)

	return &PTY{
		File:     ptyFile,
		Cmd:      cmd,
		Emulator: emulator,
	}, nil
}

// findBash finds the bash executable on the system
func findBash() (string, error) {
	// Common paths for bash
	bashPaths := []string{
		"/bin/bash",
		"/usr/bin/bash",
		"/usr/local/bin/bash",
	}

	for _, path := range bashPaths {
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}

	// Try to find bash using exec.LookPath as fallback
	if path, err := exec.LookPath("bash"); err == nil {
		return path, nil
	}

	return "", ErrBashNotFound
}

// Write writes data to the PTY
func (p *PTY) Write(data []byte) (int, error) {
	return p.File.Write(data)
}

// Resize resizes the PTY window and the terminal emulator
func (p *PTY) Resize(rows, cols uint16) error {
	winSize := &pty.Winsize{
		Rows: rows,
		Cols: cols,
	}
	if err := pty.Setsize(p.File, winSize); err != nil {
		logError("Failed to resize PTY: %v", err)
		return err
	}

	// Also resize the terminal emulator
	if p.Emulator != nil {
		p.Emulator.Resize(int(cols), int(rows))
	}

	logDebug("PTY resized: %dx%d", cols, rows)
	return nil
}

// Close closes the PTY
func (p *PTY) Close() error {
	logDebug("Closing PTY")
	if p.File != nil {
		return p.File.Close()
	}
	return nil
}

// ListenPTY reads from PTY and preserves all output including control sequences
// Uses larger buffer for better performance and reduced syscall overhead
func ListenPTY(ptyFile *os.File) tea.Cmd {
	return func() tea.Msg {
		// Use larger buffer for better performance (16KB instead of 4KB)
		// This reduces the number of read syscalls and context switches
		buf := make([]byte, 16384)
		n, err := ptyFile.Read(buf)
		if err != nil {
			if err == io.EOF {
				logDebug("PTY EOF received")
				return PtyOutputMsg("")
			}
			logError("PTY read error: %v", err)
			return PtyOutputMsg(fmt.Sprintf("\r\nError: %v\r\n", err))
		}
		logDebug("PTY read %d bytes", n)
		return PtyOutputMsg(string(buf[:n]))
	}
}
