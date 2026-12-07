package sandbox

import (
	"os"
	"path/filepath"
)

// PolicyStrict returns a strict policy: read-only access to specified paths.
// Suitable for: read_file, search_text, find_files, glob.
func PolicyStrict(readPaths []string) *SandboxPolicy {
	rules := make([]PathRule, 0, len(readPaths)+8)

	for _, p := range readPaths {
		rules = append(rules, PathRule{
			Path:      p,
			Access:    CapFSRead | CapFSExecute,
			Recursive: true,
		})
	}

	// Runtime library paths (libc, ld-linux, etc.)
	for _, p := range []string{"/lib", "/lib64", "/usr/lib", "/usr/lib64"} {
		rules = append(rules, PathRule{
			Path:      p,
			Access:    CapFSRead | CapFSExecute,
			Recursive: true,
		})
	}

	// /etc and /dev needed by most programs
	rules = append(rules,
		PathRule{Path: "/etc", Access: CapFSRead, Recursive: true},
		PathRule{Path: "/dev", Access: CapFSRead | CapFSWrite, Recursive: true},
		PathRule{Path: "/proc", Access: CapFSRead, Recursive: true},
	)

	return &SandboxPolicy{
		Name:        "strict",
		PathRules:   rules,
		AllowedCaps: CapSyscallProc, // Need execve for sh
		InheritEnv:  defaultInheritEnv(),
	}
}

// PolicyStandard returns a standard policy: read/write in working directory, network allowed.
// Suitable for: execute_command (most commands).
func PolicyStandard(workDir string, extraReadPaths []string) *SandboxPolicy {
	rules := []PathRule{
		// Working directory: full read/write
		{Path: workDir, Access: CapFSRead | CapFSWrite | CapFSCreate | CapFSDelete | CapFSExecute | CapFSMakeDir | CapFSRemoveDir, Recursive: true},
		// /tmp: temporary files
		{Path: "/tmp", Access: CapFSRead | CapFSWrite | CapFSCreate | CapFSDelete | CapFSMakeDir, Recursive: true},
		// Runtime libraries and binaries
		{Path: "/lib", Access: CapFSRead | CapFSExecute, Recursive: true},
		{Path: "/lib64", Access: CapFSRead | CapFSExecute, Recursive: true},
		{Path: "/usr", Access: CapFSRead | CapFSExecute, Recursive: true},
		{Path: "/bin", Access: CapFSRead | CapFSExecute, Recursive: true},
		{Path: "/sbin", Access: CapFSRead | CapFSExecute, Recursive: true},
		{Path: "/opt", Access: CapFSRead | CapFSExecute, Recursive: true},
		// /etc read-only (many commands need /etc/passwd, /etc/resolv.conf, etc.)
		{Path: "/etc", Access: CapFSRead, Recursive: true},
		// /var read-only (package managers: yum/dnf/rpm/apt read /var/lib/rpm, /var/cache/yum, etc.)
		{Path: "/var", Access: CapFSRead, Recursive: true},
		// /var/tmp writable: many programs (yum/dnf, rpm, journalctl, etc.) need to write
		// temporary files under /var/tmp which is distinct from /tmp.
		// bwrap processes path rules in order, so this more-specific rule overrides the /var read-only above.
		{Path: "/var/tmp", Access: CapFSRead | CapFSWrite | CapFSCreate | CapFSDelete | CapFSMakeDir, Recursive: true},
		// /proc, /sys read-only (system info queries)
		{Path: "/proc", Access: CapFSRead, Recursive: true},
		{Path: "/sys", Access: CapFSRead, Recursive: true},
		// /dev recursive (programs need /dev/null, /dev/urandom, /dev/pts/*, etc.)
		{Path: "/dev", Access: CapFSRead | CapFSWrite, Recursive: true},
		// /run (D-Bus sockets, systemd runtime data)
		{Path: "/run", Access: CapFSRead, Recursive: true},
	}

	// Add user home directory if different from workDir
	if home := os.Getenv("HOME"); home != "" {
		absHome, _ := filepath.Abs(home)
		absWork, _ := filepath.Abs(workDir)
		if absHome != absWork {
			rules = append(rules, PathRule{
				Path: absHome, Access: CapFSRead | CapFSWrite | CapFSCreate, Recursive: true,
			})
		}
	}

	for _, p := range extraReadPaths {
		rules = append(rules, PathRule{
			Path: p, Access: CapFSRead, Recursive: true,
		})
	}

	return &SandboxPolicy{
		Name:        "standard",
		PathRules:   rules,
		AllowedCaps: CapSyscallProc | CapSyscallNet | CapFSWrite | CapFSCreate | CapFSDelete,
		InheritEnv:  defaultInheritEnv(),
	}
}

// PolicyPermissive returns a permissive policy: allows most operations, blocks only high-risk syscalls.
// Suitable for: user-trusted scenarios.
func PolicyPermissive() *SandboxPolicy {
	return &SandboxPolicy{
		Name: "permissive",
		PathRules: []PathRule{
			{Path: "/", Access: CapFSRead | CapFSWrite | CapFSCreate | CapFSDelete | CapFSExecute | CapFSMakeDir | CapFSRemoveDir, Recursive: true},
		},
		AllowedCaps: CapSyscallProc | CapSyscallNet | CapFSWrite | CapFSCreate | CapFSDelete,
		InheritEnv:  defaultInheritEnv(),
		// Still blocks: mount, ptrace, module_load, reboot, setuid
	}
}

// PolicyWriteFile returns a policy for file write operations.
// Suitable for: write_file, smart_edit.
func PolicyWriteFile(targetPath string, workDir string) *SandboxPolicy {
	return &SandboxPolicy{
		Name: "write_file",
		PathRules: []PathRule{
			{Path: targetPath, Access: CapFSRead | CapFSWrite | CapFSCreate, Recursive: false},
			{Path: workDir, Access: CapFSRead, Recursive: true},
			// tee/sh need runtime libraries and binaries
			{Path: "/lib", Access: CapFSRead | CapFSExecute, Recursive: true},
			{Path: "/lib64", Access: CapFSRead | CapFSExecute, Recursive: true},
			{Path: "/usr/lib", Access: CapFSRead | CapFSExecute, Recursive: true},
			{Path: "/usr/lib64", Access: CapFSRead | CapFSExecute, Recursive: true},
			{Path: "/bin", Access: CapFSRead | CapFSExecute, Recursive: true},
			{Path: "/usr/bin", Access: CapFSRead | CapFSExecute, Recursive: true},
			// /etc and /dev needed even for simple tee
			{Path: "/etc", Access: CapFSRead, Recursive: true},
			{Path: "/dev", Access: CapFSRead | CapFSWrite, Recursive: true},
		},
		AllowedCaps: CapSyscallProc, // tee runs via sh -c, needs execve/fork
		InheritEnv:  []string{"PATH", "HOME", "USER", "LANG"},
	}
}

// RelaxPolicy returns a less restrictive version of the given policy.
// Used when the user chooses ActionRetryRelaxed.
func RelaxPolicy(policy *SandboxPolicy) *SandboxPolicy {
	if policy == nil {
		return PolicyPermissive()
	}

	switch policy.Name {
	case "strict":
		workDir := ""
		if len(policy.PathRules) > 0 {
			workDir = policy.PathRules[0].Path
		}
		return PolicyStandard(workDir, nil)
	case "standard":
		return PolicyPermissive()
	case "write_file":
		workDir := ""
		if len(policy.PathRules) > 1 {
			workDir = policy.PathRules[1].Path
		}
		return PolicyStandard(workDir, nil)
	default:
		return PolicyPermissive()
	}
}

// defaultInheritEnv returns the standard set of environment variables to inherit.
func defaultInheritEnv() []string {
	return []string{
		// Core
		"PATH", "HOME", "USER", "LOGNAME",
		"LANG", "LC_ALL", "LC_CTYPE", "LC_MESSAGES",
		"TERM", "SHELL", "TMPDIR", "TZ",
		// Agent-managed shared scratch dir (always "/tmp" inside the sandbox,
		// backed by a persistent host dir when SharedTmp is enabled).
		"AI_TMPDIR",
		// Proxy
		"http_proxy", "https_proxy", "no_proxy",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY",
		// Development toolchains
		"GOPATH", "GOROOT", "GOBIN", "GOPROXY", "GONOSUMCHECK", "GOPRIVATE",
		"NODE_PATH", "NPM_CONFIG_PREFIX", "NPM_CONFIG_REGISTRY",
		"PYTHONPATH", "VIRTUAL_ENV", "CONDA_PREFIX",
		"CARGO_HOME", "RUSTUP_HOME",
		"JAVA_HOME", "MAVEN_HOME", "GRADLE_HOME",
		// Build tools
		"CC", "CXX", "CFLAGS", "CXXFLAGS", "LDFLAGS", "PKG_CONFIG_PATH",
		"LD_LIBRARY_PATH", "LIBRARY_PATH", "C_INCLUDE_PATH", "CPLUS_INCLUDE_PATH",
		// Editors & misc
		"EDITOR", "VISUAL", "PAGER",
		// SSH
		"SSH_AUTH_SOCK",
		// XDG
		"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR",
	}
}
