package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/tuxbuddy/ai-agent/internal/platform"
)

// EscapePrevention provides protection against sandbox escape attacks.
// It manages deny-write paths (config files, skills directories) and
// detects/cleans up bare git repository attacks (core.fsmonitor escape).
type EscapePrevention struct {
	mu sync.RWMutex

	homeDir string
	workDir string
	logger  Logger

	// bareGitScrubPaths holds paths that should be cleaned up after command execution.
	// These are bare git repo files (HEAD, objects, refs, hooks, config) that didn't
	// exist before the command ran — if they appear after execution, they were likely
	// planted by a malicious command for a core.fsmonitor escape attack.
	bareGitScrubPaths []string

	// snapshotExisted tracks which bare git repo files existed before command execution.
	// key: file path, value: true if existed before.
	snapshotExisted map[string]bool
}

// NewEscapePrevention creates a new escape prevention instance.
func NewEscapePrevention(homeDir, workDir string, logger Logger) *EscapePrevention {
	if logger == nil {
		logger = &defaultLogger{}
	}
	return &EscapePrevention{
		homeDir:         homeDir,
		workDir:         workDir,
		logger:          logger,
		snapshotExisted: make(map[string]bool),
	}
}

// DenyWritePaths returns all paths that must never be writable inside the sandbox.
// These protect against sandbox escape via configuration/skills modification.
func (ep *EscapePrevention) DenyWritePaths() []string {
	var paths []string

	// 1. Protect agent configuration files (modifying config could bypass security settings).
	// Protect both the new YAML files and legacy JSON files so upgrades and
	// pre-migration installations are equally covered.
	if ep.homeDir != "" {
		configDir := filepath.Join(ep.homeDir, "."+platform.ConfigDirName)
		paths = append(paths,
			filepath.Join(configDir, "config.yaml"),
			filepath.Join(configDir, "config.json"),
			filepath.Join(configDir, "subagents.yaml"),
			filepath.Join(configDir, "subagents.json"),
			filepath.Join(configDir, "mcp.yaml"),
			filepath.Join(configDir, "mcp.json"),
			filepath.Join(configDir, "settings.json"),
			filepath.Join(configDir, "settings.local.json"),
		)

		// 2. Protect skills directory (skills have tool execution privileges)
		paths = append(paths, filepath.Join(configDir, "skills"))
	}

	// 3. Protect system-level config
	etcConfigDir := filepath.Join("/etc", platform.ConfigDirName)
	paths = append(paths,
		filepath.Join(etcConfigDir, "config.yaml"),
		filepath.Join(etcConfigDir, "config.json"),
		filepath.Join(etcConfigDir, "subagents.yaml"),
		filepath.Join(etcConfigDir, "subagents.json"),
		filepath.Join(etcConfigDir, "mcp.yaml"),
		filepath.Join(etcConfigDir, "mcp.json"),
		filepath.Join(etcConfigDir, "settings.json"),
	)

	// 4. Protect project-level settings
	if ep.workDir != "" {
		projectDir := filepath.Join(ep.workDir, "."+platform.ProjectConfigDirName)
		paths = append(paths,
			filepath.Join(projectDir, "settings.json"),
			filepath.Join(projectDir, "settings.local.json"),
			filepath.Join(projectDir, "skills"),
		)
	}

	return paths
}

// BareGitRepoFiles returns the list of files that constitute a bare git repository.
// These files in the working directory root could be exploited for core.fsmonitor
// escape attacks where a malicious repo tricks git into executing arbitrary code.
var BareGitRepoFiles = []string{"HEAD", "objects", "refs", "hooks", "config"}

// SnapshotBareGitState records which bare git repo files currently exist in the
// working directory. This must be called BEFORE command execution so that
// CleanupAfterCommand can detect and remove newly planted files.
func (ep *EscapePrevention) SnapshotBareGitState() {
	ep.mu.Lock()
	defer ep.mu.Unlock()

	ep.snapshotExisted = make(map[string]bool)
	ep.bareGitScrubPaths = nil

	if ep.workDir == "" {
		return
	}

	for _, f := range BareGitRepoFiles {
		p := filepath.Join(ep.workDir, f)
		if _, err := os.Stat(p); err == nil {
			ep.snapshotExisted[p] = true
		}
	}
}

// BareGitDenyWritePaths returns paths that should be read-only in the sandbox
// because they are existing bare git repo files. Files that existed before
// command execution should be protected as read-only; files that didn't exist
// will be cleaned up after execution if they appear.
func (ep *EscapePrevention) BareGitDenyWritePaths() []string {
	ep.mu.RLock()
	defer ep.mu.RUnlock()

	var paths []string
	for p, existed := range ep.snapshotExisted {
		if existed {
			paths = append(paths, p)
		}
	}
	return paths
}

// CleanupAfterCommand removes bare git repo files that were planted during
// command execution. Only files that did NOT exist before the command are removed.
// Returns the list of removed paths (for audit logging).
func (ep *EscapePrevention) CleanupAfterCommand() []string {
	ep.mu.Lock()
	defer ep.mu.Unlock()

	if ep.workDir == "" {
		return nil
	}

	var removed []string
	for _, f := range BareGitRepoFiles {
		p := filepath.Join(ep.workDir, f)
		if ep.snapshotExisted[p] {
			continue // existed before, don't remove
		}
		// Check if file was created during command execution
		if _, err := os.Stat(p); err == nil {
			ep.logger.Warn("sandbox: removing planted bare git repo file: %s", p)
			if err := os.RemoveAll(p); err != nil {
				ep.logger.Error("sandbox: failed to remove %s: %v", p, err)
			} else {
				removed = append(removed, p)
			}
		}
	}

	return removed
}

// AllDenyWritePaths returns the combined list of all paths that should be
// denied write access in the sandbox, including both config/settings protection
// and bare git repo protection for existing files.
func (ep *EscapePrevention) AllDenyWritePaths() []string {
	paths := ep.DenyWritePaths()
	paths = append(paths, ep.BareGitDenyWritePaths()...)
	return paths
}

// ValidateCommandTarget checks if a command's target path is in the deny-write list.
// Returns (denied bool, reason string).
func (ep *EscapePrevention) ValidateCommandTarget(targetPath string) (bool, string) {
	if targetPath == "" {
		return false, ""
	}

	// Normalize the path
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		absTarget = targetPath
	}

	for _, denyPath := range ep.DenyWritePaths() {
		absDeny, err := filepath.Abs(denyPath)
		if err != nil {
			absDeny = denyPath
		}

		// Check exact match
		if absTarget == absDeny {
			return true, "write to protected path: " + denyPath
		}

		// Check if target is under a protected directory
		if strings.HasSuffix(absDeny, "/skills") || strings.HasSuffix(absDeny, string(filepath.Separator)+"skills") {
			if strings.HasPrefix(absTarget, absDeny+string(filepath.Separator)) {
				return true, "write to protected directory: " + denyPath
			}
		}
	}

	return false, ""
}

// IsProtectedPath checks if a given path is in the deny-write list or under
// a protected directory. This is a convenience method for pre-execution checks.
func (ep *EscapePrevention) IsProtectedPath(path string) bool {
	denied, _ := ep.ValidateCommandTarget(path)
	return denied
}

// GetWorkDir returns the current working directory.
func (ep *EscapePrevention) GetWorkDir() string {
	return ep.workDir
}

// SetWorkDir updates the working directory (e.g., when cd changes it).
func (ep *EscapePrevention) SetWorkDir(dir string) {
	ep.mu.Lock()
	defer ep.mu.Unlock()
	ep.workDir = dir
}
