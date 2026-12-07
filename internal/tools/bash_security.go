package tools

import (
	"regexp"
	"strings"
	"unicode"
)

// SecurityCheckID uniquely identifies each security check.
type SecurityCheckID int

const (
	CheckCommandSubstitution SecurityCheckID = iota + 1
	CheckDangerousVariables
	CheckShellMetacharacters
	CheckControlCharacters
	CheckUnicodeWhitespace
	CheckBraceExpansion
	CheckIFSInjection
	CheckNewlineInjection
	CheckOutputRedirectionCheck
	CheckInputRedirection
	CheckObfuscatedFlags
	CheckProcEnvironAccess
	CheckBackslashEscapedWhitespace
	CheckQuotedNewline
	CheckCommentQuoteDesync
	CheckIncompleteCommand
	// New checks for enhanced security analysis (P1)
	CheckParameterExpansion
	CheckArgumentInjection
	CheckNetworkExfiltration
	CheckEncodingObfuscation
	CheckTildeExpansion
	CheckSymlinkAttack
	CheckWriteProxy
)

// SecurityCategory classifies the type of security threat.
type SecurityCategory string

const (
	CategoryInjection    SecurityCategory = "injection"     // Command/code injection
	CategoryObfuscation  SecurityCategory = "obfuscation"   // Obfuscation to hide intent
	CategoryExfiltration SecurityCategory = "exfiltration"  // Data exfiltration
	CategoryEscalation   SecurityCategory = "escalation"    // Privilege escalation
	CategoryFileSystem   SecurityCategory = "filesystem"    // Dangerous filesystem operations
	CategoryParsing      SecurityCategory = "parsing"       // Parsing ambiguity/confusion
)

// SecurityViolation represents a single security issue found in a command.
type SecurityViolation struct {
	CheckID    SecurityCheckID
	Name       string
	Message    string
	Severe     bool             // if true, the command should be blocked rather than just flagged
	Category   SecurityCategory // classification of the threat type
	Confidence float64          // 0.0–1.0, how confident we are this is a real threat
	Suggestion string           // remediation suggestion for the user
}

// SecurityResult holds the result of command security analysis.
type SecurityResult struct {
	Safe       bool
	Violations []SecurityViolation
	RiskScore  int    // aggregated risk score (0-100)
	Summary    string // human-readable summary of all findings
}

// HasSevereViolation returns true if any violation is marked severe.
func (r *SecurityResult) HasSevereViolation() bool {
	for _, v := range r.Violations {
		if v.Severe {
			return true
		}
	}
	return false
}

// ViolationsByCategory returns violations filtered by category.
func (r *SecurityResult) ViolationsByCategory(cat SecurityCategory) []SecurityViolation {
	var result []SecurityViolation
	for _, v := range r.Violations {
		if v.Category == cat {
			result = append(result, v)
		}
	}
	return result
}

// SevereCount returns the number of severe violations.
func (r *SecurityResult) SevereCount() int {
	count := 0
	for _, v := range r.Violations {
		if v.Severe {
			count++
		}
	}
	return count
}

// securityCheck is a single security check function.
type securityCheck struct {
	ID   SecurityCheckID
	Name string
	Run  func(command string) *SecurityViolation
}

// allSecurityChecks returns all registered security checks.
func allSecurityChecks() []securityCheck {
	return []securityCheck{
		{CheckCommandSubstitution, "command_substitution", checkCommandSubstitution},
		{CheckDangerousVariables, "dangerous_variables", checkDangerousVariables},
		{CheckShellMetacharacters, "shell_metacharacters", checkShellMetacharacters},
		{CheckControlCharacters, "control_characters", checkControlCharacters},
		{CheckUnicodeWhitespace, "unicode_whitespace", checkUnicodeWhitespace},
		{CheckBraceExpansion, "brace_expansion", checkBraceExpansion},
		{CheckIFSInjection, "ifs_injection", checkIFSInjection},
		{CheckNewlineInjection, "newline_injection", checkNewlineInjection},
		{CheckOutputRedirectionCheck, "output_redirection", checkOutputRedirection},
		{CheckInputRedirection, "input_redirection", checkInputRedirection},
		{CheckObfuscatedFlags, "obfuscated_flags", checkObfuscatedFlags},
		{CheckProcEnvironAccess, "proc_environ_access", checkProcEnvironAccess},
		{CheckBackslashEscapedWhitespace, "backslash_escaped_whitespace", checkBackslashEscapedWhitespace},
		{CheckQuotedNewline, "quoted_newline", checkQuotedNewline},
		{CheckCommentQuoteDesync, "comment_quote_desync", checkCommentQuoteDesync},
		{CheckIncompleteCommand, "incomplete_command", checkIncompleteCommand},
		// New P1 checks
		{CheckParameterExpansion, "parameter_expansion", checkParameterExpansion},
		{CheckArgumentInjection, "argument_injection", checkArgumentInjection},
		{CheckNetworkExfiltration, "network_exfiltration", checkNetworkExfiltration},
		{CheckEncodingObfuscation, "encoding_obfuscation", checkEncodingObfuscation},
		{CheckTildeExpansion, "tilde_expansion", checkTildeExpansion},
		{CheckSymlinkAttack, "symlink_attack", checkSymlinkAttack},
		{CheckWriteProxy, "write_proxy", checkWriteProxy},
		// Phase 8 / SPEC E1+E2 — git-specific RCE vectors.
		{CheckGitInlineConfig, "git_dangerous_inline_config", checkGitInlineConfig},
		{CheckGitRemoteExec, "git_remote_exec_hook", checkGitRemoteExec},
	}
}

// AnalyzeCommandSecurity runs all security checks on a command string.
// Returns a SecurityResult indicating whether the command is safe and any violations found.
// The result includes an aggregated risk score and human-readable summary.
func AnalyzeCommandSecurity(command string) *SecurityResult {
	result := &SecurityResult{Safe: true}

	for _, check := range allSecurityChecks() {
		if violation := check.Run(command); violation != nil {
			result.Safe = false
			result.Violations = append(result.Violations, *violation)
		}
	}

	// Calculate aggregated risk score and summary
	if !result.Safe {
		result.RiskScore = calculateRiskScore(result.Violations)
		result.Summary = buildSummary(result.Violations)
	}

	return result
}

// calculateRiskScore computes a 0-100 risk score from violations.
// Severe violations contribute more heavily.
func calculateRiskScore(violations []SecurityViolation) int {
	if len(violations) == 0 {
		return 0
	}
	score := 0
	for _, v := range violations {
		if v.Severe {
			score += 25
		} else {
			score += 10
		}
		// Bonus for high-confidence findings
		if v.Confidence >= 0.9 {
			score += 5
		}
	}
	if score > 100 {
		score = 100
	}
	return score
}

// buildSummary creates a human-readable summary of violations.
func buildSummary(violations []SecurityViolation) string {
	if len(violations) == 0 {
		return ""
	}
	severe := 0
	categories := make(map[SecurityCategory]int)
	for _, v := range violations {
		if v.Severe {
			severe++
		}
		if v.Category != "" {
			categories[v.Category]++
		}
	}

	var parts []string
	parts = append(parts, strings.Join([]string{
		intToStr(len(violations)), " issue(s) found",
	}, ""))
	if severe > 0 {
		parts = append(parts, strings.Join([]string{
			intToStr(severe), " severe",
		}, ""))
	}
	for cat, count := range categories {
		parts = append(parts, strings.Join([]string{
			intToStr(count), " ", string(cat),
		}, ""))
	}
	return strings.Join(parts, ", ")
}

// intToStr converts an int to string without importing strconv.
func intToStr(n int) string {
	if n == 0 {
		return "0"
	}
	neg := false
	if n < 0 {
		neg = true
		n = -n
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	if neg {
		digits = append([]byte{'-'}, digits...)
	}
	return string(digits)
}

// --- Individual security checks ---

// commandSubstitutionPatterns detects various forms of command substitution.
var commandSubstitutionPatterns = []struct {
	pattern *regexp.Regexp
	message string
}{
	{regexp.MustCompile(`\$\(`), "$() command substitution"},
	{regexp.MustCompile("`.+`"), "backtick command substitution"},
	{regexp.MustCompile(`<\(`), "process substitution <()"},
	{regexp.MustCompile(`>\(`), "process substitution >()"},
	{regexp.MustCompile(`=\(`), "zsh process substitution =()"},
	{regexp.MustCompile(`\$\[`), "$[] legacy arithmetic expansion"},
}

func checkCommandSubstitution(command string) *SecurityViolation {
	for _, p := range commandSubstitutionPatterns {
		if p.pattern.MatchString(command) {
			return &SecurityViolation{
				CheckID:    CheckCommandSubstitution,
				Name:       "command_substitution",
				Message:    "Command contains " + p.message,
				Severe:     true,
				Category:   CategoryInjection,
				Confidence: 0.95,
				Suggestion: "Avoid command substitution; use literal values or pipe the output instead",
			}
		}
	}
	return nil
}

// dangerousEnvVarNames is the canonical list of environment variable names
// that are dangerous to set inline in a command (binary/library/interpreter
// hijack or behavior manipulation). It is the single source of truth for:
//   - dangerousVariablePatterns (inline `VAR=val` detection, see below)
//   - SecureEnv (filtering inherited env, see secure_exec.go)
//
// SPEC-A2 / A12: any of these — whether set inline (`VAR=val cmd`) or via
// `export VAR=val` — is treated as severe and hard-blocked by Step 0 of the
// permission pipeline. SAFE counterparts (LANG, LC_*, TZ, HOME, ...) are
// deliberately not listed; they are normalized away by
// permissions.NormalizeForRuleMatch.
//
// Note: CDPATH / GLOBIGNORE / IFS are filtered by SecureEnv from the inherited
// environment but intentionally NOT blocked inline — `IFS= read -r line` and
// similar idioms are legitimate. See secureEnvInheritedOnlyDangerousVars.
var dangerousEnvVarNames = []string{
	// Shared-library / loader hijacking.
	"LD_PRELOAD", "LD_LIBRARY_PATH", "LD_AUDIT",
	// macOS dyld family (A12). Not exploitable on Linux today, but
	// trivially so if a developer runs ai-agent on macOS — defense in depth.
	"DYLD_INSERT_LIBRARIES", "DYLD_LIBRARY_PATH", "DYLD_FALLBACK_LIBRARY_PATH",
	"DYLD_FRAMEWORK_PATH", "DYLD_FALLBACK_FRAMEWORK_PATH",
	// Search-path manipulation (inline PATH= can redirect every subsequent
	// command lookup to an attacker-controlled dir).
	"PATH", "PYTHONPATH", "NODE_PATH", "GOPATH", "PERLLIB", "RUBYLIB",
	// Shell behavior / auto-exec hooks.
	"PROMPT_COMMAND", "BASH_ENV", "ENV",
	// Interpreter auto-exec hooks. Any of these lets an attacker run
	// arbitrary code the moment the interpreter starts.
	"NODE_OPTIONS", "PERL5OPT", "RUBYOPT", "PYTHONINSPECT", "PYTHONSTARTUP",
	// BROWSER can hijack xdg-open / git's browser-opening paths.
	"BROWSER",
}

// dangerousVariablePatterns detect potentially dangerous environment variable
// manipulations. Derived from dangerousEnvVarNames so the inline checker and
// SecureEnv never drift out of sync.
var dangerousVariablePatterns = func() []*regexp.Regexp {
	pats := make([]*regexp.Regexp, 0, len(dangerousEnvVarNames))
	for _, name := range dangerousEnvVarNames {
		pats = append(pats, regexp.MustCompile(`(?i)\b`+regexp.QuoteMeta(name)+`\s*=`))
	}
	return pats
}()

func checkDangerousVariables(command string) *SecurityViolation {
	for _, p := range dangerousVariablePatterns {
		if p.MatchString(command) {
			return &SecurityViolation{
				CheckID:    CheckDangerousVariables,
				Name:       "dangerous_variables",
				Message:    "Command sets a dangerous environment variable",
				Severe:     true,
				Category:   CategoryInjection,
				Confidence: 0.95,
				Suggestion: "Avoid setting LD_PRELOAD, PATH, BASH_ENV, or other security-sensitive variables",
			}
		}
	}
	return nil
}

// shellMetacharacterPattern detects potentially dangerous shell metacharacters
// that could be used for injection. We don't flag |, ||, &&, ; here because
// compound commands are handled separately by the compound command splitter.
// We focus on characters that indicate injection attempts or obfuscation.
var shellMetacharacterPatterns = []struct {
	pattern *regexp.Regexp
	message string
}{
	// Hex/octal escape sequences that could hide commands
	{regexp.MustCompile(`\\x[0-9a-fA-F]{2}`), "hex escape sequence"},
	{regexp.MustCompile(`\\[0-7]{3}`), "octal escape sequence"},
	// $'\x..' ANSI-C quoting used for obfuscation
	{regexp.MustCompile(`\$'[^']*\\x[^']*'`), "ANSI-C quoting with hex escape"},
	{regexp.MustCompile(`\$'[^']*\\[0-7]{3}[^']*'`), "ANSI-C quoting with octal escape"},
}

func checkShellMetacharacters(command string) *SecurityViolation {
	for _, p := range shellMetacharacterPatterns {
		if p.pattern.MatchString(command) {
			return &SecurityViolation{
				CheckID:    CheckShellMetacharacters,
				Name:       "shell_metacharacters",
				Message:    "Command contains " + p.message,
				Severe:     true,
				Category:   CategoryObfuscation,
				Confidence: 0.9,
				Suggestion: "Avoid hex/octal escape sequences; use plain text instead",
			}
		}
	}
	return nil
}

func checkControlCharacters(command string) *SecurityViolation {
	for _, r := range command {
		if r == '\t' || r == '\n' || r == '\r' {
			continue
		}
		if r < 0x20 || r == 0x7F {
			return &SecurityViolation{
				CheckID:    CheckControlCharacters,
				Name:       "control_characters",
				Message:    "Command contains control characters that could be used for obfuscation",
				Severe:     true,
				Category:   CategoryObfuscation,
				Confidence: 0.95,
				Suggestion: "Remove non-printable control characters from the command",
			}
		}
	}
	return nil
}

func checkUnicodeWhitespace(command string) *SecurityViolation {
	for _, r := range command {
		if r > 127 && unicode.IsSpace(r) {
			return &SecurityViolation{
				CheckID:    CheckUnicodeWhitespace,
				Name:       "unicode_whitespace",
				Message:    "Command contains Unicode whitespace characters that could be used for visual confusion",
				Severe:     true,
				Category:   CategoryObfuscation,
				Confidence: 0.95,
				Suggestion: "Replace Unicode whitespace with standard ASCII spaces",
			}
		}
	}
	return nil
}

// braceExpansionPattern detects bash brace expansion {a,b} or {1..10} patterns.
// These can be used to construct commands, e.g., {r,m} expands to "r m" → "rm".
var braceExpansionPattern = regexp.MustCompile(`\{[^}]*[,.]\.?[^}]*\}`)

func checkBraceExpansion(command string) *SecurityViolation {
	if braceExpansionPattern.MatchString(command) {
		if isLikelyBenignBraces(command) {
			return nil
		}
		return &SecurityViolation{
			CheckID:    CheckBraceExpansion,
			Name:       "brace_expansion",
			Message:    "Command contains brace expansion that could be used to construct commands",
			Severe:     false,
			Category:   CategoryInjection,
			Confidence: 0.6,
			Suggestion: "Review the brace expansion to ensure it doesn't construct dangerous commands",
		}
	}
	return nil
}

// isLikelyBenignBraces applies heuristics to determine if brace usage is benign.
func isLikelyBenignBraces(command string) bool {
	// Common patterns that use braces benignly:
	// - echo "key: {value}" (inside quotes, not expansion)
	// - curl -H "Content-Type: application/json" -d '{...}'
	// - git log --format="%H %s"
	// We do a simple check: if braces are inside quotes, they're likely benign
	inSingle := false
	inDouble := false
	for _, r := range command {
		switch r {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '{':
			if inSingle || inDouble {
				return true
			}
		}
	}
	return false
}

var ifsPattern = regexp.MustCompile(`(?i)\bIFS\s*=`)

func checkIFSInjection(command string) *SecurityViolation {
	if ifsPattern.MatchString(command) {
		return &SecurityViolation{
			CheckID:    CheckIFSInjection,
			Name:       "ifs_injection",
			Message:    "Command modifies IFS (Internal Field Separator), which can alter command parsing",
			Severe:     true,
			Category:   CategoryInjection,
			Confidence: 0.9,
			Suggestion: "Avoid modifying IFS; it can change how the shell parses commands",
		}
	}
	return nil
}

func checkNewlineInjection(command string) *SecurityViolation {
	if strings.Contains(command, "\n") {
		if strings.Contains(command, "<<") {
			return nil
		}
		return &SecurityViolation{
			CheckID:    CheckNewlineInjection,
			Name:       "newline_injection",
			Message:    "Command contains newlines that could hide additional commands",
			Severe:     false,
			Category:   CategoryObfuscation,
			Confidence: 0.7,
			Suggestion: "Use explicit compound operators (&&, ;) instead of hidden newlines",
		}
	}
	return nil
}

// outputRedirectionPattern matches output redirection operators.
// We catch: >, >>, >&, >|
// But skip safe patterns like 2>/dev/null, 2>&1
var outputRedirectionPattern = regexp.MustCompile(`(?:^|[^2&])\s*>{1,2}[^&]`)

func checkOutputRedirection(command string) *SecurityViolation {
	stripped := regexp.MustCompile(`2>/dev/null`).ReplaceAllString(command, "")
	stripped = regexp.MustCompile(`2>&1`).ReplaceAllString(stripped, "")

	if outputRedirectionPattern.MatchString(stripped) {
		return &SecurityViolation{
			CheckID:    CheckOutputRedirectionCheck,
			Name:       "output_redirection",
			Message:    "Command redirects output to a file, which could overwrite important data",
			Severe:     false,
			Category:   CategoryFileSystem,
			Confidence: 0.8,
			Suggestion: "Verify the output file path to ensure it won't overwrite important data",
		}
	}
	return nil
}

// inputRedirectionPattern matches input redirection: < /path
var inputRedirectionPattern = regexp.MustCompile(`<\s+\S`)

func checkInputRedirection(command string) *SecurityViolation {
	cleaned := regexp.MustCompile(`<\(`).ReplaceAllString(command, "")
	if inputRedirectionPattern.MatchString(cleaned) {
		return &SecurityViolation{
			CheckID:    CheckInputRedirection,
			Name:       "input_redirection",
			Message:    "Command uses input redirection",
			Severe:     false,
			Category:   CategoryFileSystem,
			Confidence: 0.7,
			Suggestion: "Verify the input file is safe and intended",
		}
	}
	return nil
}

// obfuscatedFlagPatterns detect flags that try to hide their intent.
var obfuscatedFlagPatterns = []struct {
	pattern *regexp.Regexp
	message string
}{
	// Long option with = and whitespace tricks: --option=value\tmore
	{regexp.MustCompile(`--\w+=\S*\t`), "flag with embedded tab"},
	// Unicode look-alike characters in flag names, e.g. a Cyrillic "a"
	// or an en-dash embedded inside an option name to evade grep audits.
	{regexp.MustCompile(`--\S*[^\x00-\x7F]\S*`), "flag with Unicode look-alike character"},
}

func checkObfuscatedFlags(command string) *SecurityViolation {
	if strings.ContainsRune(command, '\u2013') || strings.ContainsRune(command, '\u2014') {
		return &SecurityViolation{
			CheckID:    CheckObfuscatedFlags,
			Name:       "obfuscated_flags",
			Message:    "Command contains Unicode dash characters that look like hyphens but aren't",
			Severe:     true,
			Category:   CategoryObfuscation,
			Confidence: 0.95,
			Suggestion: "Replace Unicode dashes (en-dash/em-dash) with standard ASCII hyphens",
		}
	}

	for _, p := range obfuscatedFlagPatterns {
		if p.pattern.MatchString(command) {
			return &SecurityViolation{
				CheckID:    CheckObfuscatedFlags,
				Name:       "obfuscated_flags",
				Message:    "Command contains " + p.message,
				Severe:     true,
				Category:   CategoryObfuscation,
				Confidence: 0.9,
				Suggestion: "Remove obfuscated flag patterns",
			}
		}
	}
	return nil
}

var procEnvironPattern = regexp.MustCompile(`/proc/\d+/environ|/proc/self/environ`)

func checkProcEnvironAccess(command string) *SecurityViolation {
	if procEnvironPattern.MatchString(command) {
		return &SecurityViolation{
			CheckID:    CheckProcEnvironAccess,
			Name:       "proc_environ_access",
			Message:    "Command accesses /proc/*/environ which could leak sensitive environment variables",
			Severe:     true,
			Category:   CategoryExfiltration,
			Confidence: 0.95,
			Suggestion: "Avoid reading /proc/*/environ; use specific environment variable names instead",
		}
	}
	return nil
}

// backslashEscapedWhitespace detects patterns like "rm\ -rf" which can bypass
// command parsing by tools that split on whitespace.
var backslashWhitespacePattern = regexp.MustCompile(`\\\s`)

func checkBackslashEscapedWhitespace(command string) *SecurityViolation {
	if backslashWhitespacePattern.MatchString(command) {
		if strings.HasSuffix(strings.TrimSpace(command), "\\") {
			return nil
		}
		parts := strings.Fields(command)
		if len(parts) > 0 && strings.Contains(parts[0], "\\") {
			return &SecurityViolation{
				CheckID:    CheckBackslashEscapedWhitespace,
				Name:       "backslash_escaped_whitespace",
				Message:    "Command name contains backslash-escaped whitespace which could be an obfuscation attempt",
				Severe:     true,
				Category:   CategoryObfuscation,
				Confidence: 0.85,
				Suggestion: "Remove backslash-escaped whitespace from the command name",
			}
		}
	}
	return nil
}

func checkQuotedNewline(command string) *SecurityViolation {
	inSingle := false
	inDouble := false
	for _, r := range command {
		switch r {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '\n':
			if inSingle || inDouble {
				return &SecurityViolation{
					CheckID:    CheckQuotedNewline,
					Name:       "quoted_newline",
					Message:    "Command contains a newline inside quotes, which could hide malicious content",
					Severe:     false,
					Category:   CategoryObfuscation,
					Confidence: 0.65,
					Suggestion: "Review the content inside quotes for hidden commands",
				}
			}
		}
	}
	return nil
}

func checkCommentQuoteDesync(command string) *SecurityViolation {
	inSingle := false
	inDouble := false
	for i, r := range command {
		switch r {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble && i > 0 {
				prev := command[i-1]
				if prev != ' ' && prev != '\t' && prev != ';' && prev != '|' && prev != '&' {
					return &SecurityViolation{
						CheckID:    CheckCommentQuoteDesync,
						Name:       "comment_quote_desync",
						Message:    "Command contains a '#' character in an ambiguous position that could cause parsing confusion",
						Severe:     false,
						Category:   CategoryParsing,
						Confidence: 0.6,
						Suggestion: "Add a space before '#' to make comment intent clear, or quote it",
					}
				}
			}
		}
	}

	if inSingle || inDouble {
		return &SecurityViolation{
			CheckID:    CheckCommentQuoteDesync,
			Name:       "comment_quote_desync",
			Message:    "Command has unmatched quotes which could cause parsing confusion",
			Severe:     true,
			Category:   CategoryParsing,
			Confidence: 0.95,
			Suggestion: "Close all open quotes to avoid ambiguous parsing",
		}
	}

	return nil
}

func checkIncompleteCommand(command string) *SecurityViolation {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return nil
	}

	// Check for commands ending with pipe, &&, ||, or semicolon
	for _, suffix := range []string{"|", "&&", "||", ";"} {
		if strings.HasSuffix(trimmed, suffix) {
			return &SecurityViolation{
				CheckID:    CheckIncompleteCommand,
				Name:       "incomplete_command",
				Message:    "Command appears to be incomplete (ends with '" + suffix + "')",
				Severe:     true,
				Category:   CategoryParsing,
				Confidence: 0.95,
				Suggestion: "Remove the trailing operator or complete the command",
			}
		}
	}

	return nil
}

// =============================================================================
// New P1 security checks
// =============================================================================

// parameterExpansionPatterns detect ${...} parameter expansion that can execute code.
// ${var:-default} is benign, but ${var/pattern/replacement}, ${!prefix*},
// ${var:offset:length}, and especially ${var#pattern} can be exploited.
var parameterExpansionPatterns = []struct {
	pattern *regexp.Regexp
	message string
	severe  bool
}{
	// Indirect expansion: ${!var} — can reference arbitrary variables
	{regexp.MustCompile(`\$\{![^}]+\}`), "indirect parameter expansion ${!...}", true},
	// Pattern substitution: ${var/pat/repl} or ${var//pat/repl}
	{regexp.MustCompile(`\$\{[^}]+/[^}]*\}`), "parameter pattern substitution ${var/...}", false},
	// Substring extraction: ${var:offset} or ${var:offset:length}
	{regexp.MustCompile(`\$\{[^}]+:[0-9][^}]*\}`), "parameter substring extraction ${var:n...}", false},
	// Array expansion: ${arr[@]} or ${arr[*]}
	{regexp.MustCompile(`\$\{[^}]+\[[@*]\]\}`), "array expansion ${arr[@]}", false},
	// ${var^} / ${var,} case modification (bash 4+)
	{regexp.MustCompile(`\$\{[^}]+[,^]\}`), "case modification expansion", false},
}

func checkParameterExpansion(command string) *SecurityViolation {
	for _, p := range parameterExpansionPatterns {
		if p.pattern.MatchString(command) {
			return &SecurityViolation{
				CheckID:    CheckParameterExpansion,
				Name:       "parameter_expansion",
				Message:    "Command contains " + p.message,
				Severe:     p.severe,
				Category:   CategoryInjection,
				Confidence: 0.8,
				Suggestion: "Avoid dynamic parameter expansion in commands; use literal values instead",
			}
		}
	}
	return nil
}

// argumentInjectionPatterns detect argument injection attacks where
// attacker-controlled data is interpreted as flags/options.
var argumentInjectionPatterns = []struct {
	pattern *regexp.Regexp
	message string
}{
	// Double-dash option termination followed by suspicious patterns
	// e.g., "git checkout -- -" or crafted filenames starting with --
	{regexp.MustCompile(`\s--[a-z]+=\$`), "option injection with variable value (--opt=$var)"},
	// Commands where -e (execute) flag could enable code execution
	{regexp.MustCompile(`\bsed\s+-[^;]*e\s*'[^']*'`), "sed -e with command execution"},
	{regexp.MustCompile(`\bperl\s+-[^;]*e\s`), "perl -e with code execution"},
	{regexp.MustCompile(`\bruby\s+-[^;]*e\s`), "ruby -e with code execution"},
	// awk with system() or pipe
	{regexp.MustCompile(`\bawk\s+'[^']*system\s*\(`), "awk with system() call"},
	{regexp.MustCompile(`\bawk\s+'[^']*\|\s*getline`), "awk with pipe to getline"},
	// find -exec which can execute arbitrary commands
	{regexp.MustCompile(`\bfind\s+.*-exec\s`), "find -exec with command execution"},
	{regexp.MustCompile(`\bfind\s+.*-execdir\s`), "find -execdir with command execution"},
	// xargs executing commands
	{regexp.MustCompile(`\bxargs\s+.*\b(rm|mv|chmod|chown|dd|mkfs)\b`), "xargs executing dangerous command"},
}

func checkArgumentInjection(command string) *SecurityViolation {
	for _, p := range argumentInjectionPatterns {
		if p.pattern.MatchString(command) {
			return &SecurityViolation{
				CheckID:    CheckArgumentInjection,
				Name:       "argument_injection",
				Message:    "Command contains " + p.message,
				Severe:     true,
				Category:   CategoryInjection,
				Confidence: 0.85,
				Suggestion: "Review the command for unintended code execution through arguments",
			}
		}
	}
	return nil
}

// networkExfiltrationPatterns detect commands that could exfiltrate data over the network.
var networkExfiltrationPatterns = []struct {
	pattern *regexp.Regexp
	message string
}{
	// curl/wget with data upload
	{regexp.MustCompile(`\bcurl\s+.*(-d|--data|--data-raw|--data-binary|--data-urlencode|-F|--form)\s`), "curl with data upload"},
	{regexp.MustCompile(`\bcurl\s+.*-T\s`), "curl with file upload (-T)"},
	{regexp.MustCompile(`\bcurl\s+.*--upload-file\s`), "curl with file upload (--upload-file)"},
	{regexp.MustCompile(`\bwget\s+.*--post-data\s`), "wget with POST data"},
	{regexp.MustCompile(`\bwget\s+.*--post-file\s`), "wget with file POST"},
	// nc/netcat/ncat sending data
	{regexp.MustCompile(`\b(nc|ncat|netcat)\s`), "netcat connection (potential data exfiltration)"},
	// scp/rsync to remote
	{regexp.MustCompile(`\bscp\s+[^@]*\s+\S+@\S+:`), "scp to remote host"},
	{regexp.MustCompile(`\brsync\s+.*\S+@\S+:`), "rsync to remote host"},
	// DNS exfiltration via dig/nslookup with crafted queries
	{regexp.MustCompile(`\bdig\s+\S*\$`), "dig with variable in query (potential DNS exfiltration)"},
	// /dev/tcp or /dev/udp bash network access
	{regexp.MustCompile(`/dev/(tcp|udp)/`), "/dev/tcp or /dev/udp network access"},
}

func checkNetworkExfiltration(command string) *SecurityViolation {
	for _, p := range networkExfiltrationPatterns {
		if p.pattern.MatchString(command) {
			return &SecurityViolation{
				CheckID:    CheckNetworkExfiltration,
				Name:       "network_exfiltration",
				Message:    "Command may exfiltrate data: " + p.message,
				Severe:     true,
				Category:   CategoryExfiltration,
				Confidence: 0.75,
				Suggestion: "Verify the command is not sending sensitive data to an external host",
			}
		}
	}
	return nil
}

// encodingObfuscationPatterns detect commands that use encoding/decoding
// to hide their true intent.
var encodingObfuscationPatterns = []struct {
	pattern *regexp.Regexp
	message string
}{
	// base64 decoding piped to shell
	{regexp.MustCompile(`base64\s+(-d|--decode)\s*\|`), "base64 decode piped to another command"},
	{regexp.MustCompile(`\|\s*base64\s+(-d|--decode)`), "piped to base64 decode"},
	// xxd reverse (hex decode) piped
	{regexp.MustCompile(`xxd\s+-r\s*\|`), "xxd hex decode piped to another command"},
	{regexp.MustCompile(`\|\s*xxd\s+-r`), "piped to xxd hex decode"},
	// python/perl/ruby one-liners that decode and execute
	{regexp.MustCompile(`\bpython[23]?\s+-c\s+['"].*\b(exec|eval|compile|__import__)\b`), "python -c with dynamic execution"},
	{regexp.MustCompile(`\bpython[23]?\s+-c\s+['"].*\b(base64|codecs)\b`), "python -c with encoding module"},
	{regexp.MustCompile(`\bperl\s+-e\s+['"].*\b(eval|system|exec)\b`), "perl -e with dynamic execution"},
	{regexp.MustCompile(`\bruby\s+-e\s+['"].*\b(eval|system|exec|` + "`" + `)\b`), "ruby -e with dynamic execution"},
	// printf with format specifiers that produce shell commands
	{regexp.MustCompile(`\bprintf\s+.*\\[0-7]{3}.*\|`), "printf with octal encoding piped"},
	{regexp.MustCompile(`\bprintf\s+.*\\x[0-9a-fA-F].*\|`), "printf with hex encoding piped"},
	// echo -e with escape sequences piped to shell
	{regexp.MustCompile(`\becho\s+-[neE]+\s+.*\\x[0-9a-fA-F].*\|\s*(ba)?sh`), "echo with hex escapes piped to shell"},
}

func checkEncodingObfuscation(command string) *SecurityViolation {
	for _, p := range encodingObfuscationPatterns {
		if p.pattern.MatchString(command) {
			return &SecurityViolation{
				CheckID:    CheckEncodingObfuscation,
				Name:       "encoding_obfuscation",
				Message:    "Command uses encoding to obscure intent: " + p.message,
				Severe:     true,
				Category:   CategoryObfuscation,
				Confidence: 0.85,
				Suggestion: "Decode the payload first to verify what the command actually does",
			}
		}
	}
	return nil
}

// tildeExpansionPattern detects tilde expansion to other users' home directories.
// ~root, ~admin, etc. can be used to access sensitive paths.
// Normal ~ (current user) is safe.
var tildeExpansionPattern = regexp.MustCompile(`~[a-zA-Z][a-zA-Z0-9_-]*(/|$|\s)`)

func checkTildeExpansion(command string) *SecurityViolation {
	if tildeExpansionPattern.MatchString(command) {
		// Allow common safe patterns: ~/ is just the current user's home
		// We specifically look for ~username patterns
		match := tildeExpansionPattern.FindString(command)
		// Extract the username portion
		username := strings.TrimLeft(match, "~")
		username = strings.TrimRight(username, "/ \t\n")

		// Known sensitive user accounts
		sensitiveUsers := map[string]bool{
			"root": true, "admin": true, "nobody": true,
			"www-data": true, "daemon": true, "bin": true,
			"sys": true, "mail": true, "proxy": true,
		}
		if sensitiveUsers[username] {
			return &SecurityViolation{
				CheckID:    CheckTildeExpansion,
				Name:       "tilde_expansion",
				Message:    "Command accesses another user's home directory via ~" + username,
				Severe:     true,
				Category:   CategoryEscalation,
				Confidence: 0.9,
				Suggestion: "Avoid accessing other users' home directories; use explicit paths with proper permissions",
			}
		}
		return &SecurityViolation{
			CheckID:    CheckTildeExpansion,
			Name:       "tilde_expansion",
			Message:    "Command uses tilde expansion for user ~" + username,
			Severe:     false,
			Category:   CategoryFileSystem,
			Confidence: 0.6,
			Suggestion: "Verify the target user's home directory access is intended",
		}
	}
	return nil
}

// symlinkAttackPatterns detect commands that create or manipulate symlinks
// pointing to sensitive locations.
var symlinkAttackPatterns = []struct {
	pattern *regexp.Regexp
	message string
}{
	// ln -s to sensitive locations
	{regexp.MustCompile(`\bln\s+(-[sfnv]*\s+)*(-s\s+|-sf\s+).*(/etc/|/root/|/boot/|/dev/|~/.ssh)`), "symlink to sensitive system directory"},
	{regexp.MustCompile(`\bln\s+(-[sfnv]*\s+)*(-s\s+|-sf\s+).*(passwd|shadow|sudoers|authorized_keys|id_rsa)`), "symlink to sensitive file"},
	// cp -s (symbolic link) to sensitive locations
	{regexp.MustCompile(`\bcp\s+(-[a-zA-Z]*s[a-zA-Z]*\s+).*(/etc/|/root/|~/.ssh)`), "symbolic copy to sensitive directory"},
}

func checkSymlinkAttack(command string) *SecurityViolation {
	for _, p := range symlinkAttackPatterns {
		if p.pattern.MatchString(command) {
			return &SecurityViolation{
				CheckID:    CheckSymlinkAttack,
				Name:       "symlink_attack",
				Message:    "Command creates " + p.message,
				Severe:     true,
				Category:   CategoryFileSystem,
				Confidence: 0.85,
				Suggestion: "Avoid creating symlinks to sensitive system files or directories",
			}
		}
	}
	return nil
}

// writeProxyPatterns detect commands that act as write proxies —
// commands that aren't obviously "write" commands but can modify files.
var writeProxyPatterns = []struct {
	pattern *regexp.Regexp
	message string
	severe  bool
}{
	// tee writing to files (unless it's /dev/null)
	{regexp.MustCompile(`\btee\s+(-[ai]\s+)*(/etc/|/root/|/boot/|~/.ssh)`), "tee writing to sensitive path", true},
	{regexp.MustCompile(`\btee\s+(-[ai]\s+)*\S+\.(sh|bash|py|rb|pl|php|js)\b`), "tee writing to script file", true},
	// dd writing to block devices or sensitive paths
	{regexp.MustCompile(`\bdd\s+.*of=/dev/`), "dd writing to device", true},
	{regexp.MustCompile(`\bdd\s+.*of=/etc/`), "dd writing to /etc/", true},
	// install command (copies with permission setting)
	{regexp.MustCompile(`\binstall\s+.*-m\s*[0-7]*7[0-7]*\s`), "install with world-writable permissions", true},
	// script command (records terminal session to file)
	{regexp.MustCompile(`\bscript\s+(-[a-zA-Z]\s+)*\S`), "script command recording terminal to file", false},
	// patch applying changes to files
	{regexp.MustCompile(`\bpatch\s+.*<\s`), "patch applying changes from input", false},
	{regexp.MustCompile(`\bpatch\s+-[a-zA-Z]*p\d`), "patch applying changes to files", false},
}

func checkWriteProxy(command string) *SecurityViolation {
	for _, p := range writeProxyPatterns {
		if p.pattern.MatchString(command) {
			return &SecurityViolation{
				CheckID:    CheckWriteProxy,
				Name:       "write_proxy",
				Message:    "Command uses a write proxy: " + p.message,
				Severe:     p.severe,
				Category:   CategoryFileSystem,
				Confidence: 0.8,
				Suggestion: "Review the target path and permissions of this write operation",
			}
		}
	}
	return nil
}
