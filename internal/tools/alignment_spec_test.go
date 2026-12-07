// Security spec test skeletons (tools layer).
//
// Each Test*_* function corresponds to a SPEC-ID. When a SPEC-ID is
// implemented, delete the t.Skip(...) line at the top of the corresponding
// test so the assertions run for real. Until then the suite compiles and
// passes (skipped).
//
// Covers: A2, A4, A5, A6, A7, A11, A12, B5.

package tools

import (
	"strings"
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/permissions"
)

// -----------------------------------------------------------------------------
// A2 — BINARY_HIJACK_VARS (extended, incl. DYLD_* and interpreter-opt envs).
// -----------------------------------------------------------------------------

func TestA2_BinaryHijackVars(t *testing.T) {
	severeCases := []string{
		"DYLD_INSERT_LIBRARIES=/tmp/e.dylib ls",
		"DYLD_LIBRARY_PATH=/tmp ls",
		"DYLD_FALLBACK_LIBRARY_PATH=/tmp ls",
		"NODE_OPTIONS='--require /tmp/e.js' npm test",
		"PERL5OPT='-Me' perl -e 1",
		"RUBYOPT=-rfoo ruby -e 1",
		"PYTHONINSPECT=1 python -c 1",
		"PYTHONSTARTUP=/tmp/e.py python",
		"BROWSER=/tmp/e.sh xdg-open http://x",
	}
	for _, cmd := range severeCases {
		t.Run("severe/"+cmd, func(t *testing.T) {
			res := AnalyzeCommandSecurity(cmd)
			if !res.HasSevereViolation() {
				t.Fatalf("expected severe violation for %q, got %+v", cmd, res.Violations)
			}
		})
	}

	safeCases := []string{
		"HOME=/tmp bash",      // HOME is SAFE
		"LANG=C ls",           // LANG is SAFE
		"TZ=UTC date",         // TZ is SAFE
	}
	for _, cmd := range safeCases {
		t.Run("safe/"+cmd, func(t *testing.T) {
			res := AnalyzeCommandSecurity(cmd)
			if res.HasSevereViolation() {
				t.Fatalf("unexpected severe violation for %q: %+v", cmd, res.Violations)
			}
		})
	}
}

// -----------------------------------------------------------------------------
// A4 — `cd <dir> && git ...` compound command must force ask.
// -----------------------------------------------------------------------------

func TestA4_CdPlusGitCompound(t *testing.T) {
	engine := permissions.NewRuleEngine(permissions.ModeDefault)
	engine.AddRules([]permissions.PermissionRule{
		{Source: permissions.SourceUser, Behavior: permissions.BehaviorAllow, ToolName: "Bash", Content: "git:*"},
		{Source: permissions.SourceUser, Behavior: permissions.BehaviorAllow, ToolName: "Bash", Content: "cd:*"},
	})
	c := NewBashPermissionChecker(engine, false)

	cases := []struct {
		name     string
		command  string
		wantPath BashDecisionPath
	}{
		{"cd + git status forces ask", "cd /tmp/x && git status", PathDefaultAsk},
		// `git status` is a read-only verb; the checker short-circuits on read-only
		// before hitting the rule allow branch. That's fine — both paths resolve
		// to behavior=allow, and this guarantees even without a Bash(git:*) rule
		// it stays allowed.
		{"git alone allowed", "git status", PathReadOnlyAllow},
		{"cd alone allowed", "cd /tmp/x", PathRuleAllow},
		// `cd /tmp/x && ls` has no Bash(ls:*) rule in this engine and `ls` is
		// treated as ask by the read-only pre-pass when paired with a non
		// read-only cd segment (cd is only read-only when arg-less / `-`),
		// so overall the compound falls through to default_ask. That's the
		// conservative, correct answer for this rule set.
		{"cd + ls ask (no ls rule)", "cd /tmp/x && ls", PathDefaultAsk},
		{"pushd + git fetch forces ask", "pushd /tmp/x && git fetch", PathDefaultAsk},
		{"cd - + git log allowed (- is OLDPWD, not attacker-controlled)", "cd - && git log", PathRuleAllow},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := c.Check(tc.command, false)
			if dec.Path != tc.wantPath {
				t.Fatalf("command %q: got path=%s (behavior=%v reason=%s), want path=%s",
					tc.command, dec.Path, dec.Behavior, dec.Reason, tc.wantPath)
			}
		})
	}
}

// -----------------------------------------------------------------------------
// A5 — multiple cd in a compound command must force ask.
// -----------------------------------------------------------------------------

func TestA5_MultipleCd(t *testing.T) {
	engine := permissions.NewRuleEngine(permissions.ModeDefault)
	engine.AddRules([]permissions.PermissionRule{
		{Source: permissions.SourceUser, Behavior: permissions.BehaviorAllow, ToolName: "Bash", Content: "cd:*"},
		{Source: permissions.SourceUser, Behavior: permissions.BehaviorAllow, ToolName: "Bash", Content: "ls:*"},
	})
	c := NewBashPermissionChecker(engine, false)

	cases := []struct {
		name     string
		command  string
		wantPath BashDecisionPath
	}{
		{"two cds", "cd /a && cd /b", PathDefaultAsk},
		{"single cd allowed", "cd /a", PathRuleAllow},
		{"multi cd interleaved with ls", "cd /a && ls && cd /b && ls", PathDefaultAsk},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := c.Check(tc.command, false)
			if dec.Path != tc.wantPath {
				t.Fatalf("command %q: got path=%s, want path=%s", tc.command, dec.Path, tc.wantPath)
			}
		})
	}
}

// -----------------------------------------------------------------------------
// A6 — compound fan-out limit (DoS defense).
// -----------------------------------------------------------------------------

func TestA6_CompoundFanoutLimit(t *testing.T) {
	engine := permissions.NewRuleEngine(permissions.ModeDefault)
	engine.AddRules([]permissions.PermissionRule{
		{Source: permissions.SourceUser, Behavior: permissions.BehaviorAllow, ToolName: "Bash", Content: "true:*"},
	})
	c := NewBashPermissionChecker(engine, false)

	mk := func(n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = "true"
		}
		return strings.Join(parts, "; ")
	}

	t.Run("50 segments is fine", func(t *testing.T) {
		dec := c.Check(mk(50), false)
		if dec.Path == PathSecurityBlock {
			t.Fatalf("50 segments should not be blocked, got %+v", dec)
		}
	})
	t.Run("51 segments blocks", func(t *testing.T) {
		dec := c.Check(mk(51), false)
		if dec.Path != PathSecurityBlock {
			t.Fatalf("51 segments should be security_block, got path=%s reason=%s", dec.Path, dec.Reason)
		}
	})
}

// -----------------------------------------------------------------------------
// A7 — heredoc body excluded from splitting, pipe `|` splits.
// -----------------------------------------------------------------------------

func TestA7_HeredocAndPipe(t *testing.T) {
	engine := permissions.NewRuleEngine(permissions.ModeDefault)
	engine.AddRules([]permissions.PermissionRule{
		{Source: permissions.SourceUser, Behavior: permissions.BehaviorAllow, ToolName: "Bash", Content: "cat:*"},
		{Source: permissions.SourceUser, Behavior: permissions.BehaviorAllow, ToolName: "Bash", Content: "grep:*"},
		{Source: permissions.SourceUser, Behavior: permissions.BehaviorDeny, ToolName: "Bash", Content: "rm:*"},
	})
	c := NewBashPermissionChecker(engine, false)

	cases := []struct {
		name     string
		command  string
		wantPath BashDecisionPath
	}{
		{
			name:     "heredoc body with rm is not evaluated as command",
			command:  "cat <<EOF\nrm -rf /\nEOF",
			wantPath: PathReadOnlyAllow,
		},
		{
			name:     "pipe splits and deny hits second segment",
			command:  "cat file | rm -rf /tmp/x",
			wantPath: PathRuleDeny,
		},
		{
			name:     "heredoc body plus pipe after heredoc",
			command:  "cat <<EOF\nhello\nEOF\n | grep foo",
			wantPath: PathReadOnlyAllow,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := c.Check(tc.command, false)
			if dec.Path != tc.wantPath {
				t.Fatalf("command %q: got path=%s reason=%s, want %s",
					tc.command, dec.Path, dec.Reason, tc.wantPath)
			}
		})
	}
}

// -----------------------------------------------------------------------------
// A11 — AddToWhitelist base-command extraction is wrapper-safe.
//
// NOTE: This test lives in `tools` but exercises behavior owned by
// `internal/agent/confirmation_handler.go`. The concrete assertion point is
// the function that extracts the base command before persisting the allow
// rule. The implementation plan (see spec) is to:
//   1. Extract `BaseCommandForWhitelist(cmd string) (base string, ok bool)`
//      into a shared package (either `internal/permissions` or
//      `internal/tools`) so both the engine (A1) and the whitelist persister
//      (A11) share the same normalization.
//   2. Point `AddToWhitelist` at it.
// The test below is written against the shared helper to keep it independent
// of package-private state. Until the helper exists, the test skips.
// -----------------------------------------------------------------------------

func TestA11_WhitelistBaseExtraction(t *testing.T) {
	cases := []struct {
		name       string
		command    string
		wantBase   string
		wantReject bool // true = must refuse to persist
	}{
		{"timeout wrapper", "timeout 30 git push", "git", false},
		{"safe env LANG", "env LANG=C git status", "git", false},
		{"nice wrapper", "nice -n 10 make", "make", false},
		{"nested safe wrappers", "nohup timeout 60 git push", "git", false},
		{"LD_PRELOAD must refuse", "env LD_PRELOAD=/tmp/e.so git status", "", true},
		{"python stays dangerous", "python -c 'x'", "python", true}, // already handled today; regression.
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base, ok := permissions.BaseCommandForWhitelist(tc.command)
			if tc.wantReject {
				if ok {
					t.Fatalf("expected rejection for %q, got base=%q ok=true", tc.command, base)
				}
				// If a base was still returned (e.g. "python"), it must
				// match the spec expectation so callers can still use it
				// for the in-memory session whitelist.
				if tc.wantBase != "" && base != tc.wantBase {
					t.Fatalf("command %q: got base=%q, want %q (reject path)", tc.command, base, tc.wantBase)
				}
				return
			}
			if !ok {
				t.Fatalf("expected %q to yield base=%q ok=true, got base=%q ok=false", tc.command, tc.wantBase, base)
			}
			if base != tc.wantBase {
				t.Fatalf("command %q: got base=%q, want %q", tc.command, base, tc.wantBase)
			}
		})
	}
}

// -----------------------------------------------------------------------------
// A12 — DYLD_* filtered by SecureEnv (defense in depth, macOS vector).
// -----------------------------------------------------------------------------

func TestA12_DyldVarsFiltered(t *testing.T) {
	injected := []string{
		"DYLD_INSERT_LIBRARIES=/tmp/e.dylib",
		"DYLD_LIBRARY_PATH=/tmp",
		"DYLD_FALLBACK_LIBRARY_PATH=/tmp",
		"DYLD_FRAMEWORK_PATH=/tmp",
		"DYLD_FALLBACK_FRAMEWORK_PATH=/tmp",
	}
	// Mix in a benign var that MUST survive filtering.
	baseEnv := append([]string{"HOME=/home/user", "LANG=C"}, injected...)

	out := SecureEnv(baseEnv)

	for _, bad := range injected {
		name := strings.SplitN(bad, "=", 2)[0]
		for _, kept := range out {
			if strings.HasPrefix(kept, name+"=") {
				t.Fatalf("SecureEnv leaked %s: %q", name, kept)
			}
		}
	}

	// Sanity: HOME / LANG should still be present.
	mustKeep := map[string]bool{"HOME": true, "LANG": true}
	for k := range mustKeep {
		found := false
		for _, kept := range out {
			if strings.HasPrefix(kept, k+"=") {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("SecureEnv dropped benign var %s", k)
		}
	}
}

// -----------------------------------------------------------------------------
// B5 — sed / awk / perl inline command substitution must be severe.
// -----------------------------------------------------------------------------

func TestB5_SedInlineCommandSubstitution(t *testing.T) {
	severeCases := []string{
		`sed -i 's/a/$(id)/g' file`,
		`sed -i "s/a/` + "`id`" + `/g" file`,
		`awk '{system("id")}' file`,
		`perl -e 'system("id")'`,
	}
	for _, cmd := range severeCases {
		t.Run("severe/"+cmd, func(t *testing.T) {
			res := AnalyzeCommandSecurity(cmd)
			if !res.HasSevereViolation() {
				t.Fatalf("expected severe violation for %q, got %+v", cmd, res.Violations)
			}
		})
	}

	safeCases := []string{
		`sed -i 's/a/b/g' file`,
		`awk '{print $1}' file`,
	}
	for _, cmd := range safeCases {
		t.Run("safe/"+cmd, func(t *testing.T) {
			res := AnalyzeCommandSecurity(cmd)
			if res.HasSevereViolation() {
				t.Fatalf("unexpected severe violation for %q: %+v", cmd, res.Violations)
			}
		})
	}
}
