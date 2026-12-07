package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/permissions"
	"github.com/tuxbuddy/tuxai-agent/internal/platform"
	"github.com/tuxbuddy/tuxai-agent/internal/tools"
)

// TestWirePolicyRules_NilPolicy is a defensive guard: WirePolicyRules
// must be safe to call on a nil policy (returning nil) so callers don't
// have to special-case the very rare "policy not yet allocated" path.
func TestWirePolicyRules_NilPolicy(t *testing.T) {
	if got := WirePolicyRules(nil, ""); got != nil {
		t.Fatalf("WirePolicyRules(nil, \"\") = %v, want nil", got)
	}
}

// TestWirePolicyRules_LoadsUserSettings is the happy-path SPEC-A1
// regression: with a Bash(git:*) allow rule sitting in
// ~/.tuxai_agent/settings.json, the wired policy must evaluate
// "git push" as BehaviorAllow via the rule path. Before this wiring
// existed the rule engine was always nil in production, so the
// rule had zero effect (`git push` would have fallen through to ask).
//
// We deliberately use a write-side git subcommand here — Step 1
// (provably read-only) already short-circuits "git status" with a
// PathReadOnlyAllow, so it would not exercise the rule pipeline at
// all. `git push` has no built-in safety net; the only thing that
// can allow it without prompting is a user-supplied rule.
func TestWirePolicyRules_LoadsUserSettings(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	userPath := filepath.Join(tmp, "."+platform.ConfigDirName, "settings.json")
	writeSettingsJSON(t, userPath, &permissions.Settings{
		Permissions: permissions.PermissionSettings{
			Allow: []string{"Bash(git:*)"},
		},
	})

	policy := tools.DefaultConfirmationPolicy()
	engine := WirePolicyRules(policy, "")
	if engine == nil {
		t.Fatal("WirePolicyRules returned nil engine")
	}
	if policy.RuleEngine != engine {
		t.Fatal("policy.RuleEngine was not attached")
	}

	dec := policy.DecideBash("git push origin main")
	if dec.Behavior != permissions.BehaviorAllow {
		t.Fatalf("git push decision = %v (path=%s reason=%q), want allow",
			dec.Behavior, dec.Path, dec.Reason)
	}
	if dec.Path != tools.PathRuleAllow {
		t.Errorf("decision path = %s, want %s — rule pipeline not engaged",
			dec.Path, tools.PathRuleAllow)
	}
}

// TestWirePolicyRules_LoadsProjectSettings verifies the per-project
// settings file under <projectRoot>/.ai/settings.json is also pulled
// into the engine. Project-level rules are how a repository ships its
// own allow / deny list (e.g. "Bash(make:*)" in an OSS project).
func TestWirePolicyRules_LoadsProjectSettings(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp) // isolate user settings to an empty dir

	project := filepath.Join(tmp, "proj")
	projectSettings := filepath.Join(project, "."+platform.ProjectConfigDirName, "settings.json")
	writeSettingsJSON(t, projectSettings, &permissions.Settings{
		Permissions: permissions.PermissionSettings{
			Allow: []string{"Bash(make:*)"},
		},
	})

	policy := tools.DefaultConfirmationPolicy()
	WirePolicyRules(policy, project)

	dec := policy.DecideBash("make build")
	if dec.Behavior != permissions.BehaviorAllow {
		t.Fatalf("make build decision = %v (path=%s), want allow", dec.Behavior, dec.Path)
	}
}

// TestWirePolicyRules_EmptyProjectRootSkipsProjectFile is a contract
// check: passing "" as projectRoot must not blow up and must not load
// a stray settings.json from the test process's CWD. Only the
// user-level file should be consulted.
func TestWirePolicyRules_EmptyProjectRootSkipsProjectFile(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	policy := tools.DefaultConfirmationPolicy()
	engine := WirePolicyRules(policy, "")
	if engine == nil {
		t.Fatal("WirePolicyRules returned nil engine")
	}
	if got := len(engine.GetRules()); got != 0 {
		t.Errorf("expected 0 rules with empty project root and no user settings, got %d", got)
	}
}

// TestWirePolicyRules_DenyTakesPrecedence guards the deny>allow ordering
// once the engine is actually populated in production. Regression test
// for any future change that swaps the order or short-circuits on first
// allow match.
func TestWirePolicyRules_DenyTakesPrecedence(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	userPath := filepath.Join(tmp, "."+platform.ConfigDirName, "settings.json")
	writeSettingsJSON(t, userPath, &permissions.Settings{
		Permissions: permissions.PermissionSettings{
			Allow: []string{"Bash(git:*)"},
			Deny:  []string{"Bash(git push:*)"},
		},
	})

	policy := tools.DefaultConfirmationPolicy()
	WirePolicyRules(policy, "")

	dec := policy.DecideBash("git push origin main")
	if dec.Behavior != permissions.BehaviorDeny {
		t.Fatalf("git push decision = %v (path=%s), want deny", dec.Behavior, dec.Path)
	}
}

// TestWirePolicyRules_PersistedAllowSurvivesReload is the end-to-end
// SPEC-A1 round-trip: the user clicks "[a]lways" on `git push` in
// session 1, persistBashAllowRule writes to settings.json AND
// registers in the live engine. In session 2 the same settings file
// must reload that rule via WirePolicyRules and Allow the same
// command without prompting. Before A1's wiring this round-trip
// silently broke between sessions — the file was written but never
// read back, so [a]lways effectively reset on every restart.
//
// We use `git push` (rather than `git status`) so the assertion
// can't accidentally pass via the Step 1 read-only short-circuit;
// the only way `git push` becomes Allow is the rule path.
func TestWirePolicyRules_PersistedAllowSurvivesReload(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	// --- session 1: user clicks [a]lways on `git push` ---
	h := NewAsyncConfirmationHandler(nil)
	WirePolicyRules(h.policy, "")
	h.AddToWhitelist("execute_command", map[string]interface{}{
		"command": "git push origin main",
	})

	// settings.json should now contain Bash(git:*).
	got := readSettingsJSON(t, permissions.DefaultUserSettingsPath())
	if !containsRule(got.Permissions.Allow, "Bash(git:*)") {
		t.Fatalf("settings.json should contain Bash(git:*), got %v", got.Permissions.Allow)
	}

	// In-session decision should already be allow (engine.AddRule was
	// called by persistBashAllowRule alongside the file write).
	if dec := h.policy.DecideBash("git push origin main"); dec.Behavior != permissions.BehaviorAllow {
		t.Fatalf("session-1 git push decision = %v (path=%s), want allow",
			dec.Behavior, dec.Path)
	}

	// --- session 2: simulate process restart by building a fresh
	// policy and re-wiring rules from the same HOME ---
	policy2 := tools.DefaultConfirmationPolicy()
	WirePolicyRules(policy2, "")

	if dec := policy2.DecideBash("git push origin main"); dec.Behavior != permissions.BehaviorAllow {
		t.Fatalf("session-2 git push decision = %v (path=%s), want allow", dec.Behavior, dec.Path)
	}
}

// --- helpers ---

func writeSettingsJSON(t *testing.T, path string, s *permissions.Settings) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal settings: %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func readSettingsJSON(t *testing.T, path string) *permissions.Settings {
	t.Helper()
	if path == "" {
		t.Fatal("empty settings path")
	}
	got, err := permissions.LoadSettingsFromFile(path)
	if err != nil {
		t.Fatalf("load %s: %v", path, err)
	}
	return got
}

func containsRule(rules []string, want string) bool {
	for _, r := range rules {
		if r == want {
			return true
		}
	}
	return false
}
