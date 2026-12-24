package permissions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// =============================================================================
// ShellRule parsing and matching tests
// =============================================================================

func TestParseShellRule_Exact(t *testing.T) {
	tests := []struct {
		input   string
		wantTyp ShellRuleType
		pattern string
	}{
		{"git status", ShellRuleExact, "git status"},
		{"ls -la", ShellRuleExact, "ls -la"},
		{"echo hello", ShellRuleExact, "echo hello"},
		{"", ShellRuleExact, ""},
	}
	for _, tt := range tests {
		r := ParseShellRule(tt.input)
		if r.Type != tt.wantTyp {
			t.Errorf("ParseShellRule(%q).Type = %q, want %q", tt.input, r.Type, tt.wantTyp)
		}
		if r.Pattern != tt.pattern {
			t.Errorf("ParseShellRule(%q).Pattern = %q, want %q", tt.input, r.Pattern, tt.pattern)
		}
	}
}

func TestParseShellRule_Prefix(t *testing.T) {
	tests := []struct {
		input   string
		pattern string
	}{
		{"git:*", "git"},
		{"npm run:*", "npm run"},
		{"docker compose:*", "docker compose"},
	}
	for _, tt := range tests {
		r := ParseShellRule(tt.input)
		if r.Type != ShellRulePrefix {
			t.Errorf("ParseShellRule(%q).Type = %q, want prefix", tt.input, r.Type)
		}
		if r.Pattern != tt.pattern {
			t.Errorf("ParseShellRule(%q).Pattern = %q, want %q", tt.input, r.Pattern, tt.pattern)
		}
	}
}

func TestParseShellRule_Wildcard(t *testing.T) {
	tests := []struct {
		input   string
		pattern string
	}{
		{"npm run *", "npm run *"},
		{"docker compose *", "docker compose *"},
		{"*.sh", "*.sh"},
	}
	for _, tt := range tests {
		r := ParseShellRule(tt.input)
		if r.Type != ShellRuleWildcard {
			t.Errorf("ParseShellRule(%q).Type = %q, want wildcard", tt.input, r.Type)
		}
		if r.Pattern != tt.pattern {
			t.Errorf("ParseShellRule(%q).Pattern = %q, want %q", tt.input, r.Pattern, tt.pattern)
		}
	}
}

func TestShellRule_Matches_Exact(t *testing.T) {
	rule := ParseShellRule("git status")
	tests := []struct {
		command string
		want    bool
	}{
		{"git status", true},
		{"git status --short", false},
		{"git commit", false},
		{"GIT STATUS", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := rule.Matches(tt.command); got != tt.want {
			t.Errorf("ShellRule(%q).Matches(%q) = %v, want %v", rule.Pattern, tt.command, got, tt.want)
		}
	}
}

func TestShellRule_Matches_Prefix(t *testing.T) {
	rule := ParseShellRule("git:*")
	tests := []struct {
		command string
		want    bool
	}{
		{"git", true},
		{"git status", true},
		{"git commit -m 'test'", true},
		{"git push origin main", true},
		{"gitk", false}, // not a prefix match — no space separator
		{"svn commit", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := rule.Matches(tt.command); got != tt.want {
			t.Errorf("ShellRule(git:*).Matches(%q) = %v, want %v", tt.command, got, tt.want)
		}
	}
}

func TestShellRule_Matches_Wildcard(t *testing.T) {
	rule := ParseShellRule("npm run *")
	tests := []struct {
		command string
		want    bool
	}{
		{"npm run build", true},
		{"npm run test", true},
		{"npm run lint:fix", true},
		{"npm run", false},
		{"npm install", false},
		{"yarn run build", false},
	}
	for _, tt := range tests {
		if got := rule.Matches(tt.command); got != tt.want {
			t.Errorf("ShellRule(npm run *).Matches(%q) = %v, want %v", tt.command, got, tt.want)
		}
	}
}

func TestShellRule_Matches_WildcardComplex(t *testing.T) {
	rule := ParseShellRule("docker compose *")
	tests := []struct {
		command string
		want    bool
	}{
		{"docker compose up", true},
		{"docker compose down", true},
		{"docker compose up -d", true},
		{"docker compose", false},
		{"docker run", false},
	}
	for _, tt := range tests {
		if got := rule.Matches(tt.command); got != tt.want {
			t.Errorf("ShellRule(docker compose *).Matches(%q) = %v, want %v", tt.command, got, tt.want)
		}
	}
}

// =============================================================================
// PathRule tests
// =============================================================================

func TestPathRule_Matches(t *testing.T) {
	tests := []struct {
		pattern string
		path    string
		want    bool
	}{
		{"/src/**", "/src/main.go", true},
		{"/src/**", "/src/pkg/util.go", true},
		{"/src/**", "/lib/main.go", false},
		{"/app/*.go", "/app/main.go", true},
		{"/app/*.go", "/app/sub/main.go", false},
		{"/.env", "/.env", true},
		{"/.env", "/app/.env", false},
	}
	for _, tt := range tests {
		rule := ParsePathRule(tt.pattern)
		if got := rule.Matches(tt.path); got != tt.want {
			t.Errorf("PathRule(%q).Matches(%q) = %v, want %v", tt.pattern, tt.path, got, tt.want)
		}
	}
}

// =============================================================================
// RuleEngine tests
// =============================================================================

func TestRuleEngine_BasicAllow(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)
	engine.AddRule(PermissionRule{
		Source:   SourceUser,
		Behavior: BehaviorAllow,
		ToolName: "Bash",
		Content:  "git status",
	})

	d := engine.Evaluate("Bash", "git status")
	if d.Behavior != BehaviorAllow {
		t.Errorf("expected allow, got %v", d.Behavior)
	}
}

func TestRuleEngine_BasicDeny(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)
	engine.AddRule(PermissionRule{
		Source:   SourceUser,
		Behavior: BehaviorDeny,
		ToolName: "Bash",
		Content:  "rm -rf:*",
	})

	d := engine.Evaluate("Bash", "rm -rf /tmp/test")
	if d.Behavior != BehaviorDeny {
		t.Errorf("expected deny, got %v", d.Behavior)
	}
}

func TestRuleEngine_NoMatchReturnsAsk(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)
	d := engine.Evaluate("Bash", "some-unknown-command")
	if d.Behavior != BehaviorAsk {
		t.Errorf("expected ask for unmatched command, got %v", d.Behavior)
	}
}

func TestRuleEngine_DenyTakesPrecedenceOverAllow(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)
	engine.AddRules([]PermissionRule{
		{Source: SourceUser, Behavior: BehaviorAllow, ToolName: "Bash", Content: "git:*"},
		{Source: SourceUser, Behavior: BehaviorDeny, ToolName: "Bash", Content: "git push:*"},
	})

	// "git status" should be allowed
	d := engine.Evaluate("Bash", "git status")
	if d.Behavior != BehaviorAllow {
		t.Errorf("git status: expected allow, got %v", d.Behavior)
	}

	// "git push origin main" should be denied
	d = engine.Evaluate("Bash", "git push origin main")
	if d.Behavior != BehaviorDeny {
		t.Errorf("git push: expected deny, got %v", d.Behavior)
	}
}

func TestRuleEngine_HigherPrioritySourceWins(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)
	engine.AddRules([]PermissionRule{
		// Project says deny git push
		{Source: SourceProject, Behavior: BehaviorDeny, ToolName: "Bash", Content: "git push:*"},
		// User says allow git push (higher priority)
		{Source: SourceUser, Behavior: BehaviorAllow, ToolName: "Bash", Content: "git push:*"},
	})

	d := engine.Evaluate("Bash", "git push origin main")
	if d.Behavior != BehaviorAllow {
		t.Errorf("expected user-level allow to override project-level deny, got %v", d.Behavior)
	}
}

func TestRuleEngine_PolicyOverridesEverything(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)
	engine.AddRules([]PermissionRule{
		// User says allow
		{Source: SourceUser, Behavior: BehaviorAllow, ToolName: "Bash", Content: "sudo:*"},
		// Policy says deny (highest priority)
		{Source: SourcePolicy, Behavior: BehaviorDeny, ToolName: "Bash", Content: "sudo:*"},
	})

	d := engine.Evaluate("Bash", "sudo apt install curl")
	if d.Behavior != BehaviorDeny {
		t.Errorf("expected policy deny to override user allow, got %v", d.Behavior)
	}
}

func TestRuleEngine_ToolNameCaseInsensitive(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)
	engine.AddRule(PermissionRule{
		Source:   SourceUser,
		Behavior: BehaviorAllow,
		ToolName: "bash",
		Content:  "git status",
	})

	d := engine.Evaluate("Bash", "git status")
	if d.Behavior != BehaviorAllow {
		t.Errorf("expected case-insensitive tool name match, got %v", d.Behavior)
	}
}

func TestRuleEngine_EmptyContentMatchesAll(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)
	engine.AddRule(PermissionRule{
		Source:   SourceUser,
		Behavior: BehaviorAllow,
		ToolName: "Bash",
		Content:  "", // matches all Bash commands
	})

	d := engine.Evaluate("Bash", "literally any command")
	if d.Behavior != BehaviorAllow {
		t.Errorf("expected empty content to match all, got %v", d.Behavior)
	}
}

func TestRuleEngine_WildcardRules(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)
	engine.AddRules([]PermissionRule{
		{Source: SourceUser, Behavior: BehaviorAllow, ToolName: "Bash", Content: "npm run *"},
		{Source: SourceUser, Behavior: BehaviorAllow, ToolName: "Bash", Content: "docker compose *"},
	})

	tests := []struct {
		command string
		wantBeh PermissionBehavior
	}{
		{"npm run build", BehaviorAllow},
		{"npm run test", BehaviorAllow},
		{"docker compose up -d", BehaviorAllow},
		{"docker compose down", BehaviorAllow},
		{"npm install", BehaviorAsk},      // not matched
		{"docker run hello", BehaviorAsk}, // not matched
	}

	for _, tt := range tests {
		d := engine.Evaluate("Bash", tt.command)
		if d.Behavior != tt.wantBeh {
			t.Errorf("Evaluate(Bash, %q) = %v, want %v", tt.command, d.Behavior, tt.wantBeh)
		}
	}
}

func TestRuleEngine_PrefixRules(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)
	engine.AddRule(PermissionRule{
		Source: SourceUser, Behavior: BehaviorAllow, ToolName: "Bash", Content: "git:*",
	})

	tests := []struct {
		command string
		want    PermissionBehavior
	}{
		{"git", BehaviorAllow},
		{"git status", BehaviorAllow},
		{"git commit -m 'test'", BehaviorAllow},
		{"gitk", BehaviorAsk}, // not a prefix match
	}
	for _, tt := range tests {
		d := engine.Evaluate("Bash", tt.command)
		if d.Behavior != tt.want {
			t.Errorf("Evaluate(Bash, %q) = %v, want %v", tt.command, d.Behavior, tt.want)
		}
	}
}

// =============================================================================
// Permission Mode tests
// =============================================================================

func TestRuleEngine_ModeBypassPermissions(t *testing.T) {
	engine := NewRuleEngine(ModeBypassPermissions)
	// Even with a deny rule, bypass mode allows everything
	engine.AddRule(PermissionRule{
		Source: SourceUser, Behavior: BehaviorDeny, ToolName: "Bash", Content: "rm -rf:*",
	})

	d := engine.Evaluate("Bash", "rm -rf /")
	if d.Behavior != BehaviorAllow {
		t.Errorf("bypass mode should allow everything, got %v", d.Behavior)
	}
}

func TestRuleEngine_ModeReadOnly(t *testing.T) {
	engine := NewRuleEngine(ModeReadOnly)

	tests := []struct {
		toolName string
		want     PermissionBehavior
	}{
		{"Bash", BehaviorDeny},
		{"execute_command", BehaviorDeny},
		{"Write", BehaviorDeny},
		{"write_file", BehaviorDeny},
		{"Edit", BehaviorDeny},
		{"smart_edit", BehaviorDeny},
		{"read_file", BehaviorAllow},
	}
	for _, tt := range tests {
		d := engine.Evaluate(tt.toolName, "anything")
		if d.Behavior != tt.want {
			t.Errorf("ReadOnly mode: Evaluate(%q) = %v, want %v", tt.toolName, d.Behavior, tt.want)
		}
	}
}

func TestRuleEngine_ModePlan(t *testing.T) {
	engine := NewRuleEngine(ModePlan)

	d := engine.Evaluate("Bash", "git status")
	if d.Behavior != BehaviorDeny {
		t.Errorf("plan mode should deny exec tools, got %v", d.Behavior)
	}

	d = engine.Evaluate("read_file", "/tmp/test.txt")
	if d.Behavior != BehaviorAllow {
		t.Errorf("plan mode should allow read tools, got %v", d.Behavior)
	}
}

func TestRuleEngine_ModeAcceptEdits(t *testing.T) {
	engine := NewRuleEngine(ModeAcceptEdits)

	// Edit tools auto-allowed
	d := engine.Evaluate("write_file", "/tmp/test.txt")
	if d.Behavior != BehaviorAllow {
		t.Errorf("accept_edits mode should allow write_file, got %v", d.Behavior)
	}

	// Bash commands still go through rule evaluation → ask (no rules)
	d = engine.Evaluate("Bash", "rm -rf /")
	if d.Behavior != BehaviorAsk {
		t.Errorf("accept_edits mode should ask for Bash, got %v", d.Behavior)
	}
}

// =============================================================================
// Compound command evaluation
// =============================================================================

func TestRuleEngine_EvaluateCompoundCommand(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)
	engine.AddRules([]PermissionRule{
		{Source: SourceUser, Behavior: BehaviorAllow, ToolName: "Bash", Content: "git:*"},
		{Source: SourceUser, Behavior: BehaviorDeny, ToolName: "Bash", Content: "rm -rf:*"},
	})

	// Both segments allowed
	d := engine.EvaluateCompoundCommand("Bash", "git status && git log")
	if d.Behavior != BehaviorAllow {
		t.Errorf("both allowed segments: expected allow, got %v", d.Behavior)
	}

	// One segment denied → overall denied
	d = engine.EvaluateCompoundCommand("Bash", "git status && rm -rf /tmp")
	if d.Behavior != BehaviorDeny {
		t.Errorf("one denied segment: expected deny, got %v", d.Behavior)
	}

	// One segment ask, one allow → overall ask (more restrictive)
	d = engine.EvaluateCompoundCommand("Bash", "git status && someunknown")
	if d.Behavior != BehaviorAsk {
		t.Errorf("one ask segment: expected ask, got %v", d.Behavior)
	}
}

// =============================================================================
// Rule management tests
// =============================================================================

func TestRuleEngine_RemoveRulesBySource(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)
	engine.AddRules([]PermissionRule{
		{Source: SourceUser, Behavior: BehaviorAllow, ToolName: "Bash", Content: "git:*"},
		{Source: SourceProject, Behavior: BehaviorAllow, ToolName: "Bash", Content: "npm:*"},
		{Source: SourceSession, Behavior: BehaviorAllow, ToolName: "Bash", Content: "ls"},
	})

	engine.RemoveRulesBySource(SourceProject)
	rules := engine.GetRules()
	if len(rules) != 2 {
		t.Errorf("expected 2 rules after removal, got %d", len(rules))
	}
	for _, r := range rules {
		if r.Source == SourceProject {
			t.Error("project rules should have been removed")
		}
	}
}

func TestRuleEngine_ClearRules(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)
	engine.AddRules([]PermissionRule{
		{Source: SourceUser, Behavior: BehaviorAllow, ToolName: "Bash", Content: "git:*"},
		{Source: SourceUser, Behavior: BehaviorDeny, ToolName: "Bash", Content: "rm:*"},
	})

	engine.ClearRules()
	rules := engine.GetRules()
	if len(rules) != 0 {
		t.Errorf("expected 0 rules after clear, got %d", len(rules))
	}
}

func TestRuleEngine_Suggestions(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)

	d := engine.Evaluate("Bash", "npm install express")
	if d.Behavior != BehaviorAsk {
		t.Fatalf("expected ask, got %v", d.Behavior)
	}
	if len(d.Suggestions) == 0 {
		t.Error("expected suggestions for unmatched command")
	}
	// Should suggest exact and prefix rules
	found := false
	for _, s := range d.Suggestions {
		if s == "Bash(npm:*)" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected prefix suggestion 'Bash(npm:*)' in %v", d.Suggestions)
	}
}

// =============================================================================
// Settings parsing and serialization tests
// =============================================================================

func TestParseRuleString(t *testing.T) {
	tests := []struct {
		input       string
		wantTool    string
		wantContent string
	}{
		{"Bash(git status)", "Bash", "git status"},
		{"Bash(git:*)", "Bash", "git:*"},
		{"Bash(npm run *)", "Bash", "npm run *"},
		{"Edit(/src/**)", "Edit", "/src/**"},
		{"Bash", "Bash", ""},
		{"Edit(/.env)", "Edit", "/.env"},
	}
	for _, tt := range tests {
		tool, content := ParseRuleString(tt.input)
		if tool != tt.wantTool || content != tt.wantContent {
			t.Errorf("ParseRuleString(%q) = (%q, %q), want (%q, %q)",
				tt.input, tool, content, tt.wantTool, tt.wantContent)
		}
	}
}

func TestFormatRuleString(t *testing.T) {
	tests := []struct {
		tool    string
		content string
		want    string
	}{
		{"Bash", "git status", "Bash(git status)"},
		{"Bash", "git:*", "Bash(git:*)"},
		{"Edit", "/src/**", "Edit(/src/**)"},
		{"Bash", "", "Bash"},
	}
	for _, tt := range tests {
		got := FormatRuleString(tt.tool, tt.content)
		if got != tt.want {
			t.Errorf("FormatRuleString(%q, %q) = %q, want %q", tt.tool, tt.content, got, tt.want)
		}
	}
}

func TestSettingsToRules(t *testing.T) {
	settings := &Settings{
		Permissions: PermissionSettings{
			Allow: []string{"Bash(git status)", "Bash(npm run:*)", "Edit(/src/**)"},
			Deny:  []string{"Bash(rm -rf:*)", "Bash(sudo:*)", "Edit(/.env)"},
		},
	}

	rules := SettingsToRules(settings, SourceUser)
	if len(rules) != 6 {
		t.Fatalf("expected 6 rules, got %d", len(rules))
	}

	allowCount := 0
	denyCount := 0
	for _, r := range rules {
		if r.Behavior == BehaviorAllow {
			allowCount++
		}
		if r.Behavior == BehaviorDeny {
			denyCount++
		}
		if r.Source != SourceUser {
			t.Errorf("expected source SourceUser, got %v", r.Source)
		}
	}
	if allowCount != 3 {
		t.Errorf("expected 3 allow rules, got %d", allowCount)
	}
	if denyCount != 3 {
		t.Errorf("expected 3 deny rules, got %d", denyCount)
	}
}

func TestSettingsLoadSave(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "settings.json")

	original := &Settings{
		Permissions: PermissionSettings{
			Allow: []string{"Bash(git:*)", "Edit(/src/**)"},
			Deny:  []string{"Bash(sudo:*)"},
		},
	}

	if err := SaveSettingsToFile(path, original); err != nil {
		t.Fatalf("SaveSettingsToFile: %v", err)
	}

	loaded, err := LoadSettingsFromFile(path)
	if err != nil {
		t.Fatalf("LoadSettingsFromFile: %v", err)
	}

	if len(loaded.Permissions.Allow) != 2 {
		t.Errorf("expected 2 allow rules, got %d", len(loaded.Permissions.Allow))
	}
	if len(loaded.Permissions.Deny) != 1 {
		t.Errorf("expected 1 deny rule, got %d", len(loaded.Permissions.Deny))
	}
}

func TestSettingsJSON(t *testing.T) {
	jsonStr := `{
		"permissions": {
			"allow": [
				"Bash(git status)",
				"Bash(npm run:*)",
				"Bash(docker compose *)",
				"Edit(/src/**)"
			],
			"deny": [
				"Bash(rm -rf:*)",
				"Bash(sudo:*)",
				"Edit(/.env)"
			]
		}
	}`

	var settings Settings
	if err := json.Unmarshal([]byte(jsonStr), &settings); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}

	if len(settings.Permissions.Allow) != 4 {
		t.Errorf("expected 4 allow rules, got %d", len(settings.Permissions.Allow))
	}
	if len(settings.Permissions.Deny) != 3 {
		t.Errorf("expected 3 deny rules, got %d", len(settings.Permissions.Deny))
	}
}

// =============================================================================
// Dangerous pattern detection tests
// =============================================================================

func TestIsDangerousPattern(t *testing.T) {
	tests := []struct {
		tool    string
		content string
		want    bool
	}{
		{"Bash", "python:*", true},
		{"Bash", "python3:*", true},
		{"Bash", "node:*", true},
		{"Bash", "eval:*", true},
		{"Bash", "sudo:*", true},
		{"Bash", "bash:*", true},
		{"Bash", "git:*", false},
		{"Bash", "docker compose:*", false},
		{"Bash", "npm run:*", true},   // npm run can execute arbitrary scripts
		{"Bash", "git status", false}, // exact match is fine
		{"Edit", "/src/**", false},    // not a shell tool
	}
	for _, tt := range tests {
		got := IsDangerousPattern(tt.tool, tt.content)
		if got != tt.want {
			t.Errorf("IsDangerousPattern(%q, %q) = %v, want %v", tt.tool, tt.content, got, tt.want)
		}
	}
}

func TestValidateRule(t *testing.T) {
	// Safe rule
	r := PermissionRule{Behavior: BehaviorAllow, ToolName: "Bash", Content: "git:*"}
	if msg := ValidateRule(r); msg != "" {
		t.Errorf("expected no warning for safe rule, got %q", msg)
	}

	// Dangerous rule
	r = PermissionRule{Behavior: BehaviorAllow, ToolName: "Bash", Content: "python:*"}
	if msg := ValidateRule(r); msg == "" {
		t.Error("expected warning for dangerous allow rule")
	}

	// Deny rules are always safe
	r = PermissionRule{Behavior: BehaviorDeny, ToolName: "Bash", Content: "python:*"}
	if msg := ValidateRule(r); msg != "" {
		t.Errorf("expected no warning for deny rule, got %q", msg)
	}
}

// =============================================================================
// Integration test: End-to-end settings loading → engine evaluation
// =============================================================================

func TestIntegration_LoadSettingsAndEvaluate(t *testing.T) {
	tmpDir := t.TempDir()

	// Create user settings
	userDir := filepath.Join(tmpDir, "user")
	os.MkdirAll(userDir, 0755)
	userSettings := &Settings{
		Permissions: PermissionSettings{
			Allow: []string{"Bash(git:*)", "Bash(npm run:*)"},
			Deny:  []string{"Bash(sudo:*)"},
		},
	}
	userPath := filepath.Join(userDir, "settings.json")
	if err := SaveSettingsToFile(userPath, userSettings); err != nil {
		t.Fatalf("save user settings: %v", err)
	}

	// Create project settings
	projectDir := filepath.Join(tmpDir, "project", ".ai")
	os.MkdirAll(projectDir, 0755)
	projectSettings := &Settings{
		Permissions: PermissionSettings{
			Allow: []string{"Bash(docker compose:*)"},
			Deny:  []string{"Bash(rm -rf:*)"},
		},
	}
	projectPath := filepath.Join(projectDir, "settings.json")
	if err := SaveSettingsToFile(projectPath, projectSettings); err != nil {
		t.Fatalf("save project settings: %v", err)
	}

	// Build engine
	engine := NewRuleEngine(ModeDefault)

	// Load user rules
	userLoaded, err := LoadSettingsFromFile(userPath)
	if err != nil {
		t.Fatalf("load user settings: %v", err)
	}
	engine.AddRules(SettingsToRules(userLoaded, SourceUser))

	// Load project rules
	projectLoaded, err := LoadSettingsFromFile(projectPath)
	if err != nil {
		t.Fatalf("load project settings: %v", err)
	}
	engine.AddRules(SettingsToRules(projectLoaded, SourceProject))

	// Test evaluations
	tests := []struct {
		command string
		want    PermissionBehavior
	}{
		{"git status", BehaviorAllow},             // user allow
		{"git push origin main", BehaviorAllow},   // user allow (prefix)
		{"npm run build", BehaviorAllow},          // user allow (prefix)
		{"npm run test", BehaviorAllow},           // user allow (prefix)
		{"docker compose up", BehaviorAllow},      // project allow (prefix)
		{"docker compose down", BehaviorAllow},    // project allow (prefix)
		{"sudo apt install curl", BehaviorDeny},   // user deny
		{"rm -rf /tmp/test", BehaviorDeny},        // project deny
		{"curl https://example.com", BehaviorAsk}, // no rule matches
		{"python3 script.py", BehaviorAsk},        // no rule matches
	}

	for _, tt := range tests {
		d := engine.Evaluate("Bash", tt.command)
		if d.Behavior != tt.want {
			t.Errorf("Evaluate(Bash, %q) = %v, want %v", tt.command, d.Behavior, tt.want)
		}
	}
}

// =============================================================================
// Integration test: Rule engine with PermissionMode + Rules combined
// =============================================================================

func TestIntegration_ModeWithRules(t *testing.T) {
	engine := NewRuleEngine(ModeAcceptEdits)
	engine.AddRules([]PermissionRule{
		{Source: SourceUser, Behavior: BehaviorAllow, ToolName: "Bash", Content: "git:*"},
		{Source: SourceUser, Behavior: BehaviorDeny, ToolName: "Bash", Content: "sudo:*"},
	})

	// Edit tools auto-allowed by mode
	d := engine.Evaluate("write_file", "/tmp/test.txt")
	if d.Behavior != BehaviorAllow {
		t.Errorf("accept_edits + write_file: expected allow, got %v", d.Behavior)
	}

	// Bash tool goes through rules
	d = engine.Evaluate("Bash", "git status")
	if d.Behavior != BehaviorAllow {
		t.Errorf("accept_edits + git status: expected allow, got %v", d.Behavior)
	}

	d = engine.Evaluate("Bash", "sudo rm -rf /")
	if d.Behavior != BehaviorDeny {
		t.Errorf("accept_edits + sudo: expected deny, got %v", d.Behavior)
	}

	d = engine.Evaluate("Bash", "curl https://example.com")
	if d.Behavior != BehaviorAsk {
		t.Errorf("accept_edits + unknown: expected ask, got %v", d.Behavior)
	}
}

// =============================================================================
// Integration test: Session-level rules added at runtime
// =============================================================================

func TestIntegration_SessionRulesAtRuntime(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)
	engine.AddRules([]PermissionRule{
		{Source: SourceProject, Behavior: BehaviorDeny, ToolName: "Bash", Content: "npm run deploy:*"},
	})

	// Initially denied by project rules
	d := engine.Evaluate("Bash", "npm run deploy production")
	if d.Behavior != BehaviorDeny {
		t.Errorf("initial: expected deny, got %v", d.Behavior)
	}

	// User adds session-level allow (lower priority than project)
	engine.AddRule(PermissionRule{
		Source: SourceSession, Behavior: BehaviorAllow, ToolName: "Bash", Content: "npm run deploy:*",
	})

	// Still denied because project has higher priority
	d = engine.Evaluate("Bash", "npm run deploy production")
	if d.Behavior != BehaviorDeny {
		t.Errorf("with session allow: expected project deny to win, got %v", d.Behavior)
	}

	// But if user adds user-level allow (higher priority than project)
	engine.AddRule(PermissionRule{
		Source: SourceUser, Behavior: BehaviorAllow, ToolName: "Bash", Content: "npm run deploy:*",
	})

	// Now user-level allow overrides project-level deny
	d = engine.Evaluate("Bash", "npm run deploy production")
	if d.Behavior != BehaviorAllow {
		t.Errorf("with user allow: expected user to override project, got %v", d.Behavior)
	}
}

// =============================================================================
// Concurrency safety test
// =============================================================================

func TestRuleEngine_ConcurrentAccess(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)
	engine.AddRules([]PermissionRule{
		{Source: SourceUser, Behavior: BehaviorAllow, ToolName: "Bash", Content: "git:*"},
	})

	done := make(chan bool, 10)
	for i := 0; i < 10; i++ {
		go func() {
			for j := 0; j < 100; j++ {
				engine.Evaluate("Bash", "git status")
				engine.AddRule(PermissionRule{
					Source: SourceSession, Behavior: BehaviorAllow, ToolName: "Bash", Content: "ls",
				})
				engine.GetRules()
			}
			done <- true
		}()
	}
	for i := 0; i < 10; i++ {
		<-done
	}
}
