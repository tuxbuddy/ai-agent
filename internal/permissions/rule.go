package permissions

import (
	"path/filepath"
	"strings"

	"github.com/oagentkit/textx/textutil"
	"github.com/oekit/pkg/pathx"
)

// PermissionBehavior defines what action to take for a matched rule.
type PermissionBehavior string

const (
	// BehaviorAllow automatically allows the action without confirmation.
	BehaviorAllow PermissionBehavior = "allow"
	// BehaviorDeny automatically denies the action.
	BehaviorDeny PermissionBehavior = "deny"
	// BehaviorAsk prompts the user for confirmation (default).
	BehaviorAsk PermissionBehavior = "ask"
)

// PermissionMode controls the overall permission handling strategy.
type PermissionMode string

const (
	// ModeDefault prompts the user for each action based on rules.
	ModeDefault PermissionMode = "default"
	// ModeAcceptEdits auto-approves file edits, asks for commands.
	ModeAcceptEdits PermissionMode = "accept_edits"
	// ModeBypassPermissions skips all permission checks (dangerous).
	ModeBypassPermissions PermissionMode = "bypass_permissions"
	// ModeReadOnly denies all write/exec operations automatically.
	ModeReadOnly PermissionMode = "read_only"
	// ModePlan planning mode, denies execution, only shows what would happen.
	ModePlan PermissionMode = "plan"
)

// RuleSource indicates where a permission rule originated.
// Rules from higher-priority sources override lower-priority ones.
type RuleSource string

const (
	// SourcePolicy is the highest priority: enterprise/org policy.
	SourcePolicy RuleSource = "policy"
	// SourceUser comes from user-level settings (~/.<config_dir>/settings.json).
	SourceUser RuleSource = "user"
	// SourceProject comes from project-level settings (<project_config_dir>/settings.json).
	SourceProject RuleSource = "project"
	// SourceSession comes from session-level overrides (runtime, /allow command).
	SourceSession RuleSource = "session"
)

// sourcePriority returns a numeric priority for rule sources.
// Higher number = higher priority.
func sourcePriority(s RuleSource) int {
	switch s {
	case SourcePolicy:
		return 100
	case SourceUser:
		return 50
	case SourceProject:
		return 30
	case SourceSession:
		return 10
	default:
		return 0
	}
}

// PermissionRule represents a single permission rule.
type PermissionRule struct {
	// Source indicates where this rule comes from.
	Source RuleSource `json:"source"`
	// Behavior is the action to take when this rule matches.
	Behavior PermissionBehavior `json:"behavior"`
	// ToolName is the tool this rule applies to (e.g., "Bash", "Edit", "Write").
	ToolName string `json:"tool_name"`
	// Content is an optional qualifier for the tool.
	// For Bash: a command pattern like "git status", "git:*", or "npm run *"
	// For Edit: a file path pattern like "/src/**"
	Content string `json:"content,omitempty"`
}

// ShellRuleType describes how a shell rule content is matched.
type ShellRuleType string

const (
	// ShellRuleExact matches the command string exactly.
	ShellRuleExact ShellRuleType = "exact"
	// ShellRulePrefix matches commands that start with the given prefix.
	// Syntax: "git:*" matches "git", "git commit", "git push", etc.
	ShellRulePrefix ShellRuleType = "prefix"
	// ShellRuleWildcard matches commands using glob-style wildcards.
	// Syntax: "npm run *" matches "npm run build", "npm run test", etc.
	ShellRuleWildcard ShellRuleType = "wildcard"
)

// ShellRule is a parsed shell command matching rule.
type ShellRule struct {
	Type    ShellRuleType
	Pattern string
}

// ParseShellRule parses a rule content string into a ShellRule.
//
// Formats:
//   - "git status"       → exact match
//   - "git:*"            → prefix match (matches "git", "git commit", etc.)
//   - "npm run *"        → wildcard match (glob-style)
func ParseShellRule(content string) ShellRule {
	content = strings.TrimSpace(content)

	// Check for prefix syntax: "word:*"
	if strings.HasSuffix(content, ":*") {
		prefix := strings.TrimSuffix(content, ":*")
		return ShellRule{Type: ShellRulePrefix, Pattern: prefix}
	}

	// Check for wildcard characters (* or ?)
	if containsUnescapedWildcard(content) {
		return ShellRule{Type: ShellRuleWildcard, Pattern: content}
	}

	return ShellRule{Type: ShellRuleExact, Pattern: content}
}

// Matches returns true if the given command matches this rule.
func (r ShellRule) Matches(command string) bool {
	command = strings.TrimSpace(command)
	switch r.Type {
	case ShellRuleExact:
		return command == r.Pattern
	case ShellRulePrefix:
		// "git" matches "git" (exact) and "git commit" (prefix + space)
		if command == r.Pattern {
			return true
		}
		return strings.HasPrefix(command, r.Pattern+" ")
	case ShellRuleWildcard:
		return matchWildcard(r.Pattern, command)
	}
	return false
}

// String returns a human-readable representation of the rule.
func (r ShellRule) String() string {
	switch r.Type {
	case ShellRuleExact:
		return r.Pattern
	case ShellRulePrefix:
		return r.Pattern + ":*"
	case ShellRuleWildcard:
		return r.Pattern
	}
	return r.Pattern
}

// PathRule is a parsed file-path matching rule.
type PathRule struct {
	Pattern string
}

// ParsePathRule parses a path pattern.
// Supports glob patterns like "/src/**", "/app/*.go".
func ParsePathRule(pattern string) PathRule {
	return PathRule{Pattern: pattern}
}

// Matches returns true if the given path matches this rule's pattern.
func (r PathRule) Matches(path string) bool {
	matched, _ := filepath.Match(r.Pattern, path)
	if matched {
		return true
	}
	// Also try matching with ** for recursive patterns
	if strings.Contains(r.Pattern, "**") {
		return matchDoubleStarGlob(r.Pattern, path)
	}
	// Try prefix matching for directory patterns
	dir := strings.TrimSuffix(r.Pattern, "/**")
	dir = strings.TrimSuffix(dir, "/*")
	if dir != r.Pattern && strings.HasPrefix(path, dir+"/") {
		return true
	}
	return false
}

// containsUnescapedWildcard checks if a string contains unescaped * or ? characters.
func containsUnescapedWildcard(s string) bool {
	for i, ch := range s {
		if ch == '*' || ch == '?' {
			// Check if preceded by backslash (escaped)
			if i > 0 && s[i-1] == '\\' {
				continue
			}
			return true
		}
	}
	return false
}

// matchWildcard performs simple glob-style wildcard matching.
// Supports * (match any sequence of chars) and ? (match single char).
func matchWildcard(pattern, str string) bool {
	// pathx.MatchGlob：* 跨任意字符序列、? 按 rune 匹配（规则内核单源）。
	return pathx.MatchGlob(pattern, str)
}

// matchDoubleStarGlob matches paths against patterns with ** (recursive glob).
func matchDoubleStarGlob(pattern, path string) bool {
	return textutil.GlobMatch(filepath.ToSlash(pattern), filepath.ToSlash(path))
}
