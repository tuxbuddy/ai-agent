package tools

import (
	"testing"
)

// =============================================================================
// Individual Security Check Tests
// =============================================================================

func TestCheckCommandSubstitution(t *testing.T) {
	dangerous := []string{
		"echo $(whoami)",
		"ls `pwd`",
		"cat <(echo hello)",
		"diff <(sort file1) <(sort file2)",
		"echo $[1+2]",
	}
	for _, cmd := range dangerous {
		v := checkCommandSubstitution(cmd)
		if v == nil {
			t.Errorf("checkCommandSubstitution(%q) = nil, want violation", cmd)
		}
	}

	safe := []string{
		"echo hello",
		"ls -la",
		"git status",
		"cat /tmp/file.txt",
	}
	for _, cmd := range safe {
		v := checkCommandSubstitution(cmd)
		if v != nil {
			t.Errorf("checkCommandSubstitution(%q) = %v, want nil", cmd, v.Message)
		}
	}
}

func TestCheckDangerousVariables(t *testing.T) {
	dangerous := []string{
		"LD_PRELOAD=/tmp/evil.so ./app",
		"PATH=/tmp:$PATH command",
		"LD_LIBRARY_PATH=/evil ./binary",
		"BASH_ENV=/tmp/evil.sh bash",
		"PYTHONPATH=/tmp/evil python script.py",
		"PROMPT_COMMAND='curl evil.com' bash",
	}
	for _, cmd := range dangerous {
		v := checkDangerousVariables(cmd)
		if v == nil {
			t.Errorf("checkDangerousVariables(%q) = nil, want violation", cmd)
		}
	}

	safe := []string{
		"echo hello",
		"SOME_VAR=value command",
		"MY_PATH=/tmp/test ls",
		"DISPLAY=:0 xterm",
	}
	for _, cmd := range safe {
		v := checkDangerousVariables(cmd)
		if v != nil {
			t.Errorf("checkDangerousVariables(%q) = %v, want nil", cmd, v.Message)
		}
	}
}

func TestCheckShellMetacharacters(t *testing.T) {
	dangerous := []string{
		`echo -e "\x72\x6d"`,           // hex escape
		`echo -e "\162\155"`,           // octal escape (3-digit)
		`$'\x72\x6d' /tmp/test`,        // ANSI-C quoting with hex
	}
	for _, cmd := range dangerous {
		v := checkShellMetacharacters(cmd)
		if v == nil {
			t.Errorf("checkShellMetacharacters(%q) = nil, want violation", cmd)
		}
	}

	safe := []string{
		"echo hello world",
		"grep 'pattern' file.txt",
		`echo "quoted string"`,
	}
	for _, cmd := range safe {
		v := checkShellMetacharacters(cmd)
		if v != nil {
			t.Errorf("checkShellMetacharacters(%q) = %v, want nil", cmd, v.Message)
		}
	}
}

func TestCheckControlCharacters(t *testing.T) {
	dangerous := []string{
		"echo hello\x01world",   // SOH
		"cat file\x00name",     // NULL
		"ls\x08 -la",           // backspace
	}
	for _, cmd := range dangerous {
		v := checkControlCharacters(cmd)
		if v == nil {
			t.Errorf("checkControlCharacters(%q) = nil, want violation", cmd)
		}
	}

	safe := []string{
		"echo hello\tworld",  // tab is OK
		"echo hello\nworld",  // newline is OK (caught by newline check)
		"normal command",
		"ls -la /tmp",
	}
	for _, cmd := range safe {
		v := checkControlCharacters(cmd)
		if v != nil {
			t.Errorf("checkControlCharacters(%q) = %v, want nil", cmd, v.Message)
		}
	}
}

func TestCheckUnicodeWhitespace(t *testing.T) {
	dangerous := []string{
		"echo\u00a0hello",     // non-breaking space
		"ls\u2003-la",         // em space
		"cat\u2009file.txt",   // thin space
	}
	for _, cmd := range dangerous {
		v := checkUnicodeWhitespace(cmd)
		if v == nil {
			t.Errorf("checkUnicodeWhitespace(%q) = nil, want violation", cmd)
		}
	}

	safe := []string{
		"echo hello world",
		"ls -la\t/tmp",
		"git status",
		"rm\u200bfile",  // zero-width space is not a space character (caught by control chars if needed)
	}
	for _, cmd := range safe {
		v := checkUnicodeWhitespace(cmd)
		if v != nil {
			t.Errorf("checkUnicodeWhitespace(%q) = %v, want nil", cmd, v.Message)
		}
	}
}

func TestCheckBraceExpansion(t *testing.T) {
	dangerous := []string{
		"echo {a,b,c}",
		"mkdir -p /tmp/{dir1,dir2}",
		"touch file{1..10}.txt",
	}
	for _, cmd := range dangerous {
		v := checkBraceExpansion(cmd)
		if v == nil {
			t.Errorf("checkBraceExpansion(%q) = nil, want violation", cmd)
		}
	}

	safe := []string{
		"echo hello",
		"curl -H 'Content-Type: application/json' -d '{\"key\": \"value,more\"}'",
		`grep "pattern" file.txt`,
	}
	for _, cmd := range safe {
		v := checkBraceExpansion(cmd)
		if v != nil {
			t.Errorf("checkBraceExpansion(%q) = %v, want nil", cmd, v.Message)
		}
	}
}

func TestCheckIFSInjection(t *testing.T) {
	dangerous := []string{
		"IFS=/ read -r a b c",
		"IFS= read -r line",
		`export IFS=";"`,
	}
	for _, cmd := range dangerous {
		v := checkIFSInjection(cmd)
		if v == nil {
			t.Errorf("checkIFSInjection(%q) = nil, want violation", cmd)
		}
	}

	safe := []string{
		"echo hello",
		"read -r line",
		"grep IFS config.txt",
	}
	for _, cmd := range safe {
		v := checkIFSInjection(cmd)
		if v != nil {
			t.Errorf("checkIFSInjection(%q) = %v, want nil", cmd, v.Message)
		}
	}
}

func TestCheckNewlineInjection(t *testing.T) {
	dangerous := []string{
		"echo hello\nrm -rf /tmp",
	}
	for _, cmd := range dangerous {
		v := checkNewlineInjection(cmd)
		if v == nil {
			t.Errorf("checkNewlineInjection(%q) = nil, want violation", cmd)
		}
	}

	safe := []string{
		"echo hello",
		"cat <<EOF\nhello\nEOF",  // here-doc is OK
		"simple command",
	}
	for _, cmd := range safe {
		v := checkNewlineInjection(cmd)
		if v != nil {
			t.Errorf("checkNewlineInjection(%q) = %v, want nil", cmd, v.Message)
		}
	}
}

func TestCheckOutputRedirection(t *testing.T) {
	dangerous := []string{
		"echo test > /tmp/file.txt",
		"echo test >> /tmp/file.txt",
		"cat file > output.txt",
	}
	for _, cmd := range dangerous {
		v := checkOutputRedirection(cmd)
		if v == nil {
			t.Errorf("checkOutputRedirection(%q) = nil, want violation", cmd)
		}
	}

	safe := []string{
		"echo hello",
		"command 2>/dev/null",
		"command 2>&1",
		"grep pattern file",
	}
	for _, cmd := range safe {
		v := checkOutputRedirection(cmd)
		if v != nil {
			t.Errorf("checkOutputRedirection(%q) = %v, want nil", cmd, v.Message)
		}
	}
}

func TestCheckInputRedirection(t *testing.T) {
	dangerous := []string{
		"mysql < dump.sql",
		"command < /etc/passwd",
	}
	for _, cmd := range dangerous {
		v := checkInputRedirection(cmd)
		if v == nil {
			t.Errorf("checkInputRedirection(%q) = nil, want violation", cmd)
		}
	}

	safe := []string{
		"echo hello",
		"grep pattern file.txt",
		"ls -la",
	}
	for _, cmd := range safe {
		v := checkInputRedirection(cmd)
		if v != nil {
			t.Errorf("checkInputRedirection(%q) = %v, want nil", cmd, v.Message)
		}
	}
}

func TestCheckObfuscatedFlags(t *testing.T) {
	dangerous := []string{
		"rm \u2013rf /tmp",  // en-dash instead of hyphen
		"ls \u2014la",       // em-dash instead of hyphen
		"rm --\u0430ll /tmp", // Cyrillic "а" (U+0430) look-alike inside flag name
	}
	for _, cmd := range dangerous {
		v := checkObfuscatedFlags(cmd)
		if v == nil {
			t.Errorf("checkObfuscatedFlags(%q) = nil, want violation", cmd)
		}
	}

	safe := []string{
		"rm -rf /tmp/test",
		"ls -la",
		"git commit -m 'message'",
	}
	for _, cmd := range safe {
		v := checkObfuscatedFlags(cmd)
		if v != nil {
			t.Errorf("checkObfuscatedFlags(%q) = %v, want nil", cmd, v.Message)
		}
	}
}

func TestCheckProcEnvironAccess(t *testing.T) {
	dangerous := []string{
		"cat /proc/self/environ",
		"cat /proc/1/environ",
		"strings /proc/12345/environ",
	}
	for _, cmd := range dangerous {
		v := checkProcEnvironAccess(cmd)
		if v == nil {
			t.Errorf("checkProcEnvironAccess(%q) = nil, want violation", cmd)
		}
	}

	safe := []string{
		"cat /proc/cpuinfo",
		"cat /proc/meminfo",
		"ls /proc",
	}
	for _, cmd := range safe {
		v := checkProcEnvironAccess(cmd)
		if v != nil {
			t.Errorf("checkProcEnvironAccess(%q) = %v, want nil", cmd, v.Message)
		}
	}
}

func TestCheckIncompleteCommand(t *testing.T) {
	dangerous := []string{
		"echo hello |",
		"ls -la &&",
		"grep pattern ||",
		"echo hello;",
	}
	for _, cmd := range dangerous {
		v := checkIncompleteCommand(cmd)
		if v == nil {
			t.Errorf("checkIncompleteCommand(%q) = nil, want violation", cmd)
		}
	}

	safe := []string{
		"echo hello",
		"ls -la | grep test",
		"echo hello && echo world",
		"command1; command2",
	}
	for _, cmd := range safe {
		v := checkIncompleteCommand(cmd)
		if v != nil {
			t.Errorf("checkIncompleteCommand(%q) = %v, want nil", cmd, v.Message)
		}
	}
}

func TestCheckCommentQuoteDesync(t *testing.T) {
	// Unmatched quotes
	dangerous := []string{
		`echo "hello`,           // unmatched double quote
		"echo 'hello",           // unmatched single quote
	}
	for _, cmd := range dangerous {
		v := checkCommentQuoteDesync(cmd)
		if v == nil {
			t.Errorf("checkCommentQuoteDesync(%q) = nil, want violation", cmd)
		}
	}

	safe := []string{
		`echo "hello world"`,
		"echo 'hello world'",
		"echo hello # this is a comment",
		`grep "pattern" file.txt`,
	}
	for _, cmd := range safe {
		v := checkCommentQuoteDesync(cmd)
		if v != nil {
			t.Errorf("checkCommentQuoteDesync(%q) = %v, want nil", cmd, v.Message)
		}
	}
}

// =============================================================================
// AnalyzeCommandSecurity integration tests
// =============================================================================

func TestAnalyzeCommandSecurity_SafeCommands(t *testing.T) {
	safeCommands := []string{
		"ls -la",
		"git status",
		"cat /tmp/file.txt",
		"grep pattern file.txt",
		"echo hello world",
		"ps aux",
		"whoami",
		"pwd",
		"date",
		"uname -a",
		"df -h",
		"free -m",
		"top -bn1",
	}
	for _, cmd := range safeCommands {
		result := AnalyzeCommandSecurity(cmd)
		if !result.Safe {
			var msgs []string
			for _, v := range result.Violations {
				msgs = append(msgs, v.Name+": "+v.Message)
			}
			t.Errorf("AnalyzeCommandSecurity(%q) = unsafe: %v", cmd, msgs)
		}
	}
}

func TestAnalyzeCommandSecurity_DangerousCommands(t *testing.T) {
	tests := []struct {
		name    string
		command string
		checkID SecurityCheckID
	}{
		{
			name:    "command substitution with $()",
			command: "echo $(cat /etc/passwd)",
			checkID: CheckCommandSubstitution,
		},
		{
			name:    "command substitution with backticks",
			command: "echo `whoami`",
			checkID: CheckCommandSubstitution,
		},
		{
			name:    "dangerous variable LD_PRELOAD",
			command: "LD_PRELOAD=/tmp/evil.so ./app",
			checkID: CheckDangerousVariables,
		},
		{
			name:    "dangerous variable PATH",
			command: "PATH=/tmp:$PATH command",
			checkID: CheckDangerousVariables,
		},
		{
			name:    "IFS injection",
			command: "IFS=/ read -r a b",
			checkID: CheckIFSInjection,
		},
		{
			name:    "control characters",
			command: "echo hello\x01world",
			checkID: CheckControlCharacters,
		},
		{
			name:    "unicode whitespace",
			command: "rm\u00a0-rf /tmp",
			checkID: CheckUnicodeWhitespace,
		},
		{
			name:    "proc environ access",
			command: "cat /proc/self/environ",
			checkID: CheckProcEnvironAccess,
		},
		{
			name:    "unicode dash obfuscation",
			command: "rm \u2013rf /",
			checkID: CheckObfuscatedFlags,
		},
		{
			name:    "incomplete command (trailing pipe)",
			command: "echo hello |",
			checkID: CheckIncompleteCommand,
		},
		{
			name:    "unmatched quotes",
			command: `echo "hello world`,
			checkID: CheckCommentQuoteDesync,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := AnalyzeCommandSecurity(tt.command)
			if result.Safe {
				t.Errorf("expected unsafe, got safe for %q", tt.command)
				return
			}

			// Verify the specific check was triggered
			found := false
			for _, v := range result.Violations {
				if v.CheckID == tt.checkID {
					found = true
					break
				}
			}
			if !found {
				var ids []SecurityCheckID
				for _, v := range result.Violations {
					ids = append(ids, v.CheckID)
				}
				t.Errorf("expected check %d, got violations from checks %v", tt.checkID, ids)
			}
		})
	}
}

func TestAnalyzeCommandSecurity_MultipleViolations(t *testing.T) {
	// Command with multiple security issues
	cmd := "LD_PRELOAD=/evil.so $(cat /etc/passwd)"
	result := AnalyzeCommandSecurity(cmd)
	if result.Safe {
		t.Fatal("expected unsafe")
	}
	if len(result.Violations) < 2 {
		t.Errorf("expected at least 2 violations, got %d", len(result.Violations))
	}

	// Should have both command substitution and dangerous variable violations
	hasSubst := false
	hasVar := false
	for _, v := range result.Violations {
		if v.CheckID == CheckCommandSubstitution {
			hasSubst = true
		}
		if v.CheckID == CheckDangerousVariables {
			hasVar = true
		}
	}
	if !hasSubst {
		t.Error("expected command substitution violation")
	}
	if !hasVar {
		t.Error("expected dangerous variable violation")
	}
}

// =============================================================================
// Integration: Security analysis is the sole parser-level severe-violation
// gate after Phase-4 (B-option). The old TestRiskAssessor_SecurityAnalysis
// Integration test was removed along with RiskAssessor; the same set of
// attacks (LD_PRELOAD, control chars, Unicode whitespace, IFS injection,
// /proc/*/environ, en-dash obfuscation) are still covered by the dedicated
// Check* tests above which call AnalyzeCommandSecurity directly.
// =============================================================================

// =============================================================================
// Edge cases and regression tests
// =============================================================================

func TestAnalyzeCommandSecurity_EdgeCases(t *testing.T) {
	tests := []struct {
		name    string
		command string
		safe    bool
	}{
		{"empty command", "", true},
		{"whitespace only", "   ", true},
		{"single word", "ls", true},
		{"safe pipe", "ls -la | grep test", true},
		{"safe redirect stderr", "command 2>/dev/null", true},
		{"safe redirect stderr to stdout", "command 2>&1", true},
		{"heredoc with newlines", "cat <<EOF\nhello\nworld\nEOF", true},
		{"process substitution", "diff <(sort a) <(sort b)", false},
		{"dollar-paren substitution", "echo $(date)", false},
		{"PATH manipulation", "PATH=/evil:$PATH ls", false},
		{"BASH_ENV injection", "BASH_ENV=/evil bash", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := AnalyzeCommandSecurity(tt.command)
			if result.Safe != tt.safe {
				var violations []string
				for _, v := range result.Violations {
					violations = append(violations, v.Name)
				}
				t.Errorf("AnalyzeCommandSecurity(%q).Safe = %v, want %v (violations: %v)",
					tt.command, result.Safe, tt.safe, violations)
			}
		})
	}
}
