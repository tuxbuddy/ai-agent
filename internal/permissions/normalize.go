// Command normalization for rule matching.
//
// This file implements SPEC-A1 (security-alignment-spec.md): before a Bash
// command is matched against allow/deny rules, strip a whitelist of "safe"
// leading wrappers and environment-variable assignments so that equivalent
// invocations map to the same rule.
//
// Examples that MUST match Bash(git:*):
//
//	env LANG=C git status
//	timeout 30 git push
//	nice -n 10 git fetch
//	nohup timeout 60 git push      (nested)
//	\git status                    (backslash-escape)
//
// Examples that MUST NOT be stripped (fall through to bash_security for
// severe-blocking, or to default-ask from the engine's POV):
//
//	env LD_PRELOAD=/tmp/e.so git status   (LD_PRELOAD is not SAFE)
//	env FOO=bar git status                (FOO is not SAFE)
//	sudo git status                       (sudo is not SAFE)
//
// The same helper is reused by SPEC-A11 (AddToWhitelist base-command
// extraction) via `BaseCommandForWhitelist`.

package permissions

import "strings"

// SafeEnvVars lists environment variables that are considered safe to
// appear at the beginning of a command. They are purely informational /
// localization and cannot change binary resolution or hijack execution.
//
// NOTE: Keep this list tight. Adding a var here weakens deny-rule matching.
// Variables that influence loader behavior (LD_*, DYLD_*, PYTHONPATH,
// NODE_OPTIONS, PERL5OPT, RUBYOPT, ...) MUST NOT be added — see SPEC-A2.
var SafeEnvVars = map[string]bool{
	"LANG":            true,
	"LANGUAGE":        true,
	"LC_ALL":          true,
	"LC_CTYPE":        true,
	"LC_COLLATE":      true,
	"LC_MESSAGES":     true,
	"LC_MONETARY":     true,
	"LC_NUMERIC":      true,
	"LC_TIME":         true,
	"TZ":              true,
	"TERM":            true,
	"HOME":            true,
	"USER":            true,
	"LOGNAME":         true,
	"SHELL":           true,
	"PWD":             true,
	"OLDPWD":          true,
	"COLUMNS":         true,
	"LINES":           true,
	"DEBIAN_FRONTEND": true,
	"NO_COLOR":        true,
	"FORCE_COLOR":     true,
	"CI":              true,
}

// SafeEnvVarPrefixes matches SafeEnvVars that are families (e.g. LC_*).
// A variable name matches if it starts with any of these prefixes.
var SafeEnvVarPrefixes = []string{
	"LC_",
	"GITHUB_",
	"AI_",
}

// safeWrappers is the list of command-invocation wrappers that are
// considered transparent: `timeout 30 git push` is semantically equivalent
// to `git push` for rule-matching purposes, because the wrapper cannot
// change what binary is executed.
//
// Each entry includes how many extra arguments to skip after the wrapper
// token. A value of -1 means "parse flags dynamically" (consume any leading
// -/-- args until the next non-flag token).
//
// NOTE: `sudo` / `su` / `doas` are intentionally absent — they DO change
// the security principal and are caught elsewhere as dangerous patterns.
// `env` is handled separately because it also accepts VAR=VAL pairs.
var safeWrappers = map[string]int{
	"timeout":  -1, // timeout [OPTIONS] NUMBER[SUFFIX]
	"nice":     -1, // nice [-n N] [CMD...]
	"nohup":    0,
	"ionice":   -1, // ionice [-c N] [-n N] ... CMD
	"chronic":  0,
	"command":  0,
	"stdbuf":   -1, // stdbuf -o0 -e0 CMD
	"setsid":   0,
	"unbuffer": 0,
}

// NormalizeForRuleMatch strips safe wrappers and safe leading env-var
// assignments from a command. The result is what should be compared
// against rule patterns for deny matching.
//
// Rules:
//  1. A leading `\<cmd>` backslash-escape is unwrapped.
//  2. Leading `KEY=VALUE` tokens are stripped only if KEY is SAFE
//     (see SafeEnvVars / SafeEnvVarPrefixes). As soon as a non-SAFE KEY
//     appears, the whole leading env-var sequence is kept as-is — we do
//     not allow partial stripping, because an attacker can use a single
//     unsafe assignment to poison the environment.
//  3. `env [-i] [KEY=VALUE...] CMD` is stripped iff every KEY=VALUE
//     after `env` is SAFE.
//  4. A leading safe-wrapper token (see safeWrappers) is stripped along
//     with its recognized argument pattern.
//  5. Steps 2–4 are applied repeatedly until the command no longer changes
//     (fixed-point) to handle nested wrappers like `nohup timeout 60 git`.
//
// The function never modifies the original command object and is safe to
// call on untrusted input.
func NormalizeForRuleMatch(command string) string {
	cur := strings.TrimSpace(command)
	if cur == "" {
		return ""
	}
	// Fixed-point iteration with a small step cap to prevent pathological
	// inputs from causing quadratic loops.
	for i := 0; i < 16; i++ {
		next := stripOneLayer(cur)
		if next == cur {
			return cur
		}
		cur = next
	}
	return cur
}

// stripOneLayer removes at most one of: a leading backslash-escape, one
// run of leading SAFE env-var assignments (possibly preceded by `env`),
// or one safe-wrapper invocation. Returns the new command string.
func stripOneLayer(cmd string) string {
	cmd = strings.TrimLeft(cmd, " \t")
	if cmd == "" {
		return cmd
	}

	// 1. Backslash-escape: `\git status` -> `git status`.
	if cmd[0] == '\\' && len(cmd) > 1 && cmd[1] != ' ' && cmd[1] != '\t' {
		return cmd[1:]
	}

	parts := splitCommandParts(cmd)
	if len(parts) == 0 {
		return cmd
	}

	// 2. `env [-i] [SAFE=val ...] CMD` — strip only if every KEY is SAFE.
	if parts[0] == "env" {
		if stripped, ok := tryStripEnvInvocation(parts); ok {
			return joinCommandParts(stripped)
		}
		return cmd
	}

	// 3. Leading bare `SAFE=val` tokens (no `env` prefix).
	if isAssignment(parts[0]) {
		if stripped, ok := tryStripLeadingAssignments(parts); ok {
			return joinCommandParts(stripped)
		}
		return cmd
	}

	// 4. Safe wrapper.
	if skip, ok := safeWrappers[parts[0]]; ok {
		if stripped, ok2 := tryStripWrapper(parts, skip); ok2 {
			return joinCommandParts(stripped)
		}
	}

	return cmd
}

// tryStripEnvInvocation handles `env [-i] [KEY=VAL ...] CMD`. Returns the
// argv with the env prefix removed, or ok=false if any KEY is not SAFE
// (in which case the caller should leave the command alone).
func tryStripEnvInvocation(parts []string) ([]string, bool) {
	i := 1
	// Accept `-i` (ignore environment) — it doesn't by itself inject
	// malicious vars but limits inherited ones.
	if i < len(parts) && parts[i] == "-i" {
		i++
	}
	for i < len(parts) && isAssignment(parts[i]) {
		key := assignmentKey(parts[i])
		if !isSafeEnvVar(key) {
			return nil, false
		}
		i++
	}
	if i >= len(parts) {
		// `env` / `env LANG=C` with no command after — nothing to match.
		return nil, false
	}
	return parts[i:], true
}

// tryStripLeadingAssignments handles bare-leading `SAFE=val cmd`.
func tryStripLeadingAssignments(parts []string) ([]string, bool) {
	i := 0
	for i < len(parts) && isAssignment(parts[i]) {
		key := assignmentKey(parts[i])
		if !isSafeEnvVar(key) {
			return nil, false
		}
		i++
	}
	if i == 0 || i >= len(parts) {
		return nil, false
	}
	return parts[i:], true
}

// tryStripWrapper removes a safe-wrapper token plus its arguments.
// For `skip == -1` we consume leading flag-like tokens (starting with `-`)
// and any operands those flags explicitly take (simple heuristic: a flag
// of the form `-X` may be followed by a value; `--flag=val` or `--flag`
// forms). This is an intentionally conservative best-effort parser — when
// in doubt we *stop* stripping and let the caller match the original
// command, which is the safe default for deny rules.
func tryStripWrapper(parts []string, skip int) ([]string, bool) {
	if len(parts) < 2 {
		return nil, false
	}
	i := 1
	if skip >= 0 {
		// Fixed number of args to consume after the wrapper.
		end := i + skip
		if end >= len(parts) {
			return nil, false
		}
		return parts[end:], true
	}
	// Dynamic: consume leading flag tokens and their values.
	for i < len(parts) {
		tok := parts[i]
		if tok == "--" {
			i++ // end-of-options: everything after is the wrapped command.
			break
		}
		if strings.HasPrefix(tok, "-") {
			// --flag=val is self-contained.
			if strings.HasPrefix(tok, "--") && strings.Contains(tok, "=") {
				i++
				continue
			}
			// -nN or -n N — for `nice -n 10` we want to consume the next
			// token as the value. `timeout 30` is not a flag, it's the
			// first positional (the duration), handled below.
			i++
			// Peek next: if it looks like a numeric/value operand, consume.
			if i < len(parts) && !strings.HasPrefix(parts[i], "-") && looksLikeFlagValue(parts[i]) {
				i++
			}
			continue
		}
		// First non-flag token.
		// For `timeout 30 cmd` the duration is the first positional; consume it.
		// Detection: the wrapper kind was `timeout` specifically.
		if parts[0] == "timeout" && isDurationLike(tok) {
			i++
			continue
		}
		break
	}
	if i >= len(parts) {
		return nil, false
	}
	return parts[i:], true
}

// StripXargsPrefix attempts to peel off a leading `xargs [flags...] <cmd>`
// prefix, returning the wrapped command (`<cmd> <rest...>`) if one is
// present. This is used by the rule engine when matching DENY rules so
// that a deny on `Bash(rm:*)` still catches `xargs rm /tmp/x` and
// `xargs -I{} rm {}` — see SPEC-A8.
//
// Returns ok=false if:
//   - The command does not start with `xargs`.
//   - No wrapped command token can be located (xargs alone, or only flags).
//
// The parser is intentionally conservative: unknown flag shapes abort the
// strip so we never MISS a deny by over-consuming a wrapped command.
func StripXargsPrefix(command string) (string, bool) {
	parts := splitCommandParts(strings.TrimSpace(command))
	if len(parts) < 2 || parts[0] != "xargs" {
		return "", false
	}
	i := 1
	for i < len(parts) {
		tok := parts[i]
		if tok == "--" {
			i++
			break
		}
		if !strings.HasPrefix(tok, "-") {
			break
		}
		// `--flag=value` is self-contained.
		if strings.HasPrefix(tok, "--") && strings.Contains(tok, "=") {
			i++
			continue
		}
		// `-I{}`, `-n10`, `-P4` and similar compact forms: the value is
		// fused into the same token (len > 2). Otherwise consume next
		// token as the operand — but stop if it looks like another flag
		// so we don't accidentally swallow `-r <cmd>` (no arg form).
		if len(tok) > 2 {
			i++
			continue
		}
		// Known arg-taking short flags: -I, -n, -P, -L, -s, -E, -d, -a.
		argTaking := map[string]bool{
			"-I": true, "-n": true, "-P": true, "-L": true,
			"-s": true, "-E": true, "-d": true, "-a": true,
		}
		i++
		if argTaking[tok] && i < len(parts) && !strings.HasPrefix(parts[i], "-") {
			i++
		}
	}
	if i >= len(parts) {
		return "", false
	}
	return joinCommandParts(parts[i:]), true
}


// persisted as `Bash(<base>:*)` when the user clicks [a]lways in a
// confirmation. It shares the normalization with the rule engine so the
// persisted rule matches the exact same commands the user was intending.
//
// Returns ok=false if the command should NOT be persisted, for example
// because it starts with a dangerous pattern (SPEC-A2) or because no
// resolvable base command was found after stripping.
//
// Examples:
//
//	"timeout 30 git push"              -> ("git", true)
//	"env LANG=C git status"            -> ("git", true)
//	"nice -n 10 make"                  -> ("make", true)
//	"nohup timeout 60 git push"        -> ("git", true)
//	"env LD_PRELOAD=/tmp/e.so git ..." -> ("", false)     // unsafe var
//	"python -c 'x'"                    -> ("python", false) // dangerous
func BaseCommandForWhitelist(command string) (string, bool) {
	normalized := NormalizeForRuleMatch(command)
	parts := splitCommandParts(normalized)
	if len(parts) == 0 {
		return "", false
	}

	// If normalization failed to remove an unsafe-env prefix, `env` /
	// `KEY=VAL` / another wrapper will still be at the head. In that case
	// we refuse to persist, because persisting `Bash(env:*)` etc. is what
	// the zero-day (SPEC-A11) is all about.
	base := parts[0]
	if _, isWrapper := safeWrappers[base]; isWrapper {
		return "", false
	}
	if base == "env" || isAssignment(base) {
		return "", false
	}

	// Refuse to persist broad rules for dangerous interpreters / shells.
	// This re-uses the SPEC-A3 table and is what keeps [a]lways safe even
	// after wrapper stripping.
	if IsDangerousPattern("Bash", base+":*") {
		return base, false
	}

	return base, true
}

// --- helpers ---

func isAssignment(tok string) bool {
	// KEY=VAL with KEY being [A-Za-z_][A-Za-z0-9_]*
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return false
	}
	key := tok[:eq]
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		switch {
		case c >= 'A' && c <= 'Z':
		case c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9':
			if i == 0 {
				return false
			}
		case c == '_':
		default:
			return false
		}
	}
	return true
}

func assignmentKey(tok string) string {
	eq := strings.IndexByte(tok, '=')
	if eq < 0 {
		return tok
	}
	return tok[:eq]
}

func isSafeEnvVar(name string) bool {
	if SafeEnvVars[name] {
		return true
	}
	for _, p := range SafeEnvVarPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// joinCommandParts rebuilds a command string from tokens. It is used only
// for normalization output and does not attempt to preserve the exact
// original quoting — consumers use the result for prefix/exact matching
// only, never for execution.
func joinCommandParts(parts []string) string {
	return strings.Join(parts, " ")
}

// looksLikeFlagValue returns true for tokens that are plausible operands
// to a preceding single-letter flag (e.g. the N in `-n N`). This is a
// heuristic — we accept short tokens that are all digits / basic
// identifiers.
func looksLikeFlagValue(tok string) bool {
	if tok == "" || len(tok) > 32 {
		return false
	}
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		switch {
		case c >= '0' && c <= '9':
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case c == '.' || c == '-' || c == '_' || c == '+' || c == ',':
		default:
			return false
		}
	}
	return true
}

// isDurationLike recognizes the `30`, `30s`, `10m`, `1h`, `2d` forms that
// `timeout(1)` accepts. Used so we can correctly consume the duration
// argument of `timeout 30 cmd`.
func isDurationLike(tok string) bool {
	if tok == "" {
		return false
	}
	// Must start with a digit.
	if tok[0] < '0' || tok[0] > '9' {
		return false
	}
	hadDigit := false
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		if c >= '0' && c <= '9' {
			hadDigit = true
			continue
		}
		if c == '.' && hadDigit {
			continue
		}
		// Allowed suffix (only at the end).
		if (c == 's' || c == 'm' || c == 'h' || c == 'd') && i == len(tok)-1 {
			return true
		}
		return false
	}
	return hadDigit
}
