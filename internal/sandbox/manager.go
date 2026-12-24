package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// SystemCapabilities describes the current system's sandbox support.
type SystemCapabilities struct {
	ActiveBackend    BackendType
	LandlockABI      int
	BwrapAvailable   bool
	BwrapPath        string
	UserNSAvailable  bool
	SeccompAvailable bool
}

// Config holds sandbox configuration from the user's config file.
type Config struct {
	Mode             string            `json:"mode" yaml:"mode"`                           // auto/enabled/disabled
	PreferredBackend string            `json:"preferred_backend" yaml:"preferred_backend"` // auto/landlock/bwrap/seccomp-only
	DefaultPolicy    string            `json:"default_policy" yaml:"default_policy"`       // standard/strict/permissive
	ExtraReadPaths   []string          `json:"extra_read_paths" yaml:"extra_read_paths"`
	ExtraWritePaths  []string          `json:"extra_write_paths" yaml:"extra_write_paths"`
	SeccompAction    string            `json:"seccomp_action" yaml:"seccomp_action"` // eperm/kill/log
	ToolPolicies     map[string]string `json:"tool_policies" yaml:"tool_policies"`
	ExemptCommands   []string          `json:"exempt_commands" yaml:"exempt_commands"`

	// Bwrap-specific config
	BwrapPath      string `json:"bwrap_path" yaml:"bwrap_path"`
	IsolateNetwork bool   `json:"isolate_network" yaml:"isolate_network"`
	IsolatePID     bool   `json:"isolate_pid" yaml:"isolate_pid"`

	// WorkDir overrides the sandbox working directory (default: current working directory).
	// This is the directory where the sandbox grants read/write access.
	WorkDir string `json:"work_dir" yaml:"work_dir"`

	// SharedTmp controls whether /tmp inside the sandbox is backed by a host
	// directory shared across sandboxed processes (true, default) or by a
	// per-invocation tmpfs that is destroyed on exit (false).
	//
	// When true, bwrap binds a persistent host directory (SharedTmpDir, or an
	// auto-managed one under $XDG_CACHE_HOME) onto /tmp inside the sandbox so
	// that skills and multi-step workflows can exchange files via /tmp, just
	// like they would on the host. When false, bwrap uses --tmpfs /tmp for
	// stronger isolation at the cost of breaking /tmp-based hand-off between
	// sandboxed steps.
	//
	// Zero value (nil) is treated as "enabled" for backwards-compatible
	// behaviour with skill-based workflows.
	SharedTmp *bool `json:"shared_tmp,omitempty" yaml:"shared_tmp,omitempty"`

	// SharedTmpDir is the host-side directory bind-mounted onto /tmp inside
	// the sandbox when SharedTmp is enabled. If empty, it defaults to
	// $XDG_CACHE_HOME/ai-agent/shared-tmp (or ~/.cache/ai-agent/shared-tmp).
	// The directory is created with mode 0700 if it does not yet exist.
	SharedTmpDir string `json:"shared_tmp_dir,omitempty" yaml:"shared_tmp_dir,omitempty"`

	// AuditLogPath is the path for the sandbox audit log file.
	// If empty, audit logging is disabled.
	AuditLogPath string `json:"audit_log_path" yaml:"audit_log_path"`

	// AllowUnsandboxed is the explicit bypass switch for the decision-layer
	// fail-closed gate (issue #2). Default false:
	//
	//   - mode=enabled: commands are REFUSED when no sandbox backend is
	//     available (or dies mid-session).
	//   - mode=auto: high-risk commands (privilege escalation / system-path
	//     writes / credential access / network egress, classified by the
	//     caller) are REFUSED; low-risk commands degrade to unsandboxed
	//     execution with an explicit audit trail.
	//
	// When true, every such refusal is relaxed into a degraded unsandboxed
	// execution. The switch is bypass-by-config: init logs a prominent
	// warning, and each degraded execution is recorded to the audit log
	// (DEGRADE event) plus the application log.
	//
	// 独立于 NonInteractivePolicy.AllowUnsandboxed（后者只作用于 apply 层
	// Landlock/seccomp 应用失败时的 execve 决策）。
	AllowUnsandboxed bool `json:"allow_unsandboxed" yaml:"allow_unsandboxed"`

	// Non-interactive mode
	NonInteractive NonInteractivePolicy `json:"non_interactive" yaml:"non_interactive"`
}

// DefaultConfig returns the default sandbox configuration.
// bwrap is the primary sandbox backend; Landlock is preserved but not auto-selected.
func DefaultConfig() *Config {
	shared := true
	return &Config{
		Mode:             "auto",
		PreferredBackend: "bwrap",
		DefaultPolicy:    "standard",
		SeccompAction:    "eperm",
		IsolatePID:       true,
		SharedTmp:        &shared,
		NonInteractive:   DefaultNonInteractivePolicy(),
	}
}

// SharedTmpEnabled reports whether /tmp should be backed by a persistent host
// directory shared across sandboxed processes. Defaults to true when unset.
func (c *Config) SharedTmpEnabled() bool {
	if c == nil || c.SharedTmp == nil {
		return true
	}
	return *c.SharedTmp
}

// ResolveSharedTmpDir returns the absolute host path to be bind-mounted onto
// /tmp inside the sandbox. If SharedTmpDir is empty, it derives a default
// under $XDG_CACHE_HOME/ai-agent/shared-tmp (or ~/.cache/ai-agent/shared-tmp).
// Returns an empty string only when neither a path nor a home directory can
// be determined; callers must treat that case as "fall back to --tmpfs".
func (c *Config) ResolveSharedTmpDir() string {
	if c != nil && c.SharedTmpDir != "" {
		return c.SharedTmpDir
	}
	if xdg := os.Getenv("XDG_CACHE_HOME"); xdg != "" {
		return xdg + "/ai-agent/shared-tmp"
	}
	if home := os.Getenv("HOME"); home != "" {
		return home + "/.cache/ai-agent/shared-tmp"
	}
	return ""
}

// Manager manages sandbox policies and backend selection.
type Manager struct {
	mu        sync.RWMutex
	logger    Logger
	audit     *AuditLogger
	backend   SandboxBackend
	seccompOK bool
	policies  map[string]*SandboxPolicy
	config    *Config
	sysCaps   *SystemCapabilities
	// runtimeWhitelist holds paths added at runtime via user confirmation
	runtimeWhitelist []string
	// escapePrevention provides protection against sandbox escape attacks
	escapePrevention *EscapePrevention
}

// NewManager detects kernel capabilities, selects the best backend, and initializes.
func NewManager(logger Logger, config *Config) (*Manager, error) {
	if logger == nil {
		logger = &defaultLogger{}
	}
	if config == nil {
		config = DefaultConfig()
	}

	// Check if sandbox is disabled
	if config.Mode == ModeDisabled {
		logger.Info("sandbox: disabled by configuration")
		homeDir := os.Getenv("HOME")
		workDir := config.WorkDir
		if workDir == "" {
			if wd, err := os.Getwd(); err == nil {
				workDir = wd
			}
		}
		return &Manager{
			logger:           logger,
			config:           config,
			policies:         make(map[string]*SandboxPolicy),
			sysCaps:          &SystemCapabilities{ActiveBackend: BackendNone},
			escapePrevention: NewEscapePrevention(homeDir, workDir, logger),
		}, nil
	}

	// Detect system capabilities
	sysCaps := DetectSystemCapabilities()
	logger.Info("sandbox: detected capabilities: landlock_abi=%d, bwrap=%v (path=%s), userns=%v, seccomp=%v",
		sysCaps.LandlockABI, sysCaps.BwrapAvailable, sysCaps.BwrapPath,
		sysCaps.UserNSAvailable, sysCaps.SeccompAvailable)

	// Initialize escape prevention
	homeDir := os.Getenv("HOME")
	workDir := config.WorkDir
	if workDir == "" {
		if wd, err := os.Getwd(); err == nil {
			workDir = wd
		}
	}

	m := &Manager{
		logger:           logger,
		config:           config,
		policies:         make(map[string]*SandboxPolicy),
		sysCaps:          sysCaps,
		escapePrevention: NewEscapePrevention(homeDir, workDir, logger),
	}

	// Ensure the shared /tmp bind-mount source exists on the host when the
	// feature is enabled. This is a best-effort step — if it fails (e.g. read
	// only HOME, disk full), bwrap will simply fall back to --tmpfs /tmp.
	if config.SharedTmpEnabled() {
		if dir := config.ResolveSharedTmpDir(); dir != "" {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				logger.Warn("sandbox: failed to create shared /tmp dir %s: %v (will fall back to per-invocation tmpfs)", dir, err)
			} else {
				// Tighten perms in case the directory already existed with weaker mode.
				_ = os.Chmod(dir, 0o700)
				logger.Info("sandbox: shared /tmp backed by host dir %s", dir)
			}
		}
	}

	// Initialize audit logger
	if config.AuditLogPath != "" {
		auditLogger, err := NewAuditLogger(config.AuditLogPath)
		if err != nil {
			logger.Warn("sandbox: failed to initialize audit log at %s: %v", config.AuditLogPath, err)
		} else {
			m.audit = auditLogger
			logger.Info("sandbox: audit logging enabled → %s", config.AuditLogPath)
		}
	}

	// Select backend based on preference and availability
	m.selectBackend(sysCaps)

	// Check seccomp availability
	m.seccompOK = sysCaps.SeccompAvailable

	if m.backend == nil || !m.backend.Available() {
		if m.seccompOK {
			logger.Warn("sandbox: 当前仅有基础系统调用保护（seccomp），文件系统和网络未隔离")
			logger.Warn("sandbox: 建议安装 bubblewrap 以获得完整的安全隔离能力")
			logInstallHint(logger)
		} else {
			logger.Warn("sandbox: 当前没有任何安全隔离保护，命令将以完整权限执行")
			logger.Warn("sandbox: 强烈建议安装 bubblewrap 来保护系统安全")
			logInstallHint(logger)
		}
		// issue #2：告知当前 fail-closed 策略如何处置无后端的情况。
		switch {
		case config.Mode == ModeEnabled:
			if config.AllowUnsandboxed {
				logger.Warn("sandbox: mode=enabled 且 allow_unsandboxed=true —— 沙箱不可用时命令将【无保护降级执行】（fail-open，记审计）")
			} else {
				logger.Warn("sandbox: mode=enabled —— 沙箱不可用时将【拒绝执行】命令（fail closed）")
			}
		case config.AllowUnsandboxed:
			logger.Warn("sandbox: allow_unsandboxed=true —— 高危命令在沙箱不可用时也将【无保护降级执行】（fail-open，记审计）")
		default:
			logger.Warn("sandbox: 沙箱不可用时高危命令将被【拒绝执行】（fail closed），低危命令降级执行并记审计")
		}
	} else {
		logger.Info("sandbox: 安全隔离已启用 (后端: %s)", m.backend.Type())
	}

	// Log sandbox initialization to audit log
	backendType := BackendNone
	if m.backend != nil {
		backendType = m.backend.Type()
	}
	m.AuditLog().LogInit(backendType, m.seccompOK,
		fmt.Sprintf("mode=%s, preferred=%s", config.Mode, config.PreferredBackend))

	return m, nil
}

// selectBackend selects the best available backend.
// Priority: bwrap (primary) > seccomp-only > none
// Landlock is preserved in code but not used in auto mode due to high kernel requirements (5.13+).
// Users can still explicitly request Landlock via preferred_backend: "landlock".
func (m *Manager) selectBackend(caps *SystemCapabilities) {
	preferred := m.config.PreferredBackend

	switch preferred {
	case "landlock":
		// Landlock can still be explicitly requested
		if caps.LandlockABI > 0 {
			m.backend = NewLandlockBackend(caps.LandlockABI)
			return
		}
		m.logger.Warn("sandbox: landlock requested but not available (abi=%d), falling back", caps.LandlockABI)
	case "bwrap":
		if caps.BwrapAvailable {
			bwrapPath := m.config.BwrapPath
			if bwrapPath == "" {
				bwrapPath = caps.BwrapPath
			}
			m.backend = NewBwrapBackendWithSharedTmp(bwrapPath, m.effectiveSharedTmpDir())
			return
		}
		m.logger.Warn("sandbox: bwrap requested but not available, falling back")
	case "seccomp-only":
		m.backend = nil
		return
	}

	// Auto selection: bwrap (primary) > none (seccomp-only fallback)
	// Landlock is not used in auto mode — kernel 5.13+ requirement is too restrictive.
	if caps.BwrapAvailable {
		bwrapPath := m.config.BwrapPath
		if bwrapPath == "" {
			bwrapPath = caps.BwrapPath
		}
		m.backend = NewBwrapBackendWithSharedTmp(bwrapPath, m.effectiveSharedTmpDir())
	}
}

// effectiveSharedTmpDir returns the host directory to bind-mount onto /tmp
// inside the sandbox, or "" if shared /tmp is disabled or the directory
// could not be prepared.
func (m *Manager) effectiveSharedTmpDir() string {
	if m.config == nil || !m.config.SharedTmpEnabled() {
		return ""
	}
	dir := m.config.ResolveSharedTmpDir()
	if dir == "" {
		return ""
	}
	// Only return the directory if it actually exists and is a directory.
	// NewManager attempts to create it on startup, but the caller may have
	// disabled that path (e.g. configured an unwritable location).
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return ""
	}
	return dir
}

// RegisterPolicy registers a named policy.
func (m *Manager) RegisterPolicy(policy *SandboxPolicy) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.policies[policy.Name] = policy
}

// GetPolicy retrieves a named policy.
func (m *Manager) GetPolicy(name string) (*SandboxPolicy, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.policies[name]
	return p, ok
}

// Capabilities returns the current system's sandbox capabilities.
func (m *Manager) Capabilities() *SystemCapabilities {
	return m.sysCaps
}

// ActiveBackend returns the type of the currently active backend.
func (m *Manager) ActiveBackend() BackendType {
	if m.backend == nil {
		return BackendNone
	}
	return m.backend.Type()
}

// IsBackendAvailable reports whether the active sandbox backend is still
// functional right now.  Unlike ActiveBackend (which returns the type that
// was selected at initialisation), this calls backend.Available() every
// time so that it detects mid-session changes such as the bwrap RPM being
// removed while the agent is running.  Returns false when no backend is
// configured (BackendNone).
func (m *Manager) IsBackendAvailable() bool {
	if m.backend == nil {
		return false
	}
	return m.backend.Available()
}

// CanWrap reports whether the manager can offer ANY isolation for a new
// execution right now: either a live filesystem backend (bwrap) or the
// Landlock/seccomp sandbox-apply path (Process.Start falls back to it when
// no FS backend is selected; the apply child is itself fail-closed — issue
// IK18MR — so a kernel without Landlock refuses rather than running bare).
//
// issue #2 的「沙箱能力不可用」判定基于本方法：每次执行前实时探测，
// bwrap 会话中途失效但 seccomp 仍在时降级到 sandbox-apply 而不是裸跑；
// 两者皆不可用（darwin 桩、极端裁剪内核）才进入 refuse/degrade 策略。
func (m *Manager) CanWrap() bool {
	return m.seccompOK || m.IsBackendAvailable()
}

// Backend returns the active SandboxBackend (may be nil).
func (m *Manager) Backend() SandboxBackend {
	return m.backend
}

// SeccompAvailable returns whether seccomp is available.
func (m *Manager) SeccompAvailable() bool {
	return m.seccompOK
}

// HasFallbackBackend checks if there's a fallback backend available.
func (m *Manager) HasFallbackBackend() bool {
	if m.backend == nil {
		return false
	}
	switch m.backend.Type() {
	case BackendBwrap:
		// bwrap is the primary backend; Landlock could theoretically be a fallback
		// but we don't auto-select it due to kernel requirements.
		return false
	case BackendLandlock:
		// If explicitly using Landlock, bwrap is a valid fallback
		return m.sysCaps.BwrapAvailable
	default:
		return false
	}
}

// FallbackBackend returns the alternative backend that can take over when the
// active one fails to initialise (issue #12), or nil when no fallback exists.
// This is the backend executed when the user accepts the
// ActionFallbackBackend choice in a violation confirmation — currently the
// only fallback path is Landlock → bwrap, mirroring HasFallbackBackend.
func (m *Manager) FallbackBackend() SandboxBackend {
	if !m.HasFallbackBackend() {
		return nil
	}
	bwrapPath := m.config.BwrapPath
	if bwrapPath == "" && m.sysCaps != nil {
		bwrapPath = m.sysCaps.BwrapPath
	}
	return NewBwrapBackendWithSharedTmp(bwrapPath, m.effectiveSharedTmpDir())
}

// IsCommandExempt checks if a command is exempt from sandboxing.
//
// Matching is performed on the full command name, not a bare string prefix:
// an exempt entry "rm" matches "rm" and "rm -rf /tmp" but NOT "rmdir" or
// "rmrf". A command is considered to match an exempt entry when the entry is a
// prefix of the command AND the character immediately after the entry is a
// whitespace separator (or the command equals the entry exactly). This avoids
// accidentally exempting unrelated commands that merely share a name prefix
// (issue IK2D0N).
func (m *Manager) IsCommandExempt(command string) bool {
	for _, prefix := range m.config.ExemptCommands {
		if prefix == "" {
			continue
		}
		if len(command) < len(prefix) {
			continue
		}
		if command[:len(prefix)] != prefix {
			continue
		}
		// Only match when the entry is the full command or is followed by a
		// whitespace separator, so "rm" does not exempt "rmdir"/"rmrf".
		if len(command) == len(prefix) || command[len(prefix)] == ' ' || command[len(prefix)] == '\t' {
			return true
		}
	}
	return false
}

// AddRuntimeWhitelist adds a path to the runtime whitelist.
func (m *Manager) AddRuntimeWhitelist(path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runtimeWhitelist = append(m.runtimeWhitelist, path)
	m.logger.Info("sandbox: added runtime whitelist path: %s", path)
}

// GetRuntimeWhitelist returns paths added at runtime.
func (m *Manager) GetRuntimeWhitelist() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make([]string, len(m.runtimeWhitelist))
	copy(result, m.runtimeWhitelist)
	return result
}

// GetConfig returns the sandbox configuration.
func (m *Manager) GetConfig() *Config {
	return m.config
}

// SharedTmpDir returns the host directory currently bind-mounted onto /tmp
// inside the sandbox, or "" when shared /tmp is disabled or unavailable.
// Callers (e.g. skill runners) can use this path to stage inputs on the host
// that should later be visible as /tmp/<file> inside the sandbox.
func (m *Manager) SharedTmpDir() string {
	if m == nil {
		return ""
	}
	return m.effectiveSharedTmpDir()
}

// PruneSharedTmp removes files and empty subdirectories under the shared /tmp
// backing directory whose modification time is older than maxAge. Intended to
// be called lazily (e.g. at agent startup) so the directory does not grow
// unbounded — the agent never clears it on shutdown because other concurrent
// agents or follow-up sessions may still need the files, mirroring the
// semantics of the host /tmp.
// Returns the number of entries removed.
func (m *Manager) PruneSharedTmp(maxAge time.Duration) (int, error) {
	dir := m.SharedTmpDir()
	if dir == "" {
		return 0, nil
	}
	if maxAge <= 0 {
		return 0, nil
	}
	cutoff := time.Now().Add(-maxAge)

	removed := 0
	// Walk bottom-up so we can delete empty directories after their contents.
	var paths []string
	if err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			// Ignore transient errors on individual entries.
			return nil
		}
		if p == dir {
			return nil
		}
		paths = append(paths, p)
		return nil
	}); err != nil {
		return 0, err
	}
	// Reverse for bottom-up traversal.
	for i, j := 0, len(paths)-1; i < j; i, j = i+1, j-1 {
		paths[i], paths[j] = paths[j], paths[i]
	}
	for _, p := range paths {
		info, err := os.Lstat(p)
		if err != nil {
			continue
		}
		if info.ModTime().After(cutoff) {
			continue
		}
		if info.IsDir() {
			// Remove only if empty; os.Remove on a non-empty dir returns an error
			// which we silently ignore so newer entries are preserved.
			if err := os.Remove(p); err == nil {
				removed++
			}
			continue
		}
		if err := os.Remove(p); err == nil {
			removed++
		}
	}
	return removed, nil
}

// GetWorkDir returns the configured sandbox working directory.
// Falls back to the current working directory if not configured.
func (m *Manager) GetWorkDir() string {
	if m.config.WorkDir != "" {
		return m.config.WorkDir
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return "."
}

// Enabled returns true if sandbox has any isolation capability.
func (m *Manager) Enabled() bool {
	return m.config.Mode != "disabled" && (m.backend != nil || m.seccompOK)
}

// AuditLog returns the audit logger. Safe to call even if audit logging is disabled (returns no-op logger).
func (m *Manager) AuditLog() *AuditLogger {
	if m.audit != nil {
		return m.audit
	}
	// Return a disabled audit logger (all methods are no-ops when al.enabled == false)
	return &AuditLogger{enabled: false}
}

// Close cleans up sandbox resources including the audit logger.
func (m *Manager) Close() error {
	if m.audit != nil {
		return m.audit.Close()
	}
	return nil
}

// EscapePrevention returns the escape prevention instance.
// Returns nil only if the Manager itself is nil.
func (m *Manager) EscapePrevention() *EscapePrevention {
	if m == nil {
		return nil
	}
	return m.escapePrevention
}

// SnapshotBeforeCommand takes a bare git repo snapshot before command execution.
// This should be called before every command that modifies the filesystem.
func (m *Manager) SnapshotBeforeCommand() {
	if m.escapePrevention != nil {
		m.escapePrevention.SnapshotBareGitState()
	}
}

// CleanupAfterCommand performs post-command cleanup including bare git repo scrubbing.
// Returns the list of removed paths (for audit logging).
func (m *Manager) CleanupAfterCommand() []string {
	if m.escapePrevention == nil {
		return nil
	}
	removed := m.escapePrevention.CleanupAfterCommand()
	if len(removed) > 0 && m.audit != nil {
		m.audit.Log(AuditEvent{
			Type:   AuditEventPolicy,
			Detail: fmt.Sprintf("bare_git_cleanup: removed %d planted files: %v", len(removed), removed),
		})
	}
	return removed
}

// IsProtectedPath checks if the given path is protected against writes.
func (m *Manager) IsProtectedPath(path string) bool {
	if m.escapePrevention == nil {
		return false
	}
	return m.escapePrevention.IsProtectedPath(path)
}

// ValidateWriteTarget checks if a write target is allowed.
// Returns (denied, reason).
func (m *Manager) ValidateWriteTarget(targetPath string) (bool, string) {
	if m.escapePrevention == nil {
		return false, ""
	}
	return m.escapePrevention.ValidateCommandTarget(targetPath)
}

// StatusString returns a human-readable status summary.
func (m *Manager) StatusString() string {
	if m.config.Mode == ModeDisabled {
		return "sandbox: disabled"
	}
	backend := "none"
	if m.backend != nil {
		backend = string(m.backend.Type())
	}
	seccomp := "off"
	if m.seccompOK {
		seccomp = "on"
	}
	return fmt.Sprintf("sandbox: backend=%s, seccomp=%s", backend, seccomp)
}

// UserFriendlyStatus returns a brief, non-technical status for display to end users.
// Returns (message, isWarning). isWarning=true means degraded security.
func (m *Manager) UserFriendlyStatus() (string, bool) {
	if m == nil {
		return "安全沙箱: 未初始化", true
	}
	if m.config.Mode == ModeDisabled {
		return "安全沙箱: 已禁用 (配置关闭)", true
	}
	if m.backend != nil && m.backend.Available() {
		if m.seccompOK {
			return "安全沙箱: 已启用 (完整保护)", false
		}
		return "安全沙箱: 已启用 (文件系统隔离)", false
	}
	if m.seccompOK {
		return "安全沙箱: 部分保护 (缺少 bubblewrap，文件系统未隔离)", true
	}
	if m.config.AllowUnsandboxed {
		return "安全沙箱: 未启用 (allow_unsandboxed=true，命令将无保护执行；建议安装 bubblewrap)", true
	}
	return "安全沙箱: 未启用 (高危命令将被拒绝；建议安装 bubblewrap)", true
}

// logInstallHint logs installation suggestions when no backend is available.
func logInstallHint(logger Logger) {
	logger.Warn("sandbox: 安装 bubblewrap:")
	logger.Warn("  OpenCloudOS/CentOS: sudo yum install bubblewrap")
	logger.Warn("  Ubuntu/Debian:    sudo apt install bubblewrap")
}
