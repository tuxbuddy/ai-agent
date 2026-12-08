package tools

// readonly_validator.go implements per-flag read-only command validation.
//
// Goal: instead of a coarse "whole command name whitelist" (safeReadOnlyCommands),
// this validator walks each command segment, inspects its flags, and returns
// true only when EVERY flag is provably read-only. An unknown flag, a known
// "write" flag, or an unknown subcommand all cause the check to fail closed.
//
// This is the read-only side of the new security pipeline:
//
//	   Phase 1 (parse-level hard block)  -> bash_security.go (already exists)
//	   Phase 2 (readonly fast-path)      -> THIS FILE
//	   Phase 3 (user rule engine)        -> internal/permissions.RuleEngine
//	   Phase 4 (sandbox auto-allow)      -> bash_permissions.go
//	   Phase 5 (default ask)             -> bash_permissions.go
//
// The validator is intentionally conservative: returning true means
// "I am confident this has no side effects". Any doubt → return false.

import (
	"path/filepath"
	"strings"
)

// ReadOnlyResult captures the outcome of a read-only check.
type ReadOnlyResult struct {
	// IsReadOnly is true only when every segment of the command is
	// determined to be read-only.
	IsReadOnly bool
	// Reason is a short human-readable explanation, useful for audit logs
	// and for UI rendering when the check fails.
	Reason string
}

// readOnlyRule describes how to validate a single command (e.g. "find", "ls").
//
// The contract:
//   - If the flag appears in ReadOnlyFlags (including value-taking ones), it is allowed.
//   - If the flag appears in BlockFlags, the command is immediately rejected.
//   - If the flag is unknown AND AllowUnknownFlags is false, the command is rejected.
//   - If Subcommands is non-nil, the first positional arg must be a read-only subcommand.
//   - If ExtraValidator is set, it is called last; a non-empty return value is
//     treated as the rejection reason.
type readOnlyRule struct {
	// Command is the base command name (e.g. "find").
	Command string
	// ReadOnlyFlags lists flags that do not mutate state. Short/long forms both allowed.
	// Values: map[flag] -> takesValue. true = consumes the next token as its value.
	ReadOnlyFlags map[string]bool
	// BlockFlags maps a forbidden flag to a short reason string.
	BlockFlags map[string]string
	// AllowUnknownFlags, if true, treats unknown flags as read-only. Use only
	// for commands whose flag surface is huge and well-known to be safe (e.g. ls, ps).
	AllowUnknownFlags bool
	// Subcommands, when non-empty, restricts the read-only set to commands
	// whose first non-flag argument is one of these subcommands.
	Subcommands map[string]bool
	// AllowPositional, if true, allows non-flag positional arguments (e.g. file paths).
	// This is the common case (ls /etc, cat /tmp/foo). Set to false for commands
	// where a positional arg turns the command into a write (e.g. `tr` without it).
	AllowPositional bool
	// ExtraValidator is called after per-flag validation with the full argv
	// (excluding the command name itself). Return a non-empty reason to reject.
	ExtraValidator func(args []string) string
}

// readOnlyRules is the central registry of per-command validation rules.
//
// Design note: the list is intentionally smaller than ai-agent's legacy
// safeReadOnlyCommands map. Commands that cannot be validated per-flag
// (npm, docker, make, anything that runs user-supplied code) are deliberately
// absent: they fall through to the rule engine / ask path, which is correct.
var readOnlyRules = map[string]*readOnlyRule{
	// --- Trivial read-only ---
	"true":     {Command: "true", AllowUnknownFlags: true, AllowPositional: true},
	"false":    {Command: "false", AllowUnknownFlags: true, AllowPositional: true},
	"echo":     {Command: "echo", AllowUnknownFlags: true, AllowPositional: true},
	"printf":   {Command: "printf", AllowUnknownFlags: true, AllowPositional: true},
	"yes":      {Command: "yes", AllowUnknownFlags: true, AllowPositional: true},
	"seq":      {Command: "seq", AllowUnknownFlags: true, AllowPositional: true},
	"basename": {Command: "basename", AllowUnknownFlags: true, AllowPositional: true},
	"dirname":  {Command: "dirname", AllowUnknownFlags: true, AllowPositional: true},
	"realpath": {Command: "realpath", AllowUnknownFlags: true, AllowPositional: true},
	"readlink": {Command: "readlink", AllowUnknownFlags: true, AllowPositional: true},

	// --- File listing / content display ---
	"ls":        {Command: "ls", AllowUnknownFlags: true, AllowPositional: true},
	"dir":       {Command: "dir", AllowUnknownFlags: true, AllowPositional: true},
	"ll":        {Command: "ll", AllowUnknownFlags: true, AllowPositional: true},
	"la":        {Command: "la", AllowUnknownFlags: true, AllowPositional: true},
	"tree":      {Command: "tree", AllowUnknownFlags: true, AllowPositional: true},
	"cat":       {Command: "cat", AllowUnknownFlags: true, AllowPositional: true},
	"head":      {Command: "head", AllowUnknownFlags: true, AllowPositional: true},
	"tail":      {Command: "tail", AllowUnknownFlags: true, AllowPositional: true},
	"less":      {Command: "less", AllowUnknownFlags: true, AllowPositional: true},
	"more":      {Command: "more", AllowUnknownFlags: true, AllowPositional: true},
	"file":      {Command: "file", AllowUnknownFlags: true, AllowPositional: true},
	"stat":      {Command: "stat", AllowUnknownFlags: true, AllowPositional: true},
	"wc":        {Command: "wc", AllowUnknownFlags: true, AllowPositional: true},
	"du":        {Command: "du", AllowUnknownFlags: true, AllowPositional: true},
	"df":        {Command: "df", AllowUnknownFlags: true, AllowPositional: true},
	"md5sum":    {Command: "md5sum", AllowUnknownFlags: true, AllowPositional: true},
	"sha1sum":   {Command: "sha1sum", AllowUnknownFlags: true, AllowPositional: true},
	"sha256sum": {Command: "sha256sum", AllowUnknownFlags: true, AllowPositional: true},
	"b2sum":     {Command: "b2sum", AllowUnknownFlags: true, AllowPositional: true},
	"cksum":     {Command: "cksum", AllowUnknownFlags: true, AllowPositional: true},

	// --- Pure text filters (consume stdin / read files, write to stdout only) ---
	"nl":       {Command: "nl", AllowUnknownFlags: true, AllowPositional: true},
	"tac":      {Command: "tac", AllowUnknownFlags: true, AllowPositional: true},
	"rev":      {Command: "rev", AllowUnknownFlags: true, AllowPositional: true},
	"fmt":      {Command: "fmt", AllowUnknownFlags: true, AllowPositional: true},
	"fold":     {Command: "fold", AllowUnknownFlags: true, AllowPositional: true},
	"column":   {Command: "column", AllowUnknownFlags: true, AllowPositional: true},
	"expand":   {Command: "expand", AllowUnknownFlags: true, AllowPositional: true},
	"unexpand": {Command: "unexpand", AllowUnknownFlags: true, AllowPositional: true},
	"tr":       {Command: "tr", AllowUnknownFlags: true, AllowPositional: true},
	"od":       {Command: "od", AllowUnknownFlags: true, AllowPositional: true},
	"xxd":      {Command: "xxd", AllowUnknownFlags: true, AllowPositional: true, BlockFlags: map[string]string{"-r": "reverse (binary write)"}},
	"hexdump":  {Command: "hexdump", AllowUnknownFlags: true, AllowPositional: true},
	"strings":  {Command: "strings", AllowUnknownFlags: true, AllowPositional: true},

	// --- Environment / identity queries ---
	"pwd":      {Command: "pwd", AllowUnknownFlags: true, AllowPositional: true},
	"whoami":   {Command: "whoami", AllowUnknownFlags: true, AllowPositional: true},
	"id":       {Command: "id", AllowUnknownFlags: true, AllowPositional: true},
	"hostname": {Command: "hostname", AllowUnknownFlags: false, AllowPositional: false}, // hostname <name> SETS it
	"uname":    {Command: "uname", AllowUnknownFlags: true, AllowPositional: false},
	"arch":     {Command: "arch", AllowUnknownFlags: true, AllowPositional: false},
	"date":     {Command: "date", AllowUnknownFlags: false, AllowPositional: true, BlockFlags: map[string]string{"-s": "sets system clock", "--set": "sets system clock"}},
	"uptime":   {Command: "uptime", AllowUnknownFlags: true, AllowPositional: false},
	"env":      {Command: "env", AllowUnknownFlags: true, AllowPositional: true}, // `env FOO=bar cmd` still harmless when cmd itself is checked separately; but we default allow since our callsite is the full compound
	"printenv": {Command: "printenv", AllowUnknownFlags: true, AllowPositional: true},
	"locale":   {Command: "locale", AllowUnknownFlags: true, AllowPositional: true},
	"which":    {Command: "which", AllowUnknownFlags: true, AllowPositional: true},
	"whereis":  {Command: "whereis", AllowUnknownFlags: true, AllowPositional: true},
	"type":     {Command: "type", AllowUnknownFlags: true, AllowPositional: true},
	"command":  {Command: "command", AllowUnknownFlags: true, AllowPositional: true},
	"man":      {Command: "man", AllowUnknownFlags: true, AllowPositional: true},
	"info":     {Command: "info", AllowUnknownFlags: true, AllowPositional: true},
	"help":     {Command: "help", AllowUnknownFlags: true, AllowPositional: true},

	// --- Process / system info ---
	"ps":     {Command: "ps", AllowUnknownFlags: true, AllowPositional: true},
	"top":    {Command: "top", AllowUnknownFlags: true, AllowPositional: true},
	"htop":   {Command: "htop", AllowUnknownFlags: true, AllowPositional: true},
	"free":   {Command: "free", AllowUnknownFlags: true, AllowPositional: false},
	"vmstat": {Command: "vmstat", AllowUnknownFlags: true, AllowPositional: true},
	"lscpu":  {Command: "lscpu", AllowUnknownFlags: true, AllowPositional: false},
	"lsblk":  {Command: "lsblk", AllowUnknownFlags: true, AllowPositional: true},
	"lspci":  {Command: "lspci", AllowUnknownFlags: true, AllowPositional: true},
	"lsusb":  {Command: "lsusb", AllowUnknownFlags: true, AllowPositional: true},
	"lsof":   {Command: "lsof", AllowUnknownFlags: true, AllowPositional: true},

	// --- Network query (read-only, no write/send) ---
	"ip": {Command: "ip", AllowUnknownFlags: true, AllowPositional: true,
		Subcommands: map[string]bool{
			"addr": true, "address": true, "a": true, "link": true, "l": true,
			"route": true, "r": true, "neigh": true, "n": true, "rule": true,
			"maddr": true, "mroute": true, "tunnel": true, "tuntap": true, "xfrm": true,
			"netns": true, "monitor": true, "help": true, "-help": true, "--help": true,
		}},
	"ifconfig": {Command: "ifconfig", AllowUnknownFlags: true, AllowPositional: false},
	"netstat":  {Command: "netstat", AllowUnknownFlags: true, AllowPositional: true},
	"ss":       {Command: "ss", AllowUnknownFlags: true, AllowPositional: true},
	"dig":      {Command: "dig", AllowUnknownFlags: true, AllowPositional: true},
	"host":     {Command: "host", AllowUnknownFlags: true, AllowPositional: true},
	"nslookup": {Command: "nslookup", AllowUnknownFlags: true, AllowPositional: true},

	// --- Searching / filtering ---
	"grep":  {Command: "grep", AllowUnknownFlags: true, AllowPositional: true},
	"egrep": {Command: "egrep", AllowUnknownFlags: true, AllowPositional: true},
	"fgrep": {Command: "fgrep", AllowUnknownFlags: true, AllowPositional: true},
	"rg":    {Command: "rg", AllowUnknownFlags: true, AllowPositional: true},
	"ag":    {Command: "ag", AllowUnknownFlags: true, AllowPositional: true},
	"fd":    {Command: "fd", AllowUnknownFlags: true, AllowPositional: true},
	"sort":  {Command: "sort", AllowUnknownFlags: true, AllowPositional: true},
	"uniq":  {Command: "uniq", AllowUnknownFlags: true, AllowPositional: true},
	"cut":   {Command: "cut", AllowUnknownFlags: true, AllowPositional: true},
	"paste": {Command: "paste", AllowUnknownFlags: true, AllowPositional: true},
	"comm":  {Command: "comm", AllowUnknownFlags: true, AllowPositional: true},
	"diff":  {Command: "diff", AllowUnknownFlags: true, AllowPositional: true},
	"cmp":   {Command: "cmp", AllowUnknownFlags: true, AllowPositional: true},
	"jq":    {Command: "jq", AllowUnknownFlags: true, AllowPositional: true},
	"yq":    {Command: "yq", AllowUnknownFlags: true, AllowPositional: true},

	// --- find: the classic footgun; require per-flag check ---
	"find": {
		Command:           "find",
		AllowUnknownFlags: true, // find has dozens of predicates; accept most as read-only
		AllowPositional:   true,
		BlockFlags: map[string]string{
			"-exec":    "executes arbitrary command",
			"-execdir": "executes arbitrary command",
			"-ok":      "executes arbitrary command",
			"-okdir":   "executes arbitrary command",
			"-delete":  "deletes matched files",
			"-fprint":  "writes to arbitrary file",
			"-fprint0": "writes to arbitrary file",
			"-fprintf": "writes to arbitrary file",
			"-fls":     "writes to arbitrary file",
		},
	},

	// --- xargs: always writes because it invokes another command ---
	// Not in readOnlyRules: falls through to ask path.

	// --- sed: only block explicit in-place or execution flags ---
	"sed": {
		Command:           "sed",
		AllowUnknownFlags: true,
		AllowPositional:   true,
		BlockFlags: map[string]string{
			"-i":           "edits files in place",
			"--in-place":   "edits files in place",
			"-e":           "disallowed: inline scripts may contain write commands",
			"--expression": "disallowed: inline scripts may contain write commands",
			"-f":           "disallowed: external scripts may contain write commands",
			"--file":       "disallowed: external scripts may contain write commands",
		},
		ExtraValidator: validateSedArgs,
	},

	// --- awk: block any form that can invoke system() ---
	"awk": {
		Command:           "awk",
		AllowUnknownFlags: true,
		AllowPositional:   true,
		ExtraValidator:    validateAwkArgs,
	},
	"gawk": {
		Command:           "gawk",
		AllowUnknownFlags: true,
		AllowPositional:   true,
		ExtraValidator:    validateAwkArgs,
	},
	"mawk": {
		Command:           "mawk",
		AllowUnknownFlags: true,
		AllowPositional:   true,
		ExtraValidator:    validateAwkArgs,
	},

	// --- tar / zip: only allow list/extract-no-action style; we DO NOT mark tar as read-only by default ---
	// They are deliberately omitted from readOnlyRules.

	// --- git: only list read-only subcommands ---
	"git": {
		Command:           "git",
		AllowUnknownFlags: true,
		AllowPositional:   true,
		Subcommands: map[string]bool{
			"status": true, "log": true, "show": true, "diff": true, "blame": true,
			"branch": true, "tag": true, "describe": true, "rev-parse": true,
			"ls-files": true, "ls-tree": true, "shortlog": true, "remote": true,
			"config": true, // config reads; we rely on BlockFlags to block --global writes
			"help":   true, "version": true, "reflog": true, "cat-file": true,
			"show-ref": true, "symbolic-ref": true, "rev-list": true,
			"for-each-ref": true, "name-rev": true, "ls-remote": true,
			"grep": true, "var": true, "whatchanged": true,
		},
		ExtraValidator: validateGitArgs,
	},

	// --- openssl: very wide; only a few subcommands are safe ---
	"openssl": {
		Command:           "openssl",
		AllowUnknownFlags: true,
		AllowPositional:   true,
		Subcommands: map[string]bool{
			"version": true, "list": true, "help": true, "ciphers": true, "errstr": true,
			// Inspection-style subcommands
			"x509": true, "asn1parse": true, "md5": true, "sha1": true, "sha256": true,
			"sha512": true, "dgst": true, "base64": true, "rand": true,
		},
	},

	// --- Language / runtime version probes (pure read-only subcommands) ---
	"go": {
		Command:           "go",
		AllowUnknownFlags: true,
		AllowPositional:   true,
		Subcommands: map[string]bool{
			"version": true, "env": true, "help": true, "doc": true, "list": true,
			"vet": true, // vet is static analysis, no side-effects
			"fmt": true, // fmt may rewrite; we deny below via ExtraValidator
		},
		ExtraValidator: validateGoArgs,
	},
	"python":  {Command: "python", AllowUnknownFlags: false, AllowPositional: false, ReadOnlyFlags: map[string]bool{"-V": false, "--version": false, "-h": false, "--help": false, "-VV": false}},
	"python2": {Command: "python2", AllowUnknownFlags: false, AllowPositional: false, ReadOnlyFlags: map[string]bool{"-V": false, "--version": false, "-h": false, "--help": false}},
	"python3": {Command: "python3", AllowUnknownFlags: false, AllowPositional: false, ReadOnlyFlags: map[string]bool{"-V": false, "--version": false, "-h": false, "--help": false, "-VV": false}},
	"node":    {Command: "node", AllowUnknownFlags: false, AllowPositional: false, ReadOnlyFlags: map[string]bool{"-v": false, "--version": false, "-h": false, "--help": false}},
	"npm": {
		Command:           "npm",
		AllowUnknownFlags: true,
		AllowPositional:   true,
		Subcommands: map[string]bool{
			"--version": true, "-v": true, "version": true, "help": true,
			"view": true, "info": true, "show": true, "search": true, "list": true, "ls": true,
			"outdated": true, "config": true, // `npm config get` is read; set is write but we don't block — follow-up
		},
		ExtraValidator: validateNpmArgs,
	},
	"yarn": {Command: "yarn", AllowUnknownFlags: true, AllowPositional: true, Subcommands: map[string]bool{"--version": true, "-v": true, "version": true, "help": true, "info": true, "list": true, "why": true}},
	"pnpm": {Command: "pnpm", AllowUnknownFlags: true, AllowPositional: true, Subcommands: map[string]bool{"--version": true, "-v": true, "version": true, "help": true, "list": true, "ls": true, "why": true, "view": true, "outdated": true}},

	// --- Container / k8s query tooling ---
	"docker": {
		Command:           "docker",
		AllowUnknownFlags: true,
		AllowPositional:   true,
		Subcommands: map[string]bool{
			"version": true, "info": true, "ps": true, "images": true, "image": true,
			"inspect": true, "logs": true, "top": true, "stats": true, "events": true,
			"history": true, "port": true, "diff": true,
			"network": true, "volume": true, "node": true, "service": true, "stack": true,
			"container": true, "system": true, "context": true, "manifest": true,
			"help": true, "--help": true,
		},
		ExtraValidator: validateDockerArgs,
	},
	"kubectl": {
		Command:           "kubectl",
		AllowUnknownFlags: true,
		AllowPositional:   true,
		Subcommands: map[string]bool{
			"get": true, "describe": true, "logs": true, "top": true, "explain": true,
			"api-resources": true, "api-versions": true, "cluster-info": true,
			"config":  true, // `kubectl config view` is read; set-* are writes — follow-up hardening
			"version": true, "help": true, "auth": true, "diff": true,
		},
		ExtraValidator: validateKubectlArgs,
	},
	"helm": {Command: "helm", AllowUnknownFlags: true, AllowPositional: true, Subcommands: map[string]bool{"version": true, "help": true, "list": true, "ls": true, "get": true, "history": true, "search": true, "show": true, "status": true, "env": true, "repo": true}},
	"gh": {
		Command:           "gh",
		AllowUnknownFlags: true,
		AllowPositional:   true,
		Subcommands: map[string]bool{
			"--version": true, "version": true, "help": true,
			"repo": true, "pr": true, "issue": true, "api": true, "search": true,
			"release": true, "run": true, "workflow": true, "auth": true,
		},
		ExtraValidator: validateGhArgs,
	},
}

// validateGoArgs allows only demonstrably read-only Go subcommands.
// `go fmt`, `go mod tidy` etc. are writes; we deny `go fmt` explicitly.
func validateGoArgs(args []string) string {
	if len(args) == 0 {
		return ""
	}
	sub := args[0]
	if sub == "fmt" {
		return "go fmt rewrites files"
	}
	if sub == "env" {
		// `go env -w` writes to env; `go env` alone / with names is read.
		for _, a := range args[1:] {
			if a == "-w" || a == "-u" {
				return "go env -w/-u modifies environment file"
			}
		}
	}
	if sub == "list" {
		// `go list -m -u -mod=mod` etc. may trigger module downloads — still
		// read-only for the filesystem in most cases, but reject explicit
		// network-mutating flags.
		for _, a := range args[1:] {
			if a == "-download" {
				return "go list -download modifies module cache"
			}
		}
	}
	return ""
}

// validateNpmArgs: the `config` subcommand is read-only only for `get`, `ls`, `list`.
func validateNpmArgs(args []string) string {
	if len(args) >= 2 && args[0] == "config" {
		switch args[1] {
		case "get", "list", "ls":
			return ""
		default:
			return "npm config " + args[1] + " may mutate config"
		}
	}
	return ""
}

// validateDockerArgs: several subcommands are read-only *unless* specific
// write verbs appear as the second token (e.g. `docker network create`).
func validateDockerArgs(args []string) string {
	if len(args) < 2 {
		return ""
	}
	// For the container-management subcommands, only list-style verbs are read.
	writeVerbs := map[string]bool{
		"create": true, "rm": true, "remove": true, "prune": true, "update": true,
		"kill": true, "start": true, "stop": true, "restart": true, "pause": true,
		"unpause": true, "rename": true, "tag": true, "push": true, "pull": true,
		"save": true, "load": true, "import": true, "export": true, "commit": true,
		"build": true, "run": true, "exec": true, "cp": true, "attach": true,
	}
	switch args[0] {
	case "network", "volume", "image", "container", "system", "node", "service",
		"stack", "manifest", "context", "config":
		if writeVerbs[args[1]] {
			return "docker " + args[0] + " " + args[1] + " is a write operation"
		}
	}
	return ""
}

// validateKubectlArgs: `kubectl config` allows only view/get-contexts/current-context.
func validateKubectlArgs(args []string) string {
	if len(args) >= 2 && args[0] == "config" {
		switch args[1] {
		case "view", "get-contexts", "current-context", "get-clusters", "get-users":
			return ""
		default:
			return "kubectl config " + args[1] + " mutates kubeconfig"
		}
	}
	// `kubectl auth can-i` is read; `auth reconcile` is write.
	if len(args) >= 2 && args[0] == "auth" {
		if args[1] == "can-i" || args[1] == "whoami" {
			return ""
		}
		return "kubectl auth " + args[1] + " may be a write"
	}
	return ""
}

// validateGhArgs: narrow each subcommand to its list/view verbs.
func validateGhArgs(args []string) string {
	if len(args) < 2 {
		return ""
	}
	readVerbs := map[string]bool{
		"list": true, "view": true, "status": true, "ls": true, "get": true,
		"diff": true, "checks": true, "--help": true, "-h": true, "help": true,
	}
	switch args[0] {
	case "pr", "issue", "release", "run", "workflow", "repo":
		if !readVerbs[args[1]] {
			return "gh " + args[0] + " " + args[1] + " is not a known read-only verb"
		}
	case "auth":
		if args[1] != "status" {
			return "gh auth " + args[1] + " may modify credentials"
		}
	case "api":
		// `gh api` is a raw REST call; only GET is safe.
		for _, a := range args[1:] {
			if a == "-X" || a == "--method" {
				// The next arg is the method; if it's not GET, reject.
				// Simplify: reject any explicit method flag — forces GET default.
				return "gh api with explicit method may be a write"
			}
		}
	}
	return ""
}

// validateSedArgs enforces that only bare "sed PATTERN [file...]" forms pass.
// Since -e/-f/--expression/--file are already blocked above, the remaining
// positional pattern must not itself contain write commands (w/W) or execution
// (e). This is a conservative string scan, not a full sed parser.
func validateSedArgs(args []string) string {
	// Skip flags
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			continue
		}
		// First non-flag token is the sed script.
		// Reject any command letter known to write / execute:
		//   w, W, e (execute), s///w (print+write to file)
		lower := strings.ToLower(a)
		if strings.Contains(lower, "w ") ||
			strings.Contains(lower, "/w ") ||
			strings.Contains(lower, ";w") ||
			strings.HasSuffix(lower, "w") ||
			strings.Contains(lower, "/e") ||
			strings.Contains(lower, ";e") {
			return "sed script may contain write/execute commands"
		}
		return ""
	}
	return ""
}

// validateAwkArgs rejects awk scripts that call system() or "cmd"|getline.
// Again a conservative scan; any suspicious construct fails closed.
func validateAwkArgs(args []string) string {
	for _, a := range args {
		lower := strings.ToLower(a)
		if strings.Contains(lower, "system(") ||
			strings.Contains(lower, "getline") ||
			strings.Contains(lower, "| sh") ||
			strings.Contains(lower, "|sh") ||
			strings.Contains(lower, "print >") ||
			strings.Contains(lower, "printf >") {
			return "awk script may invoke shell or write to files"
		}
	}
	return ""
}

// validateGitArgs rejects git invocations whose flags are known to mutate state,
// even when the subcommand itself (e.g. "config") is considered read-only.
func validateGitArgs(args []string) string {
	// args includes the subcommand as args[0] (or a -c/-C option before it).
	// Walk all args, treat any of these flags as a reject.
	forbidden := map[string]string{
		"--set":         "config write",
		"--unset":       "config write",
		"--unset-all":   "config write",
		"--add":         "config write",
		"--replace-all": "config write",
		"--edit":        "opens editor",
		"-e":            "may open editor",
		"--exec":        "executes arbitrary command",
	}
	for _, a := range args {
		if reason, ok := forbidden[a]; ok {
			return "git: " + reason
		}
	}
	// Special case: `git config --global K V` or `git config K V` with both
	// a key and value is a write. The list-style forms (`git config --list`,
	// `git config --get K`) are read-only.
	if len(args) >= 1 && args[0] == "config" {
		// Collect non-flag tokens after "config"
		var positional []string
		hasGetFlag := false
		for _, a := range args[1:] {
			if strings.HasPrefix(a, "-") {
				switch a {
				case "--list", "-l", "--get", "--get-all", "--get-regexp",
					"--show-origin", "--show-scope", "--help":
					hasGetFlag = true
				}
				continue
			}
			positional = append(positional, a)
		}
		if hasGetFlag {
			return ""
		}
		// `git config key value` (2+ positional args) = write.
		// `git config key`        (1 positional)      = read.
		if len(positional) >= 2 {
			return "git: config write (key value)"
		}
	}
	return ""
}

// IsReadOnlyCommand is the top-level check for a full command string.
// It handles pipelines and compound commands (||, &&, ;): the whole command
// is read-only only when EVERY segment is read-only.
func IsReadOnlyCommand(command string) ReadOnlyResult {
	command = strings.TrimSpace(command)
	if command == "" {
		return ReadOnlyResult{IsReadOnly: false, Reason: "empty command"}
	}

	// Hard block any shell meta that we can't statically reason about.
	if containsShellSpecials(command) {
		return ReadOnlyResult{IsReadOnly: false, Reason: "contains shell substitution"}
	}

	segments := splitAllSegments(command)
	if len(segments) == 0 {
		return ReadOnlyResult{IsReadOnly: false, Reason: "no executable segment"}
	}

	for _, seg := range segments {
		if res := isSegmentReadOnly(seg); !res.IsReadOnly {
			return res
		}
	}
	return ReadOnlyResult{IsReadOnly: true, Reason: "all segments are read-only"}
}

// splitAllSegments splits a command string by BOTH compound operators (||, &&, ;)
// AND pipes (|). Each returned segment is a single argv-style command.
func splitAllSegments(cmd string) []string {
	const sep = "\x00"
	s := cmd
	s = strings.ReplaceAll(s, "||", sep)
	s = strings.ReplaceAll(s, "&&", sep)
	s = strings.ReplaceAll(s, ";", sep)
	// Pipe: split only single '|' (not ||, which we already replaced).
	s = strings.ReplaceAll(s, "|", sep)
	parts := strings.Split(s, sep)
	var result []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

// isSegmentReadOnly validates ONE command segment (no shell operators).
func isSegmentReadOnly(segment string) ReadOnlyResult {
	// Strip common harmless stderr redirects like "2>/dev/null".
	segment = stripShellRedirects(segment)

	// Any remaining output redirection => write.
	parts := strings.Fields(segment)
	if len(parts) == 0 {
		return ReadOnlyResult{IsReadOnly: false, Reason: "empty segment"}
	}
	if hasOutputRedirect(parts) {
		return ReadOnlyResult{IsReadOnly: false, Reason: "output redirection"}
	}

	base := filepath.Base(parts[0])

	// Handle sudo prefix: stripping would invert the safety model.
	// sudo is NEVER considered read-only here.
	if base == "sudo" {
		return ReadOnlyResult{IsReadOnly: false, Reason: "sudo is never read-only"}
	}
	// Handle "env FOO=bar cmd ...": skip the env vars and re-dispatch on cmd.
	if base == "env" {
		// Find first non-assignment, non-flag token.
		i := 1
		for i < len(parts) && (strings.Contains(parts[i], "=") || strings.HasPrefix(parts[i], "-")) {
			i++
		}
		if i < len(parts) {
			return isSegmentReadOnly(strings.Join(parts[i:], " "))
		}
		// bare "env" just prints environment
		return ReadOnlyResult{IsReadOnly: true, Reason: "env"}
	}

	rule, ok := readOnlyRules[base]
	if !ok {
		return ReadOnlyResult{IsReadOnly: false, Reason: "command '" + base + "' not in read-only allow list"}
	}

	args := parts[1:]

	// Subcommand gating.
	if len(rule.Subcommands) > 0 {
		// Find first non-flag token — that's the subcommand.
		sub := ""
		for _, a := range args {
			if !strings.HasPrefix(a, "-") {
				sub = a
				break
			}
		}
		if sub == "" {
			// Commands like "git" with no subcommand just print usage — harmless.
			return ReadOnlyResult{IsReadOnly: true, Reason: base + " (no subcommand)"}
		}
		if !rule.Subcommands[sub] {
			return ReadOnlyResult{IsReadOnly: false, Reason: base + " subcommand '" + sub + "' is not read-only"}
		}
	}

	// Per-flag validation.
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			if !rule.AllowPositional {
				return ReadOnlyResult{IsReadOnly: false, Reason: base + " does not allow positional args"}
			}
			continue
		}
		// Block list always wins.
		if reason, blocked := rule.BlockFlags[a]; blocked {
			return ReadOnlyResult{IsReadOnly: false, Reason: base + " flag " + a + ": " + reason}
		}
		// Explicit allow list wins next.
		if _, allowed := rule.ReadOnlyFlags[a]; allowed {
			continue
		}
		// Unknown flag handling.
		if !rule.AllowUnknownFlags {
			return ReadOnlyResult{IsReadOnly: false, Reason: base + " flag " + a + " not in known-safe list"}
		}
	}

	if rule.ExtraValidator != nil {
		if reason := rule.ExtraValidator(args); reason != "" {
			return ReadOnlyResult{IsReadOnly: false, Reason: reason}
		}
	}

	return ReadOnlyResult{IsReadOnly: true, Reason: base + " is read-only"}
}

// --- small shell-parsing helpers ----------------------------------------
//
// These used to live in risk.go alongside the RiskAssessor. They are now
// owned by the read-only validator (the only remaining caller) so that
// removing the risk machinery doesn't leak unrelated helpers into the
// global tools namespace.

// containsShellSpecials returns true when the raw command string contains
// shell constructs that the static read-only analysis cannot reason about:
//   - `$(...)` command substitution
//   - `${...}` parameter expansion (may expand to anything, including
//     writable paths — we can't prove read-only through it)
//   - backtick command substitution
//   - `<(...)` / `>(...)` process substitution
//
// We deliberately don't try to skip these when they're inside single
// quotes — our tokenizer is deliberately dumb and fail-closed, and
// declining to prove a command read-only is always safe.
func containsShellSpecials(cmd string) bool {
	if strings.Contains(cmd, "$(") {
		return true
	}
	if strings.Contains(cmd, "${") {
		return true
	}
	if strings.Contains(cmd, "`") {
		return true
	}
	if strings.Contains(cmd, "<(") || strings.Contains(cmd, ">(") {
		return true
	}
	return false
}

// stripShellRedirects removes harmless stderr redirect tokens like
// `2>/dev/null`, `2>&1`, `2>>/tmp/x` from a segment.
//
// Other redirections (bare `>foo`, `>>foo`, `<foo`) are deliberately
// left intact so hasOutputRedirect can flag them as writes.
func stripShellRedirects(segment string) string {
	parts := strings.Fields(segment)
	var kept []string
	for _, tok := range parts {
		// 2>/dev/null, 2>>/tmp/x, 2>&1
		if strings.HasPrefix(tok, "2>") || strings.HasPrefix(tok, "2>>") || tok == "2>&1" {
			continue
		}
		kept = append(kept, tok)
	}
	return strings.Join(kept, " ")
}

// hasOutputRedirect returns true when the given argv-style tokens contain
// an output redirection (`>file`, `>>file`, or a bare `>` / `>>` followed
// by a filename). Stderr-only redirects are expected to have been stripped
// by stripShellRedirects first.
func hasOutputRedirect(parts []string) bool {
	for i, tok := range parts {
		if tok == ">" || tok == ">>" {
			return true
		}
		// Skip stderr-only redirects; handled elsewhere.
		if strings.HasPrefix(tok, "2>") {
			continue
		}
		if strings.HasPrefix(tok, ">") || strings.HasPrefix(tok, ">>") {
			return true
		}
		// Detect `cmd > file` where > is attached on its own token,
		// already handled above; this catches the compound forms too.
		_ = i
	}
	return false
}
