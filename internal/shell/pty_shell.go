package shell

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/oekit/pkg/stringx"

	"github.com/tuxbuddy/ai-agent/internal/agent"
	"github.com/tuxbuddy/ai-agent/internal/config"
	"github.com/tuxbuddy/ai-agent/internal/llm"
	"github.com/tuxbuddy/ai-agent/internal/memory"
	"github.com/tuxbuddy/ai-agent/internal/mode"
	"github.com/tuxbuddy/ai-agent/internal/platform"
	"github.com/tuxbuddy/ai-agent/internal/sandbox"
	"github.com/tuxbuddy/ai-agent/internal/session"
	"github.com/tuxbuddy/ai-agent/internal/skills"
	"github.com/tuxbuddy/ai-agent/internal/tools"

	"github.com/creack/pty"
	"github.com/mattn/go-runewidth"
	"golang.org/x/sys/unix"

	"github.com/oekit/concurrency/async"
)

// PTYShell is the PTY-delegated shell that spawns the user's real shell
// inside a PTY and only intercepts AI commands via OSC 777 sequences.
// All ":" prefixed input is treated as AI consultation at the shell level;
// there is no separate "chat mode" — AI interaction happens inline.
type PTYShell struct {
	inventory *mode.ManageClient // only set for a model-free personal terminal
	// Shell configuration
	shellPath  string
	configPath string
	adapter    ShellAdapter

	// PTY
	ptyFile *os.File
	cmd     *os.Process

	// AI agent
	agent               *agent.SmartOpsAgent
	agentCancel         context.CancelFunc
	confirmationHandler *agent.AsyncConfirmationHandler
	activeRenderer      *StreamRenderer

	// Session management
	sessionManager *session.Manager

	// Shared stdin reader for confirmation prompts.
	// A single bufio.Reader avoids losing bytes buffered by a previous reader,
	// and pendingRead lets us drain a goroutine that was orphaned by a timeout.
	stdinReader *bufio.Reader
	pendingRead <-chan readLineResult

	// stdinPaused controls whether the stdin→PTY forwarder should discard input.
	// When an AI query (including confirmation prompts) is active, stdin forwarding
	// is paused so keystrokes don't leak into the underlying shell.
	stdinPaused  chan struct{} // closed = paused; re-created on resume
	stdinResumed chan struct{} // closed when stdin forwarding should resume
	stdinPauseMu sync.Mutex    // protects stdinPaused and stdinResumed
	interruptCh  chan struct{} // wakes the POSIX input router for Ctrl+C
	// wakePipe is used to interrupt the poll(2) call in forwardStdinToPTY
	// when pausing stdin forwarding. wakeR is the read end; wakeW is the write end.
	wakeR *os.File
	wakeW *os.File

	// Synchronization
	mu          sync.Mutex
	saveMu      sync.Mutex     // protects saveSession from concurrent goroutine calls
	saveWG      sync.WaitGroup // tracks in-flight async saveSession goroutines so cleanup() can wait for them
	cleanupOnce sync.Once      // ensures cleanup runs exactly once across Close + Run's defer + signal handler
	done        chan struct{}

	// State for POSIX mode line buffering
	posixLineBuffer []byte
}

// NewPTYShell creates a new PTY-delegated shell.
func NewPTYShell(configPath string, shellOverride string) (*PTYShell, error) {
	return NewPTYShellWithManage(configPath, shellOverride, nil)
}

// NewPTYShellWithManage attaches the caller's per-terminal Manage client.
func NewPTYShellWithManage(configPath string, shellOverride string, sessionClient *mode.ManageClient) (*PTYShell, error) {
	shellPath := detectShell(shellOverride)

	wakeR, wakeW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("failed to create wake pipe: %w", err)
	}

	s := &PTYShell{
		shellPath:   shellPath,
		configPath:  configPath,
		adapter:     NewShellAdapter(shellPath),
		interruptCh: make(chan struct{}, 4),
		done:        make(chan struct{}),
		wakeR:       wakeR,
		wakeW:       wakeW,
	}

	// Initialize session manager
	sm, err := session.NewManager("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s[!] Failed to init session manager: %v%s\n", colorYellow, err, colorReset)
	} else {
		s.sessionManager = sm
		sm.NewSession() // start a fresh session
	}

	// A model-free hybrid terminal can still query its own Manage inventory.
	// Avoid constructing LLM, MCP, SSH and skill runtimes in this case.
	if sessionClient != nil {
		cfg, err := config.LoadConfig(configPath)
		if err == nil {
			r, err := cfg.ResolveMode()
			if err == nil && r.Mode == mode.ModeHybrid && len(cfg.Providers) == 0 && cfg.ActiveProvider == "" && strings.TrimRight(r.Manage.BaseURL, "/") == sessionClient.BaseURL() {
				s.inventory = sessionClient
				fmt.Fprintln(os.Stderr, "当前未配置模型，可使用 :hosts 查询主机和本地 Shell。")
				return s, nil
			}
		}
	}
	// Initialize AI agent (non-fatal for regular, local sessions).
	s.initAgent(configPath, sessionClient)
	if sessionClient != nil && s.agent == nil {
		s.Close()
		return nil, fmt.Errorf("failed to initialize Manage session")
	}

	return s, nil
}

// Run starts the PTY shell main loop.
func (s *PTYShell) Run() error {
	// Print welcome banner
	s.printWelcome()

	// Build the shell command via adapter
	cmd, err := s.adapter.BuildCommand()
	if err != nil {
		return fmt.Errorf("failed to build shell command: %w", err)
	}

	// Start the shell in a PTY
	ptyFile, err := pty.Start(cmd)
	if err != nil {
		return fmt.Errorf("failed to start PTY: %w", err)
	}
	s.ptyFile = ptyFile
	s.cmd = cmd.Process

	defer s.cleanup()

	// Set stdin terminal to "PTY proxy" mode:
	// - Disable ECHO (child shell handles echoing via PTY)
	// - Disable ICANON (pass input byte-by-byte, not line-buffered)
	// - Keep OPOST enabled (so \n from PTY output is converted to \r\n on stdout)
	// - Keep ISIG enabled; Run's SIGINT handler forwards Ctrl+C into the PTY
	fd := int(os.Stdin.Fd())
	oldTermios, err := unix.IoctlGetTermios(fd, ioctlReadTermios)
	if err != nil {
		return fmt.Errorf("failed to get terminal attributes: %w", err)
	}
	defer unix.IoctlSetTermios(fd, ioctlWriteTermios, oldTermios)

	newTermios := *oldTermios
	// Input: disable echo and canonical mode
	newTermios.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON
	// Input: keep ISIG. The foreground process is this proxy, so its SIGINT
	// handler must translate Ctrl+C back into input on the inner PTY.
	// Output: keep OPOST so \n → \r\n translation works for stdout
	// Set minimum bytes to read = 1, timeout = 0
	newTermios.Cc[unix.VMIN] = 1
	newTermios.Cc[unix.VTIME] = 0
	if err := unix.IoctlSetTermios(fd, ioctlWriteTermios, &newTermios); err != nil {
		return fmt.Errorf("failed to set terminal attributes: %w", err)
	}

	// Set initial PTY size from current terminal
	s.syncTerminalSize()

	// Handle SIGWINCH for terminal resize
	go s.handleResize()

	// Handle SIGTERM / SIGHUP so that container stops, `kill <pid>`,
	// and terminal-window-closed events all get a chance to flush the
	// in-memory conversation to disk before the process dies.
	termSig := make(chan os.Signal, 1)
	signal.Notify(termSig, syscall.SIGTERM, syscall.SIGHUP)
	async.GoSafe(func() {
		sig, ok := <-termSig
		if !ok {
			return
		}
		// Persist + tear down. cleanup is idempotent (sync.Once), so
		// it's safe even though the deferred cleanup in Run will also
		// fire when cmd.Process.Wait() returns.
		fmt.Fprintf(os.Stderr, "\n%s[!] Received %s, saving session and shutting down...%s\n",
			colorYellow, sig, colorReset)
		s.cleanup()
		s.hangupShell()
	})
	defer signal.Stop(termSig)

	// With ISIG enabled on the outer terminal, Ctrl+C is consumed by the
	// kernel and delivered only to this foreground process group. The inner
	// shell runs in its own session and never sees that signal. Translate it
	// back into the Ctrl+C byte on the PTY master so the inner line discipline
	// delivers SIGINT to its own foreground job and echoes ^C normally. AI
	// queries keep the signal for chat_mode.go's cancel/force-cancel handler.
	interruptSig := make(chan os.Signal, 4)
	signal.Notify(interruptSig, syscall.SIGINT)
	async.GoSafe(func() {
		for {
			select {
			case <-interruptSig:
				s.forwardInterrupt()
			case <-s.done:
				return
			}
		}
	})
	defer signal.Stop(interruptSig)

	// Start bidirectional IO
	go s.forwardPTYOutput(int32(ptyFile.Fd()))
	go s.forwardStdinToPTY()

	// Wait for the shell process to exit
	_, err = cmd.Process.Wait()

	close(s.done)
	return err
}

// Close cleans up all resources.
func (s *PTYShell) Close() {
	s.cleanup()
}

func (s *PTYShell) cleanup() {
	// Idempotent: cleanup may be triggered from defer s.Close() in main,
	// from defer s.cleanup() in Run, AND from a signal handler — all
	// three paths can fire on the same exit. Running the body more than
	// once would double-close pipes / files (panic) and double-flush
	// the session (harmless but noisy).
	s.cleanupOnce.Do(s.doCleanup)
}

// shutdownGracePeriod bounds how long cleanup will wait for in-flight
// saveSession / memory-extraction goroutines to finish before forcibly
// proceeding with shutdown. We prefer eventual exit over a hung
// process if (e.g.) the LLM endpoint is unreachable.
const shutdownGracePeriod = 5 * time.Second

// shellExitGrace bounds how long the signal path waits for the shell to
// leave on its own once cleanup has closed the PTY master. The terminal
// Job allows two seconds before SIGKILL, so this has to stay shorter.
var shellExitGrace = time.Second

// hangupShell makes cmd.Process.Wait() return after cleanup closed the PTY
// master. The kernel hangup alone reaches ordinary shells, but interactive
// bash, zsh and busybox ash ignore SIGTERM, so follow up with SIGHUP and,
// past the grace period, kill the shell. Before this, the process outlived
// its terminal on SIGTERM, SIGHUP and window close.
func (s *PTYShell) hangupShell() {
	if s.cmd == nil {
		return
	}
	_ = s.cmd.Signal(syscall.SIGHUP)
	time.AfterFunc(shellExitGrace, func() { _ = s.cmd.Kill() })
}

func (s *PTYShell) doCleanup() {
	// 1. Persist the current conversation FIRST, while the agent and
	//    session manager are still wired up. This is the last
	//    opportunity to save the user's most recent turn before
	//    SIGTERM / hangup / exit terminates the process. Errors are
	//    surfaced to the user inside persistSession.
	if s.sessionManager != nil && s.agent != nil {
		_ = s.persistSession()
	}

	// 2. Wait (briefly) for any background save / memory-extraction
	//    goroutines spawned during the last turn to finish. Without
	//    this, `exit` immediately after a chat turn races with the
	//    `go s.saveSession()` in chat_mode.go and the goroutine gets
	//    killed mid-write.
	done := make(chan struct{})
	async.GoSafe(func() {
		s.saveWG.Wait()
		close(done)
	})
	select {
	case <-done:
	case <-time.After(shutdownGracePeriod):
		// Background save still in flight — proceed with shutdown
		// anyway so we don't hang the user's terminal.
		fmt.Fprintf(os.Stderr, "%s[!] Background save did not finish within %s; exiting anyway%s\n",
			colorYellow, shutdownGracePeriod, colorReset)
	}

	// 3. Now tear down resources.
	if s.ptyFile != nil {
		s.ptyFile.Close()
	}
	if s.wakeR != nil {
		s.wakeR.Close()
	}
	if s.wakeW != nil {
		s.wakeW.Close()
	}
	if s.adapter != nil {
		s.adapter.Cleanup()
	}
	if s.agent != nil {
		s.agent.Close()
	}
	if s.sessionManager != nil {
		// Already persisted above; Close() is a defensive no-op for
		// empty sessions.
		_ = s.sessionManager.Close()
	}
}

// --- Stdin pause/resume for AI interactions ---

// pauseStdinForward signals the stdin→PTY forwarder to stop forwarding input.
// It uses a pipe to wake up the poll(2) call so the forwarder can notice
// the pause immediately, even if it's blocked waiting for stdin.
func (s *PTYShell) pauseStdinForward() {
	s.stdinPauseMu.Lock()
	defer s.stdinPauseMu.Unlock()
	if s.stdinPaused != nil {
		return // already paused
	}
	s.stdinPaused = make(chan struct{})
	close(s.stdinPaused) // mark as paused
	s.stdinResumed = make(chan struct{})
	// Wake the poll(2) in the forwarder by writing to the pipe.
	s.wakeW.Write([]byte{1})
}

// resumeStdinForward allows the stdin→PTY forwarder to resume forwarding input.
func (s *PTYShell) resumeStdinForward() {
	s.stdinPauseMu.Lock()
	defer s.stdinPauseMu.Unlock()
	if s.stdinPaused == nil {
		return // not paused
	}
	s.stdinPaused = nil
	close(s.stdinResumed)
	s.stdinResumed = nil
}

// waitForResume blocks until stdin forwarding is resumed.
// Returns the resume channel that the forwarder should wait on, or nil if not paused.
func (s *PTYShell) getResumeChannel() <-chan struct{} {
	s.stdinPauseMu.Lock()
	defer s.stdinPauseMu.Unlock()
	return s.stdinResumed
}

// isStdinPaused returns whether stdin forwarding is currently paused.
func (s *PTYShell) isStdinPaused() bool {
	s.stdinPauseMu.Lock()
	defer s.stdinPauseMu.Unlock()
	return s.stdinPaused != nil
}

// pollStdin uses poll(2) to wait for stdin to be readable, while also
// watching the wake pipe for pause signals. Returns true if stdin is readable,
// false if the wake pipe was signaled (pause requested) or an error occurred.
func (s *PTYShell) pollStdin() bool {
	stdinFd := int32(os.Stdin.Fd())
	wakeFd := int32(s.wakeR.Fd())

	fds := []unix.PollFd{
		{Fd: stdinFd, Events: unix.POLLIN},
		{Fd: wakeFd, Events: unix.POLLIN},
	}

	for {
		n, err := unix.Poll(fds, -1) // block until one fd is ready
		if err != nil {
			if err == unix.EINTR {
				continue // retry on signal interrupt
			}
			return false
		}
		if n <= 0 {
			continue
		}

		// Check if wake pipe was signaled (pause request)
		if fds[1].Revents&unix.POLLIN != 0 {
			// Drain the wake byte
			var drain [1]byte
			s.wakeR.Read(drain[:])
			return false
		}

		// A hung-up or failed stdin counts as readable: Read reports the end.
		if fds[0].Revents&(unix.POLLIN|unix.POLLHUP|unix.POLLERR|unix.POLLNVAL) != 0 {
			return true
		}
	}
}

// eofChar is Ctrl-D, forwarded to the PTY when terminal input ends.
const eofChar = byte(0x04)

// interruptChar is Ctrl-C, forwarded into the inner PTY when the outer
// terminal turns a keypress into SIGINT for this proxy process.
const interruptChar = byte(0x03)

// endOfInput runs when stdin can no longer deliver input. An interactive
// shell finishes the command in flight and exits at the next prompt, which
// ends the session the way typing exit does. Without this the process idled
// forever once its terminal went away without a SIGHUP, such as a closed
// exec stream or a pipe that reached EOF.
func (s *PTYShell) endOfInput() {
	s.writeToPTY([]byte{eofChar})
}

// --- IO Forwarding ---

// forwardPTYOutput reads from the PTY and writes to stdout, intercepting
// OSC 777 sequences for AI command handling. fd is the master descriptor,
// which the caller captures before starting this goroutine: Fd() switches
// the file to blocking mode and must not overlap Close().
func (s *PTYShell) forwardPTYOutput(fd int32) {
	buf := make([]byte, 16384)
	// Poll before every read and never idle inside Read. File.Close only
	// releases the descriptor once in-flight I/O returns, and the shell only
	// sees the hangup once the descriptor is really closed. A reader parked in
	// Read therefore waits for the shell while cleanup waits for the reader,
	// and Wait() never returns.
	fds := []unix.PollFd{{Fd: fd, Events: unix.POLLIN}}
	for {
		select {
		case <-s.done:
			return
		default:
		}

		// The bounded wait also notices a descriptor that was closed and
		// handed to something else.
		if _, err := unix.Poll(fds, 250); err != nil {
			if err == unix.EINTR {
				continue
			}
			return
		}
		if fds[0].Revents&unix.POLLNVAL != 0 {
			return
		}
		if fds[0].Revents&(unix.POLLIN|unix.POLLHUP|unix.POLLERR) == 0 {
			continue
		}

		n, err := s.ptyFile.Read(buf)
		if err != nil {
			return
		}
		if n == 0 {
			if fds[0].Revents&(unix.POLLHUP|unix.POLLERR) != 0 {
				return
			}
			continue
		}

		data := buf[:n]

		// Check for OSC 777 sequences
		if findOSC777(data) >= 0 {
			events, cleaned := extractOSCEvents(data)

			// Write non-OSC data to stdout
			if len(cleaned) > 0 {
				os.Stdout.Write(cleaned)
			}

			// Handle OSC events
			for _, event := range events {
				s.handleOSCEvent(event)
			}
		} else {
			// Fast path: no OSC sequences, write directly
			os.Stdout.Write(data)
		}
	}
}

// forwardStdinToPTY reads from stdin and writes to the PTY.
// For POSIX shells, it performs line-buffered interception.
// Uses poll(2) so that stdin reads can be interrupted when pausing.
func (s *PTYShell) forwardStdinToPTY() {
	if s.adapter.InjectMethod() == InjectViaStdin {
		// POSIX mode: line-buffered interception in Go
		s.forwardStdinPOSIX()
		return
	}

	// Normal mode: direct forwarding
	buf := make([]byte, 4096)
	for {
		select {
		case <-s.done:
			return
		default:
		}

		// Wait until stdin is readable via poll(2). If the wake pipe fires
		// (pause requested), pollStdin returns false and we block until resumed.
		if !s.pollStdin() {
			resumeCh := s.getResumeChannel()
			if resumeCh == nil {
				continue
			}
			select {
			case <-resumeCh:
				continue
			case <-s.done:
				return
			}
		}

		n, err := os.Stdin.Read(buf)
		if err != nil {
			s.endOfInput()
			return
		}
		if n == 0 {
			continue
		}

		// Double-check pause state after read (narrow race window)
		if s.isStdinPaused() {
			continue
		}

		data := buf[:n]

		s.ptyFile.Write(data)
	}
}

// forwardStdinPOSIX performs line-buffered stdin forwarding for POSIX shells.
// It reads character by character to detect : and agent-binary prefixes.
// Uses poll(2) so that stdin reads can be interrupted when pausing.
func (s *PTYShell) forwardStdinPOSIX() {
	buf := make([]byte, 1)
	var line posixLine

	for {
		select {
		case <-s.done:
			return
		default:
		}
		if s.processInterrupt(&line) {
			continue
		}

		// Wait until stdin is readable via poll(2). If the wake pipe fires
		// (pause requested), pollStdin returns false and we block until resumed.
		if !s.pollStdin() {
			if s.processInterrupt(&line) {
				continue
			}
			resumeCh := s.getResumeChannel()
			if resumeCh == nil {
				continue
			}
			select {
			case <-resumeCh:
				continue
			case <-s.done:
				return
			}
		}

		n, err := os.Stdin.Read(buf)
		if err != nil || n == 0 {
			s.endOfInput()
			return
		}

		// Double-check pause state after read (narrow race window)
		if s.isStdinPaused() {
			continue
		}

		forward, echo, raw := line.route(buf[0])
		if len(forward) != 0 {
			s.ptyFile.Write(forward)
		}
		if echo != "" {
			_, _ = fmt.Fprint(os.Stdout, echo)
		}
		if raw != "" {
			cmd, args, prefixed := ParseAiCommandWithPrefix(raw)
			s.handleAiCommand(cmd, args, prefixed)
		}
	}
}

// writeToPTY writes data to the PTY.
func (s *PTYShell) writeToPTY(data []byte) {
	if s.ptyFile != nil {
		s.ptyFile.Write(data)
	}
}

// forwardInterrupt translates SIGINT received by the outer terminal into
// Ctrl+C for the PTY-owned shell. During an AI query the same signal is
// handled by chat_mode.go, which cancels the turn instead of interrupting the
// underlying shell.
func (s *PTYShell) forwardInterrupt() {
	s.mu.Lock()
	aiQueryActive := s.agentCancel != nil
	s.mu.Unlock()
	if aiQueryActive {
		return
	}
	if s.adapter != nil && s.adapter.InjectMethod() == InjectViaStdin {
		select {
		case s.interruptCh <- struct{}{}:
		default:
		}
		if s.wakeW != nil {
			_, _ = s.wakeW.Write([]byte{1})
		}
		return
	}
	s.writeToPTY([]byte{interruptChar})
}

func (s *PTYShell) processInterrupt(line *posixLine) bool {
	select {
	case <-s.interruptCh:
		forward, echo, _ := line.route(interruptChar)
		if len(forward) != 0 {
			s.writeToPTY(forward)
		}
		if echo != "" {
			_, _ = fmt.Fprint(os.Stdout, echo)
		}
		return true
	default:
		return false
	}
}

// --- OSC Event Handling ---

// handleOSCEvent processes an OSC 777 event from the shell.
func (s *PTYShell) handleOSCEvent(event *oscEvent) {
	switch event.Type {
	case oscTypeAiCmd:
		cmd, args, colonPrefixed := ParseAiCommandWithPrefix(event.Payload)
		s.handleAiCommand(cmd, args, colonPrefixed)

	case oscTypePreexec:
		// Could be used for command tracking in the future

	case oscTypePrecmd:
		// Could be used for exit code tracking in the future
	}
}

// handleAiCommand dispatches a parsed agent command.
//
// Known sub-commands (help, config, mcp, etc.) are handled directly.
//
// Anything that is not a known sub-command is treated as a natural-language
// question and forwarded to the AI, regardless of whether the user used the
// `:` prefix or the `<binary> <free text>` form. This matches the documented
// behaviour where both `:<question>` and `<binary> <question>` consult the AI
// (see showHelp). The colonPrefixed flag is retained for callers/future use
// but no longer changes dispatch.
func (s *PTYShell) handleAiCommand(cmd, args string, colonPrefixed bool) {
	_ = colonPrefixed

	switch cmd {
	case "help":
		s.showHelp()

	case "config":
		s.handleConfigCommand()

	case "mcp":
		// parts[0] is the command name ("mcp"); parts[1] is the subcommand
		// (e.g. "list"/"refresh"), matching handleMCPCommand's switch parts[1].
		// Previously this prefixed ":mcp", leaving parts[0]=":mcp" which was
		// inconsistent with the "mcp" command name and would break any future
		// refactor that reads parts[0].
		parts := strings.Fields("mcp " + args)
		s.handleMCPCommand(parts)

	case "context":
		parts := strings.Fields(args)
		s.handleContextCommand(parts)

	case "new":
		s.handleNewSession()

	case "history":
		s.handleHistoryCommand(args)

	case "hosts":
		s.handleHosts(args)

	case "skills", "skill":
		parts := strings.Fields(args)
		s.handleSkillsCommand(parts)

	default:
		// Unknown verb: forward as an AI query (works for both `:<question>`
		// and `<binary> <free text>`).
		query := cmd
		if args != "" {
			query = cmd + " " + args
		}
		s.handleAIQuery(query)
	}
}

// --- Terminal Resize ---

func (s *PTYShell) handleResize() {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGWINCH)
	defer signal.Stop(sigCh)

	for {
		select {
		case <-s.done:
			return
		case <-sigCh:
			s.syncTerminalSize()
		}
	}
}

func (s *PTYShell) syncTerminalSize() {
	if s.ptyFile == nil {
		return
	}
	// Get current terminal size
	rows, cols, err := pty.Getsize(os.Stdin)
	if err != nil {
		return
	}
	pty.Setsize(s.ptyFile, &pty.Winsize{
		Rows: uint16(rows),
		Cols: uint16(cols),
	})
}

// --- Agent Initialization ---

func (s *PTYShell) initAgent(configPath string, sessionClient *mode.ManageClient) {
	if configPath == "" {
		fmt.Fprintf(os.Stderr, "%s[!] No config path specified, AI features disabled%s\n", colorYellow, colorReset)
		return
	}

	ag, err := agent.NewSmartOpsAgentWithManage(configPath, sessionClient)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s[!] Failed to initialize AI agent: %v%s\n", colorYellow, err, colorReset)
		fmt.Fprintf(os.Stderr, "%s  AI features will be unavailable. Check config: %s%s\n", colorGray, configPath, colorReset)
		return
	}

	s.agent = ag

	// Setup confirmation handler
	s.confirmationHandler = agent.NewAsyncConfirmationHandler(func(req agent.ConfirmationRequest) agent.ConfirmationResponse {
		resp := s.handleConfirmation(req)
		if err := s.confirmationHandler.Respond(req.ID, resp); err != nil {
			// Request already timed out or was cancelled — don't show error to user,
			// handleConfirmation already informed them.
			return resp
		}
		return resp
	})
	s.agent.SetConfirmationHandler(s.confirmationHandler)

	// Security pipeline wiring:
	//
	// Post Phase-4 (B-option) there is only one pipeline — the 6-step flow
	// (readonly → rules → sandbox auto-allow → ask).
	// The old legacy RiskLevel × Threshold path was deleted along with
	// RiskAssessor. SecurityConfig.Mode and the env override are still
	// honoured for forward compatibility (config files from older
	// versions won't break), but they all resolve to "new" now.
	//
	// The pipeline's Step 5 (auto-allow when the command will be
	// sandboxed) is enabled only when a real sandbox backend (bwrap) is
	// actually active — otherwise "sandbox auto-allow" has no safety
	// meaning and we fall through to rule_ask / default_ask.
	policy := s.confirmationHandler.GetPolicy()
	hasRealSandbox := false
	if mgr := ag.GetSandboxManager(); mgr != nil && mgr.ActiveBackend() == sandbox.BackendBwrap {
		hasRealSandbox = true
	}

	var secCfg *config.SecurityConfig
	if c := ag.GetConfig(); c != nil {
		secCfg = c.Security
	}
	// Post Phase-4 there is no longer a "mode" to resolve — there is
	// exactly one pipeline. We stamp config.SecurityModeNew on every
	// audit record so downstream tooling still sees a stable field.

	// Install the JSONL permission-audit writer if the user configured
	// a path. Failures are logged and swallowed — audit logging must
	// not prevent the shell from starting.
	if secCfg != nil && secCfg.AuditLog != "" {
		if err := tools.SetPermissionAuditLog(secCfg.AuditLog, config.SecurityModeNew); err != nil {
			fmt.Fprintf(os.Stderr,
				"%s[!] permission audit log disabled: %v%s\n",
				colorYellow, err, colorReset)
		}
	}

	if hasRealSandbox {
		mgr := ag.GetSandboxManager()
		policy.AutoAllowIfSandboxed = secCfg.ResolveAutoAllowIfSandboxed()
		// Decouple sandbox.ShouldSandbox from the tools package to avoid
		// an import cycle: we inject a closure instead of a package dep.
		policy.SandboxDecider = func(command string) bool {
			return sandbox.ShouldSandbox(mgr, command).UseSandbox
		}
	}
	// else: no sandbox — leave AutoAllowIfSandboxed off and SandboxDecider
	// nil. The pipeline's Step 5 will be a no-op and every unknown command
	// reaches default_ask, which matches pre-refactor conservative UX.

	// Feed the workspace boundary to the bash write-op guard
	// (rm/mv/cp/rmdir/sed -i). With a non-empty root, destructive
	// writes outside the workspace do NOT receive sandbox auto-allow
	// and escalate to ask. With an empty root the guard still enforces
	// the hard dangerous-path list (/etc, /boot, $HOME, ...).
	workspaceRoot := secCfg.ResolveWorkspaceRoot()
	policy.WorkspaceRoot = workspaceRoot

	// Wire user + project permission rules into the policy so
	// Steps 2-4 of the bash pipeline (rule deny / allow / ask)
	// actually consult settings.json. Without this the persistent
	// "[a]lways" allow rules would be written but never read back.
	// projectRoot doubles as the workspace boundary above, so the
	// per-project settings file lives at
	// <workspaceRoot>/.<project_config_dir>/settings.json.
	agent.WirePolicyRules(policy, workspaceRoot)

	// Phase 5: the PTY shell no longer registers a SandboxConfirmFunc.
	// The sandbox now only wraps read-only commands (see tools.shouldWrapInSandbox),
	// so a genuine sandbox violation means something really tried to escape:
	// the right UX is to auto-deny and surface "[SANDBOX_DENIED] ..." to the
	// LLM so it can self-correct, not to pop a cryptic 4-option picker at the
	// user. builtin.go's `confirmFunc == nil` branch implements exactly that
	// behaviour. We intentionally leave the SandboxConfirmFunc extension
	// point on the Agent for future callers (e.g. a TUI) that may want a
	// richer dialog.

	// Initialize memory manager
	memoryCfg := memory.DefaultConfig()
	memoryMgr, memErr := memory.NewManager(memoryCfg)
	if memErr != nil {
		fmt.Fprintf(os.Stderr, "%s[!] Failed to initialize memory manager: %v%s\n", colorYellow, memErr, colorReset)
	} else {
		memoryLdr := memory.NewLoader(memoryMgr)
		ag.SetMemoryManager(memoryMgr, memoryLdr)
	}

	// Load MCP servers asynchronously.
	//
	// MCP servers can take several seconds to initialize (especially with
	// slow network / process spawn), and failures must NOT pop up on the
	// user's TTY — by the time the callback fires the user has almost
	// always started typing commands, and a "[!] MCP server 'x' failed"
	// line clobbering their prompt is extremely jarring.
	//
	// Instead we stay silent here: the agent layer already records
	// failures into initWarnings and the module log. Users can inspect
	// live MCP status (including per-server failure reason) via `:mcp`.
	s.agent.LoadMCPServersAsync(context.Background(), nil)

	// Show sandbox status to user
	if mgr := ag.GetSandboxManager(); mgr != nil {
		msg, isWarning := mgr.UserFriendlyStatus()
		if isWarning {
			fmt.Fprintf(os.Stderr, "%s[!] %s%s\n", colorYellow, msg, colorReset)
		} else {
			fmt.Fprintf(os.Stderr, "%s[✓] %s%s\n", colorGreen, msg, colorReset)
		}
	} else {
		fmt.Fprintf(os.Stderr, "%s[!] 安全沙箱: 未初始化，高危命令将被拒绝执行，低危只读命令将以无保护方式降级执行并记入审计%s\n", colorYellow, colorReset)
	}

	// 平台能力边界提示（issue #5）：沙箱相关能力缺失时显式告知用户
	// 「缺的是哪项平台能力」与后果，而不是静默降级。每个缺失能力一行
	// [UNSUPPORTED:name] 标记，与命令拒绝错误消息共用同一渲染。
	for _, name := range []string{
		platform.CapSandboxBwrap, platform.CapSandboxLandlock,
		platform.CapSandboxSeccomp, platform.CapFSBoundary,
	} {
		if marker := platform.FormatUnsupported(name); marker != "" {
			fmt.Fprintf(os.Stderr, "%s[!] %s%s\n", colorYellow, marker, colorReset)
		}
	}

	// Show init warnings.
	//
	// We deliberately skip "MCP" warnings here: MCP servers are loaded
	// asynchronously (see LoadMCPServersAsync above) so anything that
	// shows up with Component == "MCP" would race with the user's
	// prompt. Users can inspect MCP failures on demand via `:mcp`.
	for _, w := range ag.GetInitWarnings() {
		if w.Component == "MCP" {
			continue
		}
		if w.IsError {
			fmt.Fprintf(os.Stderr, "%s[x] [%s/%s] %s%s\n", colorRed, w.Component, w.Name, w.Message, colorReset)
		} else {
			fmt.Fprintf(os.Stderr, "%s[!] [%s/%s] %s%s\n", colorYellow, w.Component, w.Name, w.Message, colorReset)
		}
	}
}

// --- Command Handlers ---

func (s *PTYShell) showHelp() {
	bin := platform.BinaryName
	help := fmt.Sprintf(`
%s (PTY Mode) - AI-Enhanced Native Shell

Commands (':' prefix and '%s' prefix are equivalent):
  :help      / %s help       Show this help
  :new       / %s new        Start a new session
  :history   / %s history    List saved sessions
  :hosts [project [cluster [page]]]  List authorized Manage hosts without a model
  :history N / %s history N  Load session by number
  :mcp       / %s mcp        MCP tools management
  :skills    / %s skills     Skills management (list / on / off / reload)
  :config    / %s config     Configuration settings
  :context   / %s context    Conversation context management

Skills sub-commands:
  :skills                     List all available skills
  :skills <name>              Show skill details
  :skills on  <name>          Activate a skill
  :skills off <name>          Deactivate a skill
  :skills reload              Reload skills from disk

AI Consultation:
  :<question>                 Send any question to AI (e.g. :how to list files)
  %s <question>              Same via %s prefix (e.g. %s how to list files)

Your shell: %s (%s)
`,
		platform.AgentDescription,
		bin,
		bin, bin, bin, bin, bin, bin, bin, bin,
		bin, bin, bin,
		s.adapter.ShellName(), s.shellPath,
	)
	fmt.Println(help)
}

func (s *PTYShell) handleMCPCommand(parts []string) {
	if s.agent == nil {
		fmt.Printf("%s[x] AI agent not initialized%s\n", colorRed, colorReset)
		return
	}

	if len(parts) < 2 {
		s.showMCPStatus()
		return
	}

	switch parts[1] {
	case "list":
		s.showMCPStatus()

	case "refresh":
		fmt.Print("  Refreshing MCP tools...")
		if err := s.agent.RefreshMCPTools(context.Background()); err != nil {
			fmt.Printf(" %s[x] %v%s\n", colorRed, err, colorReset)
		} else {
			fmt.Printf(" %s[v] Done%s\n", colorGreen, colorReset)
		}

	default:
		fmt.Printf("  Unknown MCP command: %s\n", parts[1])
	}
}

func (s *PTYShell) showMCPStatus() {
	cfg := s.agent.GetConfig()
	mcpManager := s.agent.GetMCPManager()

	// Build set of connected server names
	connectedServers := make(map[string]bool)
	if mcpManager != nil {
		for _, name := range mcpManager.ListServers() {
			connectedServers[name] = true
		}
	}

	// Collect MCP-related init warnings (populated asynchronously by
	// LoadMCPServersAsync). Keyed by server name so we can show the
	// failure reason inline next to the "(disconnected)" label.
	mcpErrors := make(map[string]string)
	for _, w := range s.agent.GetInitWarnings() {
		if w.Component == "MCP" && w.IsError {
			mcpErrors[w.Name] = w.Message
		}
	}

	// Group MCP tools by server name
	agentTools := s.agent.GetTools()
	mcpToolsByServer := make(map[string][]toolInfo)
	mcpToolCount := 0
	for _, t := range agentTools {
		parts := strings.SplitN(t.Name, "__", 3)
		if len(parts) == 3 && parts[0] == "mcp" {
			mcpToolsByServer[parts[1]] = append(mcpToolsByServer[parts[1]], toolInfo{name: parts[2], desc: t.Description})
			mcpToolCount++
		}
	}

	fmt.Println()
	fmt.Printf("%s MCP Servers & Tools%s\n", colorBold, colorReset)
	fmt.Printf("%s─────────────────────────────────────────%s\n", colorGray, colorReset)

	failedCount := 0
	if cfg != nil {
		for _, serverCfg := range cfg.MCPServers {
			if serverCfg.Disabled {
				fmt.Printf("\n  %s⊘ %s%s %s(disabled)%s\n", colorGray, serverCfg.Name, colorReset, colorGray, colorReset)
				continue
			}

			connected := connectedServers[serverCfg.Name]
			serverTools := mcpToolsByServer[serverCfg.Name]

			if connected {
				fmt.Printf("\n  %s● %s%s%s %s(%d tools)%s\n", colorGreen, colorBold, serverCfg.Name, colorReset, colorGray, len(serverTools), colorReset)
			} else {
				// Prefer the concrete failure reason when available;
				// otherwise the server may still be connecting.
				if reason, ok := mcpErrors[serverCfg.Name]; ok {
					failedCount++
					shortReason := truncateReason(reason, 80)
					fmt.Printf("\n  %s○ %s%s %s(failed: %s)%s\n",
						colorRed, serverCfg.Name, colorReset,
						colorRed, shortReason, colorReset)
				} else {
					fmt.Printf("\n  %s○ %s%s %s(connecting…)%s\n",
						colorYellow, serverCfg.Name, colorReset,
						colorYellow, colorReset)
				}
				continue
			}

			for _, tool := range serverTools {
				desc := tool.desc
				if len(desc) > 60 {
					desc = desc[:57] + "..."
				}
				fmt.Printf("    %s•%s %-28s %s%s%s\n", colorCyan, colorReset, tool.name, colorGray, desc, colorReset)
			}
		}
	}

	fmt.Printf("\n%s─────────────────────────────────────────%s\n", colorGray, colorReset)
	totalServers := 0
	if cfg != nil {
		totalServers = len(cfg.MCPServers)
	}
	fmt.Printf("  %sTotal: %d servers, %d tools%s\n", colorGray, totalServers, mcpToolCount, colorReset)
	if failedCount > 0 {
		fmt.Printf("  %s%d server(s) failed — see reason above%s\n", colorRed, failedCount, colorReset)
	}
	fmt.Printf("  %s:mcp refresh — reload MCP tools%s\n\n", colorGray, colorReset)
}

type toolInfo struct {
	name string
	desc string
}

// truncateReason shortens an error string for display inside the :mcp
// status panel: newlines are collapsed to " / " and the result is
// truncated with an ellipsis if it exceeds max runes. Errors coming
// from stdio MCP servers can be multi-line (initialize handshake +
// stderr tail), which would otherwise corrupt the panel layout.
func truncateReason(s string, max int) string {
	s = strings.TrimSpace(s)
	// Collapse any newline / CR sequences into a single separator.
	s = strings.ReplaceAll(s, "\r\n", " / ")
	s = strings.ReplaceAll(s, "\n", " / ")
	s = strings.ReplaceAll(s, "\r", " / ")
	// Collapse runs of whitespace.
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	if max > 3 {
		if out, truncated := stringx.TruncRunes(s, max-3); truncated {
			return out + "..."
		}
	}
	return s
}

func (s *PTYShell) handleConfigCommand() {
	fmt.Println("Configuration:")
	fmt.Printf("  Config file:       %s\n", s.configPath)
	fmt.Printf("  Shell:             %s (%s)\n", s.adapter.ShellName(), s.shellPath)

	if s.agent != nil {
		cfg := s.agent.GetConfig()
		fmt.Printf("  AI agent:          %s[v] initialized%s\n", colorGreen, colorReset)
		if cfg != nil {
			fmt.Printf("  LLM provider:      %s\n", cfg.ActiveProvider)
			if llmCfg, ok := cfg.Providers[cfg.ActiveProvider]; ok {
				fmt.Printf("  Model:             %s\n", llmCfg.Model)
			}
		}
		agentTools := s.agent.GetTools()
		fmt.Printf("  Tools:             %d registered\n", len(agentTools))
	} else {
		fmt.Printf("  AI agent:          %s[x] not initialized%s\n", colorRed, colorReset)
	}
}

// handleContextCommand implements the `:context` command. It takes no
// sub-commands: invoking it always dumps the full conversation transcript,
// in order, with full content (including tool calls and tool results).
func (s *PTYShell) handleContextCommand(parts []string) {
	// Any arguments are silently ignored — `:context` has no sub-commands.
	_ = parts

	if s.agent == nil {
		fmt.Printf("%s[x] AI agent not initialized%s\n", colorRed, colorReset)
		return
	}
	s.showContextFull()
}

// showContextFull dumps the conversation with tool calls merged into their
// originating assistant message. The transformation is:
//
//	#N [assistant] text + tool_calls     (original)
//	#N+1 [tool]    tool_results          (original, OpenAI wire format)
//	                                → collapsed into a single [assistant]
//	                                  block that shows, for each tool call,
//	                                  its matched response inline.
//
// This gives a cleaner view where "one complete tool invocation" (the
// model's call + the runtime's response) stays on a single numbered entry
// instead of being split across two messages.
//
// Conversation "turns" are additionally delimited by a prominent Turn
// header printed immediately before each real user message (role=user and
// no ToolResults payload), so it is easy to see where one round of user ⇄
// assistant ⇄ tool exchange ends and the next one begins.
func (s *PTYShell) showContextFull() {
	history := s.agent.GetHistory()
	if len(history) == 0 {
		fmt.Printf("  %s(no messages in context)%s\n", colorGray, colorReset)
		return
	}

	// Collect every tool-result payload by id so that an assistant message
	// can pull in its matching response(s) regardless of how the wire
	// format chose to package them.
	resultByID := make(map[string]interface{})
	consumed := make([]bool, len(history))
	for i := range history {
		if effectiveRole(&history[i]) != "tool" {
			continue
		}
		for _, r := range history[i].ToolResults {
			if m, ok := r.(map[string]interface{}); ok {
				if id, _ := m["id"].(string); id != "" {
					resultByID[id] = r
				}
			}
		}
	}

	fmt.Println()
	fmt.Printf("%s Conversation (%d messages)%s\n", colorBold, len(history), colorReset)

	turn := 0
	displayIdx := 0
	for i := range history {
		if consumed[i] {
			continue
		}
		msg := &history[i]
		role := effectiveRole(msg)

		// Print Turn header before each real user-input message.
		if role == "user" {
			turn++
			fmt.Println()
			fmt.Printf("%s═════════════════════════════════════════%s\n", colorYellow, colorReset)
			fmt.Printf("%s  Turn %d%s\n", colorBold+colorYellow, turn, colorReset)
			fmt.Printf("%s═════════════════════════════════════════%s\n", colorYellow, colorReset)
		}

		// For an assistant message with tool calls, absorb any following
		// tool-result messages whose ids match, so they render inline.
		var merged []interface{}
		if role == "assistant" && len(msg.ToolCalls) > 0 {
			wantIDs := make(map[string]bool)
			for _, c := range msg.ToolCalls {
				if m, ok := c.(map[string]interface{}); ok {
					if id, _ := m["id"].(string); id != "" {
						wantIDs[id] = true
					}
				}
			}
			for j := i + 1; j < len(history); j++ {
				if effectiveRole(&history[j]) != "tool" {
					break
				}
				matched := false
				for _, r := range history[j].ToolResults {
					if m, ok := r.(map[string]interface{}); ok {
						if id, _ := m["id"].(string); id != "" && wantIDs[id] {
							matched = true
							break
						}
					}
				}
				if !matched {
					break
				}
				merged = append(merged, history[j].ToolResults...)
				consumed[j] = true
			}
		}

		// If for any reason a tool-result message could not be attached to
		// an earlier assistant call (e.g. orphaned after history trim), it
		// is still rendered on its own so nothing is lost.
		displayIdx++
		s.printFullMessage(displayIdx, msg, role, merged, resultByID)
	}
	fmt.Printf("%s─────────────────────────────────────────%s\n\n", colorGray, colorReset)
}

// effectiveRole returns the semantic role of a message for display purposes.
// In OpenAI's wire format, tool results are delivered as messages with role
// "user" whose only meaningful payload is ToolResults. Those are NOT user
// input — they are tool output — so we re-label them as "tool" here.
func effectiveRole(msg *llm.Message) string {
	if msg.Role == "user" && len(msg.ToolResults) > 0 && strings.TrimSpace(msg.Content) == "" {
		return "tool"
	}
	return msg.Role
}

// printFullMessage renders a single message block. For assistant messages
// that carry tool calls, `mergedResults` holds the tool-result payloads
// pulled in from the following tool message(s) so that each tool call can
// be shown together with its response under one numbered entry. The
// `resultByID` fallback is consulted when `mergedResults` does not cover
// every call id (e.g. out-of-order history).
func (s *PTYShell) printFullMessage(
	index int,
	msg *llm.Message,
	role string,
	mergedResults []interface{},
	resultByID map[string]interface{},
) {
	fmt.Printf("%s─────────────────────────────────────────%s\n", colorGray, colorReset)
	fmt.Printf("  %s#%d%s %s[%s]%s\n",
		colorGray, index, colorReset,
		roleColor(role), role, colorReset)

	if strings.TrimSpace(msg.Content) != "" {
		fmt.Println()
		// Indent each line by two spaces for readability.
		for _, line := range strings.Split(msg.Content, "\n") {
			fmt.Printf("  %s\n", line)
		}
	}

	if len(msg.ToolCalls) > 0 {
		// Build a lookup for the merged results (this call's companions).
		localResults := make(map[string]interface{}, len(mergedResults))
		for _, r := range mergedResults {
			if m, ok := r.(map[string]interface{}); ok {
				if id, _ := m["id"].(string); id != "" {
					localResults[id] = r
				}
			}
		}

		fmt.Println()
		fmt.Printf("  %sTool invocations:%s\n", colorBold, colorReset)
		for j, raw := range msg.ToolCalls {
			name, args := extractToolCall(raw)
			id := ""
			if m, ok := raw.(map[string]interface{}); ok {
				id, _ = m["id"].(string)
			}
			fmt.Printf("    %s%d.%s %s%s%s\n", colorGray, j+1, colorReset, colorCyan, name, colorReset)
			if args != "" {
				fmt.Printf("       %sargs:%s %s\n", colorGray, colorReset, truncateReason(args, 200))
			}

			// Show matching response inline.
			var resp interface{}
			if r, ok := localResults[id]; ok {
				resp = r
			} else if r, ok := resultByID[id]; ok {
				resp = r
			}
			if resp != nil {
				_, body := extractToolResult(resp)
				if body == "" {
					body = "(empty)"
				}
				fmt.Printf("       %sresult:%s %s%s%s\n",
					colorGray, colorReset,
					colorGray, truncateReason(body, 400), colorReset)
			} else {
				fmt.Printf("       %sresult:%s %s(pending/missing)%s\n",
					colorGray, colorReset, colorGray, colorReset)
			}
		}
		return
	}

	// Standalone tool-result message (orphan — not merged into an earlier
	// assistant block). Show it verbatim so nothing is silently dropped.
	if len(msg.ToolResults) > 0 {
		fmt.Println()
		fmt.Printf("  %sTool results:%s\n", colorBold, colorReset)
		for j, raw := range msg.ToolResults {
			name, body := extractToolResult(raw)
			fmt.Printf("    %s%d.%s %s%s%s\n", colorGray, j+1, colorReset, colorCyan, name, colorReset)
			if body != "" {
				fmt.Printf("       %s%s%s\n", colorGray, truncateReason(body, 400), colorReset)
			}
		}
	}
}

// roleColor picks an ANSI color for a given message role to make the
// transcript easier to scan.
func roleColor(role string) string {
	switch role {
	case "user":
		return colorGreen
	case "assistant":
		return colorBlue
	case "tool":
		return colorMagenta
	case "system":
		return colorYellow
	default:
		return colorReset
	}
}

// extractToolCall pulls (name, args-as-string) out of one entry from
// llm.Message.ToolCalls. The agent layer stores entries as
// map[string]interface{}{"id":..., "name":..., "args": <map or string>}.
func extractToolCall(raw interface{}) (string, string) {
	m, ok := raw.(map[string]interface{})
	if !ok {
		return "", fmt.Sprintf("%v", raw)
	}
	name, _ := m["name"].(string)
	args := m["args"]
	switch a := args.(type) {
	case nil:
		return name, ""
	case string:
		return name, a
	default:
		if b, err := json.Marshal(a); err == nil {
			return name, string(b)
		}
		return name, fmt.Sprintf("%v", a)
	}
}

// extractToolResult pulls (name, body-as-string) out of one entry from
// llm.Message.ToolResults. Stored shape:
// map[string]interface{}{"id":..., "name":..., "response": <map or string>}.
func extractToolResult(raw interface{}) (string, string) {
	m, ok := raw.(map[string]interface{})
	if !ok {
		return "", fmt.Sprintf("%v", raw)
	}
	name, _ := m["name"].(string)
	resp := m["response"]
	switch r := resp.(type) {
	case nil:
		return name, ""
	case string:
		return name, r
	default:
		if b, err := json.Marshal(r); err == nil {
			return name, string(b)
		}
		return name, fmt.Sprintf("%v", r)
	}
}

// --- Skills Management ---

func (s *PTYShell) handleSkillsCommand(parts []string) {
	if s.agent == nil {
		fmt.Printf("%s[x] AI agent not initialized%s\n", colorRed, colorReset)
		return
	}

	mgr := s.agent.GetSkillManager()
	if mgr == nil {
		fmt.Printf("%s[x] Skill manager not available%s\n", colorRed, colorReset)
		return
	}

	if len(parts) == 0 {
		s.showSkillsList(mgr)
		return
	}

	switch sub := strings.ToLower(parts[0]); sub {
	case "list", "ls":
		s.showSkillsList(mgr)

	case "reload":
		fmt.Print("  Reloading skills...")
		if err := s.agent.ReloadSkills(); err != nil {
			fmt.Printf(" %s[x] %v%s\n", colorRed, err, colorReset)
			return
		}
		count := len(mgr.GetNames())
		fmt.Printf(" %s[v] Loaded %d skills%s\n", colorGreen, count, colorReset)

	case "config":
		s.showSkillsConfig()

	case "on":
		if len(parts) < 2 {
			fmt.Println("  Usage: :skills on <skill-name>")
			return
		}
		name := parts[1]
		if err := mgr.Activate(name); err != nil {
			fmt.Printf("%s[x] %v%s\n", colorRed, err, colorReset)
			return
		}
		sk, _ := mgr.Get(name)
		fmt.Printf("%s[v] Skill '%s' activated%s\n", colorGreen, sk.DisplayName, colorReset)

	case "off":
		if len(parts) < 2 {
			fmt.Println("  Usage: :skills off <skill-name>")
			return
		}
		name := parts[1]
		if _, ok := mgr.Get(name); !ok {
			fmt.Printf("%s[x] Skill '%s' not found%s\n", colorRed, name, colorReset)
			return
		}
		mgr.Deactivate(name)
		fmt.Printf("%s[v] Skill '%s' deactivated%s\n", colorGreen, name, colorReset)

	default:
		// Treat the first arg as a skill name and show its details.
		s.showSkillDetails(mgr, parts[0])
	}
}

func (s *PTYShell) showSkillsList(mgr *skills.Manager) {
	all := mgr.List()

	fmt.Println()
	fmt.Printf("%s Skills%s\n", colorBold, colorReset)
	fmt.Printf("%s─────────────────────────────────────────%s\n", colorGray, colorReset)

	if len(all) == 0 {
		fmt.Printf("\n  %sNo skills available.%s\n", colorGray, colorReset)
		fmt.Printf("  %sDrop SKILL.md files into:%s\n", colorGray, colorReset)
		fmt.Printf("    %s• /usr/share/%s/skills/<name>/SKILL.md   (system)%s\n",
			colorGray, platform.ConfigDirName, colorReset)
		fmt.Printf("    %s• ~/.%s/skills/<name>/SKILL.md           (user)%s\n",
			colorGray, platform.ConfigDirName, colorReset)
		fmt.Printf("    %s• .%s/skills/<name>/SKILL.md             (project)%s\n",
			colorGray, platform.ProjectConfigDirName, colorReset)
		fmt.Printf("\n%s─────────────────────────────────────────%s\n\n", colorGray, colorReset)
		return
	}

	for _, st := range []skills.SkillType{skills.SkillTypeAlways, skills.SkillTypeManual, skills.SkillTypeRequested} {
		group := mgr.ListByType(st)
		if len(group) == 0 {
			continue
		}
		fmt.Printf("\n  %s[%s]%s\n", colorCyan, st, colorReset)
		for _, sk := range group {
			statusMark := "○"
			statusColor := colorGray
			if mgr.IsActive(sk.Name) {
				statusMark = "●"
				statusColor = colorGreen
			}
			desc := sk.Description
			if len(desc) > 60 {
				desc = desc[:57] + "..."
			}
			loc := string(sk.Location)
			if loc == "" {
				loc = "?"
			}
			fmt.Printf("    %s%s%s %s%-22s%s %s[%s]%s %s%s%s\n",
				statusColor, statusMark, colorReset,
				colorBold, sk.Name, colorReset,
				colorGray, loc, colorReset,
				colorGray, desc, colorReset,
			)
		}
	}

	active := len(mgr.GetActiveSkills())
	fmt.Printf("\n%s─────────────────────────────────────────%s\n", colorGray, colorReset)
	fmt.Printf("  %sTotal: %d skills, %d active%s\n", colorGray, len(all), active, colorReset)
	fmt.Printf("  %s:skills on <name>  — activate a skill%s\n", colorGray, colorReset)
	fmt.Printf("  %s:skills off <name> — deactivate a skill%s\n", colorGray, colorReset)
	fmt.Printf("  %s:skills reload     — reload skills from disk%s\n\n", colorGray, colorReset)
}

func (s *PTYShell) showSkillDetails(mgr *skills.Manager, name string) {
	sk, ok := mgr.Get(name)
	if !ok {
		fmt.Printf("%s[x] Skill '%s' not found%s\n", colorRed, name, colorReset)
		return
	}

	fmt.Println()
	fmt.Printf("%s Skill: %s%s%s\n", colorBold, colorCyan, sk.DisplayName, colorReset)
	fmt.Printf("%s─────────────────────────────────────────%s\n", colorGray, colorReset)
	fmt.Printf("  Name:        %s\n", sk.Name)
	fmt.Printf("  Type:        %s\n", sk.Type)
	fmt.Printf("  Location:    %s\n", sk.Location)
	if sk.SourcePath != "" {
		fmt.Printf("  Source:      %s\n", sk.SourcePath)
	}
	if mgr.IsActive(sk.Name) {
		fmt.Printf("  Status:      %s● active%s\n", colorGreen, colorReset)
	} else {
		fmt.Printf("  Status:      %s○ inactive%s\n", colorGray, colorReset)
	}
	if len(sk.Tools) > 0 {
		fmt.Printf("  Tools:       %s\n", strings.Join(sk.Tools, ", "))
	}
	if sk.Description != "" {
		fmt.Printf("\n  %sDescription:%s\n", colorBold, colorReset)
		fmt.Printf("    %s\n", sk.Description)
	}
	fmt.Println()
}

func (s *PTYShell) showSkillsConfig() {
	fmt.Println()
	fmt.Printf("%s Skills Configuration%s\n", colorBold, colorReset)
	fmt.Printf("%s─────────────────────────────────────────%s\n", colorGray, colorReset)
	fmt.Println("  Skills are loaded from (later overrides earlier):")
	fmt.Printf("    %s1.%s builtin   — compiled into the binary\n", colorCyan, colorReset)
	fmt.Printf("    %s2.%s system    — %s\n", colorCyan, colorReset, skills.GetSystemSkillsDir())
	fmt.Printf("    %s3.%s user      — %s\n", colorCyan, colorReset, skills.GetDefaultSkillsConfigPath())
	fmt.Printf("    %s4.%s project   — <project-root>/.%s/skills/\n", colorCyan, colorReset, platform.ProjectConfigDirName)
	fmt.Println()
	fmt.Println("  File formats:")
	fmt.Println("    • <name>/SKILL.md   (skill bundle, with YAML frontmatter)")
	fmt.Println("    • <name>.md         (markdown with YAML frontmatter)")
	fmt.Println("    • <name>.yaml       (pure YAML)")
	fmt.Println()
}

// --- Session Management ---

// saveSession persists the current conversation to disk AND triggers
// memory extraction synchronously. Memory extraction makes an LLM call
// and can take many seconds — callers that are on a latency-sensitive
// path (e.g. switching sessions via `:history N`, starting a new
// session, or returning the prompt after a chat turn) should prefer
// saveSessionAsync instead.
func (s *PTYShell) saveSession() {
	_ = s.persistSession() // user already notified by persistSession on failure

	// Auto-extract memories from conversation as a fallback
	// (in case the LLM didn't proactively use update_memory during the conversation).
	// NOTE: this issues a real LLM call and can be slow.
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	if s.agent == nil {
		return
	}
	if err := s.agent.ExtractMemoriesFromConversation(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "%s[!] Memory extraction failed: %v%s\n", colorYellow, err, colorReset)
	}
}

// persistSession only flushes the in-memory conversation history to the
// on-disk session file. It does NOT trigger memory extraction, so it
// returns in milliseconds and is safe to call on the UI thread before
// switching sessions.
//
// Returns the underlying SaveSession error (if any) so callers that
// care about durability (e.g. exit-time persistence) can react. Errors
// are also surfaced to the user via stderr exactly once per failure
// so silent disk-full / EACCES situations don't go unnoticed.
func (s *PTYShell) persistSession() error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	if s.sessionManager == nil || s.agent == nil {
		return nil
	}
	rawHistory := s.agent.GetRawHistory()
	if len(rawHistory) == 0 {
		return nil
	}
	// Defensive: don't persist a "session" that consists solely of
	// dangling user messages with no assistant response. This typically
	// happens when an LLM call errors out (e.g. network failure) before
	// an assistant turn was recorded — the user's message has already
	// been added to history by OpenAIClient.SendMessage[Stream], but the
	// caller's recovery path may not have removed it (the cancellation
	// path uses DropTrailingUserMessage; non-cancel errors don't). If we
	// wrote this to disk it would later show up in `:history` as a
	// ghost session whose title is the user's last input.
	if !hasAssistantContent(rawHistory) {
		// No assistant turn was ever recorded — likely a cancelled or
		// failed first call. Skip writing to disk so this fragment
		// doesn't surface as a ghost session in `:history`.
		return nil
	}
	s.sessionManager.SetMessages(rawHistory)
	if err := s.sessionManager.SaveSession(); err != nil {
		// Surface persistence failures to the user so silent data loss
		// (disk full, permission denied, read-only fs) is visible.
		// Logged additionally for post-hoc diagnosis.
		fmt.Fprintf(os.Stderr, "%s[!] Failed to save session: %v%s\n", colorYellow, err, colorReset)
		return err
	}
	return nil
}

// hasAssistantContent reports whether the conversation history contains
// any assistant ("model") turn. Used by persistSession to avoid creating
// ghost sessions from histories that only ever recorded user input.
func hasAssistantContent(history []llm.Content) bool {
	for _, c := range history {
		if c.Role == "model" || c.Role == "assistant" {
			return true
		}
	}
	return false
}

// saveSessionAsync persists the session synchronously (so messages are
// safely on disk before the caller proceeds) and kicks off the slow
// memory-extraction LLM call in the background. Use this anywhere on
// the interactive path where blocking the user would be unacceptable.
func (s *PTYShell) saveSessionAsync() {
	_ = s.persistSession() // user already notified by persistSession on failure

	if s.agent == nil {
		return
	}
	s.saveWG.Add(1)
	async.GoSafe(func() {
		defer s.saveWG.Done()
		s.saveMu.Lock()
		defer s.saveMu.Unlock()
		if s.agent == nil {
			return
		}
		if err := s.agent.ExtractMemoriesFromConversation(context.Background()); err != nil {
			// Don't write to stderr from a background goroutine — it
			// would clobber the user's prompt. Stay silent; failures
			// are also logged inside ExtractMemoriesFromConversation
			// callers via the module logger when applicable.
			_ = err
		}
	})
}

func (s *PTYShell) handleNewSession() {
	// Persist the current session immediately, but do not block on
	// memory extraction — the user is asking to start fresh and
	// expects the new prompt right away.
	s.saveSessionAsync()
	if s.sessionManager != nil {
		s.sessionManager.NewSession()
	}
	if s.agent != nil {
		s.agent.ClearHistory()
	}
	fmt.Printf("%s[v] Started new session%s\n", colorGreen, colorReset)
}

func (s *PTYShell) handleHistoryCommand(args string) {
	if s.sessionManager == nil {
		fmt.Printf("%s[x] Session manager not initialized%s\n", colorRed, colorReset)
		return
	}

	args = strings.TrimSpace(args)

	// :history <number> — load session by index
	if args != "" {
		var idx int
		if _, err := fmt.Sscanf(args, "%d", &idx); err == nil {
			s.loadSessionByIndex(idx)
			return
		}
		fmt.Printf("  Usage: :history [number]\n")
		return
	}

	// :history — list sessions
	sessions := s.sessionManager.ListSessions()
	if len(sessions) == 0 {
		fmt.Println("  No saved sessions")
		return
	}

	currentID := s.sessionManager.GetCurrentSessionID()

	fmt.Println()
	fmt.Printf("%s Sessions%s\n", colorBold, colorReset)
	fmt.Printf("%s─────────────────────────────────────────%s\n", colorGray, colorReset)

	now := time.Now()
	lastGroup := ""

	for i, sess := range sessions {
		// Date grouping
		group := formatDateGroup(sess.UpdatedAt, now)
		if group != lastGroup {
			if lastGroup != "" {
				fmt.Println()
			}
			fmt.Printf("  %s%s%s\n", colorDim, group, colorReset)
			lastGroup = group
		}

		// Current session marker
		marker := " "
		if sess.ID == currentID {
			marker = fmt.Sprintf("%s▸%s", colorGreen, colorReset)
		}

		// Index, marker, title, message count
		title := sess.Title
		const maxTitleWidth = 50
		titleWidth := runewidth.StringWidth(title)
		if titleWidth > maxTitleWidth {
			title = runewidth.Truncate(title, maxTitleWidth-3, "...")
			titleWidth = runewidth.StringWidth(title)
		}
		padding := ""
		if pad := maxTitleWidth - titleWidth; pad > 0 {
			padding = strings.Repeat(" ", pad)
		}
		fmt.Printf("  %s%2d%s %s %s%s %s%3d msgs%s\n",
			colorCyan, i+1, colorReset,
			marker,
			title, padding,
			colorGray, sess.MessageCount, colorReset)
	}

	fmt.Printf("\n%s─────────────────────────────────────────%s\n", colorGray, colorReset)
	fmt.Printf("  %s:history <number> — load session | :new — new session%s\n\n", colorGray, colorReset)
}

func (s *PTYShell) loadSessionByIndex(idx int) {
	// Persist the current session synchronously so we don't lose
	// messages, but kick the slow memory-extraction step into the
	// background — otherwise switching sessions can stall the prompt
	// for many seconds while an LLM call runs.
	s.saveSessionAsync()

	sess, err := s.sessionManager.LoadSession(s.sessionManager.GetSessionIDByIndex(idx))
	if err != nil {
		fmt.Printf("%s[x] Failed to load session: %v%s\n", colorRed, err, colorReset)
		return
	}

	if s.agent != nil {
		s.agent.ClearHistory()
		s.agent.SetHistory(sess.Messages)
	}

	title := sess.Title
	const maxLoadTitleWidth = 50
	if runewidth.StringWidth(title) > maxLoadTitleWidth {
		title = runewidth.Truncate(title, maxLoadTitleWidth-3, "...")
	}
	fmt.Printf("%s[v] Loaded session: %s%s\n", colorGreen, title, colorReset)
}

func formatDateGroup(t time.Time, now time.Time) string {
	tDate := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	nDate := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	days := int(nDate.Sub(tDate).Hours() / 24)

	switch {
	case days == 0:
		return "Today"
	case days == 1:
		return "Yesterday"
	case days < 7:
		return fmt.Sprintf("%d days ago", days)
	default:
		return t.Format("2006-01-02")
	}
}

// --- Welcome Banner ---

func (s *PTYShell) printWelcome() {
	// Build the banner content from platform-specific identifiers so
	// `ai` and `ai` (and any future binaries) get accurate branding
	// without hard-coded strings. The box auto-sizes to the longest line,
	// so longer agent descriptions don't break the borders.
	title := fmt.Sprintf("%s (PTY) - Native Shell + AI", platform.AgentDescription)
	bin := platform.BinaryName
	lines := []string{
		"  " + title,
		"",
		"  :<question>      Ask AI anything",
		fmt.Sprintf("  %s <question>%s  Same via the %s prefix", bin, strings.Repeat(" ", maxInt(0, 9-len(bin))), bin),
		"  :help            Show all commands",
	}

	width := 0
	for _, l := range lines {
		if w := runewidth.StringWidth(l); w > width {
			width = w
		}
	}
	width += 2 // small right padding inside the box

	border := strings.Repeat("═", width)
	fmt.Printf("%s╔%s╗%s\n", colorCyan, border, colorReset)
	for _, l := range lines {
		pad := strings.Repeat(" ", width-runewidth.StringWidth(l))
		fmt.Printf("%s║%s%s║%s\n", colorCyan, l, pad, colorReset)
	}
	fmt.Printf("%s╚%s╝%s\n", colorCyan, border, colorReset)
	fmt.Printf("%sShell: %s (%s)%s\n\n", colorGray, s.adapter.ShellName(), s.shellPath, colorReset)

	// Brief delay to let the banner be visible before shell output
	time.Sleep(50 * time.Millisecond)
}

// maxInt is a small helper used to compute padding widths in the banner.
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
