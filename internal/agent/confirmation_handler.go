package agent

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/permissions"
	"github.com/tuxbuddy/tuxai-agent/internal/tools"
	"github.com/tuxbuddy/tuxai-agent/pkg/logger"
)

var confirmLog = logger.Default().WithModule("confirmation")

// ConfirmationCallback is called when a tool needs user confirmation
// It should return the user's decision
type ConfirmationCallback func(request ConfirmationRequest) ConfirmationResponse

// ConfirmationRequest represents a request for user confirmation
type ConfirmationRequest struct {
	// ID uniquely identifies this request
	ID string
	// ToolName is the name of the tool being executed
	ToolName string
	// ToolCall contains the full tool call information
	ToolCall *tools.ToolCall
	// BashDecision, when non-nil, carries the 6-step pipeline decision for
	// bash/execute_command tools. UIs render `Path + Reason` instead of the
	// old RiskLevel badge.
	//
	// Populated only when both:
	//   * the tool is a bash tool (execute_command / Bash), and
	//   * the decision was BehaviorAsk (Allow/Deny short-circuit earlier).
	BashDecision *tools.BashDecision
	// StepNumber is the current step in the agent execution
	StepNumber int
	// Timestamp when the request was created
	Timestamp time.Time
}

// ConfirmationResponse represents the user's response to a confirmation request
type ConfirmationResponse struct {
	// RequestID matches the request
	RequestID string
	// Approved is true if the user approved the action
	Approved bool
	// AddToWhitelist is true if the user wants to whitelist this action
	AddToWhitelist bool
	// ModifiedParams contains modified parameters if user edited them
	ModifiedParams map[string]interface{}
	// RejectReason is the user-provided reason for rejection (helps LLM understand why)
	RejectReason string
	// Error contains any error that occurred during confirmation
	Error error
}

// AsyncConfirmationHandler handles confirmation requests asynchronously
// It's designed to work with UI frameworks like bubbletea
type AsyncConfirmationHandler struct {
	mu sync.Mutex
	// pendingRequests maps request ID to response channel
	pendingRequests map[string]chan ConfirmationResponse
	// cancelledRequests maps request ID to a channel that is closed when the request is cancelled/timed out
	cancelledRequests map[string]chan struct{}
	// callback is called when a new confirmation is needed
	callback ConfirmationCallback
	// timeout for waiting for user response
	timeout time.Duration
	// policy determines when confirmation is needed
	policy *tools.ConfirmationPolicy
	// nextID is used to generate unique request IDs
	nextID int
}

// NewAsyncConfirmationHandler creates a new async confirmation handler
func NewAsyncConfirmationHandler(callback ConfirmationCallback) *AsyncConfirmationHandler {
	return &AsyncConfirmationHandler{
		pendingRequests:   make(map[string]chan ConfirmationResponse),
		cancelledRequests: make(map[string]chan struct{}),
		callback:          callback,
		timeout:           5 * time.Minute, // 5 minute timeout for user response
		policy:            tools.DefaultConfirmationPolicy(),
	}
}

// SetTimeout sets the timeout for waiting for user response
func (h *AsyncConfirmationHandler) SetTimeout(timeout time.Duration) {
	h.timeout = timeout
}

// SetPolicy sets the confirmation policy
func (h *AsyncConfirmationHandler) SetPolicy(policy *tools.ConfirmationPolicy) {
	h.policy = policy
}

// GetPolicy returns the current confirmation policy
func (h *AsyncConfirmationHandler) GetPolicy() *tools.ConfirmationPolicy {
	return h.policy
}

// AddSubAgentTool marks a tool as a sub-agent tool (skips confirmation for the tool itself)
func (h *AsyncConfirmationHandler) AddSubAgentTool(toolName string) {
	if h.policy != nil {
		h.policy.AddSubAgentTool(toolName)
	}
}

// generateID generates a unique request ID
func (h *AsyncConfirmationHandler) generateID() string {
	h.nextID++
	return fmt.Sprintf("confirm-%d-%d", time.Now().UnixNano(), h.nextID)
}

// RequestConfirmation requests user confirmation for a tool call
// This method blocks until the user responds or timeout
func (h *AsyncConfirmationHandler) RequestConfirmation(
	ctx context.Context,
	toolCall *tools.ToolCall,
	stepNumber int,
) (ConfirmationResponse, error) {
	// Extract content for rule engine evaluation
	content := extractToolContent(toolCall)

	// --- Decision dispatch -------------------------------------------------
	// Bash tools go through the 6-step permission pipeline (BashDecision).
	// Non-bash tools use the policy's fast-path (rule engine + static maps).
	//
	// Possible outcomes:
	//   * Allow / no-confirm → return approved immediately, skip the UI.
	//   * Deny               → reject without asking the user; the decision
	//                          reason is passed to the LLM as rejection
	//                          feedback so it can self-correct.
	//   * Ask                → fall through to the normal callback flow.
	var bashDecision *tools.BashDecision
	if isBashToolName(toolCall.Name) && content != "" {
		dec := h.policy.DecideBash(content)
		switch dec.Behavior {
		case permissions.BehaviorAllow:
			return ConfirmationResponse{Approved: true}, nil
		case permissions.BehaviorDeny:
			confirmLog.Info(
				"policy denied without prompting: tool=%s path=%s reason=%q",
				toolCall.Name, dec.Path, dec.Reason,
			)
			return ConfirmationResponse{
				Approved:     false,
				RejectReason: "Policy denied (" + string(dec.Path) + "): " + dec.Reason,
			}, nil
		case permissions.BehaviorAsk:
			bashDecision = &dec
			// fall through to the normal ask flow
		}
	} else if !h.policy.NeedsConfirmationForNonBash(toolCall.Name, content) {
		return ConfirmationResponse{Approved: true}, nil
	}

	// Create request
	requestID := h.generateID()
	request := ConfirmationRequest{
		ID:           requestID,
		ToolName:     toolCall.Name,
		ToolCall:     toolCall,
		BashDecision: bashDecision,
		StepNumber:   stepNumber,
		Timestamp:    time.Now(),
	}

	// Create response channel and cancellation channel
	responseChan := make(chan ConfirmationResponse, 1)
	cancelChan := make(chan struct{})

	h.mu.Lock()
	h.pendingRequests[requestID] = responseChan
	h.cancelledRequests[requestID] = cancelChan
	h.mu.Unlock()

	// Cleanup on exit: remove pending request and signal cancellation
	defer func() {
		h.mu.Lock()
		delete(h.pendingRequests, requestID)
		// Close the cancel channel to signal the callback goroutine
		if ch, ok := h.cancelledRequests[requestID]; ok {
			close(ch)
			delete(h.cancelledRequests, requestID)
		}
		h.mu.Unlock()
	}()

	// Call the callback to notify UI
	if h.callback != nil {
		// Run callback in goroutine to not block
		go h.callback(request)
	}

	// Wait for response with timeout.
	// We prefer the user's response over cancellation/timeout to avoid the race
	// where the user approves at nearly the same instant as Ctrl+C or timeout.
	// First do a non-blocking check on responseChan to give it priority.
	select {
	case response := <-responseChan:
		response.RequestID = requestID
		return response, response.Error
	default:
	}

	select {
	case <-ctx.Done():
		// One more check: the response may have arrived between the two selects.
		select {
		case response := <-responseChan:
			response.RequestID = requestID
			return response, response.Error
		default:
		}
		return ConfirmationResponse{
			RequestID: requestID,
			Error:     ctx.Err(),
		}, ctx.Err()
	case <-time.After(h.timeout):
		// One more check: the response may have arrived during the timeout.
		select {
		case response := <-responseChan:
			response.RequestID = requestID
			return response, response.Error
		default:
		}
		return ConfirmationResponse{
			RequestID: requestID,
			Error:     fmt.Errorf("confirmation timeout after %v", h.timeout),
		}, fmt.Errorf("confirmation timeout")
	case response := <-responseChan:
		response.RequestID = requestID
		return response, response.Error
	}
}

// Respond sends a response to a pending confirmation request
func (h *AsyncConfirmationHandler) Respond(requestID string, response ConfirmationResponse) error {
	h.mu.Lock()
	responseChan, ok := h.pendingRequests[requestID]
	h.mu.Unlock()

	if !ok {
		return fmt.Errorf("no pending request with ID: %s", requestID)
	}

	// Send response (non-blocking)
	select {
	case responseChan <- response:
		return nil
	default:
		return fmt.Errorf("response channel full or closed")
	}
}

// HasPendingRequest checks if there's a pending request with the given ID
func (h *AsyncConfirmationHandler) HasPendingRequest(requestID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.pendingRequests[requestID]
	return ok
}

// CancelledChan returns a channel that is closed when the given request is
// cancelled or timed out. If the request ID is unknown, a closed channel is returned.
func (h *AsyncConfirmationHandler) CancelledChan(requestID string) <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if ch, ok := h.cancelledRequests[requestID]; ok {
		return ch
	}
	// Already cancelled or unknown — return a closed channel
	ch := make(chan struct{})
	close(ch)
	return ch
}

// GetPendingCount returns the number of pending requests
func (h *AsyncConfirmationHandler) GetPendingCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.pendingRequests)
}

// AddToWhitelist adds a tool/command to the whitelist.
//
// For bash tools, pressing [a]lways in the confirmation dialog promotes
// the choice into a persistent allow rule (Bash(<base>:*)) written to
// the user settings.json and registered with the in-memory rule engine.
// An in-memory WhitelistedCommands entry is also kept as a belt-and-
// suspenders fallback for the rest of the session.
//
// Dangerous base commands (see permissions.DangerousBashPatterns) are
// never persisted as broad prefix rules; we keep them as in-memory
// allows to prevent accidental arbitrary-code-execution rules from
// leaking into settings.json.
func (h *AsyncConfirmationHandler) AddToWhitelist(toolName string, params map[string]interface{}) {
	if h.policy == nil {
		return
	}

	switch toolName {
	case "execute_command", "Bash", "bash":
		cmd, _ := params["command"].(string)
		if cmd == "" {
			return
		}

		// SPEC-A11: strip safe wrappers / safe env-vars before extracting
		// the base command. Without this, clicking [a]lways on
		// `timeout 30 git push` would persist `Bash(timeout:*)` and
		// silently allow any future `timeout ... <anything>`.
		//
		// BaseCommandForWhitelist returns ok=false when persistence would
		// be unsafe (unsafe env-var like LD_PRELOAD at the head, or a
		// dangerous interpreter such as python / bash / node). In that
		// case we still register an in-memory whitelist entry for the
		// original base token (for the rest of the session) but refuse
		// to write it to settings.json.
		base, okPersist := permissions.BaseCommandForWhitelist(cmd)
		if base == "" {
			// Could not resolve a base command at all — fall back to the
			// legacy head-token extraction so in-memory whitelisting
			// still works; refuse to persist.
			parts := splitCommand(cmd)
			if len(parts) == 0 {
				return
			}
			base = parts[0]
			okPersist = false
		}

		// In-memory whitelist (session-scoped fallback).
		h.policy.AddWhitelistedCommand(base)

		if okPersist {
			// Persistent allow rule (survives restarts).
			h.persistBashAllowRule(base)
		} else {
			confirmLog.Warn(
				"refusing to persist Bash(%s:*): base command extracted from %q is unsafe or dangerous; kept as in-memory whitelist only",
				base, cmd,
			)
		}

	case "write_file", "smart_edit":
		if path, ok := params["file_path"].(string); ok {
			h.policy.AddWhitelistedPath(path)
		}
	}
}

// persistBashAllowRule writes an allow rule `Bash(<base>:*)` to the user
// settings.json and registers it with the in-memory RuleEngine so it takes
// effect immediately. Best-effort: failures are logged but never surfaced
// to the user — they still got the in-memory whitelist as a fallback.
func (h *AsyncConfirmationHandler) persistBashAllowRule(baseCmd string) {
	if baseCmd == "" {
		return
	}
	ruleContent := baseCmd + ":*" // Bash(git:*) — matches any "git ..." invocation
	ruleStr := permissions.FormatRuleString("Bash", ruleContent)

	// Don't persist a broad rule for known-dangerous base commands. The
	// user can still explicitly edit settings.json if they really want to.
	// Important: check against the prefix rule we would actually store,
	// not the bare base command — IsDangerousPattern only flags wildcard /
	// prefix patterns, so passing `python` alone returns false.
	if permissions.IsDangerousPattern("Bash", ruleContent) {
		confirmLog.Warn(
			"refusing to persist broad allow rule for dangerous command: %q (kept as in-memory whitelist only)",
			baseCmd,
		)
		return
	}

	// 1. Update in-memory engine (takes effect for the rest of the session).
	if h.policy.RuleEngine != nil {
		h.policy.RuleEngine.AddRule(permissions.PermissionRule{
			Source:   permissions.SourceUser,
			Behavior: permissions.BehaviorAllow,
			ToolName: "Bash",
			Content:  ruleContent,
		})
	}

	// 2. Persist to user settings.json. Best-effort; log on failure.
	path := permissions.DefaultUserSettingsPath()
	if path == "" {
		confirmLog.Warn("could not resolve user settings path; rule %q added in-memory only", ruleStr)
		return
	}
	settings, err := permissions.LoadSettingsFromFile(path)
	if err != nil {
		// Missing file is fine — start with an empty Settings.
		settings = &permissions.Settings{}
	}
	// Deduplicate: don't append if an equivalent allow entry already exists.
	for _, existing := range settings.Permissions.Allow {
		if existing == ruleStr {
			confirmLog.Info("allow rule already present: %s", ruleStr)
			return
		}
	}
	settings.Permissions.Allow = append(settings.Permissions.Allow, ruleStr)
	if err := permissions.SaveSettingsToFile(path, settings); err != nil {
		confirmLog.Error("failed to persist allow rule %q to %s: %v", ruleStr, path, err)
		return
	}
	confirmLog.Info("persisted allow rule %s to %s", ruleStr, path)
}

// isBashToolName mirrors tools.isBashToolName (which is private). Any tool
// whose primary content is a shell command string belongs here.
func isBashToolName(name string) bool {
	switch name {
	case "execute_command", "Bash", "bash":
		return true
	}
	return false
}

// splitCommand splits a command string into parts
func splitCommand(cmd string) []string {
	var parts []string
	var current string
	inQuote := false
	quoteChar := byte(0)

	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if inQuote {
			if c == quoteChar {
				inQuote = false
			} else {
				current += string(c)
			}
		} else {
			switch c {
			case '"', '\'':
				inQuote = true
				quoteChar = c
			case ' ', '\t':
				if current != "" {
					parts = append(parts, current)
					current = ""
				}
			default:
				current += string(c)
			}
		}
	}
	if current != "" {
		parts = append(parts, current)
	}
	return parts
}

// ConfirmableToolExecutor wraps tool execution with confirmation support
type ConfirmableToolExecutor struct {
	registry *tools.Registry
	handler  *AsyncConfirmationHandler
}

// NewConfirmableToolExecutor creates a new confirmable tool executor
func NewConfirmableToolExecutor(registry *tools.Registry, handler *AsyncConfirmationHandler) *ConfirmableToolExecutor {
	return &ConfirmableToolExecutor{
		registry: registry,
		handler:  handler,
	}
}

// Execute executes a tool call with confirmation if needed
func (e *ConfirmableToolExecutor) Execute(
	ctx context.Context,
	toolCall tools.ToolCall,
	stepNumber int,
) (*tools.ToolResult, error) {
	// Request confirmation
	response, err := e.handler.RequestConfirmation(ctx, &toolCall, stepNumber)
	if err != nil {
		return &tools.ToolResult{
			Content: fmt.Sprintf("Confirmation failed: %v", err),
			Error:   "confirmation_failed",
		}, nil
	}

	// Check if approved
	if !response.Approved {
		// Include reject reason in the message to help LLM understand
		// Use enhanced format with clear markers for better LLM recognition
		var message string
		if response.RejectReason != "" {
			message = fmt.Sprintf(
				"[USER REJECTION WITH FEEDBACK]\n"+
					"The user has REJECTED this operation and provided the following guidance:\n"+
					">>> %s <<<\n"+
					"Please adjust your approach based on this feedback.",
				response.RejectReason)
			confirmLog.Info("User rejected with reason: tool=%s, reason=%q", toolCall.Name, response.RejectReason)
		} else {
			message = "Operation cancelled by user"
			confirmLog.Info("User rejected without reason: tool=%s", toolCall.Name)
		}
		confirmLog.Debug("Rejection message to LLM: %s", message)
		return &tools.ToolResult{
			Content: message,
			Error:   "user_cancelled",
		}, nil
	}

	// Apply modified params if any
	if response.ModifiedParams != nil {
		toolCall.Parameters = response.ModifiedParams
	}

	execCtx := e.buildApprovedContext(ctx, toolCall)

	// Execute the tool
	result := e.registry.Execute(execCtx, toolCall)

	// If user chose to whitelist, add to whitelist
	if response.AddToWhitelist {
		e.handler.AddToWhitelist(toolCall.Name, toolCall.Parameters)
	}

	return &result, nil
}

// ExecuteStream executes a tool call with streaming and confirmation
func (e *ConfirmableToolExecutor) ExecuteStream(
	ctx context.Context,
	toolCall tools.ToolCall,
	stepNumber int,
	callback tools.ToolStreamCallback,
) (*tools.ToolResult, error) {
	// Request confirmation
	response, err := e.handler.RequestConfirmation(ctx, &toolCall, stepNumber)
	if err != nil {
		return &tools.ToolResult{
			Content: fmt.Sprintf("Confirmation failed: %v", err),
			Error:   "confirmation_failed",
		}, nil
	}

	// Check if approved
	if !response.Approved {
		// Include reject reason in the message to help LLM understand
		// Use enhanced format with clear markers for better LLM recognition
		var message string
		if response.RejectReason != "" {
			message = fmt.Sprintf(
				"[USER REJECTION WITH FEEDBACK]\n"+
					"The user has REJECTED this operation and provided the following guidance:\n"+
					">>> %s <<<\n"+
					"Please adjust your approach based on this feedback.",
				response.RejectReason)
			confirmLog.Info("User rejected with reason: tool=%s, reason=%q", toolCall.Name, response.RejectReason)
		} else {
			message = "Operation cancelled by user"
			confirmLog.Info("User rejected without reason: tool=%s", toolCall.Name)
		}
		confirmLog.Debug("Rejection message to LLM: %s", message)
		return &tools.ToolResult{
			Content: message,
			Error:   "user_cancelled",
		}, nil
	}

	// Apply modified params if any
	if response.ModifiedParams != nil {
		toolCall.Parameters = response.ModifiedParams
	}

	execCtx := e.buildApprovedContext(ctx, toolCall)

	// Execute the tool with streaming
	result := e.registry.ExecuteStream(execCtx, toolCall, callback)

	// If user chose to whitelist, add to whitelist
	if response.AddToWhitelist {
		e.handler.AddToWhitelist(toolCall.Name, toolCall.Parameters)
	}

	return &result, nil
}

// buildApprovedContext injects UserApprovalInfo into ctx.
//
// Design premise (Phase-4 B): "sandbox is the last line of defense,
// even after approval". The Approved flag lets the command pass the
// confirmation gate; it does NOT grant a sandbox bypass. If a user
// truly needs a command to run outside the sandbox (e.g. it needs
// network access the sandbox blocks), they should add an explicit
// allow rule via [a]lways — the command will then run sandboxed but
// without further prompting, which is still auditable.
func (e *ConfirmableToolExecutor) buildApprovedContext(ctx context.Context, toolCall tools.ToolCall) context.Context {
	_ = toolCall // reserved for future per-tool approval metadata
	return tools.WithUserApproval(ctx, &tools.UserApprovalInfo{Approved: true})
}

// extractToolContent extracts the primary content from a tool call for rule matching.
// For execute_command: returns the command string.
// For write_file/smart_edit: returns the file path.
// For read_file: returns the file path.
func extractToolContent(toolCall *tools.ToolCall) string {
	if toolCall == nil {
		return ""
	}
	switch toolCall.Name {
	case "execute_command":
		if cmd, ok := toolCall.Parameters["command"].(string); ok {
			return cmd
		}
	case "write_file", "smart_edit", "read_file":
		if path, ok := toolCall.Parameters["file_path"].(string); ok {
			return path
		}
		if path, ok := toolCall.Parameters["path"].(string); ok {
			return path
		}
	}
	return ""
}

