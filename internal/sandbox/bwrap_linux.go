//go:build linux

package sandbox

import (
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/tuxbuddy/ai-agent/internal/platform"
)

// BwrapBackend implements SandboxBackend using bubblewrap (bwrap).
type BwrapBackend struct {
	bwrapPath    string
	features     BwrapFeatures
	sharedTmpDir string // host dir bind-mounted onto /tmp; empty means use --tmpfs /tmp
}

// NewBwrapBackend creates a new bwrap backend.
func NewBwrapBackend(bwrapPath string) *BwrapBackend {
	return &BwrapBackend{
		bwrapPath: bwrapPath,
		features:  DetectBwrapFeatures(bwrapPath),
	}
}

// NewBwrapBackendWithSharedTmp creates a bwrap backend that binds sharedTmpDir
// onto /tmp inside the sandbox. Passing an empty string preserves the legacy
// behaviour of mounting an isolated tmpfs on /tmp.
func NewBwrapBackendWithSharedTmp(bwrapPath, sharedTmpDir string) *BwrapBackend {
	return &BwrapBackend{
		bwrapPath:    bwrapPath,
		features:     DetectBwrapFeatures(bwrapPath),
		sharedTmpDir: sharedTmpDir,
	}
}

// SharedTmpDir returns the host directory bind-mounted onto /tmp (or "" if disabled).
func (b *BwrapBackend) SharedTmpDir() string { return b.sharedTmpDir }

func (b *BwrapBackend) Type() BackendType { return BackendBwrap }

func (b *BwrapBackend) Available() bool {
	_, err := os.Stat(b.bwrapPath)
	return err == nil
}

func (b *BwrapBackend) Capabilities() BackendCapabilities {
	return BackendCapabilities{
		FSIsolation:  true,
		NetIsolation: true,
		PIDIsolation: true,
		SeccompPass:  true,
		Details: map[string]interface{}{
			"bwrap_path": b.bwrapPath,
		},
	}
}

// BwrapPath returns the path to the bwrap binary.
func (b *BwrapBackend) BwrapPath() string {
	return b.bwrapPath
}

// WrapCommand wraps a command with bwrap for sandboxed execution.
// It translates SandboxPolicy into bwrap command-line arguments,
// including seccomp BPF filter passed via --seccomp FD.
func (b *BwrapBackend) WrapCommand(cmd *exec.Cmd, policy *SandboxPolicy) error {
	// Fail-closed：没有可执行路径的 bwrap 后端绝不能继续——此前空路径会把
	// cmd.Path 置空，得到难懂的 "exec: no command"（issue #12 的 CI 回归即
	// 由此暴露）。生产路径经 selectBackend/DetectBwrap 解析出真实路径，
	// 这里防御的是手搓或未配置的后端实例。
	if b.bwrapPath == "" {
		return fmt.Errorf("bwrap path not configured (backend unavailable)")
	}

	// Ensure AI_TMPDIR（EnvPrefix 驱动） is visible inside the sandbox on the non-ClearEnv
	// path. On the ClearEnv path it is set via --setenv inside buildBwrapArgs,
	// but when bwrap is older than 0.5.0 we rely on cmd.Env being inherited.
	// Appending it here is safe even if the policy did not whitelist it,
	// because bwrap forwards cmd.Env literally when --clearenv is absent.
	if !b.features.ClearEnv {
		cmd.Env = appendOrReplaceEnv(cmd.Env, platform.EnvVar("TMPDIR"), "/tmp")
	}

	args := b.buildBwrapArgs(cmd, policy)

	// Build and attach seccomp BPF filter.
	// seccomp args must be inserted BEFORE the "--" separator in bwrap args.
	seccompArgs, seccompFile, err := b.buildSeccompArgs(cmd, policy)
	if err != nil {
		return fmt.Errorf("seccomp setup: %w", err)
	}
	if len(seccompArgs) > 0 {
		// Find the "--" separator and insert seccomp args before it
		for i, a := range args {
			if a == "--" {
				newArgs := make([]string, 0, len(args)+len(seccompArgs))
				newArgs = append(newArgs, args[:i]...)
				newArgs = append(newArgs, seccompArgs...)
				newArgs = append(newArgs, args[i:]...)
				args = newArgs
				break
			}
		}
	}
	// Keep reference to seccompFile to prevent GC from closing it before bwrap starts.
	_ = seccompFile

	// Append the original command args after "--"
	originalArgs := cmd.Args

	cmd.Path = b.bwrapPath
	cmd.Args = append(args, originalArgs...)

	return nil
}

// buildSeccompArgs generates seccomp BPF filter and returns bwrap args to load it.
// Returns (args, file, error). The file must be kept alive until cmd.Start().
func (b *BwrapBackend) buildSeccompArgs(cmd *exec.Cmd, policy *SandboxPolicy) ([]string, *os.File, error) {
	allowed := buildAllowedSyscalls(policy.AllowedCaps)
	filter := buildSeccompBPF(allowed)
	if len(filter) == 0 {
		return nil, nil, nil
	}

	// Serialize BPF filter to bytes (each sock_filter is 8 bytes: u16 code, u8 jt, u8 jf, u32 k)
	buf := make([]byte, len(filter)*8)
	for i, f := range filter {
		binary.LittleEndian.PutUint16(buf[i*8:], f.Code)
		buf[i*8+2] = f.Jt
		buf[i*8+3] = f.Jf
		binary.LittleEndian.PutUint32(buf[i*8+4:], f.K)
	}

	// Create a memfd (anonymous file) to hold the BPF program
	fd, err := unix.MemfdCreate("seccomp-bpf", unix.MFD_CLOEXEC)
	if err != nil {
		// Fallback to pipe if memfd not available
		return b.buildSeccompArgsPipe(cmd, buf)
	}

	file := os.NewFile(uintptr(fd), "seccomp-bpf")
	if _, err := file.Write(buf); err != nil {
		file.Close()
		return nil, nil, fmt.Errorf("write seccomp bpf: %w", err)
	}
	// Seek back to start so bwrap can read it
	if _, err := file.Seek(0, 0); err != nil {
		file.Close()
		return nil, nil, fmt.Errorf("seek seccomp bpf: %w", err)
	}

	// Add to ExtraFiles — the fd number will be 3 + len(existing ExtraFiles)
	fdNum := 3 + len(cmd.ExtraFiles)
	cmd.ExtraFiles = append(cmd.ExtraFiles, file)

	return []string{"--seccomp", fmt.Sprintf("%d", fdNum)}, file, nil
}

// buildSeccompArgsPipe is a fallback when memfd is not available.
func (b *BwrapBackend) buildSeccompArgsPipe(cmd *exec.Cmd, bpfBytes []byte) ([]string, *os.File, error) {
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, nil, fmt.Errorf("create seccomp pipe: %w", err)
	}

	fdNum := 3 + len(cmd.ExtraFiles)
	cmd.ExtraFiles = append(cmd.ExtraFiles, pr)

	// Write BPF program to pipe asynchronously
	go func() {
		pw.Write(bpfBytes)
		pw.Close()
	}()

	return []string{"--seccomp", fmt.Sprintf("%d", fdNum)}, pr, nil
}

// buildBwrapArgs generates bwrap CLI arguments from a SandboxPolicy.
func (b *BwrapBackend) buildBwrapArgs(cmd *exec.Cmd, policy *SandboxPolicy) []string {
	args := []string{"bwrap"}

	// Basic security
	args = append(args, "--die-with-parent")
	args = append(args, "--new-session")

	// Default: unshare all namespaces
	args = append(args, "--unshare-all")

	// Network: default isolated, share if policy allows
	if policy.AllowedCaps&CapSyscallNet != 0 && policy.DeniedCaps&CapIsolateNet == 0 {
		args = append(args, "--share-net")
	}

	// Basic runtime environment
	args = append(args, "--proc", "/proc")
	args = append(args, "--dev", "/dev")
	// Always bind mount essential device nodes from the host on top of the
	// devtmpfs created by --dev. This is a no-op on bare metal (bind-mounting
	// a device over itself) but critical in container environments where bwrap's
	// --dev may create non-functional device nodes (e.g., missing CAP_MKNOD).
	// IMPORTANT: Must use --dev-bind (not --bind) because in user namespaces
	// (--unshare-all), regular --bind on device files loses device access
	// permissions, causing EACCES on open(O_RDWR).
	for _, dev := range []string{"/dev/null", "/dev/zero", "/dev/urandom", "/dev/random"} {
		if _, err := os.Stat(dev); err == nil {
			args = append(args, "--dev-bind", dev, dev)
		}
	}
	// /tmp mount strategy:
	//   - sharedTmpDir != "" and directory exists → bind-mount the host dir
	//     onto /tmp so that sandboxed steps can exchange files via /tmp,
	//     matching the user-visible "/tmp is shared between commands"
	//     contract that skills/workflows rely on.
	//   - otherwise fall back to an isolated per-invocation tmpfs so the
	//     sandbox still has a usable writable /tmp.
	tmpBindApplied := false
	if b.sharedTmpDir != "" {
		if st, err := os.Stat(b.sharedTmpDir); err == nil && st.IsDir() {
			args = append(args, "--bind", b.sharedTmpDir, "/tmp")
			tmpBindApplied = true
		}
	}
	if !tmpBindApplied {
		args = append(args, "--tmpfs", "/tmp")
	}

	// Path rules → bind mounts
	// Track which paths are bind-mounted to avoid conflicts with --symlink later.
	boundPaths := make(map[string]bool)
	for _, rule := range policy.PathRules {
		if _, err := os.Stat(rule.Path); err != nil {
			continue // Skip non-existent paths
		}

		// Skip paths that are symlinks — their targets are typically covered
		// by another PathRule (e.g., /lib -> /usr/lib, and /usr is already bound).
		// These will be handled by the symlink section below.
		if fi, err := os.Lstat(rule.Path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			continue
		}

		// Skip /tmp — it is already mounted above (either as --tmpfs or as a
		// --bind from b.sharedTmpDir). PathRules are intentionally not allowed
		// to override that mount choice: the shared-tmp contract is a
		// sandbox-wide decision controlled via Config.SharedTmp.
		if rule.Path == "/tmp" {
			continue
		}

		// Skip /dev and its children — they are already handled above via
		// --dev /dev (creates a minimal devtmpfs) plus explicit --dev-bind
		// for essential device nodes (/dev/null, /dev/zero, /dev/urandom,
		// /dev/random). Using --bind or --ro-bind on /dev would override
		// the devtmpfs and --dev-bind mounts, causing device files to lose
		// their character-device permissions (e.g., /dev/null becomes
		// unopenable with O_RDWR, breaking programs like git).
		if rule.Path == "/dev" || strings.HasPrefix(rule.Path, "/dev/") {
			continue
		}

		if rule.Access&(CapFSWrite|CapFSCreate|CapFSDelete) != 0 {
			args = append(args, "--bind", rule.Path, rule.Path)
		} else if rule.Access&CapFSRead != 0 {
			args = append(args, "--ro-bind", rule.Path, rule.Path)
		}
		boundPaths[rule.Path] = true
	}

	// Handle common symlinks (/lib -> /usr/lib, etc.)
	// Only create symlinks for paths that were NOT already bind-mounted.
	for _, link := range []struct{ src, dst string }{
		{"/usr/lib", "/lib"},
		{"/usr/lib64", "/lib64"},
		{"/usr/bin", "/bin"},
		{"/usr/sbin", "/sbin"},
	} {
		if boundPaths[link.dst] {
			continue // Already bind-mounted, skip symlink
		}
		if target, err := os.Readlink(link.dst); err == nil {
			args = append(args, "--symlink", target, link.dst)
		}
	}

	// Apply DenyWritePaths: override writable mounts with read-only binds.
	// This must come AFTER the normal path rules so that bwrap applies
	// the more restrictive --ro-bind last (bwrap processes args in order,
	// later mounts override earlier ones for the same path).
	for _, denyPath := range policy.DenyWritePaths {
		if _, err := os.Stat(denyPath); err != nil {
			continue // Skip non-existent paths
		}
		args = append(args, "--ro-bind", denyPath, denyPath)
	}

	// Environment variables
	if b.features.ClearEnv {
		// bwrap 0.5.0+: use --clearenv + --setenv for strict env control
		args = append(args, "--clearenv")
		envMap := envToMap(FilterEnv(policy.InheritEnv))
		for k, v := range envMap {
			args = append(args, "--setenv", k, v)
		}
		// Always expose AI_TMPDIR（EnvPrefix 驱动） inside the sandbox so skills/scripts that
		// want a stable, agent-managed scratch path can rely on it regardless
		// of whether /tmp is a shared bind-mount or an ephemeral tmpfs. The
		// value is always "/tmp" because that is the in-sandbox mount point;
		// the host path differs and is not leaked.
		args = append(args, "--setenv", platform.EnvVar("TMPDIR"), "/tmp")
	}
	// For older bwrap (<0.5.0): environment is already filtered via cmd.Env
	// in NewProcess() (FilterEnv), and bwrap inherits the parent's env.
	// The non-ClearEnv path relies on defaultInheritEnv() including
	// AI_TMPDIR（EnvPrefix 驱动） in its whitelist so the caller can set it in cmd.Env.

	// Working directory
	if cmd.Dir != "" {
		args = append(args, "--chdir", cmd.Dir)
	}

	// Separator
	args = append(args, "--")

	return args
}

// envToMap converts "KEY=VALUE" slice to a map.
func envToMap(envs []string) map[string]string {
	m := make(map[string]string, len(envs))
	for _, e := range envs {
		parts := strings.SplitN(e, "=", 2)
		if len(parts) == 2 {
			m[parts[0]] = parts[1]
		}
	}
	return m
}

// appendOrReplaceEnv ensures env contains exactly one entry for key=value.
// If an entry with the same key already exists it is overwritten; otherwise
// a new entry is appended. A nil input slice produces a fresh slice.
func appendOrReplaceEnv(env []string, key, value string) []string {
	prefix := key + "="
	for i, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			env[i] = prefix + value
			return env
		}
	}
	return append(env, prefix+value)
}
