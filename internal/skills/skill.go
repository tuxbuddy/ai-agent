// Package skills provides skill management for the agent.
// Skills are lightweight extensions that inject specialized prompts and capabilities.
package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/tuxbuddy/tuxai-agent/internal/platform"
)

// SkillType defines how a skill is triggered
type SkillType string

const (
	// SkillTypeAlways - skill is always active, prompt is injected into system prompt
	SkillTypeAlways SkillType = "always"
	// SkillTypeManual - skill is manually activated via /skill command
	SkillTypeManual SkillType = "manual"
	// SkillTypeRequested - skill can be invoked by LLM via use_skill tool
	SkillTypeRequested SkillType = "requested"
)

// SkillLocation defines where the skill comes from
type SkillLocation string

const (
	// LocationBuiltin - built-in skills compiled into the agent binary (lowest priority)
	LocationBuiltin SkillLocation = "builtin"
	// LocationSystem - system-level skills installed alongside the agent
	// (e.g. via RPM to /usr/share/<config_dir>/skills/). Higher priority than builtin,
	// lower than user. These are the "shipped extras" that an admin or rpm package
	// drops onto the host.
	LocationSystem SkillLocation = "system"
	// LocationUser - user-level skills from ~/.<config_dir>/skills/
	// Users can freely add, modify or delete skills here. Overrides system & builtin.
	LocationUser SkillLocation = "user"
	// LocationProject - project-level skills from <project-root>/.<project_config_dir>/skills/
	// (highest priority).
	LocationProject SkillLocation = "project"
)

// Skill represents a skill that can enhance the agent's capabilities
type Skill struct {
	// Name is the unique identifier for the skill
	Name string `json:"name"`
	// DisplayName is the human-readable name
	DisplayName string `json:"display_name"`
	// Description describes what the skill does (used for LLM selection)
	Description string `json:"description"`
	// Type defines how the skill is triggered
	Type SkillType `json:"type"`
	// Prompt is the skill's prompt content that gets injected
	Prompt string `json:"prompt"`
	// Tools is the list of tool names this skill can use (optional)
	Tools []string `json:"tools,omitempty"`
	// Location indicates where the skill comes from
	Location SkillLocation `json:"location,omitempty"`
	// SourcePath is the absolute path to the skill's directory (for script execution)
	// This allows LLM to correctly reference scripts and resources within the skill
	SourcePath string `json:"source_path,omitempty"`
}

// Manager manages all skills
type Manager struct {
	skills       map[string]*Skill
	activeSkills map[string]bool // skills activated in current session
	mu           sync.RWMutex
}

// NewManager creates a new skill manager
func NewManager() *Manager {
	return &Manager{
		skills:       make(map[string]*Skill),
		activeSkills: make(map[string]bool),
	}
}

// Register registers a new skill
func (m *Manager) Register(skill *Skill) error {
	if skill == nil {
		return fmt.Errorf("skill cannot be nil")
	}
	if skill.Name == "" {
		return fmt.Errorf("skill name cannot be empty")
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.skills[skill.Name] = skill
	// Skills are not auto-activated; LLM decides when to use them via use_skill tool
	// Users can still manually activate via /skill command

	return nil
}

// Unregister removes a skill by name
func (m *Manager) Unregister(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.skills[name]; ok {
		delete(m.skills, name)
		delete(m.activeSkills, name)
		return true
	}
	return false
}

// Get retrieves a skill by name
func (m *Manager) Get(name string) (*Skill, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	skill, ok := m.skills[name]
	return skill, ok
}

// List returns all registered skills
func (m *Manager) List() []*Skill {
	m.mu.RLock()
	defer m.mu.RUnlock()

	skills := make([]*Skill, 0, len(m.skills))
	for _, skill := range m.skills {
		skills = append(skills, skill)
	}
	return skills
}

// ListByType returns skills of a specific type
func (m *Manager) ListByType(skillType SkillType) []*Skill {
	m.mu.RLock()
	defer m.mu.RUnlock()

	skills := make([]*Skill, 0)
	for _, skill := range m.skills {
		if skill.Type == skillType {
			skills = append(skills, skill)
		}
	}
	return skills
}

// Activate activates a skill for the current session
func (m *Manager) Activate(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.skills[name]; !ok {
		return fmt.Errorf("skill not found: %s", name)
	}

	m.activeSkills[name] = true
	return nil
}

// Deactivate deactivates a skill
func (m *Manager) Deactivate(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.activeSkills, name)
}

// IsActive checks if a skill is currently active
func (m *Manager) IsActive(name string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.activeSkills[name]
}

// GetActiveSkills returns all currently active skills
func (m *Manager) GetActiveSkills() []*Skill {
	m.mu.RLock()
	defer m.mu.RUnlock()

	skills := make([]*Skill, 0)
	for name := range m.activeSkills {
		if skill, ok := m.skills[name]; ok {
			skills = append(skills, skill)
		}
	}
	return skills
}

// GetActivePrompts returns combined prompts from all currently active skills
// Only manually activated skills (via /skill command or use_skill tool) are included
func (m *Manager) GetActivePrompts() string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var prompts string
	for name := range m.activeSkills {
		if skill, ok := m.skills[name]; ok {
			if prompts != "" {
				prompts += "\n\n"
			}
			prompts += fmt.Sprintf("### %s\n%s", skill.DisplayName, skill.Prompt)
		}
	}
	return prompts
}

// GetAvailableSkillsDescription returns descriptions of all available skills
// Only descriptions are included (not full prompts) to save context window
// LLM can use use_skill tool to activate any skill when needed
//
// Each entry includes the skill's location (builtin / system / user / project)
// and source path when available, so the LLM knows exactly where a skill is
// installed without having to probe the filesystem.
func (m *Manager) GetAvailableSkillsDescription() string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	// Stable order: sort by name within each group.
	names := make([]string, 0, len(m.skills))
	for name := range m.skills {
		if m.activeSkills[name] {
			// Skip already active skills (their full prompt is already loaded)
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)

	var sb strings.Builder
	for _, name := range names {
		skill := m.skills[name]
		loc := string(skill.Location)
		if loc == "" {
			loc = "unknown"
		}

		// Compact single-line description. Source path is included when present
		// (builtin skills have no SourcePath).
		sb.WriteString(fmt.Sprintf("- **%s** (`%s`) [%s]: %s",
			skill.DisplayName, skill.Name, loc, skill.Description))
		if skill.SourcePath != "" {
			sb.WriteString(fmt.Sprintf(" _(source: `%s`)_", skill.SourcePath))
		}
		sb.WriteString("\n")
	}
	// Trim trailing newline so callers can append freely.
	return strings.TrimRight(sb.String(), "\n")
}

// GetSkillsInstallationInfo returns a human-readable summary of where skills
// are loaded from. This is embedded into the system prompt so the LLM can
// answer questions like "where are skills installed?" without running shell
// commands.
func GetSkillsInstallationInfo(projectRoot string) string {
	var sb strings.Builder
	sb.WriteString("Skills are loaded from the following locations (later entries override earlier ones with the same name):\n")
	sb.WriteString(fmt.Sprintf("1. **builtin** — compiled into the %s binary\n", platform.AgentName))
	sb.WriteString(fmt.Sprintf("2. **system** — `%s` (override via `%s`)\n",
		GetSystemSkillsDir(), platform.EnvVar("SYSTEM_SKILLS_DIR")))
	sb.WriteString(fmt.Sprintf("3. **user** — `%s`\n", GetDefaultSkillsConfigPath()))
	if projectRoot != "" {
		sb.WriteString(fmt.Sprintf("4. **project** — `%s`\n", GetProjectSkillsDir(projectRoot)))
	} else {
		sb.WriteString(fmt.Sprintf("4. **project** — `<project-root>/.%s/skills/` (when launched inside a project)\n",
			platform.ProjectConfigDirName))
	}
	sb.WriteString("\nSupported file layouts inside each directory:\n")
	sb.WriteString("- `<skill-name>/SKILL.md` (skill bundle, markdown with YAML frontmatter)\n")
	sb.WriteString("- `<skill-name>.md` (markdown with YAML frontmatter)\n")
	sb.WriteString("- `<skill-name>.yaml` (pure YAML)\n")
	return sb.String()
}

// GetRequestedSkillsDescription is deprecated, use GetAvailableSkillsDescription instead
// Kept for backward compatibility
func (m *Manager) GetRequestedSkillsDescription() string {
	return m.GetAvailableSkillsDescription()
}

// Clear removes all skills and resets active state
func (m *Manager) Clear() {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.skills = make(map[string]*Skill)
	m.activeSkills = make(map[string]bool)
}

// GetNames returns all skill names
func (m *Manager) GetNames() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	names := make([]string, 0, len(m.skills))
	for name := range m.skills {
		names = append(names, name)
	}
	return names
}

// GetDefaultSkillsConfigPath returns the default user-level skills directory
// (e.g. ~/.tuxai_agent/skills/).
func GetDefaultSkillsConfigPath() string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join("/etc", platform.ConfigDirName, "skills")
	}
	return filepath.Join(homeDir, "."+platform.ConfigDirName, "skills")
}

// GetSystemSkillsDir returns the system-level skills directory shipped with the
// installed package (e.g. /usr/share/tuxai_agent/skills/). Skills under this path
// are loaded automatically and act as defaults that the user can override or
// disable by placing a same-named skill in their personal skills directory.
//
// The path can be overridden via the AI_SYSTEM_SKILLS_DIR environment variable.
func GetSystemSkillsDir() string {
	if v, ok := platform.LookupEnvCompat("SYSTEM_SKILLS_DIR"); ok && v != "" {
		return v
	}
	return filepath.Join("/usr/share", platform.ConfigDirName, "skills")
}

// GetProjectSkillsDir returns the project-level skills directory path
// (e.g. <projectRoot>/.tuxai/skills).
func GetProjectSkillsDir(projectRoot string) string {
	return filepath.Join(projectRoot, "."+platform.ProjectConfigDirName, "skills")
}
