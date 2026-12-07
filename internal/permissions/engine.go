package permissions

import (
	"sort"
	"sync"
)

// Decision is the result of evaluating rules for a specific action.
type Decision struct {
	// Behavior is the final determined behavior.
	Behavior PermissionBehavior
	// MatchedRule is the rule that produced this decision (nil if no match).
	MatchedRule *PermissionRule
	// Suggestions contains suggested rules to add (for "ask" decisions).
	Suggestions []string
}

// RuleEngine evaluates permission rules from multiple sources to decide
// whether a tool action should be allowed, denied, or require confirmation.
//
// Rule evaluation order:
//  1. Deny rules are checked first (deny takes priority over allow)
//  2. Allow rules are checked next
//  3. If no rule matches, the default behavior is "ask"
//
// Within each behavior group, rules from higher-priority sources win.
type RuleEngine struct {
	mu    sync.RWMutex
	rules []PermissionRule
	mode  PermissionMode
}

// NewRuleEngine creates a new rule engine with the given permission mode.
func NewRuleEngine(mode PermissionMode) *RuleEngine {
	return &RuleEngine{
		mode:  mode,
		rules: make([]PermissionRule, 0),
	}
}

// SetMode changes the permission mode.
func (e *RuleEngine) SetMode(mode PermissionMode) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.mode = mode
}

// GetMode returns the current permission mode.
func (e *RuleEngine) GetMode() PermissionMode {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.mode
}

// AddRule adds a permission rule to the engine.
func (e *RuleEngine) AddRule(rule PermissionRule) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rules = append(e.rules, rule)
}

// AddRules adds multiple permission rules to the engine.
func (e *RuleEngine) AddRules(rules []PermissionRule) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rules = append(e.rules, rules...)
}

// RemoveRulesBySource removes all rules from a specific source.
func (e *RuleEngine) RemoveRulesBySource(source RuleSource) {
	e.mu.Lock()
	defer e.mu.Unlock()
	filtered := make([]PermissionRule, 0, len(e.rules))
	for _, r := range e.rules {
		if r.Source != source {
			filtered = append(filtered, r)
		}
	}
	e.rules = filtered
}

// ClearRules removes all rules.
func (e *RuleEngine) ClearRules() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rules = e.rules[:0]
}

// GetRules returns a copy of all current rules.
func (e *RuleEngine) GetRules() []PermissionRule {
	e.mu.RLock()
	defer e.mu.RUnlock()
	result := make([]PermissionRule, len(e.rules))
	copy(result, e.rules)
	return result
}

// Evaluate determines the permission decision for a tool action.
//
// Parameters:
//   - toolName: the tool being called (e.g., "Bash", "Edit", "Write")
//   - content: the specific action (e.g., command string for Bash, file path for Edit)
//
// Returns a Decision indicating whether the action should be allowed, denied, or asked.
func (e *RuleEngine) Evaluate(toolName string, content string) Decision {
	e.mu.RLock()
	mode := e.mode
	rules := make([]PermissionRule, len(e.rules))
	copy(rules, e.rules)
	e.mu.RUnlock()

	// Check mode-level overrides first
	switch mode {
	case ModeBypassPermissions:
		return Decision{Behavior: BehaviorAllow}
	case ModeReadOnly:
		if isWriteOrExecTool(toolName) {
			return Decision{Behavior: BehaviorDeny}
		}
		return Decision{Behavior: BehaviorAllow}
	case ModePlan:
		if isWriteOrExecTool(toolName) {
			return Decision{Behavior: BehaviorDeny}
		}
		return Decision{Behavior: BehaviorAllow}
	case ModeAcceptEdits:
		if isEditTool(toolName) {
			return Decision{Behavior: BehaviorAllow}
		}
		// Fall through to rule evaluation for other tools
	}

	// For shell tools, pre-compute a normalized form of the command with
	// safe wrappers and safe env-var assignments stripped. Deny rules match
	// only against the normalized form (conservative — closes wrapper/env-var
	// bypasses).
	// Allow rules match against the normalized form first and fall back
	// to the original text for backwards-compatibility with existing
	// rules that might have been written expecting the wrapper form.
	normalized := content
	hasNormalized := false
	if isShellTool(toolName) {
		n := NormalizeForRuleMatch(content)
		if n != "" && n != content {
			normalized = n
			hasNormalized = true
		}
	}

	// Collect matching rules, separated by behavior
	var denyMatches []matchedRule
	var allowMatches []matchedRule

	for i := range rules {
		r := &rules[i]
		if !matchesToolName(r.ToolName, toolName) {
			continue
		}
		var matched bool
		switch r.Behavior {
		case BehaviorDeny:
			// Conservative: always compare against normalized text so
			// `timeout 30 rm -rf ...` cannot bypass `Bash(rm:*)`.
			if hasNormalized {
				matched = matchesContent(r, normalized)
			} else {
				matched = matchesContent(r, content)
			}
			// SPEC-A8: also try to peel off an xargs wrapper so deny
			// rules catch `xargs rm`, `xargs -I{} rm {}`, etc. We do
			// this on BOTH the normalized form and the raw content so
			// combinations like `timeout 30 xargs rm x` resolve.
			if !matched && isShellTool(toolName) {
				for _, candidate := range []string{normalized, content} {
					if wrapped, ok := StripXargsPrefix(candidate); ok {
						if matchesContent(r, wrapped) {
							matched = true
							break
						}
					}
				}
			}
		case BehaviorAllow:
			// Prefer normalized (so `env LANG=C git status` matches
			// `Bash(git:*)`), fall back to original (so historical rules
			// that already include wrappers keep working).
			if hasNormalized {
				matched = matchesContent(r, normalized) || matchesContent(r, content)
			} else {
				matched = matchesContent(r, content)
			}
		default:
			matched = matchesContent(r, content)
		}
		if !matched {
			continue
		}
		mr := matchedRule{rule: r, priority: sourcePriority(r.Source)}
		switch r.Behavior {
		case BehaviorDeny:
			denyMatches = append(denyMatches, mr)
		case BehaviorAllow:
			allowMatches = append(allowMatches, mr)
		}
	}

	// Sort by priority (highest first)
	sort.Slice(denyMatches, func(i, j int) bool {
		return denyMatches[i].priority > denyMatches[j].priority
	})
	sort.Slice(allowMatches, func(i, j int) bool {
		return allowMatches[i].priority > allowMatches[j].priority
	})

	// Deny takes precedence: if any deny rule matches, deny.
	// But a higher-priority allow can override a lower-priority deny.
	if len(denyMatches) > 0 && len(allowMatches) > 0 {
		topDeny := denyMatches[0]
		topAllow := allowMatches[0]
		if topAllow.priority > topDeny.priority {
			return Decision{
				Behavior:    BehaviorAllow,
				MatchedRule: topAllow.rule,
			}
		}
		return Decision{
			Behavior:    BehaviorDeny,
			MatchedRule: topDeny.rule,
		}
	}

	if len(denyMatches) > 0 {
		return Decision{
			Behavior:    BehaviorDeny,
			MatchedRule: denyMatches[0].rule,
		}
	}

	if len(allowMatches) > 0 {
		return Decision{
			Behavior:    BehaviorAllow,
			MatchedRule: allowMatches[0].rule,
		}
	}

	// No matching rules → generate suggestions and return ask
	suggestions := generateSuggestions(toolName, content)
	return Decision{
		Behavior:    BehaviorAsk,
		Suggestions: suggestions,
	}
}

// EvaluateCompoundCommand splits a compound command (with ||, &&, ;) into
// segments and evaluates each independently. The most restrictive result wins:
// deny > ask > allow.
func (e *RuleEngine) EvaluateCompoundCommand(toolName string, fullCommand string) Decision {
	segments := splitCompoundCommand(fullCommand)
	if len(segments) <= 1 {
		return e.Evaluate(toolName, fullCommand)
	}

	mostRestrictive := Decision{Behavior: BehaviorAllow}
	for _, seg := range segments {
		d := e.Evaluate(toolName, seg)
		if behaviorSeverity(d.Behavior) > behaviorSeverity(mostRestrictive.Behavior) {
			mostRestrictive = d
		}
		// Short-circuit on deny
		if d.Behavior == BehaviorDeny {
			return d
		}
	}
	return mostRestrictive
}

// matchedRule pairs a rule with its computed priority for sorting.
type matchedRule struct {
	rule     *PermissionRule
	priority int
}

// matchesToolName checks if a rule's ToolName matches the given tool.
// Case-insensitive comparison.
func matchesToolName(ruleToolName, toolName string) bool {
	return equalFoldSimple(ruleToolName, toolName)
}

// matchesContent checks if a rule's Content matches the given action content.
// Empty rule content matches everything for that tool.
func matchesContent(rule *PermissionRule, content string) bool {
	if rule.Content == "" {
		return true
	}

	// For shell commands, use ShellRule matching
	if isShellTool(rule.ToolName) {
		shellRule := ParseShellRule(rule.Content)
		return shellRule.Matches(content)
	}

	// For file-based tools, use PathRule matching
	if isFileTool(rule.ToolName) {
		pathRule := ParsePathRule(rule.Content)
		return pathRule.Matches(content)
	}

	// Fallback: exact match
	return rule.Content == content
}

// isWriteOrExecTool returns true for tools that modify state.
func isWriteOrExecTool(toolName string) bool {
	t := toLowerSimple(toolName)
	switch t {
	case "bash", "execute_command", "write", "write_file", "edit", "smart_edit":
		return true
	}
	return false
}

// isEditTool returns true for file editing tools.
func isEditTool(toolName string) bool {
	t := toLowerSimple(toolName)
	switch t {
	case "edit", "smart_edit", "write", "write_file":
		return true
	}
	return false
}

// isShellTool returns true for shell/command execution tools.
func isShellTool(toolName string) bool {
	t := toLowerSimple(toolName)
	switch t {
	case "bash", "execute_command":
		return true
	}
	return false
}

// isFileTool returns true for file-related tools.
func isFileTool(toolName string) bool {
	t := toLowerSimple(toolName)
	switch t {
	case "edit", "smart_edit", "write", "write_file", "read", "read_file":
		return true
	}
	return false
}

// behaviorSeverity returns the severity of a behavior (higher = more restrictive).
func behaviorSeverity(b PermissionBehavior) int {
	switch b {
	case BehaviorAllow:
		return 0
	case BehaviorAsk:
		return 1
	case BehaviorDeny:
		return 2
	}
	return 1
}

// generateSuggestions creates rule suggestions when no rule matches.
func generateSuggestions(toolName string, content string) []string {
	if content == "" {
		return nil
	}

	var suggestions []string

	if isShellTool(toolName) {
		// Suggest exact match
		suggestions = append(suggestions, toolName+"("+content+")")

		// Suggest prefix match if command has subcommands
		parts := splitCommandParts(content)
		if len(parts) > 1 {
			suggestions = append(suggestions, toolName+"("+parts[0]+":*)")
		}
	} else if isFileTool(toolName) {
		suggestions = append(suggestions, toolName+"("+content+")")
	}

	return suggestions
}

// splitCommandParts splits a command string by spaces, respecting quotes.
func splitCommandParts(cmd string) []string {
	var parts []string
	var current []byte
	inQuote := false
	quoteChar := byte(0)

	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if inQuote {
			if c == quoteChar {
				inQuote = false
			} else {
				current = append(current, c)
			}
		} else {
			switch c {
			case '"', '\'':
				inQuote = true
				quoteChar = c
			case ' ', '\t':
				if len(current) > 0 {
					parts = append(parts, string(current))
					current = current[:0]
				}
			default:
				current = append(current, c)
			}
		}
	}
	if len(current) > 0 {
		parts = append(parts, string(current))
	}
	return parts
}

// splitCompoundCommand splits a command by shell compound operators (||, &&, ;).
// SplitCompoundCommand is the exported form of splitCompoundCommand. It
// splits a shell command at compound operators (||, &&, ;) and returns
// the trimmed segments. Kept stable so other packages (tools/
// bash_permissions.go) can perform pre-rule compound analysis
// (SPEC-A4 / A5 / A6) without duplicating the splitter.
func SplitCompoundCommand(cmd string) []string {
	return splitCompoundCommand(cmd)
}

func splitCompoundCommand(cmd string) []string {
	// SPEC-A7: strip heredoc bodies before splitting. A heredoc is *data*,
	// not a chain of commands — `rm -rf /` inside `cat <<EOF ... EOF` must
	// never be treated as a command segment. We only keep the prefix up to
	// (and including) the `<<[-]TAG` introducer: the command itself still
	// needs to be evaluated (so `cat` gets its allow check), but the body
	// is dropped.
	cmd = extractPrefixBeforeHeredoc(cmd)

	const sep = "\x00"
	s := cmd
	s = replaceAll(s, "||", sep)
	s = replaceAll(s, "&&", sep)
	// SPEC-A7: pipes also split. `|&` must be handled before `|` so the `&`
	// doesn't leak into the next segment.
	s = replaceAll(s, "|&", sep)
	s = replaceAll(s, "|", sep)
	s = replaceAll(s, ";", sep)

	parts := splitBySep(s, sep)
	var result []string
	for _, p := range parts {
		p = trimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

// extractPrefixBeforeHeredoc returns cmd with any heredoc body removed.
// Supported forms:
//
//	cmd <<EOF ... EOF
//	cmd <<-EOF ... EOF    (leading tabs stripped, closing tag may be indented)
//	cmd <<'EOF' ... EOF
//	cmd <<"EOF" ... EOF
//
// The body and closing tag are stripped; any content after the closing tag
// (on its own line) is preserved so chained operators (`... EOF | grep foo`)
// still work. Only the *first* heredoc is recognised — nested / multiple
// heredocs fall back to the raw splitter semantics which is acceptably
// conservative because the rule match on the prefix already restricts
// behaviour.
func extractPrefixBeforeHeredoc(cmd string) string {
	idx := indexOf(cmd, "<<")
	if idx < 0 {
		return cmd
	}
	// Skip past `<<` and optional `-`.
	p := idx + 2
	if p < len(cmd) && cmd[p] == '-' {
		p++
	}
	// Skip whitespace between `<<` and the tag.
	for p < len(cmd) && (cmd[p] == ' ' || cmd[p] == '\t') {
		p++
	}
	if p >= len(cmd) {
		return cmd
	}
	// Parse the tag (optionally single- or double-quoted).
	var tag string
	switch cmd[p] {
	case '\'', '"':
		quote := cmd[p]
		p++
		start := p
		for p < len(cmd) && cmd[p] != quote {
			p++
		}
		if p >= len(cmd) {
			return cmd
		}
		tag = cmd[start:p]
		p++ // consume closing quote
	default:
		start := p
		for p < len(cmd) {
			c := cmd[p]
			if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
				break
			}
			p++
		}
		tag = cmd[start:p]
	}
	if tag == "" {
		return cmd
	}
	// Find the closing tag on its own line (optionally preceded by
	// whitespace in the <<- form; we accept either way since stripping is
	// conservative).
	rest := cmd[p:]
	// Advance to the first newline so the tag on the same line
	// (`cat <<EOF content`) is never mistaken for a body line.
	nl := indexOf(rest, "\n")
	if nl < 0 {
		// No newline after tag — no body; return prefix only.
		return trimSpace(cmd[:p])
	}
	search := rest[nl+1:]
	// Scan lines until we hit the tag.
	lineStart := 0
	for lineStart < len(search) {
		lineEnd := lineStart
		for lineEnd < len(search) && search[lineEnd] != '\n' {
			lineEnd++
		}
		line := search[lineStart:lineEnd]
		trimmed := trimSpace(line)
		if trimmed == tag {
			// Everything after this line is legitimate chained
			// shell; stitch prefix + post-body tail together.
			after := ""
			if lineEnd < len(search) {
				after = search[lineEnd+1:]
			}
			prefix := cmd[:p]
			if after == "" {
				return trimSpace(prefix)
			}
			return trimSpace(prefix) + " ; " + trimSpace(after)
		}
		if lineEnd >= len(search) {
			break
		}
		lineStart = lineEnd + 1
	}
	// No closing tag found: treat entire tail as body.
	return trimSpace(cmd[:p])
}

// Helper functions to avoid importing strings for simple operations.
// These are kept minimal and inline for clarity.

func equalFoldSimple(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

func toLowerSimple(s string) string {
	b := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b[i] = c
	}
	return string(b)
}

func replaceAll(s, old, new string) string {
	var result []byte
	for i := 0; i < len(s); {
		if i+len(old) <= len(s) && s[i:i+len(old)] == old {
			result = append(result, new...)
			i += len(old)
		} else {
			result = append(result, s[i])
			i++
		}
	}
	return string(result)
}

func splitBySep(s, sep string) []string {
	var parts []string
	for {
		idx := indexOf(s, sep)
		if idx < 0 {
			parts = append(parts, s)
			break
		}
		parts = append(parts, s[:idx])
		s = s[idx+len(sep):]
	}
	return parts
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func trimSpace(s string) string {
	start := 0
	for start < len(s) && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	end := len(s)
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}
