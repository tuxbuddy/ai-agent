// Package applog centralises the one-time initialisation of the global
// file logger and fans the resulting *logger.Logger out to packages that
// have a SetLogger entry point (terminal, agent, config).
//
// Resolution order for the log file path:
//  1. cliLogPath (the binary's -log flag); takes precedence when non-empty.
//  2. cfg.GetLogFilePath() — only returns a path when both
//     enable_agent_logging is true AND agent_log_file is set in config.
//  3. config.GetDefaultLogPath() — /tmp/<service_name>.log fallback.
//
// The function is safe to call multiple times; only the first invocation
// has an effect (sync.Once). This lets both the ptyshell entry point in
// main.go and the legacy TUI's NewModel call it without double-opening
// the file or re-pointing the global logger.
package applog

import (
	"fmt"
	"sync"

	"github.com/tuxbuddy/tuxai-agent/internal/agent"
	"github.com/tuxbuddy/tuxai-agent/internal/config"
	"github.com/tuxbuddy/tuxai-agent/internal/llm"
	"github.com/tuxbuddy/tuxai-agent/internal/mcp"
	"github.com/tuxbuddy/tuxai-agent/internal/memory"
	"github.com/tuxbuddy/tuxai-agent/internal/session"
	"github.com/tuxbuddy/tuxai-agent/internal/skills"
	"github.com/tuxbuddy/tuxai-agent/internal/terminal"
	"github.com/tuxbuddy/tuxai-agent/pkg/logger"
)

var (
	once     sync.Once
	resolved string
	initErr  error
)

// Init wires up the global default file logger and module loggers based
// on a CLI override (cliLogPath) plus the agent config. It returns the
// log path that was actually used.
//
// On error the returned path may still be non-empty (the path we tried
// to open); callers should treat the error as advisory and continue —
// logging silently degrades rather than blocking shell startup.
func Init(cliLogPath string, cfg *config.AgentConfig) (string, error) {
	once.Do(func() {
		path := cliLogPath
		if path == "" && cfg != nil {
			path = cfg.GetLogFilePath()
		}
		if path == "" {
			path = config.GetDefaultLogPath()
		}
		resolved = path

		level := logger.LevelDebug
		if cfg != nil {
			switch cfg.GetLogLevel() {
			case "debug":
				level = logger.LevelDebug
			case "info":
				level = logger.LevelInfo
			case "warn":
				level = logger.LevelWarn
			case "error":
				level = logger.LevelError
			}
		}

		if err := logger.InitDefaultFileLogger(path, level); err != nil {
			initErr = fmt.Errorf("init default file logger at %s: %w", path, err)
			return
		}

		// Fan the global default out to every package that exposes a
		// SetLogger entry point. Forgetting any of these means that
		// package's logs silently fall back to io.Discard (the initial
		// std writer) — making post-hoc debugging impossible. If you
		// add a new package with package-level `var log`, also add a
		// SetLogger call here.
		main := logger.Default().WithModule("app")
		terminal.SetLogger(main)
		agent.SetLogger(main) // also fans out to executor + subagent
		config.SetLogger(main)
		session.SetLogger(main)
		skills.SetLogger(main)
		llm.SetLogger(main)
		mcp.SetLogger(main)
		memory.SetLogger(main)
	})
	return resolved, initErr
}

// Path returns the log file path Init resolved to, or "" if Init has not
// been called yet.
func Path() string { return resolved }
