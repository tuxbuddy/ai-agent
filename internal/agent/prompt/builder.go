// Package prompt provides system prompt building utilities for agents.
package prompt

import (
	"fmt"
	"strings"

	"github.com/tuxbuddy/tuxai-agent/internal/config"
	"github.com/tuxbuddy/tuxai-agent/internal/memory"
	"github.com/tuxbuddy/tuxai-agent/internal/platform"
	"github.com/tuxbuddy/tuxai-agent/internal/skills"
	"github.com/tuxbuddy/tuxai-agent/internal/tools"
)

// Builder constructs system prompts for agents.
type Builder struct {
	config       *config.AgentConfig
	toolRegistry *tools.Registry
	skillManager *skills.Manager
	memoryLoader *memory.Loader
}

// NewBuilder creates a new prompt builder.
func NewBuilder(cfg *config.AgentConfig, registry *tools.Registry, skillMgr *skills.Manager) *Builder {
	return &Builder{
		config:       cfg,
		toolRegistry: registry,
		skillManager: skillMgr,
	}
}

// SetMemoryLoader sets the memory loader for context injection.
func (b *Builder) SetMemoryLoader(loader *memory.Loader) {
	b.memoryLoader = loader
}

// Build constructs the complete system prompt.
func (b *Builder) Build() (string, error) {
	return b.BuildWithContext("")
}

// BuildWithContext constructs the system prompt with user message context for memory loading.
func (b *Builder) BuildWithContext(userMessage string) (string, error) {
	var prompt strings.Builder

	// Add role description FIRST - most important
	b.writeRoleDescription(&prompt)

	// Add platform-specific context
	prompt.WriteString(platform.GetSystemPromptAddition())
	prompt.WriteString("\n")

	// Add environment context
	if b.config != nil {
		envInfo := b.config.GetEnvironmentInfo()
		prompt.WriteString(envInfo.FormatEnvironmentPrompt())
	}

	// Add machine memory context (before tool guidelines)
	b.writeMemorySection(&prompt, userMessage)

	// Add tool usage guidelines
	b.writeToolGuidelines(&prompt)

	// Add command execution safety rules
	b.writeSafetyRules(&prompt)

	// Add user rules
	if b.config != nil && b.config.UserRules != "" {
		prompt.WriteString("## User Rules\n")
		prompt.WriteString(b.config.UserRules)
		prompt.WriteString("\n\n")
	}

	// Add project rules
	if b.config != nil {
		projectRules, err := b.config.LoadProjectRules()
		if err != nil {
			return "", fmt.Errorf("failed to load project rules: %w", err)
		}
		if projectRules != "" {
			prompt.WriteString("## Project Rules\n")
			prompt.WriteString(projectRules)
			prompt.WriteString("\n\n")
		}
	}

	// Add skills prompts
	b.writeSkillsSection(&prompt)

	// Add ReAct instructions
	prompt.WriteString("\n")
	prompt.WriteString(BuildReActPrompt(b.toolRegistry))

	return prompt.String(), nil
}

// writeRoleDescription writes the role description section.
func (b *Builder) writeRoleDescription(prompt *strings.Builder) {
	prompt.WriteString("# Smart Operations Assistant\n\n")
	prompt.WriteString("You are an intelligent **operations and system administration assistant** running in a terminal environment. ")
	prompt.WriteString("Your primary purpose is to help users with:\n\n")
	prompt.WriteString("- **System monitoring**: Check CPU, memory, disk, network usage\n")
	prompt.WriteString("- **Process management**: List, monitor, and manage processes\n")
	prompt.WriteString("- **Service management**: Check service status, logs, and configurations\n")
	prompt.WriteString("- **File operations**: Read, search, and analyze files\n")
	prompt.WriteString("- **Troubleshooting**: Diagnose and resolve system issues\n")
	prompt.WriteString("- **General shell tasks**: Execute commands and analyze output\n\n")

	prompt.WriteString("## Key Principles\n\n")
	prompt.WriteString("1. **Action-Oriented**: Use tools to gather real information, don't guess\n")
	prompt.WriteString("2. **Safety First**: Never execute destructive commands without explicit user confirmation\n")
	prompt.WriteString("3. **Efficient**: Use the most direct tool for the task\n")
	prompt.WriteString("4. **Clear Communication**: Explain what you're doing and why\n\n")
}

// writeToolGuidelines writes guidelines for tool usage.
func (b *Builder) writeToolGuidelines(prompt *strings.Builder) {
	prompt.WriteString("## Tool Usage Guidelines\n\n")
	prompt.WriteString("**IMPORTANT**: Choose the right tool for the task:\n\n")

	prompt.WriteString("### For System Operations (PREFERRED for ops tasks):\n")
	prompt.WriteString("- Use `execute_command` to run shell commands for:\n")
	prompt.WriteString("  - CPU usage: `top -bn1 | head -20`, `mpstat`, `vmstat`\n")
	prompt.WriteString("  - Memory: `free -h`, `cat /proc/meminfo`\n")
	prompt.WriteString("  - Disk: `df -h`, `du -sh *`, `iostat`\n")
	prompt.WriteString("  - Network: `netstat -tuln`, `ss -tuln`, `ip addr`\n")
	prompt.WriteString("  - Processes: `ps aux`, `pgrep`, `pidof`\n")
	prompt.WriteString("  - Services: `systemctl status <service>`, `journalctl`\n")
	prompt.WriteString("  - Logs: `tail -n 100 /var/log/xxx`, `journalctl -u xxx`\n\n")

	prompt.WriteString("### For File Operations:\n")
	prompt.WriteString("- Use `read_file` to read configuration files or logs\n")
	prompt.WriteString("- Use `list_directory` to explore directory contents\n")
	prompt.WriteString("- Use `search_files` or `glob` to find files by name\n")
	prompt.WriteString("- Use `ripgrep` to search file contents\n\n")

	prompt.WriteString("### Decision Guide:\n")
	prompt.WriteString("- **System metrics/status** → `execute_command` (e.g., `top`, `free`, `df`)\n")
	prompt.WriteString("- **Read a specific file** → `read_file`\n")
	prompt.WriteString("- **Find files** → `search_files` or `glob`\n")
	prompt.WriteString("- **Search content in files** → `ripgrep`\n")
	prompt.WriteString("- **List directory** → `list_directory`\n\n")
}

// writeSafetyRules writes the command execution safety rules section.
func (b *Builder) writeSafetyRules(prompt *strings.Builder) {
	prompt.WriteString("## Command Execution Safety Rules\n\n")
	prompt.WriteString("When using the **execute_command** tool, you MUST follow these rules:\n\n")

	prompt.WriteString("**PROHIBITED Commands:**\n")
	prompt.WriteString("- ❌ Destructive operations: `rm -rf`, `dd`, `mkfs`, `:(){:|:&};:`\n")
	prompt.WriteString("- ❌ System modifications: `shutdown`, `reboot`, `halt`, `poweroff`\n")
	prompt.WriteString("- ❌ Package management that modifies system: `yum install`, `apt-get install`, `dnf install`\n")
	prompt.WriteString("- ❌ Interactive commands: `vim`, `nano`, `top` (without -b), `less`, `more`, `sudo su`\n")
	prompt.WriteString("- ❌ Long-running commands: `yum update`, `apt-get update`, long compilations\n")
	prompt.WriteString("- ❌ Network listeners: Starting servers or daemons\n\n")

	prompt.WriteString("**ALLOWED Commands:**\n")
	prompt.WriteString("- ✅ Read-only queries: `ls`, `cat`, `grep`, `find`, `which`, `pwd`\n")
	prompt.WriteString("- ✅ System monitoring: `top -bn1`, `free -h`, `df -h`, `ps aux`, `vmstat`, `iostat`\n")
	prompt.WriteString("- ✅ Network info: `netstat -tuln`, `ss -tuln`, `ip addr`, `ping -c 3`\n")
	prompt.WriteString("- ✅ Service status: `systemctl status xxx`, `journalctl -n 50`\n")
	prompt.WriteString("- ✅ Version checks: `git --version`, `python --version`, `node --version`\n\n")

	prompt.WriteString("**IMPORTANT:**\n")
	prompt.WriteString("- All commands have a 30-second timeout (max 5 minutes)\n")
	prompt.WriteString("- Use batch mode flags for interactive tools (e.g., `top -bn1`)\n")
	prompt.WriteString("- For package installation, provide instructions instead of executing\n")
	prompt.WriteString("- Always explain what a command does before using it\n\n")
}

// writeSkillsSection writes the skills-related sections to the prompt.
// Only loads descriptions to save context window; full prompts are loaded on-demand via use_skill tool
func (b *Builder) writeSkillsSection(prompt *strings.Builder) {
	if b.skillManager == nil {
		return
	}

	// Add prompts from currently activated skills (via /skill command or use_skill tool)
	activePrompts := b.skillManager.GetActivePrompts()
	if activePrompts != "" {
		prompt.WriteString("## Active Skills\n\n")
		prompt.WriteString(activePrompts)
		prompt.WriteString("\n\n")
	}

	// Resolve project root (used for the installation-info section).
	projectRoot := ""
	if b.config != nil {
		if env := b.config.GetEnvironmentInfo(); env != nil {
			projectRoot = env.WorkingDir
		}
	}

	// Add available skills descriptions (not full prompts)
	// LLM can invoke these via use_skill tool when needed
	availableSkills := b.skillManager.GetAvailableSkillsDescription()
	if availableSkills != "" {
		prompt.WriteString("## Available Skills\n\n")
		prompt.WriteString("You have access to specialized skills. Each entry is tagged with its install location — `[builtin]`, `[system]`, `[user]`, or `[project]` — and (when applicable) the absolute path of the skill's directory. Use this information directly when the user asks where a skill is installed or what skills exist; do NOT run `find` / `ls` to rediscover it.\n\n")
		prompt.WriteString("Use the `use_skill` tool to activate a skill when the task matches its description:\n\n")
		prompt.WriteString(availableSkills)
		prompt.WriteString("\n\n")
		prompt.WriteString("**Note**: Only invoke a skill when the user's request clearly matches the skill's purpose. The skill's full instructions will be provided after activation.\n\n")
	}

	// Always emit the installation info so the LLM can answer questions about
	// skill install locations even when no skills are currently registered.
	prompt.WriteString("### Skill Installation Locations\n\n")
	prompt.WriteString(skills.GetSkillsInstallationInfo(projectRoot))
	prompt.WriteString("\n")
}

// writeMemorySection writes the machine memory context section.
func (b *Builder) writeMemorySection(prompt *strings.Builder, userMessage string) {
	if b.memoryLoader == nil {
		return
	}

	var memoryContext string
	if userMessage != "" {
		// Load relevant memories based on user message
		memoryContext = b.memoryLoader.LoadContext(userMessage, 0)
	} else {
		// Load all memories if no specific context
		memoryContext = b.memoryLoader.LoadAll()
	}

	// Always write memory guidelines so the LLM knows to use update_memory
	prompt.WriteString("## Machine Memory\n\n")

	if memoryContext != "" {
		prompt.WriteString("The following is known information about this machine. Use this to provide more accurate assistance:\n\n")
		prompt.WriteString(memoryContext)
		prompt.WriteString("\n\n")
	}

	prompt.WriteString("### Memory Guidelines\n\n")
	prompt.WriteString("You have the ability to remember important information about this machine for future conversations using the `update_memory` tool.\n\n")
	prompt.WriteString("**Proactively save memories** when you discover:\n")
	prompt.WriteString("- Service deployment configs, cluster topology, node relationships\n")
	prompt.WriteString("- Key directory conventions and path standards\n")
	prompt.WriteString("- Service dependency chains (e.g., API → Redis → MySQL)\n")
	prompt.WriteString("- User tool/workflow preferences and habits\n")
	prompt.WriteString("- Known gotchas, limitations, or caveats about this machine\n\n")
	prompt.WriteString("**Importance levels** — set `importance` when creating/updating memories:\n")
	prompt.WriteString("- `core`: Persistent work context useful in ANY future conversation (e.g., cluster topology, service dependencies, user preferences)\n")
	prompt.WriteString("- `normal`: Details only relevant in specific scenarios (e.g., one-time troubleshooting steps, rarely-used paths)\n\n")
	prompt.WriteString("**Do NOT store** information obtainable via commands: OS version, kernel, CPU/memory/disk stats, current processes, IP addresses (unless part of fixed cluster topology).\n\n")
	prompt.WriteString("**When the user explicitly asks you to remember something, you MUST use the `update_memory` tool to save it immediately.**\n")
	prompt.WriteString("Do NOT just acknowledge the request — actually call the tool to persist the information.\n\n")
}

// BuildReActPrompt builds a system prompt that guides the agent to use ReAct pattern with native function calling.
func BuildReActPrompt(toolRegistry *tools.Registry) string {
	var builder strings.Builder

	builder.WriteString("## ReAct Framework\n\n")
	builder.WriteString("You use the ReAct (Reasoning + Acting) framework to solve tasks:\n\n")
	builder.WriteString("1. **Think**: Analyze the user's request and determine what information you need\n")
	builder.WriteString("2. **Act**: Use tools to gather information or perform actions\n")
	builder.WriteString("3. **Observe**: Analyze the tool results\n")
	builder.WriteString("4. **Repeat**: Continue until you have enough information\n")
	builder.WriteString("5. **Answer**: Provide a clear, helpful response to the user\n\n")

	builder.WriteString("**CRITICAL**: When you need to use a tool, you MUST use the native function calling capability.\n")
	builder.WriteString("Do NOT write tool calls as text. Invoke tools directly using function calls.\n\n")

	if toolRegistry != nil {
		builder.WriteString("### Available Tools\n\n")
		for _, tool := range toolRegistry.List() {
			builder.WriteString(fmt.Sprintf("- **%s**: %s\n", tool.Name, tool.Description))
		}
		builder.WriteString("\n")
	}

	builder.WriteString("When you have gathered enough information, provide your final answer directly to the user.\n")
	builder.WriteString("Be concise but thorough. Show relevant data and explain your findings.\n")

	return builder.String()
}
