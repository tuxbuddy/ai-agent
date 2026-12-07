package ui

import (
	"strings"
)

// =====================================================
// Slash Command Constants
// =====================================================
// All command strings are defined here to ensure consistency
// across the codebase. When modifying command names, only
// this file needs to be updated.

// Command names - primary commands
const (
	CmdNew       = "/new"
	CmdHistory   = "/history"
	CmdExport    = "/export"
	CmdClear     = "/clear"
	CmdHelp      = "/help"
	CmdMCP       = "/mcp"
	CmdSubagents = "/subagents"
	CmdSkills    = "/skills"
	CmdLLM       = "/llm"
	CmdMemory    = "/memory"
	CmdExit      = "/exit"
)

// Command aliases
const (
	CmdNewAlias     = "/new_session"
	CmdHistoryAlias = "/sessions"
	CmdLLMAlias     = "/model"
)

// Subcommand names
const (
	SubCmdReload = "reload"
	SubCmdConfig = "config"
	SubCmdList   = "list"
	SubCmdModels = "models"
	SubCmdUse    = "use"
	SubCmdOn     = "on"
	SubCmdOff    = "off"
	SubCmdShow   = "show"
	SubCmdDelete = "delete"
	SubCmdClear  = "clear"
)

// SlashCommand represents a slash command with its metadata
type SlashCommand struct {
	Name        string
	Aliases     []string
	Description string
	SubCommands []string
}

// slashCommands is the single source of truth for all slash commands
var slashCommands = []SlashCommand{
	{
		Name:        CmdNew,
		Aliases:     []string{CmdNewAlias},
		Description: "Start a new session",
	},
	{
		Name:        CmdHistory,
		Aliases:     []string{CmdHistoryAlias},
		Description: "Show session history",
	},
	{
		Name:        CmdExport,
		Description: "Export session to file",
		SubCommands: []string{"json", "md"},
	},
	{
		Name:        CmdClear,
		Description: "Clear screen",
	},
	{
		Name:        CmdHelp,
		Description: "Show help",
	},
	{
		Name:        CmdMCP,
		Description: "MCP server management",
		SubCommands: []string{SubCmdReload, SubCmdConfig},
	},
	{
		Name:        CmdSubagents,
		Description: "Sub-agent management",
		SubCommands: []string{SubCmdReload, SubCmdConfig},
	},
	{
		Name:        CmdSkills,
		Description: "Skills management",
		SubCommands: []string{SubCmdReload, SubCmdConfig, SubCmdOn, SubCmdOff},
	},
	{
		Name:        CmdLLM,
		Aliases:     []string{CmdLLMAlias},
		Description: "LLM configuration",
		SubCommands: []string{SubCmdConfig},
	},
	{
		Name:        CmdMemory,
		Description: "Machine memory management",
		SubCommands: []string{SubCmdList, SubCmdShow, SubCmdDelete, SubCmdClear},
	},
	{
		Name:        CmdExit,
		Description: "Exit the program",
	},
}

// GetSlashCommands returns all available slash commands
func GetSlashCommands() []SlashCommand {
	return slashCommands
}

// GetSlashCommandCompletions returns completions for a partial slash command input
func GetSlashCommandCompletions(partial string) []string {
	partial = strings.ToLower(partial)
	commands := GetSlashCommands()
	var completions []string

	// Check if we're completing a subcommand
	parts := strings.Fields(partial)
	if len(parts) >= 1 {
		mainCmd := parts[0]

		// If we have a space after the main command, complete subcommands
		if len(parts) > 1 || strings.HasSuffix(partial, " ") {
			subPartial := ""
			if len(parts) > 1 {
				subPartial = parts[1]
			}

			for _, cmd := range commands {
				if cmd.Name == mainCmd || contains(cmd.Aliases, mainCmd) {
					for _, sub := range cmd.SubCommands {
						if subPartial == "" || strings.HasPrefix(sub, subPartial) {
							completions = append(completions, mainCmd+" "+sub)
						}
					}
					break
				}
			}
			return completions
		}
	}

	// Complete main commands
	for _, cmd := range commands {
		if strings.HasPrefix(cmd.Name, partial) {
			completions = append(completions, cmd.Name)
		}
		for _, alias := range cmd.Aliases {
			if strings.HasPrefix(alias, partial) {
				completions = append(completions, alias)
			}
		}
	}

	return completions
}

// GetSlashCommandHelp returns help text for slash commands
func GetSlashCommandHelp(cmd string) string {
	commands := GetSlashCommands()
	cmd = strings.ToLower(cmd)

	for _, c := range commands {
		if c.Name == cmd || contains(c.Aliases, cmd) {
			help := c.Description
			if len(c.SubCommands) > 0 {
				help += "\nSubcommands: " + strings.Join(c.SubCommands, ", ")
			}
			return help
		}
	}
	return ""
}

// MatchCommand checks if input matches a command (including aliases)
func MatchCommand(input string, cmdName string) bool {
	input = strings.ToLower(input)
	if input == cmdName {
		return true
	}
	// Check aliases
	for _, cmd := range slashCommands {
		if cmd.Name == cmdName {
			return contains(cmd.Aliases, input)
		}
	}
	return false
}

// GetCommandWithAliases returns command name with its aliases formatted
// e.g., "/new, /new_session"
func GetCommandWithAliases(cmdName string) string {
	for _, cmd := range slashCommands {
		if cmd.Name == cmdName {
			if len(cmd.Aliases) > 0 {
				return cmd.Name + ", " + strings.Join(cmd.Aliases, ", ")
			}
			return cmd.Name
		}
	}
	return cmdName
}

// GenerateHelpText generates the help text dynamically from command definitions
func GenerateHelpText() string {
	var sb strings.Builder

	sb.WriteString("Available Commands:\n")
	sb.WriteString("  " + formatCmdHelp(CmdNew, 20) + "- Start a new session\n")
	sb.WriteString("  " + formatCmdHelp(CmdHistory, 20) + "- Show session history\n")
	sb.WriteString("  " + formatCmdHelp(CmdClear, 20) + "- Clear screen\n")
	sb.WriteString("  " + formatCmdHelp(CmdHelp, 20) + "- Show this help\n")

	sb.WriteString("\nExport Commands:\n")
	sb.WriteString("  " + padRight(CmdExport, 28) + "- Export current session (markdown)\n")
	sb.WriteString("  " + padRight(CmdExport+" [n] [format] [path]", 28) + "- Export session by index\n")
	sb.WriteString("    n: session index (1=most recent, see /history)\n")
	sb.WriteString("    format: md (default), json\n")

	sb.WriteString("\nMCP Commands:\n")
	sb.WriteString("  " + padRight(CmdMCP, 22) + "- Show all MCP servers status with tools\n")
	sb.WriteString("  " + padRight(CmdMCP+" <server>", 22) + "- Show specific server details\n")
	sb.WriteString("  " + padRight(CmdMCP+" "+SubCmdReload+" [server]", 22) + "- Reload MCP servers\n")
	sb.WriteString("  " + padRight(CmdMCP+" "+SubCmdConfig, 22) + "- Open MCP configuration page\n")

	sb.WriteString("\nSubAgent Commands:\n")
	sb.WriteString("  " + padRight(CmdSubagents, 22) + "- Show all sub-agents status with tools\n")
	sb.WriteString("  " + padRight(CmdSubagents+" <name>", 22) + "- Show sub-agent details\n")
	sb.WriteString("  " + padRight(CmdSubagents+" "+SubCmdReload, 22) + "- Reload sub-agents\n")
	sb.WriteString("  " + padRight(CmdSubagents+" "+SubCmdConfig, 22) + "- Open sub-agent configuration page\n")

	sb.WriteString("\nSkills Commands:\n")
	sb.WriteString("  " + padRight(CmdSkills, 22) + "- Show all available skills\n")
	sb.WriteString("  " + padRight(CmdSkills+" <name>", 22) + "- Show skill details\n")
	sb.WriteString("  " + padRight(CmdSkills+" "+SubCmdReload, 22) + "- Reload skills\n")
	sb.WriteString("  " + padRight(CmdSkills+" "+SubCmdOn+" <name>", 22) + "- Activate a skill\n")
	sb.WriteString("  " + padRight(CmdSkills+" "+SubCmdOff+" <name>", 22) + "- Deactivate a skill\n")

	sb.WriteString("\nLLM Commands:\n")
	sb.WriteString("  " + padRight(CmdLLM, 22) + "- Show current LLM status\n")
	sb.WriteString("  " + padRight(CmdLLM+" <provider>", 22) + "- Switch to provider\n")
	sb.WriteString("  " + padRight(CmdLLM+" "+SubCmdConfig, 22) + "- Open LLM configuration page\n")

	sb.WriteString("\nMemory Commands:\n")
	sb.WriteString("  " + padRight(CmdMemory, 22) + "- Show all stored memories\n")
	sb.WriteString("  " + padRight(CmdMemory+" "+SubCmdList+" [cat]", 22) + "- List memories (optional category filter)\n")
	sb.WriteString("  " + padRight(CmdMemory+" "+SubCmdShow+" <id>", 22) + "- Show memory details\n")
	sb.WriteString("  " + padRight(CmdMemory+" "+SubCmdDelete+" <id>", 22) + "- Delete a memory\n")
	sb.WriteString("  " + padRight(CmdMemory+" "+SubCmdClear, 22) + "- Clear all memories\n")

	sb.WriteString("\nTip: Press Tab to auto-complete commands")

	return sb.String()
}

// formatCmdHelp formats a command with its aliases for help display
func formatCmdHelp(cmdName string, width int) string {
	cmdWithAliases := GetCommandWithAliases(cmdName)
	return padRight(cmdWithAliases, width)
}

// padRight pads a string to the specified width
func padRight(s string, width int) string {
	if len(s) >= width {
		return s
	}
	return s + strings.Repeat(" ", width-len(s))
}

func contains(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}
