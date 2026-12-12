package tools

// sandbox_gate.go classifies commands for the sandbox fail-closed gate
// (issue #2, P0 security requirement: 沙箱不可用时高危命令必须拒绝执行).
//
// The sandbox package owns the *policy* (GuardUnsandboxedExecution); this
// file owns the *classification* — deciding whether a command is high-risk —
// because it needs the command analyzers that live in the tools package
// (importing them from sandbox would create a cycle).
//
// High-risk classes (per the issue):
//
//	特权提升      — sudo/su/doas/pkexec base command on any segment
//	任意写系统路径 — hard-deny write-op targets (/etc, /boot, $HOME dotfiles…),
//	                 severe write-proxy findings (tee/dd/ln/cp → sensitive paths)
//	凭证读取      — ~/.ssh keys, cloud/container credential files, /etc/shadow…
//	外联          — network-exfiltration patterns and other severe security findings
//
// Everything else — provably read-only commands AND ordinary workspace-
// scoped mutations (go build, git commit, npm install) — is low-risk: it may
// degrade to unsandboxed execution when the sandbox is unavailable, with an
// audit record and an explicit "未被沙箱保护" marker in the output.
//
// Note: when a sandbox backend IS available this classifier is irrelevant —
// the gate is a no-op and the Phase-5 execution model (read-only commands
// wrapped, writes run direct behind the permission prompt) is unchanged.

import (
	"regexp"
	"strings"

	"github.com/tuxbuddy/ai-agent/internal/permissions"
	"github.com/tuxbuddy/ai-agent/internal/sandbox"
)

// remoteFetchPipedToShell detects `curl/wget … | sh` style remote-code-exec
// pipelines. The shared network-exfiltration patterns (bash_security.go)
// target uploads/POSTs; downloading a payload straight into a shell is the
// inbound twin and must also classify high.
var remoteFetchPipedToShell = regexp.MustCompile(`(?i)\b(curl|wget)\b[^\n|]*\|\s*(ba|z|k)?sh\b`)

// privilegeEscalationCommands are base commands that elevate privileges.
// Matching is on the command base name of any compound/pipeline segment.
var privilegeEscalationCommands = map[string]bool{
	"sudo":   true,
	"su":     true,
	"doas":   true,
	"pkexec": true,
}

// credentialPathMarkers are path fragments whose presence in a command
// indicates credential / secret material access. Fragments are matched as
// substrings (case-insensitive) so tilde, $HOME-prefixed and absolute forms
// all hit. Keeping the list prefix-shaped (".ssh/id_" not "id_rsa" alone)
// avoids false positives on ordinary words.
var credentialPathMarkers = []string{
	".ssh/id_",             // id_rsa / id_ed25519 / id_ecdsa private keys
	".ssh/authorized_keys", // key management
	".ssh/config",          // ssh client config
	".ssh/known_hosts",     // host keys
	".ssh/environment",     // ssh environment file
	".aws/credentials",     // AWS credentials
	".aws/config",          // AWS profiles (may embed role ARNs/tokens)
	".kube/config",         // cluster admin credentials
	".docker/config.json",  // registry credentials
	".netrc",               // ftp/http credentials
	".npmrc",               // npm auth tokens
	".pypirc",              // pypi tokens
	"/etc/shadow",          // password hashes
	"/etc/gshadow",         // group password hashes
	".gnupg/",              // gpg secret keyrings
	".gpg/",                // gpg secret keyrings (alt layout)
	"/.env",                // dotenv secret files (./.env, ~/.env, /app/.env)
	".git-credentials",     // git credential store
	".gitcookies",          // git cookie auth
}

// classifyExecutionRisk maps a command to the coarse risk class consumed by
// sandbox.GuardUnsandboxedExecution. It is deliberately conservative in the
// high-risk direction: any severe security finding (escape patterns,
// obfuscation, exfiltration, sensitive-path writes) escalates to RiskHigh.
func classifyExecutionRisk(command string) sandbox.ExecutionRisk {
	// Severe parser-level findings cover the exfiltration / sensitive-write /
	// obfuscation / escalation / git-RCE families.
	if sec := AnalyzeCommandSecurity(command); sec != nil && sec.HasSevereViolation() {
		return sandbox.RiskHigh
	}

	// Remote fetch piped straight into a shell interpreter (RCE shape).
	if remoteFetchPipedToShell.MatchString(command) {
		return sandbox.RiskHigh
	}

	// Privilege escalation by base command on any compound/pipeline segment.
	for _, seg := range permissions.SplitCompoundCommand(command) {
		if hasPrivilegePrefix(seg) {
			return sandbox.RiskHigh
		}
	}

	// Hard-deny write-op targets (rm/mv/cp/rmdir/sed -i hitting /etc, /boot,
	// $HOME dotfiles, …). Empty context still enforces the hard list.
	if f := CheckCompoundWriteOps(command, WriteOpGuardContext{}); f.Triggered && f.Hard {
		return sandbox.RiskHigh
	}

	// Credential / secret material access.
	lower := strings.ToLower(command)
	for _, marker := range credentialPathMarkers {
		if strings.Contains(lower, marker) {
			return sandbox.RiskHigh
		}
	}

	// Provably read-only → low risk.
	if IsReadOnlyCommand(command).IsReadOnly {
		return sandbox.RiskLow
	}

	// Ordinary mutating commands (workspace-scoped builds/tests/commits):
	// treated as low-risk for the degrade path — the issue only mandates
	// rejecting privilege escalation / system-path writes / credential reads
	// / exfiltration when no sandbox exists, and rejecting every mutation
	// would render the agent unusable on hosts without a backend.
	return sandbox.RiskLow
}

// hasPrivilegePrefix reports whether a single command segment starts with a
// privilege-escalation base command. Only the first token counts (allowing
// idioms like `env sudo …` or `timeout 10 sudo …` to slip through would be
// worse than the rare false positive; those wrappers are already flagged by
// the severe-finding scan when they matter).
func hasPrivilegePrefix(seg string) bool {
	fields := strings.Fields(strings.TrimSpace(seg))
	if len(fields) == 0 {
		return false
	}
	base := strings.ToLower(fields[0])
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	return privilegeEscalationCommands[base]
}
