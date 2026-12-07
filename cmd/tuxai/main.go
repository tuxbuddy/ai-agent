package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tuxbuddy/tuxai-agent/internal/applog"
	"github.com/tuxbuddy/tuxai-agent/internal/config"
	"github.com/tuxbuddy/tuxai-agent/internal/platform"
	"github.com/tuxbuddy/tuxai-agent/internal/sandbox"
	"github.com/tuxbuddy/tuxai-agent/internal/shell"
	"github.com/tuxbuddy/tuxai-agent/internal/ui"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// Version is set at build time via ldflags from VERSION file
var Version = "dev"

// getDefaultConfigPath returns the default config path based on platform
// Config is stored in ~/.<ConfigDirName>/config.json (user home directory)
// This avoids permission issues with /etc/ directory
func getDefaultConfigPath() string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		// Fallback to /etc if home dir is not available
		return filepath.Join("/etc", platform.ConfigDirName, "config.json")
	}
	return filepath.Join(homeDir, "."+platform.ConfigDirName, "config.json")
}

// printHelp prints the help message
func printHelp() {
	bin := platform.BinaryName
	fmt.Printf(`%s - %s

Usage:
  %s [options]

Description:
  Enter the AI-powered shell directly. Prefix any line with ':' (or '%s ')
  to invoke the AI agent for intelligent assistance.

Options:
  -config string  Path to agent config file (default: %s)
  -log string     Path to debug log file (overrides agent_log_file in config)
  -ui string      UI mode: "ptyshell" (default) or "tui" (Bubble Tea TUI, deprecated)
  -shell string   Shell path for ptyshell mode (default: $SHELL)
  -h, --help      Show this help message
  -v, --version   Show version information

Inside the AI Shell (ptyshell mode):
  <command>          Execute shell commands normally
  :<question>        Send any question to AI (e.g. ':how to list files')
  %-18s Same via the %s prefix
  :help              Show in-app help and full command list
  :new               Start a new session
  :history [N]       List or load saved sessions
  :skills            Skills management (list / on / off / reload)
  :mcp               MCP tools management
  :config            Configuration settings

Deprecated Commands:
  chat, cmd, code, not_found, _fix are no longer available.
  Use '%s' directly and ':' prefix for AI assistance.

`, platform.AgentDescription, Version,
		bin,
		bin,
		getDefaultConfigPath(),
		bin+" <question>", bin,
		bin)
}

// printVersion prints version information
func printVersion() {
	fmt.Printf("%s version %s\n", platform.AgentName, Version)
}

// handleDeprecatedCommand handles deprecated commands and returns appropriate exit code
// Returns true if a deprecated command was handled
func handleDeprecatedCommand(args []string) (handled bool, exitCode int) {
	if len(args) < 1 {
		return false, 0
	}

	cmd := args[0]

	switch cmd {
	case "not_found":
		// Handle: ai not_found 'command'
		if len(args) >= 2 {
			notFoundCmd := args[1]
			fmt.Fprintf(os.Stderr, "%s: command not found: %s\n", platform.BinaryName, notFoundCmd)
		}
		fmt.Fprintf(os.Stderr, "%s: 'not_found' is deprecated. Run '%s' to enter the AI shell.\n", platform.BinaryName, platform.BinaryName)
		return true, 127

	case "_fix":
		fmt.Fprintf(os.Stderr, "%s: '_fix' is deprecated. Run '%s' to enter the AI shell.\n", platform.BinaryName, platform.BinaryName)
		return true, 127

	case "chat", "cmd", "code":
		fmt.Fprintf(os.Stderr, "%s: '%s' is deprecated. Run '%s' to enter the AI shell.\n", platform.BinaryName, cmd, platform.BinaryName)
		return true, 1
	}

	return false, 0
}

// detectColorProfile returns the appropriate termenv color profile based on
// environment variables (TERM, COLORTERM). This bypasses termenv's TTY check
// which can fail in some terminal environments (e.g., when CI is set, or when
// running inside certain terminal multiplexers).
func detectColorProfile() termenv.Profile {
	colorTerm := strings.ToLower(os.Getenv("COLORTERM"))
	term := strings.ToLower(os.Getenv("TERM"))

	// Check for TrueColor support
	if colorTerm == "truecolor" || colorTerm == "24bit" {
		return termenv.TrueColor
	}

	// Check for 256-color support
	if strings.Contains(term, "256color") {
		return termenv.ANSI256
	}

	// Check for basic ANSI support
	if term != "" && term != "dumb" {
		return termenv.ANSI
	}

	return termenv.Ascii
}

// isSandboxApply detects whether we were invoked as the sandbox-apply subprocess.
// Two invocation patterns exist:
//  1. Self-exec pattern: cmd.Args[0]="sandbox-apply" → os.Args[0] ends with "sandbox-apply"
//  2. Subcommand pattern: ai sandbox-apply ... → os.Args[1]=="sandbox-apply"
func isSandboxApply() bool {
	// Pattern 1: argv[0] is "sandbox-apply" (from Process.prepareSandboxApply)
	if filepath.Base(os.Args[0]) == "sandbox-apply" {
		return true
	}
	// Pattern 2: first argument is "sandbox-apply" AND it's the only non-flag argument
	// (prevents accidental matching like "ai sandbox-apply random-arg")
	if len(os.Args) == 2 && os.Args[1] == "sandbox-apply" {
		return true
	}
	// Pattern 2b: sandbox-apply with its expected arguments (fd number follows)
	if len(os.Args) > 2 && os.Args[1] == "sandbox-apply" {
		return true
	}
	return false
}

func main() {
	// Internal subcommand: sandbox-apply (called by sandbox Process for Landlock + seccomp)
	// Check both os.Args[0] (self-exec pattern: argv[0]="sandbox-apply") and
	// os.Args[1] (subcommand pattern: ai sandbox-apply ...)
	if isSandboxApply() {
		sandbox.SandboxApplyMain()
		return // SandboxApplyMain calls os.Exit or execve, should not reach here
	}

	// Force lipgloss color profile based on TERM/COLORTERM environment variables.
	// lipgloss v1.1.0 has a lazy initialization issue where ColorProfile() detection
	// can return Ascii (no color) even when the terminal supports colors (e.g., when
	// stdout is not detected as a TTY, or CI env var is set). By explicitly setting
	// the profile based on TERM/COLORTERM, we ensure colors work correctly.
	if profile := detectColorProfile(); profile != termenv.Ascii {
		lipgloss.SetColorProfile(profile)
	}

	// Handle help flags before anything else
	if len(os.Args) > 1 {
		arg := os.Args[1]
		if arg == "-h" || arg == "--help" || arg == "help" {
			printHelp()
			os.Exit(0)
		}
		if arg == "-v" || arg == "--version" || arg == "version" {
			printVersion()
			os.Exit(0)
		}
	}

	// Handle deprecated commands
	if len(os.Args) > 1 {
		if handled, exitCode := handleDeprecatedCommand(os.Args[1:]); handled {
			os.Exit(exitCode)
		}
	}

	// Parse command line flags
	configPath := flag.String("config", getDefaultConfigPath(), "Path to agent config file (optional)")
	logPath := flag.String("log", "", "Path to debug log file")
	noMouse := flag.Bool("no-mouse", false, "Disable mouse capture (useful for nested terminals)")
	uiMode := flag.String("ui", "ptyshell", "UI mode: \"ptyshell\" (default) or \"tui\" (Bubble Tea TUI)")
	shellPath := flag.String("shell", "", "Shell path for ptyshell mode (default: $SHELL)")
	flag.Parse()

	// Also check environment variable for UI mode
	// <ENV_PREFIX>_UI=tui (e.g. AI_UI / AI_UI) to use Bubble Tea TUI mode
	if envUI, ok := platform.LookupEnvCompat("UI"); ok && envUI != "" {
		*uiMode = envUI
	}

	// Also check environment variable for no-mouse mode
	// <ENV_PREFIX>_NO_MOUSE=1 or <ENV_PREFIX>_DISABLE_MOUSE=1
	if platform.GetenvCompat("NO_MOUSE") == "1" || platform.GetenvCompat("DISABLE_MOUSE") == "1" {
		*noMouse = true
	}

	// Initialise the global file logger as early as possible so that
	// every subsystem (agent, terminal, config, ...) writes to the same
	// destination. Resolution order is: -log flag > config.agent_log_file
	// > /tmp/<service>.log fallback. The config load is best-effort
	// — the agent itself reloads the same file later.
	var earlyCfg *config.AgentConfig
	if cfg, err := config.LoadConfig(*configPath); err == nil {
		earlyCfg = cfg
	}
	if _, err := applog.Init(*logPath, earlyCfg); err != nil {
		fmt.Fprintf(os.Stderr, "%s[!] file logging disabled: %v%s\n", "\x1b[33m", err, "\x1b[0m")
	}

	// Route to PTY shell mode (default)
	if *uiMode == "ptyshell" {
		s, err := shell.NewPTYShell(*configPath, *shellPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to initialize PTY shell: %v\n", err)
			os.Exit(1)
		}
		defer s.Close()
		if err := s.Run(); err != nil {
			// Shell process exited — this is normal
			_ = err
		}
		return
	}

	// Show loading message (will be cleared when TUI enters alt screen)
	// Deprecated: TUI mode is being phased out in favor of PTY Shell mode.
	// Use -ui=ptyshell (default) for the recommended experience.
	fmt.Fprintf(os.Stderr, "Loading... (note: TUI mode is deprecated, use -ui=ptyshell instead)\n")

	// Create the model
	model, err := ui.NewModel(*logPath, *configPath)
	if err != nil {
		fmt.Printf("Error initializing application: %v\n", err)
		os.Exit(1)
	}

	// Create the program
	// Enable mouse for wheel scrolling by default, unless disabled for nested terminal compatibility
	// For text selection in mouse mode, hold Shift while selecting (most terminals support Shift+Click to bypass mouse capture)
	opts := []tea.ProgramOption{
		tea.WithAltScreen(),
	}
	if !*noMouse {
		opts = append(opts, tea.WithMouseCellMotion())
	}
	p := tea.NewProgram(model, opts...)

	// Run the program
	if _, err := p.Run(); err != nil {
		fmt.Printf("Error: %v\n", err)
		os.Exit(1)
	}
}
