//go:build linux

package sandbox

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// ============================================================
// Seccomp - buildAllowedSyscalls Tests
// ============================================================

func TestBuildAllowedSyscalls_Base(t *testing.T) {
	allowed := buildAllowedSyscalls(CapNone)

	// Base syscalls should always be present
	for _, sc := range baseSyscalls {
		if !allowed[sc] {
			t.Errorf("base syscall %d should be allowed", sc)
		}
	}

	// Network syscalls should NOT be present
	netSyscalls := []uint32{
		syscall.SYS_SOCKET, syscall.SYS_CONNECT, syscall.SYS_BIND,
	}
	for _, sc := range netSyscalls {
		if allowed[sc] {
			t.Errorf("network syscall %d should NOT be allowed with CapNone", sc)
		}
	}

	// Process management should NOT be present
	// FORK/VFORK 仅 amd64 有 legacy 表（per-arch shim，arm64 走 clone）。
	procSyscalls := append([]uint32{
		syscall.SYS_EXECVE, syscall.SYS_CLONE,
	}, legacyProcSyscalls...)
	for _, sc := range procSyscalls {
		if allowed[sc] {
			t.Errorf("process syscall %d should NOT be allowed with CapNone", sc)
		}
	}
}

// TestBuildAllowedSyscalls_XattrReads guards against regression of the
// "ls -la inside sandbox returns Operation not permitted" bug: ls probes
// SELinux labels and POSIX ACLs via lgetxattr/getxattr on every entry,
// so read-side xattr syscalls must always be in baseSyscalls.
func TestBuildAllowedSyscalls_XattrReads(t *testing.T) {
	allowed := buildAllowedSyscalls(CapNone)

	xattrReadSyscalls := []uint32{
		unix.SYS_GETXATTR, unix.SYS_LGETXATTR, unix.SYS_FGETXATTR,
		unix.SYS_LISTXATTR, unix.SYS_LLISTXATTR, unix.SYS_FLISTXATTR,
	}
	for _, sc := range xattrReadSyscalls {
		if !allowed[sc] {
			t.Errorf("xattr read syscall %d must always be allowed (needed by ls -la, cp -a, git, tar)", sc)
		}
	}

	// Write-side xattr syscalls must NEVER be allowed, even with all caps,
	// because modifying security.* / trusted.* has security implications.
	writeCaps := CapSyscallProc | CapSyscallNet | CapFSWrite | CapFSCreate | CapFSDelete
	allowedAll := buildAllowedSyscalls(writeCaps)
	xattrWriteSyscalls := []uint32{
		unix.SYS_SETXATTR, unix.SYS_LSETXATTR, unix.SYS_FSETXATTR,
		unix.SYS_REMOVEXATTR, unix.SYS_LREMOVEXATTR, unix.SYS_FREMOVEXATTR,
	}
	for _, sc := range xattrWriteSyscalls {
		if allowedAll[sc] {
			t.Errorf("xattr write syscall %d must NEVER be in whitelist", sc)
		}
	}
}

func TestBuildAllowedSyscalls_WithNet(t *testing.T) {
	allowed := buildAllowedSyscalls(CapSyscallNet)

	netSyscalls := []uint32{
		syscall.SYS_SOCKET, syscall.SYS_CONNECT, syscall.SYS_BIND,
		syscall.SYS_LISTEN, syscall.SYS_ACCEPT4,
	}
	for _, sc := range netSyscalls {
		if !allowed[sc] {
			t.Errorf("network syscall %d should be allowed with CapSyscallNet", sc)
		}
	}
}

func TestBuildAllowedSyscalls_WithProc(t *testing.T) {
	allowed := buildAllowedSyscalls(CapSyscallProc)

	procSyscalls := append([]uint32{
		syscall.SYS_EXECVE, syscall.SYS_CLONE,
	}, legacyProcSyscalls...) // amd64 的 FORK/VFORK 经 per-arch shim
	for _, sc := range procSyscalls {
		if !allowed[sc] {
			t.Errorf("process syscall %d should be allowed with CapSyscallProc", sc)
		}
	}
}

func TestBuildAllowedSyscalls_DangerousNeverAllowed(t *testing.T) {
	// Even with ALL capabilities, mount/ptrace/reboot should never be present
	allCaps := CapFSRead | CapFSWrite | CapFSCreate | CapFSDelete | CapFSExecute |
		CapFSMakeDir | CapFSRemoveDir | CapSyscallNet | CapSyscallProc
	allowed := buildAllowedSyscalls(allCaps)

	dangerousSyscalls := []struct {
		name string
		nr   uint32
	}{
		{"mount", syscall.SYS_MOUNT},
		{"umount2", syscall.SYS_UMOUNT2},
		{"reboot", syscall.SYS_REBOOT},
		{"init_module", syscall.SYS_INIT_MODULE},
		{"ptrace", syscall.SYS_PTRACE},
	}
	for _, sc := range dangerousSyscalls {
		if allowed[sc.nr] {
			t.Errorf("dangerous syscall %s (%d) should NEVER be allowed", sc.name, sc.nr)
		}
	}
}

func TestBuildAllowedSyscalls_FSWrite(t *testing.T) {
	allowed := buildAllowedSyscalls(CapFSWrite)

	// File mutation syscalls should be present
	fsSyscalls := []uint32{
		syscall.SYS_RENAME, syscall.SYS_CHMOD, syscall.SYS_CHOWN,
		syscall.SYS_MKDIR, syscall.SYS_UNLINK, syscall.SYS_RMDIR,
	}
	for _, sc := range fsSyscalls {
		if !allowed[sc] {
			t.Errorf("file mutation syscall %d should be allowed with CapFSWrite", sc)
		}
	}
}

// ============================================================
// BPF Generation Tests
// ============================================================

func TestBuildSeccompBPF_Empty(t *testing.T) {
	filter := buildSeccompBPF(nil)
	if filter != nil {
		t.Error("empty allowed map should return nil filter")
	}
}

func TestBuildSeccompBPF_Small(t *testing.T) {
	allowed := map[uint32]bool{
		uint32(syscall.SYS_READ):  true,
		uint32(syscall.SYS_WRITE): true,
		uint32(syscall.SYS_EXIT):  true,
	}
	filter := buildSeccompBPF(allowed)
	if len(filter) == 0 {
		t.Fatal("filter should not be empty for valid allowed syscalls")
	}
	// Basic structure check: at least arch check (2 insns) + syscall checks + 2 returns
	if len(filter) < 7 {
		t.Errorf("filter too short: %d instructions", len(filter))
	}
}

func TestBuildLinearBPF_Structure(t *testing.T) {
	archConst, ok := auditArchCurrent()
	if !ok {
		t.Skip("unsupported architecture")
	}

	nrs := []uint32{0, 1, 2, 60} // read, write, open, exit
	filter := buildLinearBPF(archConst, nrs)

	// Expected structure:
	// [0] LD arch
	// [1] JEQ arch
	// [2] LD nr
	// [3..6] 4 JEQ checks
	// [7] RET ERRNO
	// [8] RET ALLOW
	expectedLen := 3 + len(nrs) + 2
	if len(filter) != expectedLen {
		t.Errorf("filter length = %d, want %d", len(filter), expectedLen)
	}

	// First instruction should be LD (load architecture)
	if filter[0].Code != BPF_LD|BPF_W|BPF_ABS {
		t.Errorf("first instruction code = 0x%x, want LD|W|ABS", filter[0].Code)
	}

	// Last instruction should be RET ALLOW
	last := filter[len(filter)-1]
	if last.Code != BPF_RET|BPF_K || last.K != SECCOMP_RET_ALLOW {
		t.Errorf("last instruction: code=0x%x K=0x%x, want RET ALLOW", last.Code, last.K)
	}

	// Second to last should be RET ERRNO
	errno := filter[len(filter)-2]
	if errno.Code != BPF_RET|BPF_K {
		t.Errorf("errno instruction code = 0x%x, want RET", errno.Code)
	}
	if errno.K&SECCOMP_RET_ERRNO == 0 {
		t.Error("errno instruction should have SECCOMP_RET_ERRNO flag")
	}
}

func TestAuditArchCurrent(t *testing.T) {
	arch, ok := auditArchCurrent()
	if !ok {
		t.Skip("unsupported architecture for seccomp")
	}
	if arch == 0 {
		t.Error("audit arch should not be zero")
	}
}

// ============================================================
// Landlock capToLandlockAccess Tests
// ============================================================

func TestCapToLandlockAccess(t *testing.T) {
	tests := []struct {
		name    string
		cap     Capability
		abi     int
		wantBit uint64
	}{
		{"read", CapFSRead, 1, unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_READ_DIR},
		{"write v1", CapFSWrite, 1, unix.LANDLOCK_ACCESS_FS_WRITE_FILE},
		{"write v3 includes truncate", CapFSWrite, 3, unix.LANDLOCK_ACCESS_FS_WRITE_FILE | unix.LANDLOCK_ACCESS_FS_TRUNCATE},
		{"execute", CapFSExecute, 1, unix.LANDLOCK_ACCESS_FS_EXECUTE},
		{"create", CapFSCreate, 1, unix.LANDLOCK_ACCESS_FS_MAKE_REG | unix.LANDLOCK_ACCESS_FS_MAKE_DIR | unix.LANDLOCK_ACCESS_FS_MAKE_SYM},
		{"delete", CapFSDelete, 1, unix.LANDLOCK_ACCESS_FS_REMOVE_FILE | unix.LANDLOCK_ACCESS_FS_REMOVE_DIR},
		{"mkdir", CapFSMakeDir, 1, unix.LANDLOCK_ACCESS_FS_MAKE_DIR},
		{"rmdir", CapFSRemoveDir, 1, unix.LANDLOCK_ACCESS_FS_REMOVE_DIR},
		{"none", CapNone, 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := capToLandlockAccess(tt.cap, tt.abi)
			if got != tt.wantBit {
				t.Errorf("capToLandlockAccess(0x%x, %d) = 0x%x, want 0x%x",
					tt.cap, tt.abi, got, tt.wantBit)
			}
		})
	}
}

// ============================================================
// Bwrap buildBwrapArgs Tests
// ============================================================

func TestBwrapBuildArgs(t *testing.T) {
	b := &BwrapBackend{bwrapPath: "/usr/bin/bwrap", features: BwrapFeatures{ClearEnv: true}}
	cmd := exec.CommandContext(context.Background(), "echo", "hello")
	cmd.Dir = "/tmp/work"
	cmd.Env = os.Environ()

	policy := &SandboxPolicy{
		Name: "test",
		PathRules: []PathRule{
			{Path: "/tmp", Access: CapFSRead | CapFSWrite, Recursive: true},
			{Path: "/usr", Access: CapFSRead | CapFSExecute, Recursive: true},
		},
		AllowedCaps: CapSyscallNet | CapSyscallProc,
		InheritEnv:  []string{"PATH"},
	}

	args := b.buildBwrapArgs(cmd, policy)

	// Check key arguments are present
	argStr := strings.Join(args, " ")

	requiredArgs := []string{
		"--die-with-parent",
		"--new-session",
		"--unshare-all",
		"--share-net", // because CapSyscallNet is allowed
		"--proc /proc",
		"--dev /dev",
		"--tmpfs /tmp", // sharedTmpDir is empty → falls back to ephemeral tmpfs
		"--clearenv",
		"--setenv AI_TMPDIR /tmp",
		"--chdir /tmp/work",
		"--",
	}
	for _, req := range requiredArgs {
		if !strings.Contains(argStr, req) {
			t.Errorf("missing arg: %s\nfull args: %s", req, argStr)
		}
	}

	// /tmp is provided as --tmpfs, not --bind (sandbox gets isolated /tmp)
	if strings.Contains(argStr, "--bind /tmp /tmp") {
		t.Errorf("should NOT have --bind /tmp /tmp (--tmpfs /tmp is used instead)\nfull args: %s", argStr)
	}

	// /usr should be bound as read-only
	if !strings.Contains(argStr, "--ro-bind /usr /usr") {
		t.Errorf("missing --ro-bind for /usr\nfull args: %s", argStr)
	}
}

// TestBwrapBuildArgs_SharedTmp verifies that when BwrapBackend is configured
// with a sharedTmpDir that actually exists on the host, bwrap is wrapped with
// `--bind <sharedTmpDir> /tmp` instead of the default `--tmpfs /tmp`. This is
// the feature that lets skills and multi-step workflows hand off files via
// /tmp the same way they would outside the sandbox.
func TestBwrapBuildArgs_SharedTmp(t *testing.T) {
	sharedDir := t.TempDir()

	b := &BwrapBackend{
		bwrapPath:    "/usr/bin/bwrap",
		features:     BwrapFeatures{ClearEnv: true},
		sharedTmpDir: sharedDir,
	}
	cmd := exec.CommandContext(context.Background(), "echo", "hello")
	cmd.Env = os.Environ()

	policy := &SandboxPolicy{
		Name:        "shared-tmp",
		AllowedCaps: CapSyscallProc,
		InheritEnv:  []string{"PATH"},
	}

	args := b.buildBwrapArgs(cmd, policy)
	argStr := strings.Join(args, " ")

	wantBind := "--bind " + sharedDir + " /tmp"
	if !strings.Contains(argStr, wantBind) {
		t.Errorf("expected %q in args; got: %s", wantBind, argStr)
	}
	if strings.Contains(argStr, "--tmpfs /tmp") {
		t.Errorf("should NOT have --tmpfs /tmp when sharedTmpDir is set; got: %s", argStr)
	}
	if !strings.Contains(argStr, "--setenv AI_TMPDIR /tmp") {
		t.Errorf("expected AI_TMPDIR=/tmp to be injected via --setenv; got: %s", argStr)
	}
}

// TestBwrapBuildArgs_SharedTmpMissing verifies that configuring a sharedTmpDir
// which does not exist on disk is treated as "disabled" and falls back to the
// isolated tmpfs rather than passing a broken bind source to bwrap.
func TestBwrapBuildArgs_SharedTmpMissing(t *testing.T) {
	b := &BwrapBackend{
		bwrapPath:    "/usr/bin/bwrap",
		features:     BwrapFeatures{ClearEnv: true},
		sharedTmpDir: "/definitely/does/not/exist/shared-tmp",
	}
	cmd := exec.CommandContext(context.Background(), "echo")
	cmd.Env = os.Environ()

	args := b.buildBwrapArgs(cmd, &SandboxPolicy{Name: "x", AllowedCaps: CapSyscallProc})
	argStr := strings.Join(args, " ")

	if !strings.Contains(argStr, "--tmpfs /tmp") {
		t.Errorf("expected fallback to --tmpfs /tmp when sharedTmpDir missing; got: %s", argStr)
	}
	if strings.Contains(argStr, "--bind /definitely/does/not/exist") {
		t.Errorf("should NOT pass a non-existent dir as --bind source; got: %s", argStr)
	}
}

func TestBwrapBuildArgs_NoNet(t *testing.T) {
	b := &BwrapBackend{bwrapPath: "/usr/bin/bwrap", features: BwrapFeatures{ClearEnv: true}}
	cmd := exec.CommandContext(context.Background(), "echo")
	cmd.Env = os.Environ()

	policy := &SandboxPolicy{
		Name:        "nonet",
		AllowedCaps: CapSyscallProc, // no CapSyscallNet
	}

	args := b.buildBwrapArgs(cmd, policy)
	argStr := strings.Join(args, " ")

	if strings.Contains(argStr, "--share-net") {
		t.Error("should NOT have --share-net without CapSyscallNet")
	}
}

func TestBwrapBuildArgs_NoClearEnv(t *testing.T) {
	b := &BwrapBackend{bwrapPath: "/usr/bin/bwrap", features: BwrapFeatures{ClearEnv: false}}
	cmd := exec.CommandContext(context.Background(), "echo", "hello")
	cmd.Dir = "/tmp/work"
	cmd.Env = os.Environ()

	policy := &SandboxPolicy{
		Name:        "test-no-clearenv",
		AllowedCaps: CapSyscallNet | CapSyscallProc,
		InheritEnv:  []string{"PATH"},
	}

	args := b.buildBwrapArgs(cmd, policy)
	argStr := strings.Join(args, " ")

	if strings.Contains(argStr, "--clearenv") {
		t.Error("should NOT have --clearenv when feature not supported")
	}
	if strings.Contains(argStr, "--setenv") {
		t.Error("should NOT have --setenv when --clearenv not supported")
	}
}

// ============================================================
// envToMap Tests (bwrap helper, Linux only)
// ============================================================

func TestEnvToMap(t *testing.T) {
	envs := []string{"PATH=/usr/bin", "HOME=/root", "MALFORMED", "EMPTY="}
	m := envToMap(envs)
	if m["PATH"] != "/usr/bin" {
		t.Errorf("PATH = %q", m["PATH"])
	}
	if m["HOME"] != "/root" {
		t.Errorf("HOME = %q", m["HOME"])
	}
	if m["EMPTY"] != "" {
		t.Errorf("EMPTY = %q, want empty string", m["EMPTY"])
	}
	if _, ok := m["MALFORMED"]; ok {
		t.Error("MALFORMED should not be in map (no = sign)")
	}
}

// ============================================================
// LandlockBackend Tests
// ============================================================

func TestLandlockBackend_Basic(t *testing.T) {
	l := NewLandlockBackend(3)
	if l.Type() != BackendLandlock {
		t.Errorf("Type = %v", l.Type())
	}
	if !l.Available() {
		t.Error("should be available with ABI > 0")
	}
	if l.ABIVersion() != 3 {
		t.Errorf("ABIVersion = %d", l.ABIVersion())
	}
	caps := l.Capabilities()
	if !caps.FSIsolation {
		t.Error("should support FS isolation")
	}
	if caps.PIDIsolation {
		t.Error("should NOT support PID isolation")
	}
}

func TestLandlockBackend_NotAvailable(t *testing.T) {
	l := NewLandlockBackend(0)
	if l.Available() {
		t.Error("should not be available with ABI = 0")
	}
}

// ============================================================
// BwrapBackend Tests
// ============================================================

func TestBwrapBackend_Basic(t *testing.T) {
	b := NewBwrapBackend("/usr/bin/bwrap")
	if b.Type() != BackendBwrap {
		t.Errorf("Type = %v", b.Type())
	}
	if b.BwrapPath() != "/usr/bin/bwrap" {
		t.Errorf("BwrapPath = %q", b.BwrapPath())
	}
	caps := b.Capabilities()
	if !caps.FSIsolation || !caps.NetIsolation || !caps.PIDIsolation || !caps.SeccompPass {
		t.Error("bwrap should support all isolation types")
	}
}
