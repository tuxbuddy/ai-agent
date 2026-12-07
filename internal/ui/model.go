package ui

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/tuxbuddy/tuxai-agent/internal/agent"
	"github.com/tuxbuddy/tuxai-agent/internal/ansi"
	"github.com/tuxbuddy/tuxai-agent/internal/applog"
	"github.com/tuxbuddy/tuxai-agent/internal/config"
	"github.com/tuxbuddy/tuxai-agent/internal/llm"
	"github.com/tuxbuddy/tuxai-agent/internal/memory"
	"github.com/tuxbuddy/tuxai-agent/internal/sandbox"
	"github.com/tuxbuddy/tuxai-agent/internal/session"
	"github.com/tuxbuddy/tuxai-agent/internal/terminal"
	"github.com/tuxbuddy/tuxai-agent/pkg/logger"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// SelectionPoint represents a document position in row/col cell coordinates.
type SelectionPoint struct {
	Row int
	Col int
}

// SelectionState tracks anchor/active points and normalized range.
type SelectionState struct {
	Anchor       SelectionPoint
	Active       SelectionPoint
	Start        SelectionPoint
	End          SelectionPoint
	Selecting    bool // true while dragging
	HasSelection bool // true when a selection exists (even after mouse up)
	AutoCopyID   int  // ID for auto-copy timer; incremented on each selection to cancel stale timers
}

// Model represents the application state
type Model struct {
	width  int
	height int

	// Main viewport for blocks
	viewport viewport.Model
	// Cache last rendered viewport content (without selection highlight) for copy
	lastViewportContent string

	// Input area
	input textarea.Model

	// Blocks (commands and agent interactions)
	blocks       []*Block
	currentBlock *Block
	nextBlockID  int
	maxBlocks    int // Maximum number of blocks to keep in history

	// PTY
	pty       *terminal.PTY
	processor *terminal.OutputProcessor

	// Agent
	agent *agent.SmartOpsAgent

	// Mode management
	agentMode bool // true = agent mode (# prefix), false = command mode
	mockMode  bool // true = use mock agent for UI testing, false = use real agent

	// Track last PTY size to avoid unnecessary updates
	lastPtyRows uint16
	lastPtyCols uint16

	// Track last rendered state to reduce logging
	lastRenderedWidth  int
	lastRenderedHeight int

	// Track current prompt
	currentPrompt string

	// Track current working directory for display
	currentWorkDir string

	// Input validator for multiline commands
	inputValidator *InputValidator

	// Interactive command support
	interactiveDetector *InteractiveCommandDetector
	interactiveMode     InteractiveMode

	// Command lifecycle tracking (NEW)
	commandTracker     *CommandTracker
	useCommandTracker  bool           // Enable/disable command tracker
	hooksNotInjected   bool           // True until hooks are injected (wait for shell to be ready)
	hooksInitializing  bool           // True while hooks are being initialized, ignore PTY output
	shellPromptPattern *regexp.Regexp // Pattern to detect shell prompt

	// Full-screen TUI session state
	fullScreenSession *FullScreenSession
	altScreenActive   bool // Track if we've sent EnterAltScreen

	// Pending full-screen output - saved when detecting full-screen mode,
	// written to terminal AFTER bubbletea exits alt screen
	pendingFullScreenOutput string

	// Flag to indicate we're waiting for alt screen to exit before writing full-screen output
	// When true, PTY output is buffered instead of being written to stdout
	waitingForAltScreenExit bool

	// REPL user input buffer - captures user input during REPL mode for history
	replUserInput strings.Builder

	// Flag to indicate if we're rendering in "emulator mode" (output goes to terminal emulator)
	// This is true when a command is running, before we know if it's REPL or quick command
	emulatorMode bool

	// Command output buffer - stores raw output with ANSI colors during command execution
	// This is used to preserve colors when command completes quickly (before REPL mode threshold)
	commandOutputBuffer strings.Builder

	// Agent streaming support
	agentProgressChan chan tea.Msg // Channel for receiving agent progress updates

	// Agent task cancellation support
	agentCtx          context.Context    // Context for current agent task
	agentCancel       context.CancelFunc // Cancel function for current agent task
	isAgentProcessing bool               // True when agent is processing a request

	// Tool confirmation support
	confirmationDialog  *ConfirmationDialog
	confirmationHandler *agent.AsyncConfirmationHandler

	// Sandbox violation confirmation support
	sandboxConfirmDialog   *SandboxConfirmationDialog
	sandboxConfirmResponse chan<- sandboxConfirmResponse

	// In-app selection state
	selectionMode  bool           // true = Select 模式（应用内选区）
	selectionState SelectionState // anchor/active/normalized range

	// Mouse capture state - can be toggled for nested terminal compatibility
	mouseEnabled bool // true = mouse capture enabled (default), false = disabled for native terminal selection

	// Pending OSC52 sequence to be sent via View() render pipeline
	// This ensures the escape sequence goes through bubbletea's stdout, which
	// may be necessary for nested terminal emulators to intercept it
	pendingOSC52 string

	// Command history for up/down navigation
	commandHistory   []string // List of executed commands
	historyIndex     int      // Current position in history (-1 = new input)
	historyTempInput string   // Temporary storage for current input when browsing history
	maxHistorySize   int      // Maximum number of commands to keep in history

	// Session management
	sessionManager *session.Manager
	historyView    *HistoryView

	// Debug logger
	logger *logger.Logger

	// Agent initialization error (for display in welcome message)
	agentInitError error

	// Notification system for async messages
	notificationManager *NotificationManager
	mcpLoadingTracker   *MCPLoadingTracker

	// Config path for reloading
	configPath string

	// MCP async loading support
	mcpProgressChan chan tea.Msg
	mcpLoading      bool

	// Configuration page
	configPage *ConfigPage

	// MCP configuration editor
	mcpEditor *MCPEditor

	// SubAgents configuration editor (JSON mode)
	subagentsEditor *SubAgentsEditor

	// SubAgents configuration page (form mode)
	subagentsConfigPage *SubAgentsConfigPage

	// LLM configuration page (form mode)
	llmConfigPage *LLMConfigPage

	// Memory management
	memoryManager *memory.Manager
	memoryLoader  *memory.Loader

	// Collapsible block selection - tracks which collapsible block is selected for Ctrl+E
	// -1 means no selection (will select the most recent collapsible block)
	selectedCollapsibleBlockID int
}

// NewModel creates a new application model.
//
// Deprecated: The TUI (Bubble Tea) mode is being phased out in favor of PTY Shell mode.
// Use shell.NewPTYShell() instead for new integrations.
func NewModel(logPath string, configPath string) (*Model, error) {
	// Try to load config first; the agent itself reloads it later.
	var agentConfig *config.AgentConfig
	if configPath != "" {
		if cfg, err := config.LoadConfig(configPath); err == nil {
			agentConfig = cfg
		}
	}

	// applog.Init centralises the file-logger setup and is idempotent,
	// so this is a no-op when main.go has already initialised logging
	// (the common case). It still works as a fallback when NewModel is
	// constructed without going through cmd/terminal/main.go.
	resolvedLogPath, err := applog.Init(logPath, agentConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize default file logger: %w", err)
	}

	mainLogger := logger.Default().WithModule("ui")
	mainLogger.Info("=== Smart Shell Starting ===")
	mainLogger.Debug("Log path: %s, Config path: %s", resolvedLogPath, configPath)

	if agentConfig != nil {
		agentConfig.GetEnvironmentInfo().LogEnvironmentInfo()
	}

	// Input area - support multi-line for incomplete commands
	input := textarea.New()
	input.Placeholder = "$ "
	input.ShowLineNumbers = false
	input.CharLimit = 0
	input.SetHeight(3)   // Fixed height of 3 lines
	input.MaxHeight = 10 // Allow up to 10 lines if needed

	// Disable keys that we handle ourselves to prevent cursor drift
	// - InsertNewline (enter, ctrl+m): we handle in handleEnterKey()
	// - LineNext (down, ctrl+n): we handle in handleHistoryDown()
	// - LinePrevious (up, ctrl+p): we handle in handleHistoryUp()
	input.KeyMap.InsertNewline.SetEnabled(false)
	input.KeyMap.LineNext.SetEnabled(false)
	input.KeyMap.LinePrevious.SetEnabled(false)

	// WORKAROUND: bubbles/textarea v0.21.0 has an infinite loop bug in wordLeft()
	// when cursor is at line start and first character is space.
	// Disable WordBackward to prevent the bug, we handle it ourselves in Update().
	input.KeyMap.WordBackward.SetEnabled(false)

	// Set textarea styles to avoid rendering issues
	// Use transparent/default background to prevent black blocks
	input.FocusedStyle.Base = lipgloss.NewStyle()
	input.BlurredStyle.Base = lipgloss.NewStyle()
	input.FocusedStyle.CursorLine = lipgloss.NewStyle()
	input.BlurredStyle.CursorLine = lipgloss.NewStyle()
	input.FocusedStyle.Placeholder = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	input.BlurredStyle.Placeholder = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	input.FocusedStyle.Text = lipgloss.NewStyle().Foreground(lipgloss.Color("255"))
	input.BlurredStyle.Text = lipgloss.NewStyle().Foreground(lipgloss.Color("255"))
	input.FocusedStyle.Prompt = lipgloss.NewStyle().Foreground(lipgloss.Color("120")).Bold(true)
	input.BlurredStyle.Prompt = lipgloss.NewStyle().Foreground(lipgloss.Color("120"))

	// Disable cursor mode that might cause rendering issues
	input.Cursor.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("255"))
	input.Cursor.SetMode(1) // Line cursor mode (blink)

	input.Focus()

	// Main viewport for blocks
	vp := viewport.New(0, 0)

	// Start PTY
	mainLogger.Debug("Creating PTY...")
	pty, err := terminal.New()
	if err != nil {
		mainLogger.Error("Failed to create PTY: %v", err)
		return nil, fmt.Errorf("failed to create PTY: %w", err)
	}
	mainLogger.Info("PTY created successfully (shell: bash)")

	// Create output processor
	processor := terminal.NewOutputProcessor(50000)

	// Connect processor to emulator
	processor.SetEmulator(pty.Emulator)

	// Create SmartOpsAgent with deferred MCP loading
	var agentInstance *agent.SmartOpsAgent
	var agentInitError error
	var hasMCPServers bool

	if configPath != "" {
		mainLogger.Debug("Creating SmartOpsAgent with config: %s", configPath)
		// Use async MCP loading - don't block startup
		agentInstance, agentInitError = agent.NewSmartOpsAgent(configPath)
		if agentInitError != nil {
			mainLogger.Warn("Failed to create SmartOpsAgent: %v", agentInitError)
		} else {
			mainLogger.Info("SmartOpsAgent initialized successfully (MCP loading deferred)")
			// Check if there are MCP servers to load
			cfg := agentInstance.GetConfig()
			for _, srv := range cfg.MCPServers {
				if !srv.Disabled {
					hasMCPServers = true
					break
				}
			}
		}
	} else {
		mainLogger.Info("No config path provided, agent disabled")
	}

	// Create confirmation dialog
	confirmDialog := NewConfirmationDialog()
	sandboxConfirmDlg := NewSandboxConfirmationDialog()

	// Create confirmation handler with UI callback
	var confirmHandler *agent.AsyncConfirmationHandler

	// Initialize session manager
	sessionMgr, err := session.NewManager("")
	if err != nil {
		mainLogger.Warn("Failed to create session manager: %v", err)
	} else {
		session.SetLogger(mainLogger)
		mainLogger.Info("Session manager initialized")
	}

	// Initialize memory manager
	var memoryMgr *memory.Manager
	var memoryLdr *memory.Loader
	memoryCfg := memory.DefaultConfig()
	memoryMgr, err = memory.NewManager(memoryCfg)
	if err != nil {
		mainLogger.Warn("Failed to create memory manager: %v", err)
	} else {
		memory.SetLogger(mainLogger)
		memoryLdr = memory.NewLoader(memoryMgr)
		mainLogger.Info("Memory manager initialized with %d memories", memoryMgr.Count())
	}

	m := &Model{
		viewport:                   vp,
		input:                      input,
		blocks:                     make([]*Block, 0),
		currentBlock:               nil,
		nextBlockID:                1,
		maxBlocks:                  30, // Keep last 50 blocks
		pty:                        pty,
		processor:                  processor,
		agent:                      agentInstance,
		agentMode:                  false,
		mockMode:                   false, // Set to true for UI testing
		currentPrompt:              "$ ",
		currentWorkDir:             "", // Will be updated after PTY starts
		inputValidator:             NewInputValidator(),
		interactiveDetector:        NewInteractiveCommandDetector(),
		interactiveMode:            InteractiveModeNone,
		commandTracker:             NewCommandTracker(),
		useCommandTracker:          true,                                              // Enable by default
		hooksNotInjected:           true,                                              // Wait for shell to be ready before injecting hooks
		shellPromptPattern:         regexp.MustCompile(`[$#%>](\x1b\[[0-9;]*m)*\s*$`), // Common shell prompt endings (with optional ANSI color codes)
		fullScreenSession:          nil,
		altScreenActive:            false,
		confirmationDialog:         confirmDialog,
		sandboxConfirmDialog:       sandboxConfirmDlg,
		commandHistory:             make([]string, 0),
		historyIndex:               -1,
		maxHistorySize:             500, // Keep last 500 commands
		sessionManager:             sessionMgr,
		historyView:                NewHistoryView(),
		logger:                     mainLogger,
		agentInitError:             agentInitError,
		notificationManager:        NewNotificationManager(),
		mcpLoadingTracker:          NewMCPLoadingTracker(),
		configPath:                 configPath,
		mcpProgressChan:            make(chan tea.Msg, 100),
		mcpLoading:                 hasMCPServers,
		memoryManager:              memoryMgr,
		memoryLoader:               memoryLdr,
		selectedCollapsibleBlockID: -1,   // No selection, will auto-select most recent
		mouseEnabled:               true, // Mouse capture enabled by default
	}

	// Setup confirmation handler after model is created (needs model reference)
	if agentInstance != nil {
		confirmHandler = agent.NewAsyncConfirmationHandler(func(request agent.ConfirmationRequest) agent.ConfirmationResponse {
			// This callback is called from a goroutine, we need to send a message to the UI
			// The UI will handle displaying the dialog
			m.sendConfirmationRequest(&request)
			// Return empty response - actual response will be sent via Respond()
			return agent.ConfirmationResponse{}
		})
		m.confirmationHandler = confirmHandler
		agentInstance.SetConfirmationHandler(confirmHandler)
		mainLogger.Info("Tool confirmation handler enabled")

		// Setup sandbox violation confirmation bridge
		// Deprecated: TUI mode is being phased out in favor of PTY Shell mode.
		// Route sandbox confirmation through Bubbletea's message loop (Program.Send)
		// to avoid cross-goroutine access to model fields without synchronization.
		// The actual dialog display is handled in Update() via SandboxConfirmationRequestMsg.
		sandboxBridge := NewSandboxConfirmBridge(func(msg SandboxConfirmationRequestMsg) {
			// This is called from the agent goroutine.
			// We cannot directly access model fields here — instead we rely on
			// the TUI's Update() handler for SandboxConfirmationRequestMsg (line ~680)
			// which is already wired up. The bridge's sendMsg just needs to ensure
			// the message reaches the TUI. Since we don't have access to
			// tea.Program here (it's created later), we store the response channel
			// and dialog state directly — but this is safe because the bridge's
			// mutex serializes calls, and the TUI reads these in its Update loop.
			m.sandboxConfirmDialog.Show(msg.Confirmation)
			m.sandboxConfirmResponse = msg.ResponseChan
		})
		agentInstance.SetSandboxConfirmFunc(sandboxBridge.ConfirmFunc())
		mainLogger.Info("Sandbox confirmation handler enabled")

		// Set up memory manager for agent
		if memoryMgr != nil && memoryLdr != nil {
			agentInstance.SetMemoryManager(memoryMgr, memoryLdr)
			mainLogger.Info("Memory manager connected to agent")
		}
	}

	mainLogger.Info("Model initialized")

	// NOTE: Shell hooks will be injected later, after shell is ready (first prompt detected)
	// This is handled in handlePtyOutput when hooksNotInjected is true

	// Create welcome message block
	var welcomeMsg string
	if agentInitError != nil {
		// Show detailed error message if agent initialization failed
		welcomeMsg = GenerateConfigErrorWelcome(agentInitError)
	} else {
		welcomeMsg = GenerateWelcomeMessage(agentInstance)
	}
	if welcomeMsg != "" {
		welcomeBlock := NewBlock(m.nextBlockID, BlockTypeInfo, welcomeMsg)
		welcomeBlock.MarkCompleted(0)
		m.blocks = append(m.blocks, welcomeBlock)
		m.nextBlockID++
	}

	// Restore session and sync with agent history
	m.restoreSession()

	return m, nil
}

// Init initializes the model
func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{
		textarea.Blink,
		terminal.ListenPTY(m.pty.File),
	}

	// Start async MCP loading if there are servers to load
	if m.mcpLoading && m.agent != nil {
		m.setNotification("Loading MCP servers...", "loading")
		cmds = append(cmds,
			StartMCPLoadingAsync(m.agent, m.mcpProgressChan),
			ListenMCPProgress(m.mcpProgressChan),
		)
	}

	return tea.Batch(cmds...)
}

// InteractiveModeCheckMsg is sent to check if a running command should enter REPL mode
type InteractiveModeCheckMsg struct{}

// FullScreenReadyMsg is sent after bubbletea exits alt screen, to write pending output
type FullScreenReadyMsg struct{}

// scheduleInteractiveModeCheck schedules a check for entering REPL mode after the threshold
func scheduleInteractiveModeCheck(threshold time.Duration) tea.Cmd {
	return tea.Tick(threshold, func(t time.Time) tea.Msg {
		return InteractiveModeCheckMsg{}
	})
}

// scheduleFullScreenReady returns a command that sends FullScreenReadyMsg
// This is called after ExitAltScreen to write pending output to the real terminal
// We add a delay to ensure:
// 1. The terminal has processed the alt screen exit sequence
// 2. The full-screen program (vim, etc.) has sent its initial output (welcome screen, file content)
func scheduleFullScreenReady() tea.Cmd {
	return func() tea.Msg {
		// Delay to ensure:
		// 1. Terminal has processed alt screen exit sequence
		// 2. Full-screen program has sent initial output
		// 50ms should be enough for most programs to send their initial content
		// This is important because vim's welcome screen is sent shortly after
		// entering alternate screen, and we need to capture it in pendingFullScreenOutput
		time.Sleep(50 * time.Millisecond)
		return FullScreenReadyMsg{}
	}
}

// Update handles messages and updates the model
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	var cmd tea.Cmd

	switch msg := msg.(type) {
	case InteractiveModeCheckMsg:
		// Check if we should enter REPL mode for a long-running command
		return m, m.checkAndEnterREPLMode()

	case FullScreenReadyMsg:
		// Bubbletea has exited alt screen, now we can take control of the terminal
		// Clear the waiting flag first so subsequent PTY output goes directly to stdout
		m.waitingForAltScreenExit = false

		// CRITICAL: Reset terminal state on main screen before writing output
		// This ensures clean state before the full-screen program takes over
		os.Stdout.Write([]byte(ansi.ClearScrollback + ansi.ScrollRegionReset + ansi.CursorHome + ansi.ClearScreen))

		if m.pendingFullScreenOutput != "" && m.interactiveMode == InteractiveModeFullScreen {
			m.logger.Debug("FullScreenReadyMsg: Writing pending full-screen output (%d bytes)", len(m.pendingFullScreenOutput))
			// Write the full-screen program's output (which includes its own alt screen entry)
			os.Stdout.Write([]byte(m.pendingFullScreenOutput))
			m.pendingFullScreenOutput = ""
		} else {
			m.logger.Debug("FullScreenReadyMsg: No pending output (len=%d, mode=%d)", len(m.pendingFullScreenOutput), m.interactiveMode)
		}

		// Continue listening to PTY
		return m, terminal.ListenPTY(m.pty.File)

	case MCPLoadStartMsg:
		// MCP loading has started
		m.logger.Debug("MCP loading started for %d servers", len(msg.Servers))
		for _, name := range msg.Servers {
			m.mcpLoadingTracker.StartLoading(name)
		}
		m.setNotification(fmt.Sprintf("Loading %d MCP servers...", len(msg.Servers)), "loading")
		// Continue listening for progress
		return m, ListenMCPProgress(m.mcpProgressChan)

	case MCPServerLoadedMsg:
		// A single MCP server has finished loading
		if msg.Result.Success {
			m.mcpLoadingTracker.SetSuccess(msg.Result.Name)
			m.logger.Debug("MCP server loaded: %s", msg.Result.Name)
		} else {
			m.mcpLoadingTracker.SetError(msg.Result.Name, msg.Result.Error.Error())
			m.logger.Warn("MCP server failed: %s - %v", msg.Result.Name, msg.Result.Error)
		}
		// Update notification with progress
		loading, success, failed := m.mcpLoadingTracker.GetSummary()
		if loading > 0 {
			m.setNotification(fmt.Sprintf("Loading MCP: %d done, %d loading...", success+failed, loading), "loading")
		}
		// Continue listening for more progress
		return m, ListenMCPProgress(m.mcpProgressChan)

	case MCPLoadCompleteMsg:
		// All MCP servers have finished loading
		m.mcpLoading = false
		successCount := 0
		failCount := 0
		for _, result := range msg.Results {
			if result.Success {
				successCount++
			} else {
				failCount++
			}
		}
		if failCount > 0 {
			m.setNotification(fmt.Sprintf("MCP loaded: %d ok, %d failed (%.1fs)", successCount, failCount, msg.Duration.Seconds()), "warning")
		} else if successCount > 0 {
			m.setNotification(fmt.Sprintf("MCP loaded: %d servers (%.1fs)", successCount, msg.Duration.Seconds()), "success")
		} else {
			m.clearNotification()
		}
		m.logger.Info("MCP loading complete: %d success, %d failed in %v", successCount, failCount, msg.Duration)
		return m, nil

	case NotificationTickMsg:
		// Update loading animation
		if m.notificationManager != nil {
			m.notificationManager.UpdateLoadingAnimation()
		}
		// Continue ticking if we have a loading notification
		if m.notificationManager != nil && m.notificationManager.HasNotification() {
			notif := m.notificationManager.Get()
			if notif != nil && notif.Type == NotificationLoading {
				return m, TickNotification()
			}
		}
		return m, nil

	case AgentStreamStartedMsg:
		// Streaming has started, just log it
		m.logger.Debug("Agent streaming started")
		return m, nil

	case AgentProgressMsg:
		// Handle streaming progress update
		if m.currentBlock != nil && m.currentBlock.Type == BlockTypeAgent {
			if msg.Process != nil {
				// Update the block's process with the latest state
				m.currentBlock.AgentProcess = msg.Process
				// Keep the block expanded during processing
				m.currentBlock.AgentProcess.Collapsed = false
				m.updateViewport()
			}
			// Continue listening for more progress updates
			if m.agentProgressChan != nil {
				return m, StartAgentStreamListener(m.agentProgressChan)
			}
		}
		return m, nil

	case AgentResponseMsg:
		// Handle agent response (final)
		if m.currentBlock != nil && m.currentBlock.Type == BlockTypeAgent {
			if msg.Error != nil {
				m.currentBlock.SetOutput(fmt.Sprintf("❌ Error: %v", msg.Error))
				m.currentBlock.MarkError()
				m.logger.Error("Agent error: %v", msg.Error)
			} else {
				// If we have a process, use it; otherwise use plain output
				if msg.Process != nil {
					m.currentBlock.AgentProcess = msg.Process
					m.currentBlock.SetOutput(msg.Response)
				} else {
					m.currentBlock.SetOutput(msg.Response)
				}
				m.currentBlock.MarkCompleted(0)
				m.logger.Info("Agent response received")
			}
			m.currentBlock = nil
			// Clear the progress channel (don't close it, goroutine might still be writing)
			m.agentProgressChan = nil
			// Reset agent processing state
			m.isAgentProcessing = false
			m.agentCancel = nil
			m.agentCtx = nil
			// Force scroll to bottom after agent task completes to avoid blank area
			// This is needed because viewport height changes when input box reappears
			m.updateSizesWithForceBottom(true)

			// Auto-save session after each conversation turn
			m.saveSession()
		}
		return m, nil

	case ConfirmationRequestMsg:
		// Handle tool confirmation request
		m.logger.Debug("Confirmation request received for tool: %s", msg.Request.ToolName)
		m.confirmationDialog.Show(msg.Request)
		m.updateViewport()
		return m, nil

	case SandboxConfirmationRequestMsg:
		// Handle sandbox violation confirmation request
		m.logger.Debug("Sandbox confirmation request received")
		m.sandboxConfirmDialog.Show(msg.Confirmation)
		m.sandboxConfirmResponse = msg.ResponseChan
		m.updateViewport()
		return m, nil

	case autoCopyMsg:
		// Handle auto-copy after selection delay
		m.handleAutoCopy(msg)
		return m, nil

	case tea.MouseMsg:
		cmd = m.handleMouseMsg(msg)
		if cmd != nil {
			return m, cmd
		}

	case tea.KeyMsg:
		// Handle confirmation dialog first if active (highest priority)
		if m.confirmationDialog.IsActive() {
			handled, state := m.confirmationDialog.HandleKeyWithRunes(msg.String(), msg.Runes)
			if handled {
				// Only process response if user made a final decision (not still inputting)
				if state != ConfirmationStatePending && state != ConfirmationStateInputtingReason {
					// User made a decision
					m.handleConfirmationResponse(state)
				}
				m.updateViewport()
				return m, nil
			}
		}

		// Handle sandbox confirmation dialog if active
		if m.sandboxConfirmDialog.IsActive() {
			handled, resolved, action := m.sandboxConfirmDialog.HandleKey(msg.String())
			if handled {
				if resolved {
					m.handleSandboxConfirmResponse(action)
				}
				m.updateViewport()
				return m, nil
			}
		}

		// Handle history view if visible
		if m.historyView != nil && m.historyView.IsVisible() {
			action := m.historyView.HandleKey(msg.String())
			switch action {
			case "select":
				if selected := m.historyView.GetSelectedSession(); selected != nil {
					m.loadSession(selected.ID)
				}
				m.historyView.Hide()
			case "delete":
				if selected := m.historyView.GetSelectedSession(); selected != nil {
					m.deleteSession(selected.ID)
					// Refresh the view
					sessions := m.sessionManager.ListSessions()
					currentID := m.sessionManager.GetCurrentSessionID()
					m.historyView.Show(sessions, currentID)
				}
			case "delete_all":
				m.deleteAllSessions()
				m.historyView.Hide()
			case "close":
				m.historyView.Hide()
			}
			m.updateViewport()
			return m, nil
		}

		// In full-screen or REPL mode, don't let keys go to the input textarea
		// Keys are forwarded directly to PTY
		if m.interactiveMode == InteractiveModeFullScreen || m.interactiveMode == InteractiveModeREPL {
			cmd = m.handleKeyMsg(msg)
			return m, cmd
		}
		cmd = m.handleKeyMsg(msg)
		if cmd != nil {
			return m, cmd
		}

	case terminal.PtyOutputMsg:
		return m, m.handlePtyOutput(string(msg))

	case CompletionResultMsg:
		return m, m.handleCompletionResult(msg)

	case tea.WindowSizeMsg:
		m.handleWindowResize(msg)
		return m, nil
	}

	// Update input (only in non-interactive modes and when no confirmation dialog)
	// Also skip when a command is running (keys are forwarded to PTY for interactive prompts)
	// Also skip when config page or editors are visible
	isCommandRunning := m.useCommandTracker && m.commandTracker.IsRunning() && m.currentBlock != nil
	isConfigPageVisible := m.configPage != nil && m.configPage.IsVisible()
	isMCPEditorVisible := m.mcpEditor != nil && m.mcpEditor.IsVisible()
	isSubagentsEditorVisible := m.subagentsEditor != nil && m.subagentsEditor.IsVisible()
	isSubagentsConfigPageVisible := m.subagentsConfigPage != nil && m.subagentsConfigPage.IsVisible()
	isLLMConfigPageVisible := m.llmConfigPage != nil && m.llmConfigPage.IsVisible()
	if m.interactiveMode == InteractiveModeNone && !m.confirmationDialog.IsActive() && !isCommandRunning && !isConfigPageVisible && !isMCPEditorVisible && !isSubagentsEditorVisible && !isSubagentsConfigPageVisible && !isLLMConfigPageVisible {
		// WORKAROUND: bubbles/textarea v0.21.0 has an infinite loop bug in wordLeft()
		// when cursor is at line start and the first character is a space.
		// The bug is in the for loop that calls characterLeft(true) which doesn't move
		// the cursor when col=0, but the loop continues because the first char is space.
		// We implement our own safe word navigation to bypass the buggy wordLeft().
		// Note: WordBackward is also disabled in textarea.KeyMap during initialization.
		if keyMsg, ok := msg.(tea.KeyMsg); ok {
			keyStr := keyMsg.String()
			// Handle word backward (alt+left, alt+b) - complete replacement of wordLeft()
			// Also check for raw Alt modifier with left arrow
			if keyStr == "alt+left" || keyStr == "alt+b" || (keyMsg.Alt && keyMsg.Type == tea.KeyLeft) {
				m.safeWordLeft()
				return m, tea.Batch(cmds...)
			}
		}
		m.input, cmd = m.input.Update(msg)
		cmds = append(cmds, cmd)
	}

	return m, tea.Batch(cmds...)
}

// handleConfirmationResponse handles the user's response to a confirmation dialog
func (m *Model) handleConfirmationResponse(state ConfirmationState) {
	if m.confirmationDialog.Request == nil {
		return
	}

	requestID := m.confirmationDialog.Request.ID
	m.logger.Debug("Confirmation response: %v for request %s", state, requestID)

	// Send response to the handler
	if m.confirmationHandler != nil {
		response := agent.ConfirmationResponse{
			RequestID:      requestID,
			Approved:       state == ConfirmationStateApproved || state == ConfirmationStateApprovedAlways,
			AddToWhitelist: state == ConfirmationStateApprovedAlways,
		}
		// Include rejection reason if provided
		if state == ConfirmationStateDeniedWithReason {
			response.RejectReason = m.confirmationDialog.GetRejectReason()
		}
		if err := m.confirmationHandler.Respond(requestID, response); err != nil {
			m.logger.Error("Failed to send confirmation response: %v", err)
		}
	}

	// Hide the dialog
	m.confirmationDialog.Hide()
}

// handleSandboxConfirmResponse handles the user's response to a sandbox violation dialog.
//
// Deprecated: TUI mode is being phased out in favor of PTY Shell mode.
func (m *Model) handleSandboxConfirmResponse(action sandbox.UserAction) {
	m.logger.Debug("Sandbox confirmation response: %v", action)

	if m.sandboxConfirmResponse != nil {
		// Use non-blocking send to prevent TUI main loop from blocking
		// if the agent goroutine has already exited (e.g., context cancelled).
		select {
		case m.sandboxConfirmResponse <- sandboxConfirmResponse{
			Action: action,
			Err:    nil,
		}:
		default:
			m.logger.Warn("Sandbox confirm response channel full or closed, dropping response")
		}
		m.sandboxConfirmResponse = nil
	}

	m.sandboxConfirmDialog.Hide()
}

// safeWordLeft moves the cursor one word to the left in the textarea.
// This is a safe replacement for bubbles/textarea's wordLeft() which has an
// infinite loop bug when cursor is at line start and first character is space.
func (m *Model) safeWordLeft() {
	value := m.input.Value()
	if value == "" {
		return
	}

	// Get current cursor position (linear position in the full text)
	lines := strings.Split(value, "\n")
	currentLine := m.input.Line()
	lineInfo := m.input.LineInfo()

	// Calculate linear cursor position in runes
	pos := 0
	for i := 0; i < currentLine && i < len(lines); i++ {
		pos += len([]rune(lines[i])) + 1 // +1 for newline
	}
	pos += lineInfo.CharOffset

	if pos == 0 {
		return // Already at start
	}

	// Convert to runes for proper Unicode handling
	runes := []rune(value)
	if pos > len(runes) {
		pos = len(runes)
	}

	// Skip spaces backward
	for pos > 0 && unicode.IsSpace(runes[pos-1]) {
		pos--
	}

	// Skip non-spaces backward (the word)
	for pos > 0 && !unicode.IsSpace(runes[pos-1]) {
		pos--
	}

	// Now move cursor to the new position
	// Count how many lines and what column we're at
	newLine := 0
	col := 0
	for i := 0; i < pos; i++ {
		if runes[i] == '\n' {
			newLine++
			col = 0
		} else {
			col++
		}
	}

	// Move cursor to the target position
	// First, move to the correct line
	for m.input.Line() > newLine {
		m.input.CursorUp()
	}
	for m.input.Line() < newLine {
		m.input.CursorDown()
	}

	// Then set the column position
	m.input.SetCursor(col)
}

// Cleanup performs cleanup operations
func (m *Model) Cleanup() {
	m.logger.Info("Cleanup started")

	// Save session before cleanup
	m.saveSession()

	if m.pty.Cmd != nil && m.pty.Cmd.Process != nil {
		m.pty.Cmd.Process.Signal(syscall.SIGTERM)
	}
	if m.pty.File != nil {
		m.pty.Close()
	}
	if m.agent != nil {
		if err := m.agent.Close(); err != nil {
			m.logger.Error("Failed to close agent: %v", err)
		}
	}
	if m.sessionManager != nil {
		if err := m.sessionManager.Close(); err != nil {
			m.logger.Error("Failed to close session manager: %v", err)
		}
	}
	m.logger.Info("Cleanup completed")
}

// restoreSession initializes a new session on program start.
// Previous sessions are preserved in history but not automatically restored.
func (m *Model) restoreSession() {
	if m.sessionManager == nil {
		return
	}

	// Always create a new session on program start
	sess := m.sessionManager.NewSession()
	m.logger.Info("Started new session: %s", sess.ID)

	// Clear agent history for fresh start
	if m.agent != nil {
		m.agent.ClearHistory()
	}
}

// saveSession saves the current session with agent history.
//
// Design note — why memory extraction is async:
//   Auto memory extraction issues an LLM call that can easily take several
//   seconds (longer on slow networks). Running it synchronously here made
//   `/new` and `/history` feel frozen because the Bubble Tea Update loop
//   is blocked until this function returns. We therefore fire it off in a
//   goroutine with its own timeout so the UI can switch sessions instantly.
//   The on-disk session save itself stays synchronous so that the new
//   session is never observed before the old one hits the filesystem.
func (m *Model) saveSession() {
	if m.sessionManager == nil {
		return
	}

	// Get raw agent history and save to session
	if m.agent != nil {
		// Use GetRawHistory to get complete conversation history including tool calls
		rawHistory := m.agent.GetRawHistory()
		m.logger.Debug("saveSession: agent raw history has %d messages", len(rawHistory))
		if len(rawHistory) > 0 {
			m.logger.Debug("saveSession: setting %d messages to session", len(rawHistory))
			m.sessionManager.SetMessages(rawHistory)
		} else {
			m.logger.Debug("saveSession: agent history is empty, not updating session messages")
		}

		// Auto-extract memories from conversation as a fallback
		// (in case the LLM didn't proactively use update_memory during the
		// conversation). This fires off an LLM request, so it must NOT run
		// on the UI goroutine — see the function comment above.
		agentRef := m.agent
		loggerRef := m.logger
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := agentRef.ExtractMemoriesFromConversation(ctx); err != nil {
				loggerRef.Warn("Failed to extract memories from conversation: %v", err)
			}
		}()
	}

	if err := m.sessionManager.SaveSession(); err != nil {
		m.logger.Error("Failed to save session: %v", err)
	} else {
		m.logger.Debug("Session saved")
	}
}

// newSession creates a new session and clears agent history.
func (m *Model) newSession() {
	if m.sessionManager == nil {
		return
	}

	m.logger.Info("newSession: starting new session creation")

	// Save current session first
	m.saveSession()

	// Create new session
	sess := m.sessionManager.NewSession()
	m.logger.Info("newSession: created new session: %s", sess.ID)

	// Clear agent history
	if m.agent != nil {
		m.agent.ClearHistory()
		m.logger.Debug("newSession: cleared agent history")
	}

	// Show info block
	infoBlock := NewInfoBlock(m.nextBlockID, "✨ Started new session")
	m.nextBlockID++
	m.blocks = append(m.blocks, infoBlock)
	m.updateViewport()
}

// loadSession loads a session by ID.
func (m *Model) loadSession(sessionID string) {
	if m.sessionManager == nil {
		return
	}

	// Save current session first
	m.saveSession()

	// Load the selected session
	sess, err := m.sessionManager.LoadSession(sessionID)
	if err != nil {
		m.logger.Error("Failed to load session: %v", err)
		infoBlock := NewInfoBlock(m.nextBlockID, fmt.Sprintf("❌ Failed to load session: %v", err))
		m.nextBlockID++
		m.blocks = append(m.blocks, infoBlock)
		m.updateViewport()
		return
	}

	// Restore agent history from session
	if m.agent != nil {
		m.agent.ClearHistory()
		if len(sess.Messages) > 0 {
			m.agent.SetHistory(sess.Messages)
			m.logger.Debug("Restored %d messages to agent history", len(sess.Messages))
		}
	}

	// Add info block showing loaded session (before history blocks)
	m.logger.Info("Loaded session: %s (%s)", sess.ID, sess.Title)
	infoBlock := NewInfoBlock(m.nextBlockID, fmt.Sprintf("📂 Loaded session: %s", sess.Title))
	m.nextBlockID++
	m.blocks = append(m.blocks, infoBlock)

	// Render session messages as UI blocks (appended after info block)
	m.renderSessionMessages(sess.Messages)

	m.updateViewport()
}

// deleteSession deletes a session by ID.
func (m *Model) deleteSession(sessionID string) {
	if m.sessionManager == nil {
		return
	}

	if err := m.sessionManager.DeleteSession(sessionID); err != nil {
		m.logger.Error("Failed to delete session: %v", err)
		return
	}

	m.logger.Info("Deleted session: %s", sessionID)
}

// deleteAllSessions deletes all sessions.
func (m *Model) deleteAllSessions() {
	if m.sessionManager == nil {
		return
	}

	if err := m.sessionManager.DeleteAllSessions(); err != nil {
		m.logger.Error("Failed to delete all sessions: %v", err)
		infoBlock := NewInfoBlock(m.nextBlockID, fmt.Sprintf("❌ Failed to delete sessions: %v", err))
		m.nextBlockID++
		m.blocks = append(m.blocks, infoBlock)
		m.updateViewport()
		return
	}

	// Create a new session after deleting all
	m.sessionManager.NewSession()

	// Clear agent history
	if m.agent != nil {
		m.agent.ClearHistory()
	}

	m.logger.Info("Deleted all sessions")
	infoBlock := NewInfoBlock(m.nextBlockID, "🗑 Deleted all sessions")
	m.nextBlockID++
	m.blocks = append(m.blocks, infoBlock)
	m.updateViewport()
}

// renderSessionMessages renders session messages as UI blocks.
// This converts llm.Content messages into displayable blocks for the UI,
// including thinking steps, tool calls, and tool results.
func (m *Model) renderSessionMessages(messages []llm.Content) {
	if len(messages) == 0 {
		return
	}

	m.logger.Debug("Rendering %d session messages", len(messages))

	// Track user questions and build agent process for each
	var currentUserInput string
	var currentProcess *AgentProcess
	var stepNumber int

	flushBlock := func() {
		if currentUserInput != "" && currentProcess != nil {
			block := NewHistoryAgentBlock(m.nextBlockID, currentUserInput)
			m.nextBlockID++
			block.AgentProcess = currentProcess
			// Set output from final answer
			if currentProcess.FinalAnswer != "" {
				block.SetOutput(currentProcess.FinalAnswer)
			}
			block.MarkCompleted(0)
			// Mark process as complete and collapsed for history blocks
			currentProcess.IsComplete = true
			currentProcess.Collapsed = true
			m.blocks = append(m.blocks, block)
		}
		currentUserInput = ""
		currentProcess = nil
		stepNumber = 0
	}

	for _, msg := range messages {
		switch msg.Role {
		case "user":
			// Check if this user message contains tool responses (FunctionResponse)
			// In OpenAI format, tool responses come as user messages with FunctionResponse parts
			hasToolResponse := false
			for _, part := range msg.Parts {
				if part.FunctionResponse != nil {
					hasToolResponse = true
					break
				}
			}

			if hasToolResponse && currentProcess != nil {
				// This is a tool response message, process it
				for _, part := range msg.Parts {
					if part.FunctionResponse != nil {
						// Extract result from response
						result := ""
						if resp := part.FunctionResponse.Response; resp != nil {
							if r, ok := resp["result"]; ok {
								result = fmt.Sprintf("%v", r)
							} else if r, ok := resp["output"]; ok {
								result = fmt.Sprintf("%v", r)
							} else if r, ok := resp["content"]; ok {
								result = fmt.Sprintf("%v", r)
							} else {
								// Fallback: serialize the whole response
								result = fmt.Sprintf("%v", resp)
							}
						}
						currentProcess.AddObservationWithStep(stepNumber, result)
					}
				}
				// After processing tool responses, increment step for next action
				stepNumber++
				continue
			}

			// Extract user text from parts (real user question)
			userText := ""
			for _, part := range msg.Parts {
				if part.Text != "" {
					userText = strings.TrimSpace(part.Text)
					break
				}
			}

			// Skip empty user messages
			if userText == "" {
				continue
			}

			// Flush previous block if exists
			flushBlock()

			// Start new block
			currentUserInput = userText
			currentProcess = NewAgentProcess()
			stepNumber = 0

		case "model", "assistant":
			if currentProcess == nil {
				// No user input yet, skip
				continue
			}

			// Check what this message contains
			hasToolCalls := false
			for _, part := range msg.Parts {
				if part.FunctionCall != nil {
					hasToolCalls = true
					break
				}
			}

			for _, part := range msg.Parts {
				// Handle thinking/reasoning from Part.Thought (for models that support it)
				if part.Thought != "" {
					stepNumber++
					currentProcess.AddThoughtWithStep(stepNumber, part.Thought)
				}

				// Handle text content
				// If message has tool calls, text is "thinking" content
				// If message has no tool calls, text is final answer
				if part.Text != "" {
					text := strings.TrimSpace(part.Text)
					if text != "" {
						if hasToolCalls {
							// Text before tool calls is thinking
							if stepNumber == 0 {
								stepNumber = 1
							}
							currentProcess.AddThoughtWithStep(stepNumber, text)
						} else {
							// No tool calls, this is the final answer
							currentProcess.FinalAnswer = text
						}
					}
				}

				// Handle tool calls
				if part.FunctionCall != nil {
					// If stepNumber is 0, this is a new step
					if stepNumber == 0 {
						stepNumber = 1
					}
					currentProcess.AddActionWithStep(stepNumber, part.FunctionCall.Name, part.FunctionCall.Args)
				}
			}

		case "tool":
			if currentProcess == nil {
				continue
			}

			// Handle tool responses (standard format)
			for _, part := range msg.Parts {
				if part.FunctionResponse != nil {
					// Extract result from response
					result := ""
					if resp := part.FunctionResponse.Response; resp != nil {
						if r, ok := resp["result"]; ok {
							result = fmt.Sprintf("%v", r)
						} else if r, ok := resp["output"]; ok {
							result = fmt.Sprintf("%v", r)
						} else if r, ok := resp["content"]; ok {
							result = fmt.Sprintf("%v", r)
						} else {
							// Fallback: serialize the whole response
							result = fmt.Sprintf("%v", resp)
						}
					}
					currentProcess.AddObservationWithStep(stepNumber, result)
				}
			}
			// After tool response, increment step for next action
			stepNumber++
		}
	}

	// Flush the last block
	flushBlock()

	m.logger.Debug("Rendered %d blocks from session messages", len(m.blocks))
}

// injectShellHooks injects preexec/precmd hooks into the bash shell
// This should be called after shell is fully initialized (prompt detected)
func (m *Model) injectShellHooks() {
	if m.pty == nil || m.pty.File == nil {
		m.logger.Warn("Cannot inject hooks: PTY not initialized")
		m.useCommandTracker = false
		return
	}

	// Generate bash hook script
	hookScript := ShellHooksScript()

	// Mark hooks as initializing - PTY output will be ignored until first precmd
	m.hooksInitializing = true

	// Inject hooks into the shell, followed by a no-op command ":" to trigger precmd.
	// This is necessary because PROMPT_COMMAND only runs before showing the next prompt.
	// On some machines with simple shell configs, the prompt won't refresh automatically
	// after sourcing the hooks script, leaving hooksInitializing=true forever.
	// The ":" command forces the shell to complete a command cycle and trigger precmd.
	_, err := m.pty.File.Write([]byte(hookScript + "\n:\n"))
	if err != nil {
		m.logger.Error("Failed to inject hooks: %v", err)
		m.useCommandTracker = false
		m.hooksInitializing = false
		return
	}

	m.logger.Info("Successfully injected bash hooks for command tracking")
}

// SetMockMode enables or disables mock mode for UI testing
func (m *Model) SetMockMode(enabled bool) {
	m.mockMode = enabled
	m.logger.Debug("Mock mode: %v", enabled)
}

// SetMockWelcome sets up a mock welcome message for demo mode
func (m *Model) SetMockWelcome() {
	welcomeMsg := GenerateMockWelcomeMessage()
	block := NewWelcomeBlock(m.nextBlockID, welcomeMsg)
	m.nextBlockID++
	m.blocks = append(m.blocks, block)
	m.updateViewport()
	m.logger.Debug("Mock welcome message added")
}

// sendConfirmationRequest sends a confirmation request to the UI.
// This is called from the confirmation handler callback (in a goroutine).
func (m *Model) sendConfirmationRequest(request *agent.ConfirmationRequest) {
	// Convert agent request to UI request.
	// Post Phase-4: RiskAssessment was removed; the dialog renders the raw
	// command content and the caller's BashDecision (when available) is
	// sufficient for any advisory messaging.
	uiRequest := &ConfirmationRequest{
		ID:         request.ID,
		ToolName:   request.ToolName,
		Parameters: request.ToolCall.Parameters,
		StepNumber: request.StepNumber,
	}

	// Show the dialog directly (we're in the UI goroutine context via callback)
	m.confirmationDialog.Show(uiRequest)
	m.logger.Debug("Confirmation dialog shown for tool: %s", request.ToolName)
}

// hasUnfinishedAgentTask checks if there's an unfinished agent task
func (m *Model) hasUnfinishedAgentTask() bool {
	// Check if currentBlock is an agent block that's still processing
	if m.currentBlock != nil && m.currentBlock.Type == BlockTypeAgent {
		if m.currentBlock.Status == "processing" || m.currentBlock.Status == "running" {
			return true
		}
	}
	return m.isAgentProcessing
}

// cancelAgentTask cancels the current agent task
func (m *Model) cancelAgentTask() {
	m.logger.Info("Cancelling agent task")

	// Cancel the context to stop the agent goroutine
	if m.agentCancel != nil {
		m.agentCancel()
		m.agentCancel = nil
		m.agentCtx = nil
	}

	// Close the progress channel to stop the listener
	if m.agentProgressChan != nil {
		// Don't close the channel directly - the goroutine might still be writing
		// Just set it to nil to signal we're done
		m.agentProgressChan = nil
	}

	// Mark the current block as cancelled
	if m.currentBlock != nil && m.currentBlock.Type == BlockTypeAgent {
		m.currentBlock.SetOutput("⚠️ Task cancelled by user")
		m.currentBlock.Status = "cancelled"
		m.currentBlock = nil
	}

	// Sanitize history to remove incomplete tool calls
	// This prevents API errors like "An assistant message with 'tool_calls' must be followed by tool messages"
	if m.agent != nil {
		m.agent.SanitizeHistory()
		// Also drop a dangling user message if the cancel happened before
		// any assistant response was produced — otherwise it would later
		// be persisted as a stale "session" titled with the mistyped input.
		m.agent.DropTrailingUserMessage()
	}

	// Reset agent processing state
	m.isAgentProcessing = false

	m.updateSizes() // Restore viewport size after cancellation
	m.logger.Info("Agent task cancelled")
}

// setNotification sets a notification message to be displayed in the help text area
func (m *Model) setNotification(message string, notifType string) {
	if m.notificationManager == nil {
		return
	}

	var nt NotificationType
	switch notifType {
	case "info":
		nt = NotificationInfo
	case "success":
		nt = NotificationSuccess
	case "warning":
		nt = NotificationWarning
	case "error":
		nt = NotificationError
	case "loading":
		nt = NotificationLoading
	default:
		nt = NotificationInfo
	}

	m.notificationManager.Set(message, nt)
}

// clearNotification clears the current notification
func (m *Model) clearNotification() {
	if m.notificationManager != nil {
		m.notificationManager.Clear()
	}
}

// getCollapsibleBlocks returns all collapsible blocks in order (oldest first)
func (m *Model) getCollapsibleBlocks() []*Block {
	var collapsible []*Block
	for _, block := range m.blocks {
		if block.IsCollapsible() {
			collapsible = append(collapsible, block)
		}
	}
	return collapsible
}

// findBlockByID finds a block by its ID
func (m *Model) findBlockByID(id int) *Block {
	for _, block := range m.blocks {
		if block.ID == id {
			return block
		}
	}
	return nil
}

// toggleSelectedCollapsibleBlock toggles ALL collapsible blocks at once
// All blocks will be expanded if any is collapsed, or all collapsed if all are expanded
func (m *Model) toggleSelectedCollapsibleBlock() {
	collapsible := m.getCollapsibleBlocks()
	if len(collapsible) == 0 {
		return
	}

	// Determine the target state: if any block is collapsed, expand all; otherwise collapse all
	anyCollapsed := false
	for _, block := range collapsible {
		if block.IsCollapsed() {
			anyCollapsed = true
			break
		}
	}

	// Toggle all blocks to the target state
	for _, block := range collapsible {
		if anyCollapsed {
			// Expand all: only toggle if currently collapsed
			if block.IsCollapsed() {
				block.ToggleCollapse()
			}
		} else {
			// Collapse all: only toggle if currently expanded
			if !block.IsCollapsed() {
				block.ToggleCollapse()
			}
		}
	}

	m.updateViewport()
}

// updateCurrentWorkDir updates the current working directory from PTY
func (m *Model) updateCurrentWorkDir() {
	if m.pty != nil && m.pty.Cmd != nil && m.pty.Cmd.Process != nil {
		cwdLink := fmt.Sprintf("/proc/%d/cwd", m.pty.Cmd.Process.Pid)
		if cwd, err := os.Readlink(cwdLink); err == nil {
			m.currentWorkDir = cwd
		}
	}
}

// getCurrentWorkDir returns the current working directory for display
func (m *Model) getCurrentWorkDir() string {
	// Update the working directory
	m.updateCurrentWorkDir()

	if m.currentWorkDir == "" {
		return ""
	}

	// Shorten home directory to ~
	homeDir, err := os.UserHomeDir()
	if err == nil && strings.HasPrefix(m.currentWorkDir, homeDir) {
		return "~" + m.currentWorkDir[len(homeDir):]
	}
	return m.currentWorkDir
}
