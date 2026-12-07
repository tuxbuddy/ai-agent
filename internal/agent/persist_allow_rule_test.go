package agent

// persist_allow_rule_test.go fills in the 20% of persistBashAllowRule
// that was not reached by the existing TestAddToWhitelist_NewMode_*
// tests:
//
//   * The dedup branch (rule already present in settings.json must not
//     be appended twice).
//   * The RuleEngine==nil branch (in-memory engine update is skipped).
//   * The empty baseCmd guard.
//   * The SafeRule path when the command is not in DangerousBashPatterns.
//
// Together with the pre-existing tests this brings the function to
// near-100% statement coverage and locks down the "no accidental
// duplicate rules on repeated [a]lways clicks" guarantee.

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/permissions"
)

func TestPersistBashAllowRule_EmptyBaseIsNoOp(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	h := NewAsyncConfirmationHandler(nil)
	h.persistBashAllowRule("")

	// settings.json must NOT be created.
	path := permissions.DefaultUserSettingsPath()
	if path == "" {
		t.Skip("no settings path resolvable in this env")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("expected no settings.json for empty baseCmd; stat err=%v", err)
	}
}

func TestPersistBashAllowRule_DedupOnSecondCall(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	engine := permissions.NewRuleEngine(permissions.ModeDefault)
	h := NewAsyncConfirmationHandler(nil)
	h.policy.RuleEngine = engine

	// First call: rule written.
	h.persistBashAllowRule("git")
	// Second call: must detect the existing rule and skip append.
	h.persistBashAllowRule("git")
	// Third call with a different command: must append a new rule.
	h.persistBashAllowRule("ls")

	path := permissions.DefaultUserSettingsPath()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	var s permissions.Settings
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, string(data))
	}

	// Expect exactly two entries: Bash(git:*) and Bash(ls:*).
	gitCount, lsCount := 0, 0
	for _, r := range s.Permissions.Allow {
		switch r {
		case "Bash(git:*)":
			gitCount++
		case "Bash(ls:*)":
			lsCount++
		}
	}
	if gitCount != 1 {
		t.Errorf("Bash(git:*) count = %d, want 1 (dedup broken?)", gitCount)
	}
	if lsCount != 1 {
		t.Errorf("Bash(ls:*) count = %d, want 1", lsCount)
	}
}

func TestPersistBashAllowRule_DangerousCommandNotPersisted(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	engine := permissions.NewRuleEngine(permissions.ModeDefault)
	h := NewAsyncConfirmationHandler(nil)
	h.policy.RuleEngine = engine

	// python is in DangerousBashPatterns — persistBashAllowRule must
	// refuse to write a broad Bash(python:*) rule.
	h.persistBashAllowRule("python")

	path := permissions.DefaultUserSettingsPath()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return // success — nothing was written, invariant holds.
	}
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	var s permissions.Settings
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	for _, r := range s.Permissions.Allow {
		if strings.Contains(r, "python") {
			t.Errorf("dangerous rule leaked to settings.json: %q", r)
		}
	}

	// And the in-memory engine also must not have it either
	// (IsDangerousPattern is checked before the engine update).
	dec := engine.Evaluate("Bash", "python evil.py")
	if dec.Behavior == permissions.BehaviorAllow {
		t.Errorf("engine should NOT auto-allow python.*; got %v", dec.Behavior)
	}
}

func TestPersistBashAllowRule_NilRuleEngineStillPersists(t *testing.T) {
	// Some embeddings may leave RuleEngine nil. The persistence path
	// must still write to settings.json (the in-memory engine update
	// is just gracefully skipped).
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	h := NewAsyncConfirmationHandler(nil)
	h.policy.RuleEngine = nil

	h.persistBashAllowRule("make")

	path := permissions.DefaultUserSettingsPath()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	var s permissions.Settings
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, string(data))
	}
	found := false
	for _, r := range s.Permissions.Allow {
		if r == "Bash(make:*)" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("Bash(make:*) not persisted even though RuleEngine was nil; allow rules = %v", s.Permissions.Allow)
	}
}

func TestPersistBashAllowRule_CorruptSettingsFileFallsBackToEmpty(t *testing.T) {
	// If the user has hand-edited settings.json into something
	// unparseable, the documented behavior is "treat as empty Settings
	// and write fresh". This keeps the [a]lways button reliable even
	// when the file is broken.
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	path := permissions.DefaultUserSettingsPath()
	if path == "" {
		t.Skip("no settings path resolvable")
	}
	// Create the parent dir and write garbage.
	if err := os.MkdirAll(stripBase(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{this is not valid json"), 0o600); err != nil {
		t.Fatal(err)
	}

	engine := permissions.NewRuleEngine(permissions.ModeDefault)
	h := NewAsyncConfirmationHandler(nil)
	h.policy.RuleEngine = engine

	// Should not panic, should overwrite / recover.
	h.persistBashAllowRule("git")

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	var s permissions.Settings
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("settings.json still corrupt after recovery: %v\n%s", err, string(data))
	}
	found := false
	for _, r := range s.Permissions.Allow {
		if r == "Bash(git:*)" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("Bash(git:*) not persisted after corrupt-file recovery; allow=%v", s.Permissions.Allow)
	}
}

// stripBase returns the parent dir for a file path.
func stripBase(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' || p[i] == '\\' {
			return p[:i]
		}
	}
	return "."
}
