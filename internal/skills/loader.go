package skills

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/tuxbuddy/tuxai-agent/pkg/logger"
)

// Module logger for skills package
var log *logger.Logger

func init() {
	log = logger.Default().WithModule("skills")
}

// SetLogger sets the logger for the skills package
func SetLogger(l *logger.Logger) {
	log = l.WithModule("skills")
}

// SkillFrontmatter represents the YAML frontmatter in SKILL.md files
type SkillFrontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Type        string `yaml:"type,omitempty"`        // "always", "manual", "requested"
	License     string `yaml:"license,omitempty"`     // Optional license info
	Tools       string `yaml:"tools,omitempty"`       // Comma-separated tool names
}

// Loader handles loading skills from various sources
type Loader struct {
	manager     *Manager
	projectRoot string
}

// NewLoader creates a new skill loader
func NewLoader(manager *Manager, projectRoot string) *Loader {
	return &Loader{
		manager:     manager,
		projectRoot: projectRoot,
	}
}

// LoadAll loads skills from all sources in priority order (lowest -> highest).
// Later sources override earlier ones for skills with the same name.
//
//	1. builtin  - compiled into the binary
//	2. system   - shipped with the package, /usr/share/<config_dir>/skills/
//	3. user     - per-user customisations, ~/.<config_dir>/skills/
//	4. project  - per-project, <project_root>/.<project_config_dir>/skills/
func (l *Loader) LoadAll() error {
	// 1. Load built-in skills first
	if err := l.LoadBuiltin(); err != nil {
		log.Warn("Failed to load builtin skills: %v", err)
	}

	// 2. Load system-level skills (shipped via package install). Users can
	// override or remove these by placing same-named skills in their personal
	// directory, or by editing/deleting files under the system directory.
	if err := l.LoadSystem(); err != nil {
		log.Warn("Failed to load system skills: %v", err)
	}

	// 3. Load user-level skills (can override builtin & system)
	if err := l.LoadUser(); err != nil {
		log.Warn("Failed to load user skills: %v", err)
	}

	// 4. Load project-level skills (highest priority)
	if err := l.LoadProject(); err != nil {
		log.Warn("Failed to load project skills: %v", err)
	}

	return nil
}

// LoadBuiltin loads built-in skills
func (l *Loader) LoadBuiltin() error {
	skills := GetBuiltinSkills()
	for _, skill := range skills {
		if err := l.manager.Register(skill); err != nil {
			log.Warn("Failed to register builtin skill %s: %v", skill.Name, err)
		}
	}
	log.Debug("Loaded %d builtin skills", len(skills))
	return nil
}

// LoadSystem loads system-level skills installed with the agent package,
// typically located at /usr/share/<config_dir>/skills/. These skills are
// shipped as defaults and can be overridden by user-level skills with the
// same name. Users can also update or delete the underlying files directly.
func (l *Loader) LoadSystem() error {
	skillsDir := GetSystemSkillsDir()

	count, err := l.loadSkillsFromDirectory(skillsDir, LocationSystem)
	if err != nil {
		log.Debug("No system skills directory or error: %v", err)
	}

	if count > 0 {
		log.Debug("Loaded %d system skills from %s", count, skillsDir)
	}
	return nil
}

// LoadUser loads user-level skills from ~/.<config_dir>/skills/
func (l *Loader) LoadUser() error {
	skillsDir := GetDefaultSkillsConfigPath()

	// Load individual skill files from skills directory
	count, err := l.loadSkillsFromDirectory(skillsDir, LocationUser)
	if err != nil {
		log.Debug("No user skills directory or error: %v", err)
	}

	if count > 0 {
		log.Debug("Loaded %d user skills", count)
	}
	return nil
}

// LoadProject loads project-level skills from <project-root>/.<project_config_dir>/skills/
func (l *Loader) LoadProject() error {
	if l.projectRoot == "" {
		return nil
	}

	skillsDir := GetProjectSkillsDir(l.projectRoot)
	count, err := l.loadSkillsFromDirectory(skillsDir, LocationProject)
	if err != nil {
		return err
	}

	if count > 0 {
		log.Debug("Loaded %d project skills from %s", count, skillsDir)
	}
	return nil
}

// loadSkillsFromDirectory loads skill files from a directory
// Supports:
// - SKILL.md in subdirectories
// - *.md files with YAML frontmatter
// - *.yaml / *.yml files
func (l *Loader) loadSkillsFromDirectory(dir string, location SkillLocation) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}

	count := 0
	for _, entry := range entries {
		entryPath := filepath.Join(dir, entry.Name())

		// Handle subdirectory with SKILL.md
		if entry.IsDir() {
			skillMdPath := filepath.Join(entryPath, "SKILL.md")
			if _, err := os.Stat(skillMdPath); err == nil {
				skill, err := l.loadSkillMd(skillMdPath, location)
				if err != nil {
					log.Warn("Failed to load SKILL.md from %s: %v", entryPath, err)
					continue
				}
				// Use directory name as skill name if not specified
				if skill.Name == "" {
					skill.Name = entry.Name()
				}
				// Set source path to the skill's directory (absolute path)
				absPath, _ := filepath.Abs(entryPath)
				skill.SourcePath = absPath
				if err := l.manager.Register(skill); err != nil {
					log.Warn("Failed to register skill %s: %v", skill.Name, err)
				} else {
					count++
				}
			}
			continue
		}

		ext := strings.ToLower(filepath.Ext(entry.Name()))
		switch ext {
		case ".md":
			skill, err := l.loadSkillMd(entryPath, location)
			if err != nil {
				log.Warn("Failed to load skill from %s: %v", entryPath, err)
				continue
			}
			// Use filename as skill name if not specified
			if skill.Name == "" {
				skill.Name = strings.TrimSuffix(entry.Name(), ext)
			}
			if err := l.manager.Register(skill); err != nil {
				log.Warn("Failed to register skill %s: %v", skill.Name, err)
			} else {
				count++
			}

		case ".yaml", ".yml":
			skill, err := l.loadSkillYaml(entryPath, location)
			if err != nil {
				log.Warn("Failed to load skill from %s: %v", entryPath, err)
				continue
			}
			if err := l.manager.Register(skill); err != nil {
				log.Warn("Failed to register skill %s: %v", skill.Name, err)
			} else {
				count++
			}
		}
	}

	return count, nil
}

// loadSkillMd loads a skill from a markdown file with optional YAML frontmatter
// Format:
// ---
// name: my-skill
// description: What this skill does
// type: manual
// ---
// # Skill Content
// The actual prompt content...
func (l *Loader) loadSkillMd(filePath string, location SkillLocation) (*Skill, error) {
	content, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}

	frontmatter, body := parseFrontmatter(string(content))

	skill := &Skill{
		Type:     SkillTypeManual, // Default type
		Prompt:   strings.TrimSpace(body),
		Location: location,
	}

	// Parse frontmatter if present
	if frontmatter != "" {
		var fm SkillFrontmatter
		if err := yaml.Unmarshal([]byte(frontmatter), &fm); err != nil {
			log.Warn("Failed to parse frontmatter in %s: %v", filePath, err)
		} else {
			if fm.Name != "" {
				skill.Name = fm.Name
			}
			if fm.Description != "" {
				skill.Description = fm.Description
			}
			if fm.Type != "" {
				switch fm.Type {
				case "always":
					skill.Type = SkillTypeAlways
				case "requested":
					skill.Type = SkillTypeRequested
				default:
					skill.Type = SkillTypeManual
				}
			}
			if fm.Tools != "" {
				skill.Tools = parseToolsList(fm.Tools)
			}
		}
	}

	// Generate display name from skill name
	if skill.Name != "" {
		skill.DisplayName = formatDisplayName(skill.Name)
	}

	// If no description, use first line of content as description
	if skill.Description == "" && skill.Prompt != "" {
		skill.Description = extractFirstLine(skill.Prompt)
	}

	return skill, nil
}

// loadSkillYaml loads a skill from a YAML file
// Format:
// name: my-skill
// description: What this skill does
// type: manual
// prompt: |
//
//	The actual prompt content...
//
// tools: read_file, execute_command
func (l *Loader) loadSkillYaml(filePath string, location SkillLocation) (*Skill, error) {
	content, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}

	var config struct {
		Name        string `yaml:"name"`
		DisplayName string `yaml:"display_name"`
		Description string `yaml:"description"`
		Type        string `yaml:"type"`
		Prompt      string `yaml:"prompt"`
		Tools       string `yaml:"tools"`
	}

	if err := yaml.Unmarshal(content, &config); err != nil {
		return nil, fmt.Errorf("failed to parse YAML: %w", err)
	}

	if config.Name == "" {
		// Use filename as name
		config.Name = strings.TrimSuffix(filepath.Base(filePath), filepath.Ext(filePath))
	}

	skillType := SkillTypeManual
	switch config.Type {
	case "always":
		skillType = SkillTypeAlways
	case "requested":
		skillType = SkillTypeRequested
	}

	displayName := config.DisplayName
	if displayName == "" {
		displayName = formatDisplayName(config.Name)
	}

	return &Skill{
		Name:        config.Name,
		DisplayName: displayName,
		Description: config.Description,
		Type:        skillType,
		Prompt:      config.Prompt,
		Tools:       parseToolsList(config.Tools),
		Location:    location,
	}, nil
}

// parseFrontmatter extracts YAML frontmatter from markdown content
// Returns (frontmatter, body)
func parseFrontmatter(content string) (string, string) {
	scanner := bufio.NewScanner(strings.NewReader(content))

	// Check for opening ---
	if !scanner.Scan() {
		return "", content
	}
	firstLine := strings.TrimSpace(scanner.Text())
	if firstLine != "---" {
		return "", content
	}

	// Collect frontmatter lines
	var frontmatterLines []string
	foundEnd := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "---" {
			foundEnd = true
			break
		}
		frontmatterLines = append(frontmatterLines, line)
	}

	if !foundEnd {
		// No closing ---, treat entire content as body
		return "", content
	}

	// Rest is body
	var bodyLines []string
	for scanner.Scan() {
		bodyLines = append(bodyLines, scanner.Text())
	}

	return strings.Join(frontmatterLines, "\n"), strings.Join(bodyLines, "\n")
}

// parseToolsList parses comma-separated tool names
func parseToolsList(tools string) []string {
	if tools == "" {
		return nil
	}
	parts := strings.Split(tools, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

// extractFirstLine extracts the first non-empty line from text
func extractFirstLine(text string) string {
	scanner := bufio.NewScanner(strings.NewReader(text))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		// Skip markdown headers for description
		line = strings.TrimLeft(line, "# ")
		if line != "" {
			if len(line) > 100 {
				return line[:97] + "..."
			}
			return line
		}
	}
	return ""
}

// formatDisplayName converts a skill name to display name
// e.g., "code-reviewer" -> "Code Reviewer"
func formatDisplayName(name string) string {
	result := ""
	capitalize := true
	for _, c := range name {
		if c == '-' || c == '_' {
			result += " "
			capitalize = true
		} else if capitalize {
			if c >= 'a' && c <= 'z' {
				result += string(c - 32)
			} else {
				result += string(c)
			}
			capitalize = false
		} else {
			result += string(c)
		}
	}
	return result
}

// InitializeSkills creates a skill manager and loads all skills
func InitializeSkills(projectRoot string) (*Manager, error) {
	manager := NewManager()
	loader := NewLoader(manager, projectRoot)

	if err := loader.LoadAll(); err != nil {
		return manager, err
	}

	return manager, nil
}
