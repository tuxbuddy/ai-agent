package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/tuxbuddy/ai-agent/internal/mode"
	"github.com/tuxbuddy/ai-agent/internal/platform"
	"github.com/tuxbuddy/ai-agent/internal/ssh"
)

// ProviderType represents the type of LLM provider
type ProviderType string

const (
	ProviderOpenAI   ProviderType = "openai"
	ProviderClaude   ProviderType = "claude"
	ProviderCustom   ProviderType = "custom"
	ProviderGLM      ProviderType = "glm"
	ProviderDeepSeek ProviderType = "deepseek"
	ProviderOllama   ProviderType = "ollama"
	ProviderHunYuan  ProviderType = "hunyuan"
)

// LLMConfig holds the configuration for a specific LLM provider
// All providers are assumed to be OpenAI-compatible unless specified otherwise
type LLMConfig struct {
	Provider    ProviderType `json:"provider"`
	APIKey      string       `json:"api_key"`
	BaseURL     string       `json:"base_url"`
	Model       string       `json:"model"`
	MaxTokens   int          `json:"max_tokens"`
	Temperature float64      `json:"temperature"`

	// SupportToolCall indicates whether the model supports native OpenAI tool_call format.
	// - nil (default): auto-detect based on provider (openai/glm=true, others=false)
	// - true: force native tool_call
	// - false: force prompt-based tool calling
	SupportToolCall *bool `json:"support_tool_call,omitempty"`

	// SkipAPIKeyValidation allows empty API key (for local servers like Ollama)
	SkipAPIKeyValidation bool `json:"skip_api_key_validation,omitempty"`

	// EnableReasoningContent enables reasoning_content field in messages (for DeepSeek R1, etc.)
	// When enabled, the model's thinking process will be captured and replayed in multi-turn conversations
	EnableReasoningContent bool `json:"enable_reasoning_content,omitempty"`

	// RequestTimeoutSec is the upper bound (in seconds) for a single LLM
	// Generate/Stream call when the caller's context has no deadline.
	// <= 0 means use the llm.DefaultRequestTimeout (5m). The LLM HTTP client
	// itself keeps Timeout==0 to support long-running streams; this field
	// supplies the missing upper deadline (IK2CN6).
	RequestTimeoutSec int `json:"request_timeout,omitempty"`
}

// SecurityConfig holds the confirmation-pipeline / permission-mode settings
// that govern *when* bash commands require user confirmation.
//
// Separate from SandboxConfig — that one configures *how* the sandbox wraps
// a command; this one configures *whether* to ask the user before running it.
//
// Post Phase-4 (B-option): the old legacy RiskLevel × Threshold pipeline
// was removed. There is now a single 6-step pipeline
// (readonly → rules → sandbox auto-allow → ask). The Mode field is kept
// for forward/backward config-file compatibility — any value resolves to
// the new pipeline — but new deployments should leave it empty.
type SecurityConfig struct {
	// Mode is accepted for backwards compatibility with older config
	// files. Possible historical values: "legacy", "new", "auto", "".
	// All values resolve to the single current pipeline.
	Mode string `json:"mode,omitempty"`

	// AutoAllowIfSandboxed controls Step 5 of the pipeline: when true,
	// commands that the sandbox will wrap are auto-allowed unless a deny
	// rule matches.
	// Pointer type so that missing ≠ false; missing means "use default (true)".
	AutoAllowIfSandboxed *bool `json:"auto_allow_if_sandboxed,omitempty"`

	// AuditLog, when non-empty, is a path to a JSONL file that records
	// every bash permission decision (allow/ask/deny + path + command hash).
	// Empty disables audit logging. Supports rolling observation of
	// production traffic without requiring code changes.
	AuditLog string `json:"audit_log,omitempty"`

	// SSRFGuard controls outbound HTTP SSRF defenses (SPEC-B1).
	// When nil, DefaultSSRFGuardConfig() applies: loopback on, private /
	// link-local / multicast / metadata all blocked.
	SSRFGuard *SSRFGuardConfig `json:"ssrf_guard,omitempty"`

	// WorkspaceRoot (SPEC-B3) is the absolute directory that bounds the
	// file-I/O tools (file_read / file_write / smart_edit). Paths
	// outside this root are rejected by the path guard unless covered
	// by an AllowOutsideRoots entry (not yet surfaced in config).
	//
	// Resolution precedence (first non-empty wins):
	//   1. AI_WORKSPACE_ROOT environment variable (EnvPrefix-driven)
	//   2. This field
	//   3. os.Getwd() at startup
	//
	// Call ResolveWorkspaceRoot to get the effective value; never
	// read this field directly — the env override would be missed.
	WorkspaceRoot string `json:"workspace_root,omitempty"`
}

// SSRFGuardConfig configures the outbound HTTP SSRF guard applied to
// MCP HTTP/SSE transports and the OpenAI-compatible LLM client. See
// internal/net/ssrfguard for the policy semantics.
type SSRFGuardConfig struct {
	// Enabled gates the guard entirely. Pointer so that missing ≠ false:
	// missing resolves to true (secure-by-default).
	Enabled *bool `json:"enabled,omitempty"`

	// AllowLoopback permits 127.0.0.0/8 and ::1 (local MCP servers).
	// Pointer: missing resolves to true.
	AllowLoopback *bool `json:"allow_loopback,omitempty"`

	// AllowPrivate permits RFC1918 + IPv6 ULA. Default false.
	// Note: CGNAT (100.64/10) is governed by AllowCGNAT, not by this flag.
	AllowPrivate bool `json:"allow_private,omitempty"`

	// AllowCGNAT permits 100.64.0.0/10 (RFC 6598). Default false.
	// Critical to leave OFF on cloud hosts because 100.100.100.200 is the
	// Alibaba Cloud instance-metadata endpoint. (Phase 8 / SPEC D1)
	AllowCGNAT bool `json:"allow_cgnat,omitempty"`

	// AllowLinkLocal permits 169.254.0.0/16 and fe80::/10. Leaving this
	// off is critical to block cloud-metadata SSRF (169.254.169.254).
	AllowLinkLocal bool `json:"allow_link_local,omitempty"`

	// ExtraAllowHosts is a case-insensitive exact-match host whitelist
	// that bypasses the DNS-layer checks (for trusted enterprise proxies).
	ExtraAllowHosts []string `json:"extra_allow_hosts,omitempty"`
}

// ResolveEnabled returns the effective Enabled flag, defaulting to true.
func (c *SSRFGuardConfig) ResolveEnabled() bool {
	if c == nil || c.Enabled == nil {
		return true
	}
	return *c.Enabled
}

// ResolveAllowLoopback returns the effective AllowLoopback flag,
// defaulting to true (local MCP servers need it).
func (c *SSRFGuardConfig) ResolveAllowLoopback() bool {
	if c == nil || c.AllowLoopback == nil {
		return true
	}
	return *c.AllowLoopback
}

// SecurityModeNew is the only pipeline mode that exists post Phase-4.
// Exported so call sites (e.g. audit log stamping) can reference the
// canonical string without hard-coding "new" everywhere.
const SecurityModeNew = "new"

// ResolveAutoAllowIfSandboxed returns the effective auto-allow-if-sandboxed flag.
// Default is true (the pipeline's primary value-add).
func (s *SecurityConfig) ResolveAutoAllowIfSandboxed() bool {
	if s == nil || s.AutoAllowIfSandboxed == nil {
		return true
	}
	return *s.AutoAllowIfSandboxed
}

// ResolveWorkspaceRoot returns the effective workspace root
// (SPEC-B3). Resolution precedence:
//
//  1. AI_WORKSPACE_ROOT env (trimmed; empty treated as unset).
//  2. s.WorkspaceRoot (trimmed).
//  3. os.Getwd().
//  4. "" if all above fail (caller MUST treat empty as "guard
//     disabled" — CheckReadPath / CheckWritePath skip the boundary
//     check when root is empty, so the hard deny list is still
//     enforced but cross-workspace escape is not).
//
// The returned path is filepath.Clean'd. It is NOT EvalSymlinks'd
// here — the path guard does that at check time.
func (s *SecurityConfig) ResolveWorkspaceRoot() string {
	if v := strings.TrimSpace(platform.GetenvCompat("WORKSPACE_ROOT")); v != "" {
		return filepath.Clean(v)
	}
	if s != nil {
		if v := strings.TrimSpace(s.WorkspaceRoot); v != "" {
			return filepath.Clean(v)
		}
	}
	if cwd, err := os.Getwd(); err == nil && cwd != "" {
		return filepath.Clean(cwd)
	}
	return ""
}

// SandboxConfig holds sandbox security configuration
type SandboxConfig struct {
	// Mode: auto/enabled/disabled (default: auto)
	Mode string `json:"mode,omitempty"`
	// PreferredBackend: auto/landlock/bwrap/seccomp-only (default: auto)
	PreferredBackend string `json:"preferred_backend,omitempty"`
	// DefaultPolicy: standard/strict/permissive (default: standard)
	DefaultPolicy string `json:"default_policy,omitempty"`
	// Extra paths to allow read access
	ExtraReadPaths []string `json:"extra_read_paths,omitempty"`
	// Extra paths to allow write access
	ExtraWritePaths []string `json:"extra_write_paths,omitempty"`
	// SeccompAction: eperm/kill/log (default: eperm)
	SeccompAction string `json:"seccomp_action,omitempty"`
	// Per-tool policy overrides
	ToolPolicies map[string]string `json:"tool_policies,omitempty"`
	// Commands exempt from sandboxing
	ExemptCommands []string `json:"exempt_commands,omitempty"`
	// Bwrap binary path (default: auto-detect from PATH)
	BwrapPath string `json:"bwrap_path,omitempty"`
	// Whether to isolate network in bwrap mode
	IsolateNetwork bool `json:"isolate_network,omitempty"`
	// Whether to isolate PID namespace in bwrap mode (default: true)
	IsolatePID *bool `json:"isolate_pid,omitempty"`
	// WorkDir overrides the sandbox working directory (default: current working directory)
	// This is the directory where the sandbox has read/write access.
	WorkDir string `json:"work_dir,omitempty"`
	// AuditLogPath is the path for the sandbox audit log file.
	// When set, all sandbox events (exec, violation, bypass, refuse,
	// degrade) are recorded to this file.
	AuditLogPath string `json:"audit_log_path,omitempty"`
	// AllowUnsandboxed is the explicit bypass switch for the fail-closed
	// sandbox gate (issue #2). Default false (fail closed):
	//
	//   - mode "enabled": commands are refused when no sandbox backend is
	//     available (e.g. bubblewrap missing, or removed mid-session).
	//   - mode "auto" (default): high-risk commands (privilege escalation,
	//     system-path writes, credential access, network egress) are
	//     refused; low-risk commands degrade to unsandboxed execution with
	//     an audit trail (type=DEGRADE).
	//
	// When true, refusals are relaxed into unsandboxed execution; each
	// degraded execution is prominently logged and recorded to the audit
	// log. 与 non_interactive.allow_unsandboxed（apply 层开关）相互独立。
	AllowUnsandboxed bool `json:"allow_unsandboxed,omitempty"`
}

// AgentConfig holds the complete agent configuration
type AgentConfig struct {
	// Active provider to use
	ActiveProvider ProviderType `json:"active_provider"`

	// LLM configurations for different providers
	Providers map[ProviderType]LLMConfig `json:"providers"`

	// User rules (custom instructions)
	UserRules string `json:"user_rules"`

	// MCP servers configuration (standard mcpServers object format)
	// Internal representation as slice, parsed from mcpServers object in JSON
	MCPServers []MCPServerConfig `json:"-"`

	// Project rules path
	ProjectRulesPath string `json:"project_rules_path"`

	// ReAct configuration
	MaxReActSteps int `json:"max_react_steps"` // Maximum steps for ReAct loop

	// UseRuntimeLoop 启用 goagent-runtime agentloop 回合循环引擎
	// （issue #1 迁移期双跑开关：false = 传统自研 ReAct 循环（默认），
	// true = runtime 引擎）。运行时可用环境变量 AI_USE_RUNTIME_LOOP
	// 覆盖（灰度不改配置文件），见 ResolveUseRuntimeLoop。
	UseRuntimeLoop bool `json:"use_runtime_loop,omitempty"`

	// Logging configuration
	EnableAgentLogging bool   `json:"enable_agent_logging"` // Enable agent logging
	AgentLogLevel      string `json:"agent_log_level"`      // Log level: debug, info, warn, error
	AgentLogFile       string `json:"agent_log_file"`       // Path to log file

	// Sandbox security configuration
	Sandbox *SandboxConfig `json:"sandbox,omitempty"`

	// Security (permission/confirmation) configuration. Separate from Sandbox
	// because the sandbox decides *how* to isolate a command while Security
	// decides *whether* the user must approve it first.
	Security *SecurityConfig `json:"security,omitempty"`

	// Mode 显式运行模式（issue #3）：local（默认）/ managed / hybrid。
	// 决定会话存储、模型来源与可访问资源边界；见 internal/mode 与
	// docs/modes.md。环境变量 AI_AGENT_MODE 等可覆盖，见 mode.Config。
	Mode *mode.Config `json:"mode,omitempty"`

	// Ssh 多主机诊断能力（issue #4）：连接池 + 跳板机（ProxyJump）+
	// host_diag / host_exec 工具。nil 或 enabled=false 时不注册工具、
	// 不建池（与未引入该能力前行为一致）。见 internal/ssh。
	Ssh *ssh.Config `json:"ssh,omitempty"`

	// Runtime environment info (not persisted, populated at runtime)
	environmentInfo *EnvironmentInfo `json:"-"`
}

// agentConfigRaw is used for custom JSON unmarshaling
type agentConfigRaw struct {
	ActiveProvider     ProviderType               `json:"active_provider"`
	Providers          map[ProviderType]LLMConfig `json:"providers"`
	UserRules          string                     `json:"user_rules"`
	ProjectRulesPath   string                     `json:"project_rules_path"`
	MaxReActSteps      int                        `json:"max_react_steps"`
	UseRuntimeLoop     bool                       `json:"use_runtime_loop,omitempty"`
	EnableAgentLogging bool                       `json:"enable_agent_logging"`
	AgentLogLevel      string                     `json:"agent_log_level"`
	AgentLogFile       string                     `json:"agent_log_file"`
	MCPServers         map[string]json.RawMessage `json:"mcpServers,omitempty"`
	Sandbox            *SandboxConfig             `json:"sandbox,omitempty"`
	Security           *SecurityConfig            `json:"security,omitempty"`
	Mode               *mode.Config               `json:"mode,omitempty"`
	Ssh                *ssh.Config                `json:"ssh,omitempty"`
}

// ResolveMode 解析生效运行模式（issue #3）：环境变量覆盖 > 配置文件 >
// 默认 local。语法错误（未知模式名）原样返回；跨字段校验交给
// Resolved.Validate（调用方决定是致命错误还是降级告警）。
func (c *AgentConfig) ResolveMode() (*mode.Resolved, error) {
	return c.Mode.Resolve()
}

// UnmarshalJSON implements custom JSON unmarshaling for standard mcpServers object format
func (c *AgentConfig) UnmarshalJSON(data []byte) error {
	var raw agentConfigRaw
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	c.ActiveProvider = raw.ActiveProvider
	c.Providers = raw.Providers
	c.UserRules = raw.UserRules
	c.ProjectRulesPath = raw.ProjectRulesPath
	c.MaxReActSteps = raw.MaxReActSteps
	c.UseRuntimeLoop = raw.UseRuntimeLoop
	c.EnableAgentLogging = raw.EnableAgentLogging
	c.AgentLogLevel = raw.AgentLogLevel
	c.AgentLogFile = raw.AgentLogFile
	c.Sandbox = raw.Sandbox
	c.Security = raw.Security
	c.Mode = raw.Mode
	c.Ssh = raw.Ssh

	// Parse mcpServers (standard object format).
	//
	// We intentionally KEEP entries with `disabled: true` in the
	// in-memory slice. Filtering them out during unmarshal made the
	// representation lossy: a subsequent MarshalJSON would silently
	// drop the disabled entry, so any UI flow that re-saved the
	// config (e.g. config_page.go / mcp_editor.go) erased the user's
	// disabled servers. The runtime loader (LoadMCPServersAsync) is
	// responsible for skipping disabled entries instead.
	if len(raw.MCPServers) > 0 {
		c.MCPServers = make([]MCPServerConfig, 0, len(raw.MCPServers))
		for name, serverData := range raw.MCPServers {
			// Validate MCP server name
			if err := ValidateName(name); err != nil {
				return fmt.Errorf("invalid MCP server name %q: %w", name, err)
			}
			var server MCPServerConfig
			if err := json.Unmarshal(serverData, &server); err != nil {
				return fmt.Errorf("failed to parse MCP server %s: %w", name, err)
			}
			server.Name = name
			c.MCPServers = append(c.MCPServers, server)
		}
	} else {
		c.MCPServers = []MCPServerConfig{}
	}

	return nil
}

// MarshalJSON implements custom JSON marshaling for standard mcpServers object format
func (c AgentConfig) MarshalJSON() ([]byte, error) {
	// Convert MCPServers slice to map for standard format
	mcpServersMap := make(map[string]MCPServerConfig)
	for _, server := range c.MCPServers {
		mcpServersMap[server.Name] = server
	}

	type agentConfigOut struct {
		ActiveProvider     ProviderType               `json:"active_provider"`
		Providers          map[ProviderType]LLMConfig `json:"providers,omitempty"`
		UserRules          string                     `json:"user_rules,omitempty"`
		ProjectRulesPath   string                     `json:"project_rules_path,omitempty"`
		MaxReActSteps      int                        `json:"max_react_steps,omitempty"`
		UseRuntimeLoop     bool                       `json:"use_runtime_loop,omitempty"`
		EnableAgentLogging bool                       `json:"enable_agent_logging,omitempty"`
		AgentLogLevel      string                     `json:"agent_log_level,omitempty"`
		AgentLogFile       string                     `json:"agent_log_file,omitempty"`
		MCPServers         map[string]MCPServerConfig `json:"mcpServers,omitempty"`
		Sandbox            *SandboxConfig             `json:"sandbox,omitempty"`
		Security           *SecurityConfig            `json:"security,omitempty"`
		Mode               *mode.Config               `json:"mode,omitempty"`
		Ssh                *ssh.Config                `json:"ssh,omitempty"`
	}

	out := agentConfigOut{
		ActiveProvider:     c.ActiveProvider,
		Providers:          c.Providers,
		UserRules:          c.UserRules,
		ProjectRulesPath:   c.ProjectRulesPath,
		MaxReActSteps:      c.MaxReActSteps,
		UseRuntimeLoop:     c.UseRuntimeLoop,
		EnableAgentLogging: c.EnableAgentLogging,
		AgentLogLevel:      c.AgentLogLevel,
		AgentLogFile:       c.AgentLogFile,
		MCPServers:         mcpServersMap,
		Sandbox:            c.Sandbox,
		Security:           c.Security,
		Mode:               c.Mode,
		Ssh:                c.Ssh,
	}

	return json.Marshal(out)
}

// MCPServerConfig holds configuration for an MCP server
// Supports both stdio (command-based) and SSE/HTTP (URL-based) transports
// This is compatible with the standard MCP server configuration format (mcpServers object format)
type MCPServerConfig struct {
	Name     string            `json:"name"`
	Type     string            `json:"type,omitempty"`    // "stdio", "sse", or "http" (default: "stdio" if Command is set, otherwise inferred from URL)
	Command  string            `json:"command,omitempty"` // For stdio transport
	Args     []string          `json:"args,omitempty"`    // For stdio transport
	Env      map[string]string `json:"env,omitempty"`     // For stdio transport
	URL      string            `json:"url,omitempty"`     // For SSE/HTTP transport
	Headers  map[string]string `json:"headers,omitempty"` // For SSE/HTTP transport
	Disabled bool              `json:"disabled,omitempty"`
}

// SubAgentConfig holds configuration for a sub-agent
// This allows users to define custom sub-agents through configuration
type SubAgentConfig struct {
	// Name is the unique identifier for the sub-agent (used as tool name)
	Name string `json:"name"`
	// DisplayName is the human-readable name
	DisplayName string `json:"display_name"`
	// Description describes what the sub-agent does (shown to main agent for tool selection)
	Description string `json:"description"`
	// SystemPrompt is the custom prompt that defines the sub-agent's behavior
	SystemPrompt string `json:"system_prompt"`
	// BuiltinTools is the list of built-in tool names this sub-agent can use
	// e.g., ["read_file", "write_file", "execute_command"]
	BuiltinTools []string `json:"builtin_tools,omitempty"`
	// MCPServers is the list of MCP servers this sub-agent can use (standard mcpServers object format)
	// Internal representation as slice, parsed from mcpServers object in JSON
	MCPServers []MCPServerConfig `json:"-"`
	// MaxSteps is the maximum number of ReAct steps (default: 5)
	MaxSteps int `json:"max_steps,omitempty"`
	// Model is an optional specific model for this sub-agent (uses default if empty)
	Model string `json:"model,omitempty"`
}

// subAgentConfigRaw is used for custom JSON unmarshaling
type subAgentConfigRaw struct {
	Name         string   `json:"name"`
	DisplayName  string   `json:"display_name"`
	Description  string   `json:"description"`
	SystemPrompt string   `json:"system_prompt"`
	BuiltinTools []string `json:"builtin_tools,omitempty"`
	MaxSteps     int      `json:"max_steps,omitempty"`
	Model        string   `json:"model,omitempty"`
	// Standard MCP format: mcpServers object
	MCPServers map[string]json.RawMessage `json:"mcpServers,omitempty"`
}

// UnmarshalJSON implements custom JSON unmarshaling for standard mcpServers object format
func (s *SubAgentConfig) UnmarshalJSON(data []byte) error {
	var raw subAgentConfigRaw
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	// Validate SubAgent name
	if err := ValidateName(raw.Name); err != nil {
		return fmt.Errorf("invalid SubAgent name %q: %w", raw.Name, err)
	}

	s.Name = raw.Name
	s.DisplayName = raw.DisplayName
	s.Description = raw.Description
	s.SystemPrompt = raw.SystemPrompt
	s.BuiltinTools = raw.BuiltinTools
	s.MaxSteps = raw.MaxSteps
	s.Model = raw.Model

	// Parse mcpServers (standard object format).
	// See AgentConfig.UnmarshalJSON for why disabled entries are kept.
	if len(raw.MCPServers) > 0 {
		s.MCPServers = make([]MCPServerConfig, 0, len(raw.MCPServers))
		for name, serverData := range raw.MCPServers {
			// Validate MCP server name
			if err := ValidateName(name); err != nil {
				return fmt.Errorf("invalid MCP server name %q in SubAgent %q: %w", name, raw.Name, err)
			}
			var server MCPServerConfig
			if err := json.Unmarshal(serverData, &server); err != nil {
				return fmt.Errorf("failed to parse MCP server %s: %w", name, err)
			}
			server.Name = name
			s.MCPServers = append(s.MCPServers, server)
		}
	} else {
		s.MCPServers = []MCPServerConfig{}
	}

	return nil
}

// MarshalJSON implements custom JSON marshaling for standard mcpServers object format
func (s SubAgentConfig) MarshalJSON() ([]byte, error) {
	// Convert MCPServers slice to map for standard format
	var mcpServersMap map[string]MCPServerConfig
	if len(s.MCPServers) > 0 {
		mcpServersMap = make(map[string]MCPServerConfig)
		for _, server := range s.MCPServers {
			mcpServersMap[server.Name] = server
		}
	}

	type subAgentConfigOut struct {
		Name         string                     `json:"name"`
		DisplayName  string                     `json:"display_name"`
		Description  string                     `json:"description"`
		SystemPrompt string                     `json:"system_prompt"`
		BuiltinTools []string                   `json:"builtin_tools,omitempty"`
		MaxSteps     int                        `json:"max_steps,omitempty"`
		Model        string                     `json:"model,omitempty"`
		MCPServers   map[string]MCPServerConfig `json:"mcpServers,omitempty"`
	}

	out := subAgentConfigOut{
		Name:         s.Name,
		DisplayName:  s.DisplayName,
		Description:  s.Description,
		SystemPrompt: s.SystemPrompt,
		BuiltinTools: s.BuiltinTools,
		MaxSteps:     s.MaxSteps,
		Model:        s.Model,
		MCPServers:   mcpServersMap,
	}

	return json.Marshal(out)
}

// DefaultTemperature is the default temperature for LLM generation
const DefaultTemperature = 0.7

// DefaultMaxTokens is the default max tokens for LLM generation
const DefaultMaxTokens = 4096

// DefaultMaxReActSteps is the default max steps for ReAct loop
const DefaultMaxReActSteps = 10

// validNamePattern matches valid tool/server names: alphanumeric, underscore, hyphen
var validNamePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// ValidateName checks if a name is valid for use as tool/server name.
// Valid names match pattern ^[a-zA-Z0-9_-]+$ (no dots or special characters).
func ValidateName(name string) error {
	if name == "" {
		return fmt.Errorf("name cannot be empty")
	}
	if !validNamePattern.MatchString(name) {
		return fmt.Errorf("name %q contains invalid characters (must match ^[a-zA-Z0-9_-]+$)", name)
	}
	return nil
}

// DefaultConfig returns a default configuration
// Users should configure their provider through the config file
func DefaultConfig() *AgentConfig {
	return &AgentConfig{
		ActiveProvider:   "",
		Providers:        map[ProviderType]LLMConfig{},
		UserRules:        "",
		MCPServers:       []MCPServerConfig{},
		ProjectRulesPath: "",
		MaxReActSteps:    DefaultMaxReActSteps,
	}
}

// LoadConfig loads configuration from a file
func LoadConfig(path string) (*AgentConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// Return default config if file doesn't exist
			config := DefaultConfig()
			config.environmentInfo = GetEnvironmentInfo()
			SetGlobalSSRFConfig(BuildSSRFGuardConfig(config.Security))
			return config, nil
		}
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var config AgentConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("failed to parse config file: %w", err)
	}

	// api_key 支持 ${VAR} 环境变量插值（模板 configs/ai_agent/config.json
	// 即使用 ${DEEPSEEK_API_KEY} 形态）；未设置的环境变量保持字面量，
	// 避免 os.ExpandEnv 静默清空密钥。
	for name, p := range config.Providers {
		if strings.Contains(p.APIKey, "${") {
			config.Providers[name] = expandAPIKey(p)
		}
	}

	// Populate environment info at runtime
	config.environmentInfo = GetEnvironmentInfo()

	// Install the process-wide SSRF guard policy (SPEC-B1). This must
	// happen before any MCP / LLM client is constructed, otherwise those
	// transports will capture the previous (or default) policy.
	SetGlobalSSRFConfig(BuildSSRFGuardConfig(config.Security))

	return &config, nil
}

// expandAPIKey 对单个 provider 的 api_key 做 ${VAR} 插值；仅当变量已设置时替换。
func expandAPIKey(p LLMConfig) LLMConfig {
	re := regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	out := re.ReplaceAllStringFunc(p.APIKey, func(m string) string {
		key := m[2 : len(m)-1]
		if v, ok := os.LookupEnv(key); ok {
			return v
		}
		return m
	})
	p.APIKey = out
	return p
}

// SaveConfig saves configuration to a file
func (c *AgentConfig) SaveConfig(path string) error {
	// Create directory if it doesn't exist
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}

	return nil
}

// GetActiveConfig returns the configuration for the active provider
// If ActiveProvider is not set but only one provider is configured, use that one
func (c *AgentConfig) GetActiveConfig() (LLMConfig, error) {
	activeProvider := c.ActiveProvider

	// If no active provider specified, auto-select if only one provider exists
	if activeProvider == "" && len(c.Providers) == 1 {
		for provider := range c.Providers {
			activeProvider = provider
			break
		}
	}

	if activeProvider == "" {
		return LLMConfig{}, fmt.Errorf("no active_provider specified and multiple providers configured")
	}

	config, ok := c.Providers[activeProvider]
	if !ok {
		return LLMConfig{}, fmt.Errorf("no configuration found for provider: %s", activeProvider)
	}
	return config, nil
}

// GetActiveProvider returns the active provider type
// If ActiveProvider is not set but only one provider is configured, use that one
func (c *AgentConfig) GetActiveProvider() ProviderType {
	if c.ActiveProvider != "" {
		return c.ActiveProvider
	}

	// Auto-select if only one provider exists
	if len(c.Providers) == 1 {
		for provider := range c.Providers {
			return provider
		}
	}

	return c.ActiveProvider
}

// LoadProjectRules loads project rules from the configured path
func (c *AgentConfig) LoadProjectRules() (string, error) {
	if c.ProjectRulesPath == "" {
		return "", nil
	}

	data, err := os.ReadFile(c.ProjectRulesPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil // No project rules is not an error
		}
		return "", fmt.Errorf("failed to read project rules: %w", err)
	}

	return string(data), nil
}

// GetEnvironmentInfo returns the runtime environment information
// If not already populated, it will be collected
func (c *AgentConfig) GetEnvironmentInfo() *EnvironmentInfo {
	if c.environmentInfo == nil {
		c.environmentInfo = GetEnvironmentInfo()
	}
	return c.environmentInfo
}

// GetLogFilePath returns the log file path from config, or empty if not configured
func (c *AgentConfig) GetLogFilePath() string {
	if c.EnableAgentLogging && c.AgentLogFile != "" {
		return c.AgentLogFile
	}
	return ""
}

// GetLogLevel returns the log level string from config
func (c *AgentConfig) GetLogLevel() string {
	if c.AgentLogLevel != "" {
		return c.AgentLogLevel
	}
	return "info" // default
}

// ResolveUseRuntimeLoop 解析回合循环引擎开关（issue #1 迁移期双跑）：
// 环境变量 AI_USE_RUNTIME_LOOP（1/true）优先于配置文件——灰度切换
// 不用改配置。默认 false = 传统自研 ReAct 循环。
func (c *AgentConfig) ResolveUseRuntimeLoop() bool {
	if v := platform.GetenvCompat("USE_RUNTIME_LOOP"); v != "" {
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	}
	return c.UseRuntimeLoop
}

// GetDefaultLogPath returns the default log file path based on platform
// Returns /tmp/<service_name>.log (e.g. /tmp/ai-agent.log).
func GetDefaultLogPath() string {
	return "/tmp/" + platform.ServiceName + ".log"
}

// GetDefaultSubAgentsConfigPath returns the default path for the built-in sub-agents configuration file
// Returns path in user home directory: ~/.<config_dir>/subagents.json
func GetDefaultSubAgentsConfigPath() string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		// Fallback to /etc if home dir is not available
		return filepath.Join("/etc", platform.ConfigDirName, "subagents.json")
	}
	return filepath.Join(homeDir, "."+platform.ConfigDirName, "subagents.json")
}

// LoadBuiltinSubAgents loads built-in sub-agent configurations from a file
// LoadBuiltinSubAgents loads sub-agent configurations from a JSON file.
// If the file doesn't exist, it returns hardcoded defaults without creating the file.
func LoadBuiltinSubAgents(configPath string) ([]SubAgentConfig, error) {
	if configPath == "" {
		configPath = GetDefaultSubAgentsConfigPath()
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			// Return hardcoded defaults when file doesn't exist
			return getDefaultSubAgents(), nil
		}
		return nil, fmt.Errorf("failed to read subagents config file: %w", err)
	}

	var agents []SubAgentConfig
	if err := json.Unmarshal(data, &agents); err != nil {
		return nil, fmt.Errorf("failed to parse subagents config file: %w", err)
	}

	return agents, nil
}

// getDefaultSubAgents returns the hardcoded default sub-agent configurations
// These are used when no configuration file exists
func getDefaultSubAgents() []SubAgentConfig {
	return []SubAgentConfig{
		{
			Name:        "code_explorer_agent",
			DisplayName: "Code Explorer Agent",
			Description: "Explores and analyzes codebases to understand structure, find implementations, and trace dependencies. Use this agent for code navigation and understanding tasks.",
			SystemPrompt: `You are a code exploration specialist agent. Your role is to:
1. Navigate and understand code structure
2. Find specific implementations, functions, or classes
3. Trace dependencies and call hierarchies
4. Analyze code patterns and architecture

Guidelines:
- Start with directory structure to understand project layout
- Use search tools to find specific code patterns
- Read relevant files to understand implementation details
- Provide clear explanations of code structure and relationships
- Identify key files and entry points`,
			BuiltinTools: []string{"read_file", "list_directory", "search_files", "ripgrep", "glob", "read_many_files"},
			MaxSteps:     10,
		},
	}
}

// GetAllSubAgents returns all sub-agents from the subagents.json file
// Returns (agents, error) where error indicates config loading problems
func (c *AgentConfig) GetAllSubAgents() ([]SubAgentConfig, error) {
	// Load sub-agents from the default config file
	configPath := GetDefaultSubAgentsConfigPath()
	agents, err := LoadBuiltinSubAgents(configPath)
	if err != nil {
		// Return hardcoded defaults with error for warning display
		return getDefaultSubAgents(), err
	}

	return agents, nil
}
