package shell

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/tuxbuddy/ai-agent/internal/agent"

	"golang.org/x/sys/unix"

	"github.com/oekit/concurrency/async"
	"github.com/oekit/pkg/stringx"
)

// --- AI interaction methods on PTYShell ---

// handleAIQuery handles AI queries with streaming output.
func (s *PTYShell) handleAIQuery(query string) {
	if s.agent == nil {
		fmt.Printf("%s[x] AI agent is not initialized. Check your config: %s%s\n",
			colorRed, s.configPath, colorReset)
		fmt.Printf("%s  Use ':config' to see current settings%s\n", colorGray, colorReset)
		return
	}

	// Pause stdin→PTY forwarding so keystrokes during AI interaction
	// (especially confirmation prompts) don't leak into the underlying shell.
	s.pauseStdinForward()
	defer s.resumeStdinForward()

	renderer := NewStreamRenderer(os.Stdout)
	s.mu.Lock()
	s.activeRenderer = renderer
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.activeRenderer = nil
		s.mu.Unlock()
	}()
	renderer.RenderHeader()

	// Create cancellable context
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.agentCancel = cancel
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		s.agentCancel = nil
		s.mu.Unlock()
		cancel()
	}()

	// SIGINT handler.
	//
	// First Ctrl+C: cancel the context and immediately clear the running
	// spinner so the "Cancelling..." line is not overwritten by the next
	// spinner tick (which would make it look like the task is still running).
	//
	// Second Ctrl+C: force-exit the handler loop so the user can get their
	// prompt back even if the underlying tool (e.g. a long-running shell
	// command) is slow to honour ctx cancellation.
	sigCh := make(chan os.Signal, 4)
	signal.Notify(sigCh, syscall.SIGINT)
	forceQuitCh := make(chan struct{})
	async.GoSafe(func() {
		first := true
		for {
			select {
			case <-sigCh:
				if first {
					first = false
					// Stop the spinner FIRST so the cancel message isn't
					// immediately overwritten by the spinner's \r refresh.
					s.stopActiveSpinner()
					fmt.Println("^C Cancelling...")
					cancel()
				} else {
					// User pressed Ctrl+C again — don't wait for the agent.
					s.stopActiveSpinner()
					fmt.Printf("\n%s[!] Force cancelled%s\n", colorYellow, colorReset)
					select {
					case <-forceQuitCh:
						// already closed
					default:
						close(forceQuitCh)
					}
					return
				}
			case <-ctx.Done():
				return
			}
		}
	})
	defer signal.Stop(sigCh)

	// Streaming state
	var (
		inStreaming   bool
		streamPhase   string
		hadToolCalls  bool
		chunkStreamed bool
		stepCount     int
		toolCount     int
	)

	finishStreaming := func() {
		if !inStreaming {
			return
		}
		fmt.Fprintln(os.Stdout)
		if streamPhase == "thought" {
			renderer.RenderThoughtEnd()
		}
		inStreaming = false
		streamPhase = ""
	}

	callback := func(event agent.StreamEvent) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		switch event.Type {
		case agent.StreamEventThought:
			finishStreaming()
			renderer.RenderThoughtStart()
			renderer.RenderThoughtChunk(event.Content)
			renderer.RenderThoughtEnd()

		case agent.StreamEventThoughtChunk:
			chunkStreamed = true
			if !inStreaming {
				if hadToolCalls {
					renderer.RenderFinalAnswerStart()
					streamPhase = "answer"
				} else {
					streamPhase = "thought"
				}
				inStreaming = true
			}
			fmt.Fprint(os.Stdout, event.Content)

		case agent.StreamEventAction:
			finishStreaming()
			hadToolCalls = true
			chunkStreamed = false
			stepCount = event.StepNumber
			toolCount++

			toolName := event.Content
			params := make(map[string]string)
			if event.Action != nil {
				toolName = event.Action.Name
				for k, v := range event.Action.Parameters {
					params[k] = fmt.Sprintf("%v", v)
				}
			}
			renderer.RenderActionStart(toolName, params)
			renderer.RenderActionProgress("Executing...")

		case agent.StreamEventObservation:
			finishStreaming()
			content := event.Content
			if out, truncated := stringx.TruncBytes(content, 500); truncated {
				content = out + "...(truncated)"
			}
			// Detect user rejection / confirmation failure so we render [x] not [v]
			isSuccess := !strings.HasPrefix(content, "[USER REJECTION") &&
				!strings.HasPrefix(content, "Operation cancelled by user") &&
				!strings.HasPrefix(content, "Confirmation failed:")
			renderer.RenderActionComplete(isSuccess, content)

		case agent.StreamEventError:
			finishStreaming()
			errMsg := event.Content
			if event.Error != nil {
				errMsg = event.Error.Error()
			}
			renderer.RenderActionComplete(false, errMsg)

		case agent.StreamEventComplete:
			if chunkStreamed {
				finishStreaming()
			} else if event.Content != "" {
				finishStreaming()
				renderer.RenderFinalAnswerStart()
				renderer.RenderFinalAnswerChunk(event.Content)
				renderer.RenderFinalAnswerEnd()
			}
		}

		return nil
	}

	// Run SendMessageStream in a separate goroutine so that a second Ctrl+C
	// can force-return even if the underlying tool is not honouring ctx
	// cancellation promptly. The goroutine is intentionally leaked on force
	// quit — it will finish on its own once the blocking tool returns.
	type streamResult struct {
		err error
	}
	resultCh := make(chan streamResult, 1)
	async.GoSafe(func() {
		_, err := s.agent.SendMessageStream(ctx, query, callback)
		resultCh <- streamResult{err: err}
	})

	var err error
	select {
	case res := <-resultCh:
		err = res.err
	case <-forceQuitCh:
		// User pressed Ctrl+C twice — don't wait for the agent. The stream
		// goroutine will drain in the background.
		err = context.Canceled
	}
	finishStreaming()
	// Ensure any spinner that was started by a tool call is cleared, even if
	// the stream aborted before RenderActionComplete was reached.
	s.stopActiveSpinner()

	if err != nil {
		if ctx.Err() != nil || err == context.Canceled {
			fmt.Printf("\n%s[!] Query cancelled%s\n", colorYellow, colorReset)
			s.agent.SanitizeHistory()
			// OpenAIClient.SendMessage[Stream] appends the user message to
			// history *before* the LLM call. If we cancelled before any
			// assistant response was produced, that user turn is now
			// orphaned — leaving it in history means the next saveSession
			// will persist it as a stale "session" titled with the
			// (often mistyped) input. Drop it.
			s.agent.DropTrailingUserMessage()
		} else {
			renderer.RenderErrorFooter(err)
		}
		return
	}

	renderer.RenderFooter(stepCount, toolCount)

	// Save session asynchronously to avoid blocking prompt restoration.
	// saveSession may trigger LLM calls (e.g. ExtractMemoriesFromConversation),
	// which would delay resumeStdinForward() and leave the cursor stuck.
	//
	// The WaitGroup is incremented here (not inside the goroutine) so
	// PTYShell.cleanup can deterministically wait for in-flight saves
	// before the process exits, avoiding a race where the user types
	// `exit` immediately after a turn and the save goroutine is killed
	// before the messages reach disk.
	s.saveWG.Add(1)
	async.GoSafe(func() {
		defer s.saveWG.Done()
		s.saveSession()
	})
}

// enableStdinEcho temporarily enables ECHO and ICANON on stdin so the user can
// see what they type during confirmation prompts. It returns a restore function
// that must be called to re-apply the PTY proxy termios settings.
func enableStdinEcho() (restore func()) {
	fd := int(os.Stdin.Fd())
	saved, err := unix.IoctlGetTermios(fd, ioctlReadTermios)
	if err != nil {
		return func() {}
	}

	modified := *saved
	modified.Lflag |= unix.ECHO | unix.ICANON
	unix.IoctlSetTermios(fd, ioctlWriteTermios, &modified)

	return func() {
		unix.IoctlSetTermios(fd, ioctlWriteTermios, saved)
	}
}

// readLineResult holds the result of a non-blocking line read.
type readLineResult struct {
	line string
	err  error
}

// readLineAsync reads a line from reader in a goroutine and sends the result on
// the returned channel. This allows the caller to select between the read and a
// cancellation signal.
func readLineAsync(reader *bufio.Reader) <-chan readLineResult {
	ch := make(chan readLineResult, 1)
	async.GoSafe(func() {
		line, err := reader.ReadString('\n')
		ch <- readLineResult{line, err}
	})
	return ch
}

// getStdinReader returns the shared bufio.Reader for stdin, creating it on first use.
func (s *PTYShell) getStdinReader() *bufio.Reader {
	if s.stdinReader == nil {
		s.stdinReader = bufio.NewReader(os.Stdin)
	}
	return s.stdinReader
}

// readConfirmationLine starts (or reuses) an async stdin read and waits for
// either the read to complete or the cancellation channel to fire.
// If a previous read was orphaned by a timeout, it is drained first.
// Returns the trimmed line, or an error if cancelled/failed.
func (s *PTYShell) readConfirmationLine(cancelledCh <-chan struct{}) (string, error) {
	reader := s.getStdinReader()

	// If there is an orphaned read from a previous timed-out confirmation,
	// drain it so we don't leak goroutines endlessly.
	readCh := s.pendingRead
	if readCh == nil {
		readCh = readLineAsync(reader)
	}
	s.pendingRead = nil

	select {
	case <-cancelledCh:
		// Stash the read channel so the next call can drain it.
		s.pendingRead = readCh
		return "", fmt.Errorf("confirmation timed out")
	case res := <-readCh:
		if res.err != nil {
			return "", res.err
		}
		// Double-check cancel after read returns (narrow race window)
		select {
		case <-cancelledCh:
			return "", fmt.Errorf("confirmation timed out")
		default:
		}
		return strings.TrimSpace(res.line), nil
	}
}

// handleConfirmation handles tool execution confirmation prompts.
//
// Post Phase-4 (B-option): there is only one rendering path. Bash tools
// come with a BashDecision carrying the 6-step-pipeline path + reason;
// non-bash tools (write_file, smart_edit, …) render a generic prompt
// without any RiskLevel badge — that concept no longer exists.
func (s *PTYShell) handleConfirmation(req agent.ConfirmationRequest) agent.ConfirmationResponse {
	s.stopActiveSpinner()

	cancelledCh := s.confirmationHandler.CancelledChan(req.ID)

	if req.BashDecision != nil {
		// Bash tool: show decision-path narrative.
		useSandbox := false
		if policy := s.confirmationHandler.GetPolicy(); policy != nil && policy.SandboxDecider != nil {
			if cmd, ok := req.ToolCall.Parameters["command"].(string); ok {
				useSandbox = policy.SandboxDecider(cmd)
			}
		}
		RenderInlineBashDecision(
			os.Stdout,
			string(req.BashDecision.Path),
			req.BashDecision.Reason,
			useSandbox,
		)
	} else {
		// Non-bash tool (write_file / smart_edit / MCP): render a neutral
		// "needs confirmation" line. The dialog's command/param body below
		// already shows what's about to happen.
		RenderInlineBashDecision(
			os.Stdout,
			"tool_ask",
			"Tool requires confirmation before modifying files.",
			false,
		)
	}
	RenderConfirmationPrompt(os.Stdout)

	// Temporarily restore ECHO + ICANON so the user can see their input
	restoreTermios := enableStdinEcho()
	defer restoreTermios()

	input, err := s.readConfirmationLine(cancelledCh)
	if err != nil {
		fmt.Printf("\n  %s%s%s %s[!] Confirmation timed out%s\n",
			colorGray, boxVertical, colorReset, colorYellow, colorReset)
		return agent.ConfirmationResponse{Approved: false, Error: err}
	}

	input = strings.ToLower(input)

	switch input {
	case "", "y", "yes":
		fmt.Printf("  %s%s%s %s[v] Approved%s\n", colorGray, boxVertical, colorReset, colorGreen, colorReset)
		s.startExecutingSpinner()
		return agent.ConfirmationResponse{Approved: true}
	case "a", "always":
		fmt.Printf("  %s%s%s %s[v] Approved (always)%s\n", colorGray, boxVertical, colorReset, colorGreen, colorReset)
		s.startExecutingSpinner()
		return agent.ConfirmationResponse{Approved: true, AddToWhitelist: true}
	case "e", "edit":
		modifiedParams := s.handleEditParams(req, cancelledCh)
		if modifiedParams == nil {
			return agent.ConfirmationResponse{Approved: false}
		}
		fmt.Printf("  %s%s%s %s[v] Approved (modified)%s\n", colorGray, boxVertical, colorReset, colorGreen, colorReset)
		s.startExecutingSpinner()
		return agent.ConfirmationResponse{Approved: true, ModifiedParams: modifiedParams}
	case "r", "reason":
		fmt.Printf("  %s%s%s %sPlease enter the reason for rejection:%s ", colorGray, boxVertical, colorReset, colorMagenta, colorReset)
		reason, err := s.readConfirmationLine(cancelledCh)
		if err != nil {
			fmt.Printf("\n  %s%s%s %s[!] Confirmation timed out%s\n",
				colorGray, boxVertical, colorReset, colorYellow, colorReset)
			return agent.ConfirmationResponse{Approved: false, Error: err}
		}
		fmt.Printf("  %s%s%s %s[x] Rejected: %s%s\n", colorGray, boxVertical, colorReset, colorRed, reason, colorReset)
		return agent.ConfirmationResponse{Approved: false, RejectReason: reason}
	default:
		fmt.Printf("  %s%s%s %s[x] Rejected%s\n", colorGray, boxVertical, colorReset, colorRed, colorReset)
		return agent.ConfirmationResponse{Approved: false}
	}
}

// handleEditParams handles the "edit" flow during tool confirmation.
// For single-parameter tools (e.g. execute_command with just "command"),
// it lets the user type the value directly instead of requiring JSON.
// For multi-parameter tools, it shows the current params as JSON and accepts
// either JSON or plain text (treated as the first param's value).
// Returns the modified params map, or nil if the edit was cancelled/invalid.
func (s *PTYShell) handleEditParams(req agent.ConfirmationRequest, cancelledCh <-chan struct{}) map[string]any {
	params := req.ToolCall.Parameters

	// Determine the parameter keys and find the "primary" key for single-param tools.
	var keys []string
	for k := range params {
		keys = append(keys, k)
	}

	if len(keys) == 1 {
		// Single-parameter tool: let user type the value directly.
		key := keys[0]
		currentVal := fmt.Sprintf("%v", params[key])
		fmt.Printf("  %s%s%s %sEdit %s%s (current: %s): ",
			colorGray, boxVertical, colorReset, colorYellow, key, colorReset, currentVal)
	} else {
		// Multi-parameter tool: show current params as JSON for reference.
		currentJSON, _ := json.MarshalIndent(params, "  "+boxVertical+"   ", "  ")
		fmt.Printf("  %s%s%s %sCurrent params:%s\n", colorGray, boxVertical, colorReset, colorGray, colorReset)
		fmt.Printf("  %s%s%s   %s\n", colorGray, boxVertical, colorReset, string(currentJSON))
		fmt.Printf("  %s%s%s %sEnter modified params (JSON):%s ", colorGray, boxVertical, colorReset, colorYellow, colorReset)
	}

	paramInput, err := s.readConfirmationLine(cancelledCh)
	if err != nil {
		fmt.Printf("\n  %s%s%s %s[!] Confirmation timed out%s\n",
			colorGray, boxVertical, colorReset, colorYellow, colorReset)
		return nil
	}

	paramInput = strings.TrimSpace(paramInput)
	if paramInput == "" {
		fmt.Printf("  %s%s%s %s[x] Operation cancelled by user%s\n", colorGray, boxVertical, colorReset, colorRed, colorReset)
		return nil
	}

	// Try parsing as JSON first (works for both single and multi-param).
	var modifiedParams map[string]any
	if err := json.Unmarshal([]byte(paramInput), &modifiedParams); err == nil {
		return modifiedParams
	}

	// Not valid JSON — for single-param tools, treat the raw input as the param value.
	if len(keys) == 1 {
		return map[string]any{keys[0]: paramInput}
	}

	// Multi-param tool with invalid JSON.
	fmt.Printf("  %s%s%s %s[x] Invalid JSON format%s\n", colorGray, boxVertical, colorReset, colorRed, colorReset)
	return nil
}

// stopActiveSpinner stops the active spinner if present, clearing the line
// without printing a result. This is used before showing confirmation prompts.
func (s *PTYShell) stopActiveSpinner() {
	s.mu.Lock()
	renderer := s.activeRenderer
	s.mu.Unlock()

	if renderer != nil && renderer.spinner != nil {
		renderer.spinner.ClearLine()
		renderer.spinner = nil
	}
}

// startExecutingSpinner starts the executing spinner after confirmation.
func (s *PTYShell) startExecutingSpinner() {
	s.mu.Lock()
	renderer := s.activeRenderer
	s.mu.Unlock()

	if renderer != nil {
		renderer.RenderActionProgress("Executing...")
	}
}
