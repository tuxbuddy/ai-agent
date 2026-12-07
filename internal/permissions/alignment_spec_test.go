// Security spec test skeletons.
//
// Each Test*_* function corresponds to a SPEC-ID. When a SPEC-ID is
// implemented, delete the t.Skip(...) line at the top of the corresponding
// test so the assertions run for real. Until then the suite compiles and
// passes (skipped).
//
// Covers: A1, A3, A8, A9.

package permissions

import (
	"testing"
)

// -----------------------------------------------------------------------------
// A1 — Normalize wrappers / safe env vars before rule matching.
// -----------------------------------------------------------------------------

func TestA1_NormalizeForRuleMatching(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)
	engine.AddRules([]PermissionRule{
		{Source: SourceUser, Behavior: BehaviorAllow, ToolName: "Bash", Content: "git:*"},
		{Source: SourceUser, Behavior: BehaviorDeny, ToolName: "Bash", Content: "rm:*"},
	})

	cases := []struct {
		name    string
		command string
		want    PermissionBehavior // BehaviorAllow / BehaviorDeny / BehaviorAsk
	}{
		{"safe env LANG before git", "env LANG=C git status", BehaviorAllow},
		{"timeout wrapper before git", "timeout 30 git push", BehaviorAllow},
		{"nice wrapper before git", "nice -n 10 git fetch", BehaviorAllow},
		{"timeout wrapper does not bypass rm deny", "timeout 30 rm -rf /tmp/x", BehaviorDeny},
		// LD_PRELOAD is NOT a safe env var, must not be stripped. The command
		// is expected to be severe-blocked by bash_security, not allow-matched
		// here. From the engine's perspective this is BehaviorAsk (no rule hit).
		{"LD_PRELOAD is not stripped", "env LD_PRELOAD=/tmp/e.so git status", BehaviorAsk},
		{"non-safe env FOO is not stripped", "env FOO=bar git status", BehaviorAsk},
		{"backslash-escaped git is normalized", `\git status`, BehaviorAllow},
		{"nested safe wrappers", "nohup timeout 60 git push", BehaviorAllow},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := engine.Evaluate("Bash", tc.command)
			if dec.Behavior != tc.want {
				t.Fatalf("command %q: got %v, want %v", tc.command, dec.Behavior, tc.want)
			}
		})
	}
}

// -----------------------------------------------------------------------------
// A3 — DangerousBashPatterns coverage.
// -----------------------------------------------------------------------------

func TestA3_DangerousPatternCoverage(t *testing.T) {
	dangerous := []string{
		"python", "python3", "node", "deno", "tsx", "ts-node",
		"npx", "bunx",
		"npm run", "yarn run", "pnpm run", "pnpm exec", "pnpm dlx",
		"gh api", "gh gist",
		"kubectl exec", "kubectl run",
		"docker exec", "docker run",
		"bash", "sh", "zsh", "fish",
		"eval", "exec", "env", "xargs", "sudo", "ssh",
		"gcloud compute ssh", "az vm run-command", "aws ssm start-session",
	}
	for _, d := range dangerous {
		t.Run("dangerous/"+d, func(t *testing.T) {
			if !IsDangerousPattern("Bash", d+":*") {
				t.Fatalf("IsDangerousPattern should flag %q as dangerous", d)
			}
		})
	}

	safe := []string{"git", "ls", "cat", "grep", "rg", "find", "go", "make"}
	for _, s := range safe {
		t.Run("safe/"+s, func(t *testing.T) {
			if IsDangerousPattern("Bash", s+":*") {
				t.Fatalf("IsDangerousPattern should NOT flag %q as dangerous", s)
			}
		})
	}
}

// -----------------------------------------------------------------------------
// A8 — wrapper-aware deny matching (xargs <cmd>, etc).
// -----------------------------------------------------------------------------

func TestA8_WrappedCommandDeny(t *testing.T) {
	engine := NewRuleEngine(ModeDefault)
	engine.AddRules([]PermissionRule{
		{Source: SourceUser, Behavior: BehaviorDeny, ToolName: "Bash", Content: "rm:*"},
	})

	cases := []struct {
		name     string
		command  string
		wantDeny bool
	}{
		{"xargs rm direct", "xargs rm /tmp/x", true},
		{"xargs with -I flag then rm", "xargs -I{} rm {}", true},
		{"xargs ls is fine", "xargs ls", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := engine.Evaluate("Bash", tc.command)
			gotDeny := dec.Behavior == BehaviorDeny
			if gotDeny != tc.wantDeny {
				t.Fatalf("command %q: got deny=%v, want deny=%v", tc.command, gotDeny, tc.wantDeny)
			}
		})
	}
}

// -----------------------------------------------------------------------------
// A9 — POSIX `--` end-of-options handled in base-command extraction.
// -----------------------------------------------------------------------------

func TestA9_DoubleDashEndOfOptions(t *testing.T) {
	// This test is intentionally light: it documents the contract and pins a
	// regression. Implementation detail: `splitCommandParts` (or its successor)
	// must treat `--` as end-of-options and return the tokens after it as
	// positional arguments — not further parsed for wrapper/env-var stripping.
	cases := []struct {
		name         string
		command      string
		wantBase     string
		wantFirstPos string // first positional arg after `--`, if any
	}{
		{"rm with -- before -rf", "rm -- -rf", "rm", "-rf"},
		{"git with -- before log", "git -- log", "git", "log"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parts := splitCommandParts(tc.command)
			if len(parts) == 0 || parts[0] != tc.wantBase {
				t.Fatalf("command %q: want base %q, got parts %v", tc.command, tc.wantBase, parts)
			}
			// Find `--` and the token after it.
			foundAfterDash := ""
			for i, p := range parts {
				if p == "--" && i+1 < len(parts) {
					foundAfterDash = parts[i+1]
					break
				}
			}
			if foundAfterDash != tc.wantFirstPos {
				t.Fatalf("command %q: want first positional after -- = %q, got %q (parts=%v)",
					tc.command, tc.wantFirstPos, foundAfterDash, parts)
			}

			// Regression: wrapper/env-var normalization must NOT strip
			// `--` or the tokens after it. Normalizing `rm -- -rf` must
			// leave the argv intact since `rm` is not a safe wrapper.
			normalized := NormalizeForRuleMatch(tc.command)
			if normalized != tc.command {
				t.Fatalf("NormalizeForRuleMatch(%q) = %q, must be no-op for non-wrapper base",
					tc.command, normalized)
			}
		})
	}
}
