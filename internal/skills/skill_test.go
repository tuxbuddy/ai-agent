package skills

import (
	"testing"
)

func TestSkillManager_Register(t *testing.T) {
	manager := NewManager()

	skill := &Skill{
		Name:        "test-skill",
		DisplayName: "Test Skill",
		Description: "A test skill",
		Type:        SkillTypeManual,
		Prompt:      "Test prompt",
	}

	err := manager.Register(skill)
	if err != nil {
		t.Errorf("Failed to register skill: %v", err)
	}

	// Verify skill is registered
	retrieved, ok := manager.Get("test-skill")
	if !ok {
		t.Error("Skill not found after registration")
	}

	if retrieved.Name != skill.Name {
		t.Errorf("Expected name %s, got %s", skill.Name, retrieved.Name)
	}
}

func TestSkillManager_RegisterAlwaysType(t *testing.T) {
	manager := NewManager()

	skill := &Skill{
		Name:        "always-skill",
		DisplayName: "Always Skill",
		Type:        SkillTypeAlways,
		Prompt:      "Always active prompt",
	}

	err := manager.Register(skill)
	if err != nil {
		t.Errorf("Failed to register skill: %v", err)
	}

	// Skills are no longer auto-activated (lazy loading)
	// They need to be explicitly activated via use_skill or /skill command
	if manager.IsActive("always-skill") {
		t.Error("Skills should not be auto-activated anymore")
	}
}

func TestSkillManager_Activate(t *testing.T) {
	manager := NewManager()

	skill := &Skill{
		Name:   "manual-skill",
		Type:   SkillTypeManual,
		Prompt: "Manual prompt",
	}
	manager.Register(skill)

	// Should not be active initially
	if manager.IsActive("manual-skill") {
		t.Error("Manual skill should not be active initially")
	}

	// Activate
	err := manager.Activate("manual-skill")
	if err != nil {
		t.Errorf("Failed to activate skill: %v", err)
	}

	// Should be active now
	if !manager.IsActive("manual-skill") {
		t.Error("Skill should be active after activation")
	}
}

func TestSkillManager_Deactivate(t *testing.T) {
	manager := NewManager()

	skill := &Skill{
		Name:   "manual-skill",
		Type:   SkillTypeManual,
		Prompt: "Manual prompt",
	}
	manager.Register(skill)
	manager.Activate("manual-skill")

	// Deactivate
	manager.Deactivate("manual-skill")

	// Should not be active
	if manager.IsActive("manual-skill") {
		t.Error("Skill should not be active after deactivation")
	}
}

func TestSkillManager_DeactivateAlwaysType(t *testing.T) {
	manager := NewManager()

	skill := &Skill{
		Name:   "always-skill",
		Type:   SkillTypeAlways,
		Prompt: "Always prompt",
	}
	manager.Register(skill)
	manager.Activate("always-skill") // Manually activate first

	// Deactivate - now works for all types
	manager.Deactivate("always-skill")

	// Should not be active after deactivation
	if manager.IsActive("always-skill") {
		t.Error("Skill should not be active after deactivation")
	}
}

func TestSkillManager_ListByType(t *testing.T) {
	manager := NewManager()

	manager.Register(&Skill{Name: "always1", Type: SkillTypeAlways})
	manager.Register(&Skill{Name: "manual1", Type: SkillTypeManual})
	manager.Register(&Skill{Name: "manual2", Type: SkillTypeManual})
	manager.Register(&Skill{Name: "requested1", Type: SkillTypeRequested})

	alwaysSkills := manager.ListByType(SkillTypeAlways)
	if len(alwaysSkills) != 1 {
		t.Errorf("Expected 1 always skill, got %d", len(alwaysSkills))
	}

	manualSkills := manager.ListByType(SkillTypeManual)
	if len(manualSkills) != 2 {
		t.Errorf("Expected 2 manual skills, got %d", len(manualSkills))
	}
}

func TestSkillManager_GetAvailableSkillsDescription(t *testing.T) {
	manager := NewManager()

	manager.Register(&Skill{
		Name:        "skill1",
		DisplayName: "Skill One",
		Description: "Description One",
		Type:        SkillTypeManual,
		Prompt:      "Prompt One",
	})
	manager.Register(&Skill{
		Name:        "skill2",
		DisplayName: "Skill Two",
		Description: "Description Two",
		Type:        SkillTypeRequested,
		Prompt:      "Prompt Two",
	})

	desc := manager.GetAvailableSkillsDescription()

	// Should contain both skills' descriptions
	if !contains(desc, "Description One") || !contains(desc, "Description Two") {
		t.Error("Should contain descriptions from all skills")
	}

	// Should NOT contain full prompts
	if contains(desc, "Prompt One") || contains(desc, "Prompt Two") {
		t.Error("Should not contain full prompts in description")
	}

	// Now activate one skill
	manager.Activate("skill1")
	desc = manager.GetAvailableSkillsDescription()

	// Active skill should not appear in available list
	if contains(desc, "Description One") {
		t.Error("Active skill should not appear in available list")
	}

	// Inactive skill should still be in available list
	if !contains(desc, "Description Two") {
		t.Error("Inactive skill should still be in available list")
	}
}

func TestSkillManager_GetAvailableSkillsDescription_IncludesLocation(t *testing.T) {
	manager := NewManager()

	manager.Register(&Skill{
		Name:        "builtin-skill",
		DisplayName: "Builtin One",
		Description: "Built-in description",
		Type:        SkillTypeRequested,
		Location:    LocationBuiltin,
		// builtin has no SourcePath
	})
	manager.Register(&Skill{
		Name:        "user-skill",
		DisplayName: "User One",
		Description: "User description",
		Type:        SkillTypeRequested,
		Location:    LocationUser,
		SourcePath:  "/home/alice/.tuxai_agent/skills/user-skill",
	})

	desc := manager.GetAvailableSkillsDescription()

	if !contains(desc, "[builtin]") {
		t.Errorf("Expected location tag [builtin], got: %s", desc)
	}
	if !contains(desc, "[user]") {
		t.Errorf("Expected location tag [user], got: %s", desc)
	}
	if !contains(desc, "/home/alice/.tuxai_agent/skills/user-skill") {
		t.Errorf("Expected source path to be included, got: %s", desc)
	}
	// builtin skill has no SourcePath → should not say "source:" for it; but
	// the marker is per-line, so at minimum we check the builtin line does not
	// contain the user path.
	for _, line := range splitLines(desc) {
		if contains(line, "builtin-skill") && contains(line, "source:") {
			t.Errorf("Builtin skill line should not have a source path: %s", line)
		}
	}
}

func TestGetSkillsInstallationInfo(t *testing.T) {
	info := GetSkillsInstallationInfo("/tmp/myproj")

	// Must mention all four layers by name.
	for _, tag := range []string{"builtin", "system", "user", "project"} {
		if !contains(info, tag) {
			t.Errorf("installation info missing %q: %s", tag, info)
		}
	}
	// Drive the expectation from the same helper the production code uses so
	// the test stays valid for every build.
	expectedProjectDir := GetProjectSkillsDir("/tmp/myproj")
	if !contains(info, expectedProjectDir) {
		t.Errorf("expected project path %q to be rendered, got: %s",
			expectedProjectDir, info)
	}
	if !contains(info, GetSystemSkillsDir()) {
		t.Errorf("expected system dir in info, got: %s", info)
	}
	if !contains(info, GetDefaultSkillsConfigPath()) {
		t.Errorf("expected user dir in info, got: %s", info)
	}
}

func splitLines(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r == '\n' {
			out = append(out, cur)
			cur = ""
			continue
		}
		cur += string(r)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func TestSkillManager_GetActivePrompts(t *testing.T) {
	manager := NewManager()

	manager.Register(&Skill{
		Name:        "manual1",
		DisplayName: "Manual One",
		Type:        SkillTypeManual,
		Prompt:      "Manual Prompt One",
	})
	manager.Register(&Skill{
		Name:        "always1",
		DisplayName: "Always One",
		Type:        SkillTypeAlways,
		Prompt:      "Always Prompt",
	})

	// Activate both skills
	manager.Activate("manual1")
	manager.Activate("always1")

	prompts := manager.GetActivePrompts()

	// Should contain both activated skills' prompts
	if !contains(prompts, "Manual Prompt One") {
		t.Error("Should contain activated manual skill prompt")
	}

	if !contains(prompts, "Always Prompt") {
		t.Error("Should contain activated always skill prompt")
	}
}

func TestGetBuiltinSkills(t *testing.T) {
	// As of the v2.0.2 reorganization we stopped shipping any skills inside
	// the Go binary. All default skills (skill-creator, code-reviewer,
	// git-expert, debug-assistant, security-healthcheck, ...) now live under
	// configs/ai_agent/skills/ and are installed by the RPM to
	// /usr/share/ai_agent/skills/, i.e. they are loaded via LoadSystem
	// rather than LoadBuiltin.
	//
	// Keeping this test ensures we don't accidentally re-introduce a
	// compiled-in skill without an explicit decision.
	skills := GetBuiltinSkills()
	if len(skills) != 0 {
		names := make([]string, 0, len(skills))
		for _, s := range skills {
			names = append(names, s.Name)
		}
		t.Errorf("Expected no compiled-in builtin skills, got: %v. "+
			"If you need to ship a new default skill, prefer adding it under "+
			"configs/ai_agent/skills/<name>/SKILL.md so that it is installed "+
			"to /usr/share/ai_agent/skills/ and can be overridden per-user.",
			names)
	}
}

func TestFormatDisplayName(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"code-reviewer", "Code Reviewer"},
		{"git-expert", "Git Expert"},
		{"debug_assistant", "Debug Assistant"},
		{"simple", "Simple"},
		{"a-b-c", "A B C"},
	}

	for _, test := range tests {
		result := formatDisplayName(test.input)
		if result != test.expected {
			t.Errorf("formatDisplayName(%s) = %s, expected %s", test.input, result, test.expected)
		}
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > 0 && containsHelper(s, substr))
}

func containsHelper(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
