// Package agent provides intelligent agent capabilities for the smart shell.
package agent

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/oekit/concurrency/async"

	"github.com/tuxbuddy/ai-agent/internal/agent/callback"
	"github.com/tuxbuddy/ai-agent/internal/agent/executor"
	"github.com/tuxbuddy/ai-agent/internal/agent/prompt"
	"github.com/tuxbuddy/ai-agent/internal/agent/subagent"
	"github.com/tuxbuddy/ai-agent/internal/config"
	"github.com/tuxbuddy/ai-agent/internal/llm"
	"github.com/tuxbuddy/ai-agent/internal/mcp"
	"github.com/tuxbuddy/ai-agent/internal/memory"
	"github.com/tuxbuddy/ai-agent/internal/mode"
	"github.com/tuxbuddy/ai-agent/internal/sandbox"
	"github.com/tuxbuddy/ai-agent/internal/skills"
	"github.com/tuxbuddy/ai-agent/internal/ssh"
	"github.com/tuxbuddy/ai-agent/internal/tools"
	"github.com/tuxbuddy/ai-agent/pkg/logger"
)

// Module logger for agent package.
var log *logger.Logger

func init() {
	log = logger.Default().WithModule("agent")
}

// SetLogger sets the logger for the agent package.
func SetLogger(l *logger.Logger) {
	log = l.WithModule("agent")
	executor.SetLogger(l)
	subagent.SetLogger(l)
	llm.SetLogger(l)
	skills.SetLogger(l)
}

// InitWarning represents a warning or error during agent initialization.
type InitWarning struct {
	Component string // Component that generated the warning (e.g., "MCP", "SubAgent")
	Name      string // Name of the specific item (e.g., server name, sub-agent name)
	Message   string // Warning/error message
	IsError   bool   // true if this is an error, false if just a warning
}

// SmartOpsAgent is an intelligent operations agent with file reading and command execution capabilities.
type SmartOpsAgent struct {
	// configMu guards reads/writes of the config pointer below. It is
	// taken in WRITE mode by ReloadConfig / UpdateConfig (which swap
	// the pointer) and in READ mode by every accessor that reaches
	// into a.config. This prevents the data race between the async
	// MCP loader (which reads a.config.MCPServers from a goroutine)
	// and a concurrent reload from the UI / config-page.
	configMu        sync.RWMutex
	config          *config.AgentConfig
	configPath      string // path to config.yaml (or legacy config.json)
	toolRegistry    *tools.Registry
	mcpManager      *mcp.MCPManager
	subAgentManager *subagent.Manager
	skillManager    *skills.Manager
	executor        executor.Executor
	reactExecutor   *executor.ReActExecutor        // 传统引擎引用（确认执行函数注入）
	runtimeExecutor *executor.RuntimeReActExecutor // runtime 引擎引用（同上，issue #1）
	llmExecutor     *llm.ToolExecutor              // Keep reference for system prompt updates
	// policyEngine        *policy.Engine
	initWarnings        []InitWarning
	initWarningsMu      sync.Mutex // protects initWarnings for async MCP loading
	confirmationHandler *AsyncConfirmationHandler
	// Sandbox security
	sandboxManager     *sandbox.Manager
	sandboxConfirmFunc tools.SandboxConfirmFunc
	// Memory management
	memoryManager *memory.Manager
	memoryLoader  *memory.Loader

	// 运行模式运行时（issue #3）。mode==nil 或 mode.res.Mode==local 时
	// 一切行为与引入模式语义之前完全一致；managed 模式下对话回合路由
	// 到 ai-service，managedHistory/managedSessionID 为本地只读镜像。
	mode             *modeRuntime
	remoteMu         sync.Mutex // 保护 managed 镜像历史与远端会话 ID
	managedHistory   []llm.Content
	managedSessionID string

	// SSH 多主机诊断池（issue #4）。nil = 未启用（不注册工具）。
	// sshPool.Close 由 agent.Close 调用，回收整链连接与后台 goroutine。
	sshPool       *ssh.Pool
	sshStopMF     func() // 周期指标日志停止函数
	promptBuilder *prompt.Builder
}

// getConfig returns the current config under read lock.
func (a *SmartOpsAgent) getConfig() *config.AgentConfig {
	a.configMu.RLock()
	defer a.configMu.RUnlock()
	return a.config
}

// setConfig swaps the config pointer under write lock.
func (a *SmartOpsAgent) setConfig(cfg *config.AgentConfig) {
	a.configMu.Lock()
	a.config = cfg
	a.configMu.Unlock()
}

// initContext holds shared state during agent initialization.
type initContext struct {
	manageSession *mode.ManageClient // explicitly supplied, never saved in AgentConfig
	cfg           *config.AgentConfig
	configPath    string // path to config.yaml (or legacy config.json)
	subagentsPath string // path to subagents.yaml (or legacy subagents.json)
	projectRoot   string // project root directory for skills
	warnings      []InitWarning
}

// addWarning adds an initialization warning/error.
func (ic *initContext) addWarning(component, name, message string, isError bool) {
	ic.warnings = append(ic.warnings, InitWarning{
		Component: component,
		Name:      name,
		Message:   message,
		IsError:   isError,
	})
	if isError {
		log.Error("[%s/%s] %s", component, name, message)
	} else {
		log.Warn("[%s/%s] %s", component, name, message)
	}
}

// initMCPManager creates the MCP manager without loading servers.
// Servers will be loaded asynchronously by the UI layer.
func initMCPManager() *mcp.MCPManager {
	return mcp.NewMCPManager()
}

// sandboxLogAdapter wraps our logger for the sandbox package.
type sandboxLogAdapter struct {
	l *logger.Logger
}

func (s *sandboxLogAdapter) Debug(format string, args ...interface{}) { s.l.Debug(format, args...) }
func (s *sandboxLogAdapter) Info(format string, args ...interface{})  { s.l.Info(format, args...) }
func (s *sandboxLogAdapter) Warn(format string, args ...interface{})  { s.l.Warn(format, args...) }
func (s *sandboxLogAdapter) Error(format string, args ...interface{}) { s.l.Error(format, args...) }

// initSandboxManager creates the sandbox manager based on config.
func initSandboxManager(ic *initContext) *sandbox.Manager {
	var sandboxCfg *sandbox.Config
	if ic.cfg.Sandbox != nil {
		sandboxCfg = &sandbox.Config{
			Mode:             ic.cfg.Sandbox.Mode,
			PreferredBackend: ic.cfg.Sandbox.PreferredBackend,
			DefaultPolicy:    ic.cfg.Sandbox.DefaultPolicy,
			ExtraReadPaths:   ic.cfg.Sandbox.ExtraReadPaths,
			ExtraWritePaths:  ic.cfg.Sandbox.ExtraWritePaths,
			SeccompAction:    ic.cfg.Sandbox.SeccompAction,
			ToolPolicies:     ic.cfg.Sandbox.ToolPolicies,
			ExemptCommands:   ic.cfg.Sandbox.ExemptCommands,
			BwrapPath:        ic.cfg.Sandbox.BwrapPath,
			IsolateNetwork:   ic.cfg.Sandbox.IsolateNetwork,
			WorkDir:          ic.cfg.Sandbox.WorkDir,
			AuditLogPath:     ic.cfg.Sandbox.AuditLogPath,
			AllowUnsandboxed: ic.cfg.Sandbox.AllowUnsandboxed,
		}
		if ic.cfg.Sandbox.IsolatePID != nil {
			sandboxCfg.IsolatePID = *ic.cfg.Sandbox.IsolatePID
		} else {
			sandboxCfg.IsolatePID = true
		}
	}

	mgr, err := sandbox.NewManager(&sandboxLogAdapter{log}, sandboxCfg)
	if err != nil {
		ic.addWarning("Sandbox", "init", fmt.Sprintf("failed to initialize: %v", err), false)
		return nil
	}

	log.Info("Sandbox initialized: %s", mgr.StatusString())
	return mgr
}

// initSubAgents creates and registers sub-agents.
func initSubAgents(ctx context.Context, ic *initContext, toolRegistry *tools.Registry) *subagent.Manager {
	manager := subagent.NewManager()

	subAgentConfigs, err := ic.cfg.GetAllSubAgents()
	if err != nil {
		ic.addWarning("SubAgent", "config", fmt.Sprintf("failed to load config (check %s)", ic.subagentsPath), true)
	}
	if len(subAgentConfigs) == 0 {
		return manager
	}

	for _, cfg := range subAgentConfigs {
		subAgentRegistry := tools.NewRegistry()

		// Register built-in tools
		for _, toolName := range cfg.BuiltinTools {
			if tool, ok := toolRegistry.Get(toolName); ok {
				subAgentRegistry.Register(tool)
			}
		}

		// Start MCP servers for this sub-agent
		if len(cfg.MCPServers) > 0 {
			subAgentMCPManager := mcp.NewMCPManager()
			for _, serverConfig := range cfg.MCPServers {
				if err := subAgentMCPManager.StartServer(ctx, serverConfig); err != nil {
					ic.addWarning("SubAgent.MCP", fmt.Sprintf("%s/%s", cfg.Name, serverConfig.Name), fmt.Sprintf("%s (check %s)", err.Error(), ic.subagentsPath), true)
					continue
				}
			}
			if err := subAgentMCPManager.DiscoverAndRegisterTools(ctx, subAgentRegistry); err != nil {
				ic.addWarning("SubAgent.MCP", cfg.Name, fmt.Sprintf("failed to discover tools (check %s)", ic.subagentsPath), true)
				continue
			}
		}

		// Create LLM client for this sub-agent (each sub-agent needs its own client
		// to have independent conversation history and tool registry)
		llmClient, err := llm.NewClientFromAgentConfig(ic.cfg, "")
		if err != nil {
			ic.addWarning("SubAgent", cfg.Name, fmt.Sprintf("LLM client error (check %s)", ic.configPath), true)
			continue
		}

		// Create executor with the sub-agent's tool registry so LLM knows available tools
		var registryAdapter llm.ToolRegistry
		if subAgentRegistry != nil {
			registryAdapter = tools.NewRegistryAdapter(subAgentRegistry)
		}
		subAgentExecutor := llm.NewToolExecutor(llmClient, registryAdapter, "", nil)

		definition := configToSubAgentDefinition(cfg, subAgentRegistry)
		sa, err := subagent.NewWithRegistry(definition, subAgentExecutor, subAgentRegistry)
		if err != nil {
			ic.addWarning("SubAgent", cfg.Name, fmt.Sprintf("creation failed (check %s)", ic.subagentsPath), true)
			continue
		}
		if err := manager.Register(sa); err != nil {
			ic.addWarning("SubAgent", cfg.Name, fmt.Sprintf("registration failed (check %s)", ic.subagentsPath), true)
			continue
		}
	}

	manager.RegisterAsTools(toolRegistry)
	return manager
}

// initLLMExecutor creates the LLM client and tool executor.
func initLLMExecutor(ic *initContext, toolRegistry *tools.Registry, skillManager *skills.Manager) (*llm.ToolExecutor, *prompt.Builder, error) {
	promptBuilder := prompt.NewBuilder(ic.cfg, toolRegistry, skillManager)
	systemPrompt, err := promptBuilder.Build()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to build system prompt: %w", err)
	}

	llmClient, err := llm.NewClientFromAgentConfig(ic.cfg, systemPrompt)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create LLM client: %w", err)
	}

	var registryAdapter llm.ToolRegistry
	if toolRegistry != nil {
		registryAdapter = tools.NewRegistryAdapter(toolRegistry)
	}

	exec := llm.NewToolExecutor(llmClient, registryAdapter, systemPrompt, nil)
	return exec, promptBuilder, nil
}

// initReActExecutor creates the conversation-loop executor.
//
// issue #1 迁移期双跑：默认传统自研 ReActExecutor（engine=legacy）；
// agent.use_runtime_loop（或环境变量 AI_USE_RUNTIME_LOOP）切换到
// runtime agentloop 引擎（engine=runtime）。两引擎共用同一确认感知
// 工具执行函数注入面与 system 提示访问器（见 executor.ReActConfig）。
func initReActExecutor(cfg *config.AgentConfig, llmExecutor *llm.ToolExecutor, toolRegistry *tools.Registry) executor.Executor {
	base := executor.ReActConfig{
		Executor:     llmExecutor,
		ToolRegistry: toolRegistry,
		MaxSteps:     cfg.MaxReActSteps,
		SystemPrompt: llmExecutor.GetSystemPrompt,
	}
	if cfg.ResolveUseRuntimeLoop() {
		re, err := executor.NewRuntimeReActExecutor(base)
		if err == nil {
			log.Info("[engine=%s] 回合循环引擎已启用（agent.use_runtime_loop）", executor.RuntimeLoopName)
			return re
		}
		// 装配失败降级传统引擎并告警——产品不能因引擎切换不可用。
		log.Warn("[engine=%s] 装配失败，降级传统引擎: %v", executor.RuntimeLoopName, err)
	}
	log.Info("[engine=%s] 传统自研 ReAct 循环（默认；use_runtime_loop 可切换）", executor.LegacyLoopName)
	return executor.NewReActExecutor(base)
}

// // NewSmartOpsAgent creates a new smart operations agent.
// func NewSmartOpsAgent(configPath string) (*SmartOpsAgent, error) {
// 	return NewSmartOpsAgentWithOptions(configPath)
// }

// NewSmartOpsAgentWithOptions creates a new smart operations agent with options.
// If loadMCPSync is false, MCP servers will not be loaded during initialization.
// Call LoadMCPServersAsync() to load them later.
func NewSmartOpsAgent(configPath string) (*SmartOpsAgent, error) {
	return NewSmartOpsAgentWithManage(configPath, nil)
}

// NewSmartOpsAgentWithManage shares the verified per-terminal client with all
// host tools. Credentials stay outside the editable agent configuration.
func NewSmartOpsAgentWithManage(configPath string, session *mode.ManageClient) (*SmartOpsAgent, error) {
	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}

	log.Debug("SmartOpsAgent initialization started")

	// Get project root from current working directory
	projectRoot, _ := os.Getwd()

	ic := &initContext{
		manageSession: session,
		cfg:           cfg,
		configPath:    configPath,
		subagentsPath: config.GetDefaultSubAgentsConfigPath(),
		projectRoot:   projectRoot,
	}

	// Create tool registry and register built-in tools
	toolRegistry := tools.NewRegistry()
	tools.RegisterAllTools(toolRegistry)

	// 运行模式装配（issue #3）：managed/hybrid 按需注册远端客户端与
	// 主机资产只读工具；失败降级 local 并记录 initWarning。必须在
	// prompt/executor 装配之前完成，保证系统提示能看到 host 资产工具。
	agentMode := initModeRuntime(ic, cfg, toolRegistry)
	if session != nil && agentMode.manage != session {
		return nil, fmt.Errorf("Manage session could not be attached")
	}

	// SSH 多主机诊断池装配（issue #4）：enabled 时注册 host_diag /
	// host_exec（后者默认变更类）。失败只告警不阻断启动。
	agentSSHPool, sshStopMetrics := initSSHPool(ic, cfg, toolRegistry)

	// Initialize skills manager
	skillManager, err := skills.InitializeSkills(projectRoot)
	if err != nil {
		ic.addWarning("Skills", "init", fmt.Sprintf("failed to initialize skills: %v", err), false)
	}
	// Register use_skill tool
	if skillManager != nil {
		skillManager.RegisterAsTools(toolRegistry)
	}

	// Initialize MCP manager (servers will be loaded asynchronously by UI)
	mcpManager := initMCPManager()

	// Initialize sandbox manager
	sandboxMgr := initSandboxManager(ic)

	// Initialize sub-agents (they may have their own MCP servers)
	initCtx, initCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer initCancel()
	subAgentManager := initSubAgents(initCtx, ic, toolRegistry)

	// Initialize LLM executor
	llmExecutor, promptBuilder, err := initLLMExecutor(ic, toolRegistry, skillManager)
	if err != nil {
		return nil, err
	}

	// Initialize conversation-loop executor（issue #1：引擎按配置双跑）
	executorImpl := initReActExecutor(cfg, llmExecutor, toolRegistry)

	agent := &SmartOpsAgent{
		config:          cfg,
		configPath:      configPath,
		toolRegistry:    toolRegistry,
		mcpManager:      mcpManager,
		subAgentManager: subAgentManager,
		skillManager:    skillManager,
		executor:        executorImpl,
		llmExecutor:     llmExecutor,
		promptBuilder:   promptBuilder,
		initWarnings:    ic.warnings,
		sandboxManager:  sandboxMgr,
		mode:            agentMode,
		sshPool:         agentSSHPool,
		sshStopMF:       sshStopMetrics,
	}
	// 保留具体类型引用：确认执行函数注入仍按引擎分派（见
	// SetConfirmationHandler）。
	if re, ok := executorImpl.(*executor.ReActExecutor); ok {
		agent.reactExecutor = re
	}
	if re, ok := executorImpl.(*executor.RuntimeReActExecutor); ok {
		agent.runtimeExecutor = re
	}
	return agent, nil
}

// mcpToolDiscoveryTimeout caps the time we wait for ListTools across
// all MCP servers after each one has finished its initial connect.
// Without this, a server whose stream silently stops emitting frames
// can wedge agent startup forever (DiscoverAndRegisterTools -> per-server
// ListTools -> blocked Receive). 10s is generous for healthy servers
// and short enough to keep the UX responsive when one is broken.
const mcpToolDiscoveryTimeout = 10 * time.Second

// LoadMCPServersAsync loads MCP servers asynchronously.
// The callback is called for each server that finishes loading.
//
// Servers are connected in PARALLEL — each MCP connect has its own
// 3s timeout in mcp.MCPConnectTimeout, so a serial loop multiplied
// startup latency by the number of broken servers (3 servers, 2
// timing out → 6s wall time before any tool was discoverable, during
// which the user could already be typing into the ReAct loop).
//
// Note: per-server failures are intentionally NOT surfaced to the user's
// TTY by this function. They are (a) recorded into initWarnings so the
// user can inspect them via :mcp / :mcp list, and (b) logged via the
// module logger. The UI layer is free to decide how (or whether) to
// surface them. In the PTY shell we deliberately stay silent so that
// late-arriving "[!] MCP server 'foo' failed" messages don't clobber
// the user's prompt after they have already started typing.
func (a *SmartOpsAgent) LoadMCPServersAsync(ctx context.Context, callback func(serverName string, err error)) {
	// Snapshot the server list under the config lock so a concurrent
	// ReloadConfig can't pull the slice out from under us mid-iteration.
	cfg := a.getConfig()
	if cfg == nil {
		return
	}
	servers := make([]config.MCPServerConfig, 0, len(cfg.MCPServers))
	for _, s := range cfg.MCPServers {
		if s.Disabled {
			continue
		}
		servers = append(servers, s)
	}

	async.GoSafe(func() {
		var wg sync.WaitGroup
		for _, serverConfig := range servers {
			wg.Add(1)
			async.GoSafe(func() {
				defer wg.Done()
				err := a.mcpManager.StartServer(ctx, serverConfig)
				if callback != nil {
					callback(serverConfig.Name, err)
				}
				if err != nil {
					log.Warn("MCP server '%s' failed to start: %v", serverConfig.Name, err)
					a.initWarningsMu.Lock()
					a.initWarnings = append(a.initWarnings, InitWarning{
						Component: "MCP",
						Name:      serverConfig.Name,
						Message:   err.Error(),
						IsError:   true,
					})
					a.initWarningsMu.Unlock()
				}
			})
		}
		wg.Wait()

		// Discover and register tools after all servers are loaded.
		// Bound the wait so a silently-stalled server cannot freeze
		// tool registration indefinitely.
		discoverCtx, cancel := context.WithTimeout(ctx, mcpToolDiscoveryTimeout)
		defer cancel()
		if err := a.mcpManager.DiscoverAndRegisterTools(discoverCtx, a.toolRegistry); err != nil {
			log.Warn("Failed to discover MCP tools: %v", err)
		}
	})
}

// SendMessage sends a message to the agent.
func (a *SmartOpsAgent) SendMessage(ctx context.Context, message string) (string, error) {
	// managed 模式：对话回合由 ai-service 服务端模型执行（远端会话），
	// 本地 LLM 客户端与记忆/系统提示更新均不参与（issue #3）。
	if a.isManaged() {
		return a.managedTurn(ctx, message, nil)
	}

	// Inject relevant memory context into system prompt before each message
	a.UpdateSystemPromptWithMemory(message)

	ctx = a.enrichContext(ctx)
	return a.executor.Execute(ctx, message)
}

// SendMessageStream sends a message with streaming callbacks.
func (a *SmartOpsAgent) SendMessageStream(ctx context.Context, message string, cb StreamCallback) (string, error) {
	// managed 模式：远端 SSE 回合（事件映射见 managedTurn）。
	if a.isManaged() {
		return a.managedTurn(ctx, message, cb)
	}

	// Inject relevant memory context into system prompt before each message
	a.UpdateSystemPromptWithMemory(message)

	ctx = a.enrichContext(ctx)
	execCallback := callback.WrapToolStreamCallback(wrapLegacyCallback(cb), nil)
	return a.executor.ExecuteStream(ctx, message, execCallback)
}

// enrichContext injects sandbox manager and sandbox confirm callback into the context.
func (a *SmartOpsAgent) enrichContext(ctx context.Context) context.Context {
	if a.sandboxManager != nil {
		ctx = sandbox.WithContext(ctx, a.sandboxManager)
	}
	if a.sandboxConfirmFunc != nil {
		ctx = tools.WithSandboxConfirmFunc(ctx, a.sandboxConfirmFunc)
	}
	// SPEC-B3: attach the configured PathGuardConfig so file-I/O
	// handlers (fileReadHandler / fileWriteHandler / smartEditHandler)
	// can enforce workspace-root + symlink-escape checks. If the
	// config is missing or the workspace root cannot be resolved, the
	// zero-value config is used — which still enforces the hard
	// dangerous-path deny list (/, /etc, /boot, ...).
	if cfg := a.getConfig(); cfg != nil {
		ctx = tools.WithPathGuard(ctx, tools.PathGuardConfig{
			WorkspaceRoot: cfg.Security.ResolveWorkspaceRoot(),
		})
	} else {
		// Even without config, resolve env / cwd fallback so the
		// guard remains active.
		var sec config.SecurityConfig
		ctx = tools.WithPathGuard(ctx, tools.PathGuardConfig{
			WorkspaceRoot: sec.ResolveWorkspaceRoot(),
		})
	}
	return ctx
}

// GetReActSteps returns the steps from the last ReAct execution.
func (a *SmartOpsAgent) GetReActSteps() []ReActStep {
	steps := a.executor.GetSteps()
	result := make([]ReActStep, len(steps))
	for i, s := range steps {
		result[i] = ReActStep{
			Thought:     s.Thought,
			Action:      s.Action,
			Observation: s.Observation,
			Final:       s.Final,
			FinalAnswer: s.FinalAnswer,
			Metadata:    s.Metadata,
		}
	}
	return result
}

// GetHistory returns the conversation history.
func (a *SmartOpsAgent) GetHistory() []llm.Message {
	llmHistory := a.executor.GetHistory(false)
	messages := make([]llm.Message, 0, len(llmHistory))

	for _, content := range llmHistory {
		msg := llm.Message{
			Role: convertRole(content.Role),
		}

		var textParts []string
		var toolCalls []interface{}
		var toolResults []interface{}

		for _, part := range content.Parts {
			if part.Text != "" {
				textParts = append(textParts, part.Text)
			}
			if part.FunctionCall != nil {
				toolCalls = append(toolCalls, map[string]interface{}{
					"id":   part.FunctionCall.ID,
					"name": part.FunctionCall.Name,
					"args": part.FunctionCall.Args,
				})
			}
			if part.FunctionResponse != nil {
				toolResults = append(toolResults, map[string]interface{}{
					"id":       part.FunctionResponse.ID,
					"name":     part.FunctionResponse.Name,
					"response": part.FunctionResponse.Response,
				})
			}
		}

		msg.Content = strings.Join(textParts, "\n")
		msg.ToolCalls = toolCalls
		msg.ToolResults = toolResults

		messages = append(messages, msg)
	}

	return messages
}

// ClearHistory clears the conversation history.
func (a *SmartOpsAgent) ClearHistory() {
	// managed 模式：清空本地镜像并让下一回合开新远端会话。
	if a.isManaged() {
		a.clearManagedHistory()
		return
	}
	if a.executor != nil {
		a.executor.ClearHistory()
	}
}

// GetRawHistory returns the raw conversation history as llm.Content slice.
// This is useful for session persistence where we need the complete history.
func (a *SmartOpsAgent) GetRawHistory() []llm.Content {
	// managed 模式：返回本地镜像（远端会话真相在 ai-service，镜像只含
	// 问答主干，供 :history 持久化与展示）。
	if a.isManaged() {
		return a.managedRawHistory()
	}
	if a.executor == nil {
		return nil
	}
	return a.executor.GetHistory(false)
}

// SetHistory restores the conversation history from a saved session.
// This allows resuming a previous conversation with full context.
// issue #1：runtime 引擎的历史在快照里——走 SeedHistory 落快照；
// 传统引擎保持 client.SetHistory 直写。
func (a *SmartOpsAgent) SetHistory(history []llm.Content) {
	if a.executor == nil {
		return
	}
	if a.runtimeExecutor != nil {
		if err := a.runtimeExecutor.SeedHistory(history); err != nil {
			log.Error("Restored %d messages to runtime snapshot failed: %v", len(history), err)
			return
		}
		log.Debug("Restored %d messages to runtime snapshot", len(history))
		return
	}
	client := a.executor.GetClient()
	if client != nil {
		client.SetHistory(history)
		log.Debug("Restored %d messages to agent history", len(history))
	}
}

// SanitizeHistory cleans up incomplete tool calls from the conversation history.
// This should be called after a task is cancelled to ensure the history is in a valid state.
func (a *SmartOpsAgent) SanitizeHistory() {
	// managed 模式：本地镜像是 append-only 的问答主干，无半截工具调用
	// 形态，无需清洗。
	if a.isManaged() {
		return
	}
	if a.executor == nil {
		return
	}
	if a.runtimeExecutor != nil {
		a.runtimeExecutor.SanitizeHistory()
		return
	}
	client := a.executor.GetClient()
	if client != nil {
		// Get current history and re-set it, which triggers sanitization
		history := client.GetHistory(false)
		client.SetHistory(history)
		log.Debug("Sanitized agent history, %d messages remaining", len(client.GetHistory(false)))
	}
}

// DropTrailingUserMessage removes a single dangling user message at the very
// end of the conversation history, if one exists.
//
// This is intended for the cancellation path: OpenAIClient.SendMessage[Stream]
// appends the user message to history *before* the LLM call begins, so when
// the user hits Ctrl+C before any assistant response is produced, history
// ends up with a trailing user message that has no reply. Persisting that
// (e.g. via :history N -> saveSessionAsync) creates a ghost session whose
// title is the user's last (often mistyped) input — confusing the user the
// next time they list sessions.
//
// Behaviour is intentionally conservative:
//   - Only the immediate last message is inspected.
//   - It must have role "user" to be eligible.
//   - The message before it (if any) must NOT be an assistant message with
//     pending tool calls — that case is handled by SanitizeHistory and
//     dropping the user turn there could leave a stale tool-call orphan.
//
// Returns true if a message was dropped.
func (a *SmartOpsAgent) DropTrailingUserMessage() bool {
	// managed 模式：回合结束才落镜像，取消路径不会产生悬挂 user 消息；
	// 但为稳妥仍检查镜像尾部（防御未来在回合中途落镜像的实现）。
	if a.isManaged() {
		a.remoteMu.Lock()
		defer a.remoteMu.Unlock()
		n := len(a.managedHistory)
		if n > 0 && a.managedHistory[n-1].Role == "user" {
			a.managedHistory = a.managedHistory[:n-1]
			return true
		}
		return false
	}
	if a.executor == nil {
		return false
	}
	client := a.executor.GetClient()
	if client == nil {
		return false
	}
	history := client.GetHistory(false)
	n := len(history)
	if n == 0 {
		return false
	}
	if history[n-1].Role != "user" {
		return false
	}
	// Don't touch a user turn that follows an assistant tool-call message —
	// SanitizeHistory has its own rules for that shape.
	if n >= 2 {
		prev := history[n-2]
		if prev.Role == "model" || prev.Role == "assistant" {
			for _, p := range prev.Parts {
				if p.FunctionCall != nil {
					return false
				}
			}
		}
	}
	client.SetHistory(history[:n-1])
	log.Debug("Dropped trailing user message after cancellation; %d messages remain", n-1)
	return true
}

// IsAvailable checks if the agent is available.
func (a *SmartOpsAgent) IsAvailable() bool {
	return a.executor != nil && a.executor.GetClient() != nil
}

// GetConfig returns the agent configuration.
func (a *SmartOpsAgent) GetConfig() *config.AgentConfig {
	return a.getConfig()
}

// GetConfigPath returns the path to the config file.
func (a *SmartOpsAgent) GetConfigPath() string {
	return a.configPath
}

// ReloadConfig reloads the configuration from the config file.
func (a *SmartOpsAgent) ReloadConfig() error {
	if a.configPath == "" {
		return fmt.Errorf("config path not set")
	}
	cfg, err := config.LoadConfig(a.configPath)
	if err != nil {
		return fmt.Errorf("failed to reload config: %w", err)
	}
	a.setConfig(cfg)
	return nil
}

// UpdateConfig updates the agent configuration.
func (a *SmartOpsAgent) UpdateConfig(cfg *config.AgentConfig) error {
	a.setConfig(cfg)
	return nil
}

// GetTools returns all registered tools.
func (a *SmartOpsAgent) GetTools() []*tools.Tool {
	return a.toolRegistry.List()
}

// GetToolRegistry returns the tool registry.
func (a *SmartOpsAgent) GetToolRegistry() *tools.Registry {
	return a.toolRegistry
}

// Close closes the agent and cleans up resources.
func (a *SmartOpsAgent) Close() error {
	if a.sandboxManager != nil {
		a.sandboxManager.Close()
	}
	// issue #4：关闭 SSH 池（整链回收 + 停后台 goroutine）。
	if a.sshStopMF != nil {
		a.sshStopMF()
		a.sshStopMF = nil
	}
	if a.sshPool != nil {
		a.sshPool.Close()
		a.sshPool = nil
	}
	return a.mcpManager.StopAll()
}

// RefreshMCPTools re-discovers and registers MCP tools.
func (a *SmartOpsAgent) RefreshMCPTools(ctx context.Context) error {
	return a.mcpManager.DiscoverAndRegisterTools(ctx, a.toolRegistry)
}

// GetMCPManager returns the MCP manager.
func (a *SmartOpsAgent) GetMCPManager() *mcp.MCPManager {
	return a.mcpManager
}

// GetSandboxManager returns the sandbox manager.
func (a *SmartOpsAgent) GetSandboxManager() *sandbox.Manager {
	return a.sandboxManager
}

// GetMode 返回生效运行模式（issue #3）。mode 未装配（极端场景/测试直构）
// 时返回 local——与历史行为一致。
func (a *SmartOpsAgent) GetMode() string {
	if a.mode == nil || a.mode.res == nil || a.mode.res.Mode == "" {
		return string(mode.ModeLocal)
	}
	return a.mode.res.Mode.String()
}

// GetRemoteSessionID 返回 managed 模式当前远端会话 ID（未开始回合为空）。
func (a *SmartOpsAgent) GetRemoteSessionID() string {
	a.remoteMu.Lock()
	defer a.remoteMu.Unlock()
	return a.managedSessionID
}

// SetSandboxConfirmFunc sets the callback used to request user confirmation
// when a sandbox violation occurs. This should be called by the TUI/shell layer
// during setup, before any message processing.
func (a *SmartOpsAgent) SetSandboxConfirmFunc(fn tools.SandboxConfirmFunc) {
	a.sandboxConfirmFunc = fn
}

// GetSubAgentManager returns the sub-agent manager.
func (a *SmartOpsAgent) GetSubAgentManager() *subagent.Manager {
	return a.subAgentManager
}

// GetSkillManager returns the skill manager.
func (a *SmartOpsAgent) GetSkillManager() *skills.Manager {
	return a.skillManager
}

// ReloadSkills reloads all skills from configuration.
func (a *SmartOpsAgent) ReloadSkills() error {
	if a.skillManager == nil {
		return fmt.Errorf("skill manager not initialized")
	}

	// Get old skill names for tool cleanup
	oldNames := a.skillManager.GetNames()

	// Clear existing skills
	a.skillManager.Clear()

	// Unregister use_skill tool (will be re-registered)
	a.toolRegistry.Unregister("use_skill")

	// Get project root
	projectRoot, _ := os.Getwd()

	// Reload skills
	loader := skills.NewLoader(a.skillManager, projectRoot)
	if err := loader.LoadAll(); err != nil {
		// Try to restore old state
		for _, name := range oldNames {
			log.Warn("Failed to reload skills, old skill %s may be lost: %v", name, err)
		}
		return fmt.Errorf("failed to reload skills: %w", err)
	}

	// Re-register use_skill tool
	a.skillManager.RegisterAsTools(a.toolRegistry)

	// Rebuild and update system prompt so LLM knows about new skills
	if a.llmExecutor != nil {
		promptBuilder := prompt.NewBuilder(a.getConfig(), a.toolRegistry, a.skillManager)
		newPrompt, err := promptBuilder.Build()
		if err != nil {
			log.Warn("Failed to rebuild system prompt after skill reload: %v", err)
		} else {
			a.llmExecutor.SetSystemPrompt(newPrompt)
			log.Debug("System prompt updated with new skills")
		}
	}

	log.Info("Reloaded %d skills", len(a.skillManager.GetNames()))
	return nil
}

// ReloadSubAgents reloads all sub-agents from configuration.
// It clears existing sub-agents and re-initializes them from the config file.
func (a *SmartOpsAgent) ReloadSubAgents(ctx context.Context) error {
	if a.subAgentManager == nil {
		return fmt.Errorf("sub-agent manager not initialized")
	}

	// Reload config first to get latest sub-agent definitions
	if err := a.ReloadConfig(); err != nil {
		return fmt.Errorf("failed to reload config: %w", err)
	}

	// Get old sub-agent names for tool cleanup
	oldNames := a.subAgentManager.GetNames()

	// Clear existing sub-agents
	a.subAgentManager.Clear()

	// Unregister old sub-agent tools from registry
	for _, name := range oldNames {
		a.toolRegistry.Unregister(name)
	}

	// Load sub-agent configs (snapshot the config pointer once so a
	// concurrent ReloadConfig does not change shape mid-loop).
	agentCfg := a.getConfig()
	if agentCfg == nil {
		return fmt.Errorf("agent config not loaded")
	}
	subAgentConfigs, err := agentCfg.GetAllSubAgents()
	if err != nil {
		return fmt.Errorf("failed to load sub-agent configs: %w", err)
	}

	if len(subAgentConfigs) == 0 {
		return nil
	}

	// Re-create sub-agents
	for _, cfg := range subAgentConfigs {
		subAgentRegistry := tools.NewRegistry()

		// Register built-in tools
		for _, toolName := range cfg.BuiltinTools {
			if tool, ok := a.toolRegistry.Get(toolName); ok {
				subAgentRegistry.Register(tool)
			}
		}

		// Start MCP servers for this sub-agent
		if len(cfg.MCPServers) > 0 {
			subAgentMCPManager := mcp.NewMCPManager()
			for _, serverConfig := range cfg.MCPServers {
				if err := subAgentMCPManager.StartServer(ctx, serverConfig); err != nil {
					continue
				}
			}
			if err := subAgentMCPManager.DiscoverAndRegisterTools(ctx, subAgentRegistry); err != nil {
				continue
			}
		}

		// Create LLM client for this sub-agent
		llmClient, err := llm.NewClientFromAgentConfig(agentCfg, "")
		if err != nil {
			continue
		}

		// Create executor with the sub-agent's tool registry
		var registryAdapter llm.ToolRegistry
		if subAgentRegistry != nil {
			registryAdapter = tools.NewRegistryAdapter(subAgentRegistry)
		}
		subAgentExecutor := llm.NewToolExecutor(llmClient, registryAdapter, "", nil)

		definition := configToSubAgentDefinition(cfg, subAgentRegistry)
		sa, err := subagent.NewWithRegistry(definition, subAgentExecutor, subAgentRegistry)
		if err != nil {
			continue
		}
		if err := a.subAgentManager.Register(sa); err != nil {
			continue
		}
	}

	// Register sub-agents as tools
	a.subAgentManager.RegisterAsTools(a.toolRegistry)

	// Update confirmation handler for new sub-agents
	if a.confirmationHandler != nil {
		for _, name := range a.subAgentManager.GetNames() {
			a.confirmationHandler.AddSubAgentTool(name)
		}
	}

	return nil
}

// GetInitWarnings returns warnings/errors collected during initialization.
// A snapshot is returned under lock because LoadMCPServersAsync appends
// to initWarnings from a background goroutine.
func (a *SmartOpsAgent) GetInitWarnings() []InitWarning {
	a.initWarningsMu.Lock()
	defer a.initWarningsMu.Unlock()
	if len(a.initWarnings) == 0 {
		return nil
	}
	out := make([]InitWarning, len(a.initWarnings))
	copy(out, a.initWarnings)
	return out
}

// SetConfirmationHandler sets up the confirmation handler for tool execution.
// This enables user confirmation for potentially dangerous operations.
// SubAgent tools themselves don't require confirmation, but their internal tool calls do.
func (a *SmartOpsAgent) SetConfirmationHandler(handler *AsyncConfirmationHandler) {
	// issue #1：两引擎都必须能接确认执行函数（runtime 引擎的注入点在
	// RuntimeReActExecutor.SetToolExecutor/SetToolStreamExecutor）。
	if handler == nil || (a.reactExecutor == nil && a.runtimeExecutor == nil) {
		return
	}

	a.confirmationHandler = handler
	// issue #4：SSH 池在线时把 host_exec 标记为变更类（每次调用必审批）。
	attachSSHPolicy(handler, a.sshPool)
	confirmableExecutor := NewConfirmableToolExecutor(a.toolRegistry, handler)

	// issue #2：把 fail-closed 沙箱闸门接进 bash 权限管线。必须在确认
	// 询问之前拒绝（BehaviorDeny），否则「沙箱不可用 + 高危命令」会先
	// 弹窗征得用户同意、再由执行层失败——既浪费一次交互，也把「策略
	// 拒绝」误呈现为「命令失败」。接线放在 agent 侧而非某个 UI 前端，
	// 这样 PTY shell / chat 等所有前端共用同一条闸门。
	//
	// 注意与 pty_shell 中 Step-5（sandbox auto-allow）的接线互不影响：
	// 那里只在有真实 bwrap 后端时启用 auto-allow；这里的闸门在任何
	// 后端状态下都必须在线，才能覆盖「后端缺失/中途失效」的拒绝路径。
	if a.sandboxManager != nil {
		mgr := a.sandboxManager
		if policy := handler.GetPolicy(); policy != nil {
			policy.SandboxGate = func(command string) tools.SandboxGateResult {
				return tools.CheckSandboxGate(mgr, command)
			}
		}
	}

	// Mark all sub-agent tools as not requiring confirmation
	// (their internal tool calls will still be checked)
	if a.subAgentManager != nil {
		for _, name := range a.subAgentManager.GetNames() {
			handler.AddSubAgentTool(name)
		}
	}

	// Create the tool executor function that uses confirmation
	toolExecFunc := func(ctx context.Context, toolCall tools.ToolCall, stepNumber int) (string, error) {
		result, err := confirmableExecutor.Execute(ctx, toolCall, stepNumber)
		if err != nil {
			return "", err
		}
		// When user rejects the operation (user_cancelled), return the rejection message
		// as a normal observation instead of an error. This allows the LLM to understand
		// the user's feedback and adjust its approach accordingly.
		if result.Error == "user_cancelled" {
			return result.Content, nil
		}
		if result.Error != "" {
			return "", fmt.Errorf("%s", result.Error)
		}
		return result.Content, nil
	}

	// Create the streaming tool executor function
	toolStreamExecFunc := func(ctx context.Context, toolCall tools.ToolCall, stepNumber int, callback executor.StreamCallback) (string, error) {
		toolCallback := wrapStreamCallbackToTool(callback)
		result, err := confirmableExecutor.ExecuteStream(ctx, toolCall, stepNumber, toolCallback)
		if err != nil {
			return "", err
		}
		// When user rejects the operation (user_cancelled), return the rejection message
		// as a normal observation instead of an error. This allows the LLM to understand
		// the user's feedback and adjust its approach accordingly.
		if result.Error == "user_cancelled" {
			return result.Content, nil
		}
		if result.Error != "" {
			return "", fmt.Errorf("%s", result.Error)
		}
		return result.Content, nil
	}

	// Set custom tool executor for the main agent（按引擎分派注入点）
	switch {
	case a.reactExecutor != nil:
		a.reactExecutor.SetToolExecutor(toolExecFunc)
		a.reactExecutor.SetToolStreamExecutor(toolStreamExecFunc)
	case a.runtimeExecutor != nil:
		a.runtimeExecutor.SetToolExecutor(toolExecFunc)
		a.runtimeExecutor.SetToolStreamExecutor(toolStreamExecFunc)
	}

	if a.subAgentManager != nil {
		for _, sa := range a.subAgentManager.List() {
			// Create a confirmable executor using the sub-agent's own registry
			saRegistry := sa.GetToolRegistry()
			saConfirmableExecutor := NewConfirmableToolExecutor(saRegistry, handler)

			// Create executor functions that use the sub-agent's registry
			saToolExecFunc := func(confirmExec *ConfirmableToolExecutor) executor.ToolExecutorFunc {
				return func(ctx context.Context, toolCall tools.ToolCall, stepNumber int) (string, error) {
					result, err := confirmExec.Execute(ctx, toolCall, stepNumber)
					if err != nil {
						return "", err
					}
					// When user rejects the operation (user_cancelled), return the rejection message
					// as a normal observation instead of an error.
					if result.Error == "user_cancelled" {
						return result.Content, nil
					}
					if result.Error != "" {
						return "", fmt.Errorf("%s", result.Error)
					}
					return result.Content, nil
				}
			}(saConfirmableExecutor)

			saToolStreamExecFunc := func(confirmExec *ConfirmableToolExecutor) executor.ToolStreamExecutorFunc {
				return func(ctx context.Context, toolCall tools.ToolCall, stepNumber int, callback executor.StreamCallback) (string, error) {
					toolCallback := wrapStreamCallbackToTool(callback)
					result, err := confirmExec.ExecuteStream(ctx, toolCall, stepNumber, toolCallback)
					if err != nil {
						return "", err
					}
					// When user rejects the operation (user_cancelled), return the rejection message
					// as a normal observation instead of an error.
					if result.Error == "user_cancelled" {
						return result.Content, nil
					}
					if result.Error != "" {
						return "", fmt.Errorf("%s", result.Error)
					}
					return result.Content, nil
				}
			}(saConfirmableExecutor)

			sa.SetToolExecutor(saToolExecFunc)
			sa.SetToolStreamExecutor(saToolStreamExecFunc)
		}
	}

	log.Info("Confirmation handler enabled for tool execution (including sub-agents)")
}

// GetConfirmationHandler returns the current confirmation handler.
func (a *SmartOpsAgent) GetConfirmationHandler() *AsyncConfirmationHandler {
	return a.confirmationHandler
}

// wrapStreamCallbackToTool converts executor.StreamCallback to tools.ToolStreamCallback.
func wrapStreamCallbackToTool(callback executor.StreamCallback) tools.ToolStreamCallback {
	if callback == nil {
		return nil
	}
	return func(event tools.ToolStreamEvent) error {
		return callback(executor.StreamEvent{
			Type:       executor.ParseStreamEventType(event.Type),
			StepNumber: event.StepNumber,
			Content:    event.Content,
			Action:     event.ToolCall,
			Error:      event.Error,
		})
	}
}

// configToSubAgentDefinition converts a SubAgentConfig to a subagent.Definition.
func configToSubAgentDefinition(cfg config.SubAgentConfig, registry *tools.Registry) *subagent.Definition {
	maxSteps := cfg.MaxSteps
	if maxSteps <= 0 {
		maxSteps = subagent.DefaultMaxSteps
	}

	inputSchema := map[string]interface{}{
		"type":     "object",
		"required": []interface{}{"query"},
		"properties": map[string]interface{}{
			"query": map[string]interface{}{
				"type":        "string",
				"description": "The task or question for the sub-agent to handle",
			},
		},
	}

	toolNames := make([]string, 0)
	for _, tool := range registry.List() {
		toolNames = append(toolNames, tool.Name)
	}

	return &subagent.Definition{
		Name:         cfg.Name,
		DisplayName:  cfg.DisplayName,
		Description:  cfg.Description,
		SystemPrompt: cfg.SystemPrompt,
		InputSchema:  inputSchema,
		OutputSchema: nil,
		Tools:        toolNames,
		MaxSteps:     maxSteps,
		Model:        cfg.Model,
	}
}

// convertRole converts llm role to agent role.
func convertRole(role string) string {
	switch role {
	case "model":
		return "assistant"
	case "tool":
		return "tool"
	default:
		return role
	}
}

// wrapLegacyCallback wraps the legacy StreamCallback to tools.ToolStreamCallback.
func wrapLegacyCallback(cb StreamCallback) tools.ToolStreamCallback {
	if cb == nil {
		return nil
	}
	return func(event tools.ToolStreamEvent) error {
		return cb(StreamEvent{
			Type:       ParseStreamEventType(event.Type),
			StepNumber: event.StepNumber,
			Content:    event.Content,
			Action:     event.ToolCall,
			Error:      event.Error,
		})
	}
}

// SetMemoryManager sets the memory manager and loader for the agent.
// This enables memory-aware features like context loading and auto-extraction.
func (a *SmartOpsAgent) SetMemoryManager(manager *memory.Manager, loader *memory.Loader) {
	a.memoryManager = manager
	a.memoryLoader = loader

	// Update prompt builder with memory loader
	if a.promptBuilder != nil {
		a.promptBuilder.SetMemoryLoader(loader)
	}

	// Register memory tools
	if manager != nil {
		memTools := memory.CreateMemoryTools(manager)
		for _, memTool := range memTools {
			a.toolRegistry.Register(&tools.Tool{
				Name:        memTool.Name,
				Description: memTool.Description,
				Parameters:  memTool.Parameters,
				Handler:     memTool.Handler,
			})
		}
		log.Info("Memory tools registered: update_memory, list_memories")
	}
}

// GetMemoryManager returns the memory manager.
func (a *SmartOpsAgent) GetMemoryManager() *memory.Manager {
	return a.memoryManager
}

// GetMemoryLoader returns the memory loader.
func (a *SmartOpsAgent) GetMemoryLoader() *memory.Loader {
	return a.memoryLoader
}

// ExtractMemoriesFromConversation extracts memories from the current conversation history.
// This is typically called after a conversation ends or periodically.
func (a *SmartOpsAgent) ExtractMemoriesFromConversation(ctx context.Context) error {
	if a.memoryManager == nil {
		return nil
	}

	// Defensive timeout: memory extraction issues a real LLM call and is
	// run from UI paths (e.g. saveSession before `/new` switches sessions)
	// that often pass a plain context.Background(). Without an upper bound
	// a slow or hung provider would keep the request outstanding forever
	// and — in synchronous call sites — freeze the UI. If the caller has
	// already set a deadline we respect it; otherwise we apply a sensible
	// default so no call site can accidentally wait unbounded.
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
	}

	// Get conversation history
	history := a.llmExecutor.GetClient().GetHistory(false)
	if len(history) == 0 {
		return nil
	}

	// Create extractor using current LLM client
	extractor := memory.NewExtractor(a.llmExecutor.GetClient())

	// Quick check if conversation might contain useful info
	if !extractor.QuickExtract(history) {
		log.Debug("No useful memory content detected in conversation")
		return nil
	}

	// Extract memories
	entries, err := extractor.ExtractFromConversation(ctx, history)
	if err != nil {
		return fmt.Errorf("memory extraction failed: %w", err)
	}

	// Save extracted memories
	for _, entry := range entries {
		if err := a.memoryManager.Add(entry); err != nil {
			log.Warn("Failed to save extracted memory: %v", err)
		} else {
			log.Info("Auto-extracted memory: %s", entry.Title)
		}
	}

	return nil
}

// UpdateSystemPromptWithMemory rebuilds the system prompt with memory context.
func (a *SmartOpsAgent) UpdateSystemPromptWithMemory(userMessage string) {
	if a.promptBuilder == nil || a.llmExecutor == nil {
		return
	}

	newPrompt, err := a.promptBuilder.BuildWithContext(userMessage)
	if err != nil {
		log.Warn("Failed to rebuild system prompt with memory: %v", err)
		return
	}

	a.llmExecutor.SetSystemPrompt(newPrompt)
}
