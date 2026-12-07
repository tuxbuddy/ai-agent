package skills

import (
	"context"
	"fmt"
	"strings"

	"github.com/tuxbuddy/tuxai-agent/internal/tools"
)

// RegisterAsTools registers skill-related tools to the tool registry
// This includes the use_skill tool for invoking requested-type skills
func (m *Manager) RegisterAsTools(registry *tools.Registry) {
	// Register use_skill tool
	registry.Register(UseSkillTool(m))
}

// UseSkillTool creates a tool for invoking skills
// LLM can use this tool to activate any skill and get its full prompt
func UseSkillTool(manager *Manager) *tools.Tool {
	return &tools.Tool{
		Name:        "use_skill",
		Description: "Activate a skill to get specialized guidance and capabilities. Use this when the user's request matches a skill's description. The skill's full instructions will be returned.",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"skill_name": map[string]interface{}{
					"type":        "string",
					"description": "The name of the skill to activate (the identifier in backticks, e.g., 'skill-creator', 'git-expert')",
				},
			},
			"required": []string{"skill_name"},
		},
		Handler: func(ctx context.Context, params map[string]interface{}) (string, error) {
			skillName, ok := params["skill_name"].(string)
			if !ok || skillName == "" {
				return "", fmt.Errorf("skill_name is required")
			}

			skill, exists := manager.Get(skillName)
			if !exists {
				// List available skills
				available := manager.GetAvailableSkillsDescription()
				return "", fmt.Errorf("skill '%s' not found\n\nAvailable skills:\n%s", skillName, available)
			}

			// Check if already active
			if manager.IsActive(skillName) {
				return buildSkillResponse(skill, true), nil
			}

			// Activate the skill
			if err := manager.Activate(skillName); err != nil {
				return "", err
			}

			// Return skill information and full prompt with path context
			return buildSkillResponse(skill, false), nil
		},
	}
}

// buildSkillResponse builds the response when a skill is activated
// Includes path context so LLM knows where to find skill scripts
func buildSkillResponse(skill *Skill, alreadyActive bool) string {
	var sb strings.Builder

	if alreadyActive {
		sb.WriteString(fmt.Sprintf("Skill '%s' is already active.\n\n", skill.DisplayName))
	} else {
		sb.WriteString(fmt.Sprintf("Skill '%s' activated successfully.\n\n", skill.DisplayName))
		sb.WriteString(fmt.Sprintf("**Description**: %s\n\n", skill.Description))
	}

	// Add skill path context if available
	// This is CRITICAL for LLM to correctly resolve relative paths in the skill's prompt
	if skill.SourcePath != "" {
		sb.WriteString(fmt.Sprintf(`## Skill Execution Context

**IMPORTANT**: This skill contains scripts and resources that must be executed from the correct path.

- **Skill Directory**: %s
- **Scripts Location**: %s/scripts/
- **References Location**: %s/references/

When executing scripts mentioned in this skill:
1. Use absolute paths: %s/scripts/<script_name>
2. Or cd to skill directory first: cd %s && <command>

---

`, skill.SourcePath, skill.SourcePath, skill.SourcePath, skill.SourcePath, skill.SourcePath))
	}

	sb.WriteString(skill.Prompt)

	return sb.String()
}

// GetSkillTools returns a list of tools that a specific skill needs
func (m *Manager) GetSkillTools(skillName string, sourceRegistry *tools.Registry) []*tools.Tool {
	skill, exists := m.Get(skillName)
	if !exists {
		return nil
	}

	skillTools := make([]*tools.Tool, 0)
	for _, toolName := range skill.Tools {
		if tool, ok := sourceRegistry.Get(toolName); ok {
			skillTools = append(skillTools, tool)
		}
	}
	return skillTools
}
