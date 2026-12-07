package permissions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/tuxbuddy/tuxai-agent/internal/platform"
)

// Settings represents the permission rules in a settings file.
// The on-disk format:
//
//	{
//	  "permissions": {
//	    "allow": ["Bash(git status)", "Bash(npm run:*)", "Edit(/src/**)"],
//	    "deny":  ["Bash(rm -rf:*)", "Bash(sudo:*)", "Edit(/.env)"]
//	  }
//	}
type Settings struct {
	Permissions PermissionSettings `json:"permissions"`
}

// PermissionSettings holds the allow/deny rule lists.
type PermissionSettings struct {
	Allow []string `json:"allow,omitempty"`
	Deny  []string `json:"deny,omitempty"`
}

// DangerousBashPatterns are command prefixes that should not be broadly allowed.
// Allowing these with :* is essentially equivalent to allowing arbitrary code execution.
//
// SPEC-A3: curated list of dangerous bash patterns. Two-token
// patterns (e.g. "npm run", "gh api") are matched by IsDangerousPattern
// against the first two space-separated tokens of the rule — single-token
// patterns keep matching the first token as before.
var DangerousBashPatterns = []string{
	// Interpreters / runtime hosts.
	"python", "python3", "node", "deno", "ruby", "perl", "php",
	"tsx", "ts-node",
	// Package runner shortcuts (each equivalent to "run this script").
	"npx", "bunx",
	"npm run", "yarn run", "pnpm run", "pnpm exec", "pnpm dlx",
	// Shells.
	"bash", "sh", "zsh", "fish",
	// Dynamic execution & wrapping.
	"eval", "exec", "env", "xargs", "sudo", "ssh",
	// Remote code execution over cloud / container control planes.
	"gh api", "gh gist",
	"kubectl exec", "kubectl run",
	"docker exec", "docker run",
	"gcloud compute ssh", "az vm run-command", "aws ssm start-session",
}

// ParseRuleString parses a rule string like "Bash(git status)" or "Edit(/src/**)".
// Returns the tool name and content.
func ParseRuleString(rule string) (toolName string, content string) {
	// Find the opening paren
	parenIdx := -1
	for i, ch := range rule {
		if ch == '(' {
			parenIdx = i
			break
		}
	}

	if parenIdx < 0 {
		// No parens: bare tool name, matches all content
		return rule, ""
	}

	toolName = rule[:parenIdx]

	// Extract content between parens
	if len(rule) > parenIdx+1 && rule[len(rule)-1] == ')' {
		content = rule[parenIdx+1 : len(rule)-1]
	}

	return toolName, content
}

// FormatRuleString formats a tool name and content into a rule string.
func FormatRuleString(toolName, content string) string {
	if content == "" {
		return toolName
	}
	return toolName + "(" + content + ")"
}

// LoadSettingsFromFile loads permission settings from a JSON file.
func LoadSettingsFromFile(path string) (*Settings, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var settings Settings
	if err := json.Unmarshal(data, &settings); err != nil {
		return nil, err
	}
	return &settings, nil
}

// SaveSettingsToFile saves permission settings to a JSON file.
func SaveSettingsToFile(path string, settings *Settings) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

// SettingsToRules converts settings to permission rules with the given source.
func SettingsToRules(settings *Settings, source RuleSource) []PermissionRule {
	var rules []PermissionRule

	for _, ruleStr := range settings.Permissions.Allow {
		toolName, content := ParseRuleString(ruleStr)
		rules = append(rules, PermissionRule{
			Source:   source,
			Behavior: BehaviorAllow,
			ToolName: toolName,
			Content:  content,
		})
	}

	for _, ruleStr := range settings.Permissions.Deny {
		toolName, content := ParseRuleString(ruleStr)
		rules = append(rules, PermissionRule{
			Source:   source,
			Behavior: BehaviorDeny,
			ToolName: toolName,
			Content:  content,
		})
	}

	return rules
}

// IsDangerousPattern checks if a rule content represents a dangerously broad allow pattern.
// For example, "Bash(python:*)" would allow running any Python script.
//
// SPEC-A3: supports both single-token entries (e.g. "python") and
// multi-token entries (e.g. "npm run", "gcloud compute ssh"). A
// multi-token entry matches when the first N tokens of the rule
// pattern equal the entry's N tokens.
func IsDangerousPattern(toolName, content string) bool {
	if !isShellTool(toolName) {
		return false
	}

	// Parse the content as a shell rule
	shellRule := ParseShellRule(content)

	// Only flag prefix and wildcard rules
	if shellRule.Type == ShellRuleExact {
		return false
	}

	for _, dangerous := range DangerousBashPatterns {
		dangerTokens := strings.Fields(dangerous)
		if len(dangerTokens) == 0 {
			continue
		}

		switch shellRule.Type {
		case ShellRulePrefix:
			// Prefix form: pattern is a bare command prefix (one
			// OR more tokens — "npm run" is valid as a prefix
			// because the rule says "anything starting with
			// `npm run`"). Match by literal equality of the
			// prefix string itself — this keeps single-token
			// entries like "python" working AND catches
			// "npm run", "gh api", "docker exec", etc.
			if shellRule.Pattern == dangerous {
				return true
			}
		case ShellRuleWildcard:
			ruleTokens := splitCommandParts(shellRule.Pattern)
			if len(ruleTokens) < len(dangerTokens) {
				continue
			}
			match := true
			for i, tok := range dangerTokens {
				if ruleTokens[i] != tok {
					match = false
					break
				}
			}
			if match {
				return true
			}
		}
	}

	return false
}

// ValidateRule checks if a rule is safe to add.
// Returns an error message if the rule is dangerous, empty string if safe.
func ValidateRule(rule PermissionRule) string {
	if rule.Behavior == BehaviorAllow && IsDangerousPattern(rule.ToolName, rule.Content) {
		return "This rule is dangerously broad and could allow arbitrary code execution: " +
			FormatRuleString(rule.ToolName, rule.Content)
	}
	return ""
}

// DefaultUserSettingsPath returns the default path for user permission settings.
func DefaultUserSettingsPath() string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(homeDir, "."+platform.ConfigDirName, "settings.json")
}

// DefaultProjectSettingsPath returns the default path for project permission settings.
// It looks for <project_config_dir>/settings.json relative to the given working directory.
func DefaultProjectSettingsPath(workDir string) string {
	return filepath.Join(workDir, "."+platform.ProjectConfigDirName, "settings.json")
}

// LoadAndApplySettings loads rules from both user and project settings files
// and adds them to the engine.
func LoadAndApplySettings(engine *RuleEngine, workDir string) error {
	// Load user settings
	userPath := DefaultUserSettingsPath()
	if userPath != "" {
		if settings, err := LoadSettingsFromFile(userPath); err == nil {
			rules := SettingsToRules(settings, SourceUser)
			engine.AddRules(rules)
		}
		// Ignore file-not-found errors
	}

	// Load project settings
	projectPath := DefaultProjectSettingsPath(workDir)
	if settings, err := LoadSettingsFromFile(projectPath); err == nil {
		rules := SettingsToRules(settings, SourceProject)
		engine.AddRules(rules)
	}
	// Ignore file-not-found errors

	return nil
}
