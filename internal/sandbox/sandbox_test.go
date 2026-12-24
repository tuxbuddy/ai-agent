package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// ============================================================
// Capability & Policy Unit Tests
// ============================================================

func TestCapabilityBitmask(t *testing.T) {
	// Verify capability flags are distinct bits
	caps := []Capability{
		CapFSRead, CapFSWrite, CapFSCreate, CapFSDelete,
		CapFSExecute, CapFSMakeDir, CapFSRemoveDir,
		CapSyscallNet, CapSyscallProc, CapSyscallPtrace,
		CapSyscallMount, CapSyscallModule, CapSyscallReboot, CapSyscallSetuid,
		CapIsolateNet, CapIsolatePID, CapIsolateIPC,
	}
	for i := 0; i < len(caps); i++ {
		if caps[i] == 0 {
			t.Errorf("capability at index %d is zero", i)
		}
		for j := i + 1; j < len(caps); j++ {
			if caps[i]&caps[j] != 0 {
				t.Errorf("capability overlap: index %d (0x%x) & index %d (0x%x) = 0x%x",
					i, caps[i], j, caps[j], caps[i]&caps[j])
			}
		}
	}
}

func TestCapNoneIsZero(t *testing.T) {
	if CapNone != 0 {
		t.Errorf("CapNone = %d, want 0", CapNone)
	}
}

// ============================================================
// Policy Factory Tests
// ============================================================

func TestPolicyStrict(t *testing.T) {
	policy := PolicyStrict([]string{"/data/workspace"})

	if policy.Name != "strict" {
		t.Errorf("Name = %q, want %q", policy.Name, "strict")
	}

	// Should have CapSyscallProc (for execve)
	if policy.AllowedCaps&CapSyscallProc == 0 {
		t.Error("strict policy should allow CapSyscallProc")
	}
	// Should NOT have network
	if policy.AllowedCaps&CapSyscallNet != 0 {
		t.Error("strict policy should not allow CapSyscallNet")
	}
	// Should NOT have write
	if policy.AllowedCaps&CapFSWrite != 0 {
		t.Error("strict policy should not allow CapFSWrite")
	}

	// Should contain the requested read path
	found := false
	for _, r := range policy.PathRules {
		if r.Path == "/data/workspace" {
			found = true
			if r.Access&CapFSRead == 0 {
				t.Error("/data/workspace should have CapFSRead")
			}
			if r.Access&CapFSWrite != 0 {
				t.Error("/data/workspace should NOT have CapFSWrite in strict")
			}
		}
	}
	if !found {
		t.Error("strict policy should contain /data/workspace path rule")
	}

	// Should contain runtime library paths
	runtimePaths := map[string]bool{"/lib": false, "/lib64": false, "/usr/lib": false, "/usr/lib64": false}
	for _, r := range policy.PathRules {
		if _, ok := runtimePaths[r.Path]; ok {
			runtimePaths[r.Path] = true
		}
	}
	for p, found := range runtimePaths {
		if !found {
			t.Errorf("strict policy missing runtime path: %s", p)
		}
	}
}

func TestPolicyStandard(t *testing.T) {
	policy := PolicyStandard("/data/workspace", []string{"/data/logs"})

	if policy.Name != "standard" {
		t.Errorf("Name = %q, want %q", policy.Name, "standard")
	}

	// Should have proc + net + write + create + delete
	requiredCaps := CapSyscallProc | CapSyscallNet | CapFSWrite | CapFSCreate | CapFSDelete
	if policy.AllowedCaps&requiredCaps != requiredCaps {
		t.Errorf("standard policy AllowedCaps = 0x%x, want all of 0x%x", policy.AllowedCaps, requiredCaps)
	}

	// Work directory should be writable
	for _, r := range policy.PathRules {
		if r.Path == "/data/workspace" {
			if r.Access&CapFSWrite == 0 || r.Access&CapFSCreate == 0 {
				t.Error("work dir should be writable in standard policy")
			}
			break
		}
	}

	// Extra read path should exist
	found := false
	for _, r := range policy.PathRules {
		if r.Path == "/data/logs" {
			found = true
			if r.Access&CapFSRead == 0 {
				t.Error("/data/logs should have read access")
			}
			if r.Access&CapFSWrite != 0 {
				t.Error("/data/logs should NOT have write access")
			}
		}
	}
	if !found {
		t.Error("standard policy should contain extra read path /data/logs")
	}
}

func TestPolicyPermissive(t *testing.T) {
	policy := PolicyPermissive()

	if policy.Name != "permissive" {
		t.Errorf("Name = %q, want %q", policy.Name, "permissive")
	}

	// Should have root "/" with full access
	if len(policy.PathRules) == 0 {
		t.Fatal("permissive policy should have at least one path rule")
	}
	if policy.PathRules[0].Path != "/" {
		t.Errorf("first path rule = %q, want %q", policy.PathRules[0].Path, "/")
	}

	fullAccess := CapFSRead | CapFSWrite | CapFSCreate | CapFSDelete | CapFSExecute | CapFSMakeDir | CapFSRemoveDir
	if policy.PathRules[0].Access&fullAccess != fullAccess {
		t.Error("permissive root path should have full FS access")
	}
}

func TestPolicyWriteFile(t *testing.T) {
	policy := PolicyWriteFile("/data/workspace/file.txt", "/data/workspace")

	if policy.Name != "write_file" {
		t.Errorf("Name = %q, want %q", policy.Name, "write_file")
	}

	// Should NOT have network capability
	if policy.AllowedCaps&CapSyscallNet != 0 {
		t.Error("write_file policy should not allow network")
	}

	// Target file should be writable
	for _, r := range policy.PathRules {
		if r.Path == "/data/workspace/file.txt" {
			if r.Access&CapFSWrite == 0 {
				t.Error("target file should be writable")
			}
			if r.Recursive {
				t.Error("target file should NOT be recursive")
			}
			break
		}
	}
}

// ============================================================
// RelaxPolicy Tests
// ============================================================

func TestRelaxPolicy(t *testing.T) {
	tests := []struct {
		name      string
		input     *SandboxPolicy
		wantName  string
		wantNet   bool
		wantWrite bool
	}{
		{
			name:      "strict -> standard",
			input:     PolicyStrict([]string{"/data/workspace"}),
			wantName:  "standard",
			wantNet:   true,
			wantWrite: true,
		},
		{
			name:      "standard -> permissive",
			input:     PolicyStandard("/data/workspace", nil),
			wantName:  "permissive",
			wantNet:   true,
			wantWrite: true,
		},
		{
			name:      "write_file -> standard",
			input:     PolicyWriteFile("/tmp/f.txt", "/tmp"),
			wantName:  "standard",
			wantNet:   true,
			wantWrite: true,
		},
		{
			name:      "nil -> permissive",
			input:     nil,
			wantName:  "permissive",
			wantNet:   true,
			wantWrite: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			relaxed := RelaxPolicy(tt.input)
			if relaxed.Name != tt.wantName {
				t.Errorf("Name = %q, want %q", relaxed.Name, tt.wantName)
			}
			hasNet := relaxed.AllowedCaps&CapSyscallNet != 0
			if hasNet != tt.wantNet {
				t.Errorf("has network = %v, want %v", hasNet, tt.wantNet)
			}
			hasWrite := relaxed.AllowedCaps&CapFSWrite != 0
			if hasWrite != tt.wantWrite {
				t.Errorf("has write = %v, want %v", hasWrite, tt.wantWrite)
			}
		})
	}
}

// ============================================================
// FilterEnv Tests
// ============================================================

func TestFilterEnv(t *testing.T) {
	// FilterEnv reads os.Environ(), so we test it returns only allowed vars
	env := FilterEnv([]string{"PATH", "HOME"})
	for _, e := range env {
		k := strings.SplitN(e, "=", 2)[0]
		if k != "PATH" && k != "HOME" {
			t.Errorf("unexpected env var: %s", k)
		}
	}
}

func TestFilterEnvDefault(t *testing.T) {
	// Empty allowed list should use defaults
	env := FilterEnv(nil)
	allowedSet := map[string]bool{
		"PATH": true, "HOME": true, "USER": true, "LANG": true,
		"LC_ALL": true, "TERM": true, "SHELL": true, "TMPDIR": true, "TZ": true,
	}
	for _, e := range env {
		k := strings.SplitN(e, "=", 2)[0]
		if !allowedSet[k] {
			t.Errorf("unexpected default env var: %s", k)
		}
	}
}

// ============================================================
// Violation Classification Tests
// ============================================================

func TestClassifySandboxError_Nil(t *testing.T) {
	v := ClassifySandboxError(nil, nil, "echo hello", BackendLandlock, "standard")
	if v != nil {
		t.Error("nil error should return nil violation")
	}
}

func TestClassifySandboxError_PermissionDenied(t *testing.T) {
	err := &exec.ExitError{ProcessState: nil}
	// Simulate by using a real but completed process
	// Use a simple approach: create an error that contains "Permission denied"
	simErr := &simpleExitError{msg: "Permission denied"}
	output := []byte("cat: /etc/shadow: Permission denied\n")

	v := ClassifySandboxError(simErr, output, "cat /etc/shadow", BackendLandlock, "strict")
	if v == nil {
		t.Fatal("expected violation, got nil")
	}
	if v.Type != ViolationPolicyDenied {
		t.Errorf("Type = %v, want ViolationPolicyDenied", v.Type)
	}
	_ = err // used for type reference
}

func TestClassifySandboxError_SandboxInit(t *testing.T) {
	err := &simpleExitError{msg: "bwrap: failed to setup mounts"}
	output := []byte("bwrap: setting up namespace: Permission denied\n")

	v := ClassifySandboxError(err, output, "ls", BackendBwrap, "standard")
	if v == nil {
		t.Fatal("expected violation, got nil")
	}
	if v.Type != ViolationInitFailed {
		t.Errorf("Type = %v, want ViolationInitFailed", v.Type)
	}
}

func TestClassifySandboxError_NonSandboxError(t *testing.T) {
	// A normal command error (e.g., "command not found") should return nil
	err := &simpleExitError{msg: "exit status 127"}
	output := []byte("bash: nosuchcmd: command not found\n")

	v := ClassifySandboxError(err, output, "nosuchcmd", BackendNone, "standard")
	if v != nil {
		t.Errorf("non-sandbox error should return nil, got %v", v.Type)
	}
}

// simpleExitError is a minimal error for testing
type simpleExitError struct {
	msg string
}

func (e *simpleExitError) Error() string { return e.msg }

// ============================================================
// ViolationType & UserAction String Tests
// ============================================================

func TestViolationTypeString(t *testing.T) {
	tests := []struct {
		v    ViolationType
		want string
	}{
		{ViolationPolicyDenied, "policy_denied"},
		{ViolationInitFailed, "init_failed"},
		{ViolationSeccompKill, "seccomp_kill"},
		{ViolationType(99), "unknown"},
	}
	for _, tt := range tests {
		if got := tt.v.String(); got != tt.want {
			t.Errorf("ViolationType(%d).String() = %q, want %q", tt.v, got, tt.want)
		}
	}
}

func TestUserActionString(t *testing.T) {
	tests := []struct {
		a    UserAction
		want string
	}{
		{ActionCancel, "cancel"},
		{ActionRetryRelaxed, "retry_relaxed"},
		{ActionBypassOnce, "bypass_once"},
		{ActionAddWhitelist, "add_whitelist"},
		{ActionFallbackBackend, "fallback_backend"},
		{UserAction(99), "unknown"},
	}
	for _, tt := range tests {
		if got := tt.a.String(); got != tt.want {
			t.Errorf("UserAction(%d).String() = %q, want %q", tt.a, got, tt.want)
		}
	}
}

// ============================================================
// FormatViolationForLLM Tests
// ============================================================

func TestFormatViolationForLLM_Cancel(t *testing.T) {
	v := &Violation{
		Type:   ViolationPolicyDenied,
		Detail: "access to /etc/shadow denied",
	}
	result := FormatViolationForLLM(v, ActionCancel)
	if !strings.Contains(result, "[SANDBOX_DENIED]") {
		t.Error("cancel format should contain [SANDBOX_DENIED]")
	}
	if !strings.Contains(result, "Do NOT attempt") {
		t.Error("cancel format should contain anti-bypass instruction")
	}
}

func TestFormatViolationForLLM_NonCancel(t *testing.T) {
	v := &Violation{Detail: "test"}
	result := FormatViolationForLLM(v, ActionRetryRelaxed)
	if result != "" {
		t.Errorf("non-cancel format should be empty, got %q", result)
	}
}

// ============================================================
// BuildConfirmation Tests
// ============================================================

func TestBuildConfirmation_PolicyDenied(t *testing.T) {
	v := &Violation{Type: ViolationPolicyDenied}
	c := BuildConfirmation(v, false)

	if c.RecommendedAction != ActionRetryRelaxed {
		t.Errorf("recommended = %v, want ActionRetryRelaxed", c.RecommendedAction)
	}
	if !containsAction(c.AvailableActions, ActionRetryRelaxed) {
		t.Error("should include ActionRetryRelaxed")
	}
	if !containsAction(c.AvailableActions, ActionAddWhitelist) {
		t.Error("should include ActionAddWhitelist")
	}
}

func TestBuildConfirmation_InitFailed_WithFallback(t *testing.T) {
	v := &Violation{Type: ViolationInitFailed}
	c := BuildConfirmation(v, true)

	if !containsAction(c.AvailableActions, ActionFallbackBackend) {
		t.Error("should include ActionFallbackBackend when fallback available")
	}
}

func TestBuildConfirmation_InitFailed_NoFallback(t *testing.T) {
	v := &Violation{Type: ViolationInitFailed}
	c := BuildConfirmation(v, false)

	if containsAction(c.AvailableActions, ActionFallbackBackend) {
		t.Error("should NOT include ActionFallbackBackend when no fallback")
	}
}

func TestBuildConfirmation_SeccompKill(t *testing.T) {
	v := &Violation{Type: ViolationSeccompKill}
	c := BuildConfirmation(v, false)

	if c.RecommendedAction != ActionCancel {
		t.Errorf("seccomp kill recommended = %v, want ActionCancel", c.RecommendedAction)
	}
}

func containsAction(actions []UserAction, target UserAction) bool {
	for _, a := range actions {
		if a == target {
			return true
		}
	}
	return false
}

// ============================================================
// Manager Tests
// ============================================================

func TestManager_Disabled(t *testing.T) {
	cfg := &Config{Mode: "disabled"}
	mgr, err := NewManager(nil, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if mgr.Enabled() {
		t.Error("disabled manager should not be enabled")
	}
	if mgr.ActiveBackend() != BackendNone {
		t.Errorf("disabled backend = %v, want none", mgr.ActiveBackend())
	}
	if mgr.StatusString() != "sandbox: disabled" {
		t.Errorf("status = %q", mgr.StatusString())
	}
}

func TestManager_DefaultConfig(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Mode != "auto" {
		t.Errorf("Mode = %q, want auto", cfg.Mode)
	}
	if cfg.PreferredBackend != "bwrap" {
		t.Errorf("PreferredBackend = %q, want bwrap", cfg.PreferredBackend)
	}
	if cfg.DefaultPolicy != "standard" {
		t.Errorf("DefaultPolicy = %q, want standard", cfg.DefaultPolicy)
	}
	if cfg.SeccompAction != "eperm" {
		t.Errorf("SeccompAction = %q, want eperm", cfg.SeccompAction)
	}
	if !cfg.SharedTmpEnabled() {
		t.Errorf("SharedTmpEnabled() = false, want true (default)")
	}
}

func TestConfig_SharedTmpEnabled(t *testing.T) {
	on, off := true, false

	cases := []struct {
		name string
		cfg  *Config
		want bool
	}{
		{"nil config", nil, true},
		{"unset field defaults true", &Config{}, true},
		{"explicit true", &Config{SharedTmp: &on}, true},
		{"explicit false", &Config{SharedTmp: &off}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.cfg.SharedTmpEnabled(); got != tc.want {
				t.Errorf("SharedTmpEnabled = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestConfig_ResolveSharedTmpDir(t *testing.T) {
	// Explicit override wins regardless of env.
	t.Setenv("XDG_CACHE_HOME", "/xdg")
	t.Setenv("HOME", "/home/u")

	cfg := &Config{SharedTmpDir: "/custom/shared"}
	if got := cfg.ResolveSharedTmpDir(); got != "/custom/shared" {
		t.Errorf("explicit override: got %q, want /custom/shared", got)
	}

	// XDG_CACHE_HOME takes precedence over HOME when the explicit field is empty.
	if got := (&Config{}).ResolveSharedTmpDir(); got != "/xdg/ai-agent/shared-tmp" {
		t.Errorf("XDG branch: got %q", got)
	}

	// Falls back to HOME when XDG is unset.
	t.Setenv("XDG_CACHE_HOME", "")
	if got := (&Config{}).ResolveSharedTmpDir(); got != "/home/u/.cache/ai-agent/shared-tmp" {
		t.Errorf("HOME branch: got %q", got)
	}

	// No env anywhere → empty (caller must handle).
	t.Setenv("HOME", "")
	if got := (&Config{}).ResolveSharedTmpDir(); got != "" {
		t.Errorf("no-env branch: got %q, want empty", got)
	}
}

func TestManager_PruneSharedTmp(t *testing.T) {
	dir := t.TempDir()
	shared := true
	cfg := &Config{
		Mode:             "disabled", // disable backend selection; we only test the prune logic.
		PreferredBackend: "bwrap",
		SharedTmp:        &shared,
		SharedTmpDir:     dir,
	}
	mgr, err := NewManager(nil, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	// Seed: one old file, one fresh file, one old empty subdir.
	oldFile := filepath.Join(dir, "old.txt")
	if err := os.WriteFile(oldFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(oldFile, past, past); err != nil {
		t.Fatal(err)
	}

	freshFile := filepath.Join(dir, "fresh.txt")
	if err := os.WriteFile(freshFile, []byte("y"), 0o600); err != nil {
		t.Fatal(err)
	}

	oldDir := filepath.Join(dir, "old-subdir")
	if err := os.Mkdir(oldDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(oldDir, past, past); err != nil {
		t.Fatal(err)
	}

	// Mode=disabled skips shared-tmp setup but SharedTmpDir() should still
	// work via effectiveSharedTmpDir when Mode != disabled. In disabled mode
	// the backend is nil; however, the prune helper operates off
	// effectiveSharedTmpDir which we exercise by forcing Mode=auto locally.
	mgr.config.Mode = "auto"

	removed, err := mgr.PruneSharedTmp(24 * time.Hour)
	if err != nil {
		t.Fatalf("PruneSharedTmp: %v", err)
	}
	if removed < 2 {
		t.Errorf("expected at least 2 entries removed (old file + old empty subdir), got %d", removed)
	}
	if _, err := os.Stat(freshFile); err != nil {
		t.Errorf("fresh file unexpectedly removed: %v", err)
	}
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Errorf("old file still present: %v", err)
	}
}

func TestManager_PolicyRegistry(t *testing.T) {
	cfg := &Config{Mode: "disabled"}
	mgr, _ := NewManager(nil, cfg)

	policy := PolicyStandard("/tmp", nil)
	mgr.RegisterPolicy(policy)

	got, ok := mgr.GetPolicy("standard")
	if !ok {
		t.Fatal("registered policy not found")
	}
	if got.Name != "standard" {
		t.Errorf("got policy name = %q", got.Name)
	}

	_, ok = mgr.GetPolicy("nonexistent")
	if ok {
		t.Error("nonexistent policy should not be found")
	}
}

func TestManager_RuntimeWhitelist(t *testing.T) {
	cfg := &Config{Mode: "disabled"}
	mgr, _ := NewManager(nil, cfg)

	mgr.AddRuntimeWhitelist("/data/extra")
	mgr.AddRuntimeWhitelist("/data/logs")

	wl := mgr.GetRuntimeWhitelist()
	if len(wl) != 2 {
		t.Fatalf("whitelist len = %d, want 2", len(wl))
	}
	if wl[0] != "/data/extra" || wl[1] != "/data/logs" {
		t.Errorf("whitelist = %v", wl)
	}
}

func TestManager_IsCommandExempt(t *testing.T) {
	cfg := &Config{
		Mode:           "disabled",
		ExemptCommands: []string{"systemctl status", "journalctl"},
	}
	mgr, _ := NewManager(nil, cfg)

	tests := []struct {
		cmd  string
		want bool
	}{
		{"systemctl status sshd", true},
		{"journalctl -f", true},
		{"rm -rf /", false},
		{"echo hello", false},
	}
	for _, tt := range tests {
		if got := mgr.IsCommandExempt(tt.cmd); got != tt.want {
			t.Errorf("IsCommandExempt(%q) = %v, want %v", tt.cmd, got, tt.want)
		}
	}
}

// TestManager_IsCommandExempt_PrefixBoundary locks in the fix for IK2D0N: an
// exempt entry must match the full command name, not merely a string prefix.
// "rm" must exempt "rm" and "rm -rf /tmp" but must NOT exempt "rmdir" or
// "rmrf".
func TestManager_IsCommandExempt_PrefixBoundary(t *testing.T) {
	cfg := &Config{
		Mode:           "disabled",
		ExemptCommands: []string{"rm"},
	}
	mgr, _ := NewManager(nil, cfg)

	tests := []struct {
		cmd  string
		want bool
	}{
		{"rm", true},          // exact match
		{"rm -rf /tmp", true}, // entry followed by space
		{"rm\t-rf", true},     // entry followed by tab
		{"rmdir", false},      // shares prefix but not a separator → NOT exempt
		{"rmrf", false},       // shares prefix but no separator → NOT exempt
		{"rmxxx", false},      // shares prefix but no separator → NOT exempt
		{"r m", false},        // does not start with "rm" as a token
		{"ls rm", false},      // entry not at start
		{"", false},           // empty command
	}
	for _, tt := range tests {
		if got := mgr.IsCommandExempt(tt.cmd); got != tt.want {
			t.Errorf("IsCommandExempt(%q) = %v, want %v", tt.cmd, got, tt.want)
		}
	}
}

// ============================================================
// Context Tests
// ============================================================

func TestContext_WithAndFrom(t *testing.T) {
	cfg := &Config{Mode: "disabled"}
	mgr, _ := NewManager(nil, cfg)

	ctx := WithContext(context.Background(), mgr)
	got := FromContext(ctx)
	if got != mgr {
		t.Error("manager from context should match")
	}
}

func TestContext_NoManager(t *testing.T) {
	got := FromContext(context.Background())
	if got != nil {
		t.Error("empty context should return nil manager")
	}
}

// ============================================================
// DefaultNonInteractivePolicy Tests
// ============================================================

func TestDefaultNonInteractivePolicy(t *testing.T) {
	p := DefaultNonInteractivePolicy()
	if p.OnViolation != ActionCancel {
		t.Errorf("OnViolation = %v, want ActionCancel", p.OnViolation)
	}
	if !p.AllowFallback {
		t.Error("AllowFallback should be true")
	}
	if p.AllowUnsandboxed {
		t.Error("AllowUnsandboxed should be false")
	}
}

// ============================================================
// isPermissionViolation / isSandboxInitError Tests
// ============================================================

func TestIsPermissionViolation(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		output  string
		backend BackendType
		want    bool
	}{
		{
			name:    "Go error with Operation not permitted",
			err:     &simpleExitError{msg: "Operation not permitted"},
			output:  "",
			backend: BackendLandlock,
			want:    true,
		},
		{
			name:    "Go error with Permission denied",
			err:     &simpleExitError{msg: "Permission denied"},
			output:  "",
			backend: BackendBwrap,
			want:    true,
		},
		{
			name:    "stderr with Errno 1 on bwrap",
			err:     &simpleExitError{msg: "exit status 1"},
			output:  "[Errno 1] Operation not permitted\n",
			backend: BackendBwrap,
			want:    true,
		},
		{
			name:    "stderr with Errno 13 on landlock",
			err:     &simpleExitError{msg: "exit status 1"},
			output:  "[Errno 13] Permission denied: '/etc/shadow'\n",
			backend: BackendLandlock,
			want:    true,
		},
		{
			name:    "stderr Permission denied but BackendNone",
			err:     &simpleExitError{msg: "exit status 1"},
			output:  "[Errno 13] Permission denied\n",
			backend: BackendNone,
			want:    false,
		},
		{
			name:    "normal command error",
			err:     &simpleExitError{msg: "exit status 127"},
			output:  "command not found\n",
			backend: BackendLandlock,
			want:    false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isPermissionViolation(tt.err, tt.output, tt.backend); got != tt.want {
				t.Errorf("isPermissionViolation = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIsSandboxInitError(t *testing.T) {
	tests := []struct {
		name   string
		output string
		err    error
		want   bool
	}{
		{"bwrap output", "bwrap: setting up namespace\n", &simpleExitError{msg: "exit 1"}, true},
		{"sandbox output", "sandbox: landlock: create ruleset\n", &simpleExitError{msg: "exit 1"}, true},
		{"create ruleset error", "", &simpleExitError{msg: "create ruleset: ENOSYS"}, true},
		{"bwrap in error", "", &simpleExitError{msg: "bwrap: failed"}, true},
		{"normal error", "file not found\n", &simpleExitError{msg: "exit 1"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isSandboxInitError(tt.output, tt.err); got != tt.want {
				t.Errorf("isSandboxInitError = %v, want %v", got, tt.want)
			}
		})
	}
}

// ============================================================
// extractViolationDetail Tests
// ============================================================

func TestExtractViolationDetail(t *testing.T) {
	output := "some output\ncat: /etc/shadow: Permission denied\nmore output"
	detail := extractViolationDetail(output)
	if !strings.Contains(detail, "Permission denied") {
		t.Errorf("detail = %q, want to contain 'Permission denied'", detail)
	}
}

func TestExtractViolationDetail_LongOutput(t *testing.T) {
	output := strings.Repeat("x", 300)
	detail := extractViolationDetail(output)
	if len(detail) > 204 { // 200 + "..."
		t.Errorf("detail length = %d, should be truncated", len(detail))
	}
}

// ============================================================
// containsPermissionError Tests
// ============================================================

func TestContainsPermissionError(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"Operation not permitted", true},
		{"Permission denied", true},
		{"EPERM", true},
		{"EACCES", true},
		{"file not found", false},
		{"exit status 1", false},
	}
	for _, tt := range tests {
		if got := containsPermissionError(tt.input); got != tt.want {
			t.Errorf("containsPermissionError(%q) = %v, want %v", tt.input, got, tt.want)
		}
	}
}

// ============================================================
// StatusString Tests
// ============================================================

func TestManager_StatusString_Variants(t *testing.T) {
	// disabled
	cfg := &Config{Mode: "disabled"}
	mgr, _ := NewManager(nil, cfg)
	if s := mgr.StatusString(); s != "sandbox: disabled" {
		t.Errorf("status = %q", s)
	}

	// auto mode (depends on system — just check it doesn't panic and has "backend=")
	mgr2, _ := NewManager(nil, nil)
	s := mgr2.StatusString()
	if !strings.Contains(s, "backend=") || !strings.Contains(s, "seccomp=") {
		t.Errorf("unexpected status format: %q", s)
	}
}

// ============================================================
// Violation.Error() Tests
// ============================================================

func TestViolation_Error(t *testing.T) {
	v := &Violation{
		Type:   ViolationPolicyDenied,
		Detail: "access to /root denied",
	}
	errStr := v.Error()
	if !strings.Contains(errStr, "policy_denied") || !strings.Contains(errStr, "/root") {
		t.Errorf("Error() = %q", errStr)
	}
}

// ============================================================
// Manager.Enabled() Tests
// ============================================================

func TestManager_Enabled_Auto(t *testing.T) {
	// With auto mode and available backends, should be enabled
	mgr, _ := NewManager(nil, nil)
	// At minimum seccomp should be available on Linux
	if !mgr.Enabled() {
		t.Log("WARNING: sandbox not enabled on this system (no backends available)")
	}
}

// ============================================================
// Manager.HasFallbackBackend Tests
// ============================================================

func TestManager_HasFallbackBackend_Disabled(t *testing.T) {
	cfg := &Config{Mode: "disabled"}
	mgr, _ := NewManager(nil, cfg)
	if mgr.HasFallbackBackend() {
		t.Error("disabled manager should not have fallback")
	}
}

// ============================================================
// Process — verify env filtering and process group setup
// ============================================================

func TestNewProcess_EnvFiltering(t *testing.T) {
	cfg := &Config{Mode: "disabled"}
	mgr, _ := NewManager(nil, cfg)

	policy := &SandboxPolicy{
		Name:       "test",
		InheritEnv: []string{"PATH"},
	}

	proc := mgr.NewProcess(context.Background(), policy, "echo", "hello")

	for _, env := range proc.cmd.Env {
		k := strings.SplitN(env, "=", 2)[0]
		if k != "PATH" {
			t.Errorf("unexpected env var in process: %s", k)
		}
	}
}

func TestNewProcess_ProcessGroup(t *testing.T) {
	cfg := &Config{Mode: "disabled"}
	mgr, _ := NewManager(nil, cfg)

	policy := &SandboxPolicy{Name: "test"}
	proc := mgr.NewProcess(context.Background(), policy, "echo")

	if proc.cmd.SysProcAttr == nil || !proc.cmd.SysProcAttr.Setpgid {
		t.Error("process should have Setpgid = true")
	}
}

func TestNewProcess_RuntimeWhitelist(t *testing.T) {
	cfg := &Config{Mode: "disabled"}
	mgr, _ := NewManager(nil, cfg)
	mgr.AddRuntimeWhitelist("/data/extra")

	policy := &SandboxPolicy{Name: "test", PathRules: []PathRule{
		{Path: "/tmp", Access: CapFSRead},
	}}
	proc := mgr.NewProcess(context.Background(), policy, "echo")

	// Policy should now include the whitelisted path
	found := false
	for _, r := range proc.policy.PathRules {
		if r.Path == "/data/extra" {
			found = true
			if r.Access&CapFSRead == 0 {
				t.Error("whitelisted path should have read access")
			}
		}
	}
	if !found {
		t.Error("runtime whitelist path should be added to process policy")
	}
}

// ============================================================
// Process command and policy accessors
// ============================================================

func TestProcess_Accessors(t *testing.T) {
	cfg := &Config{Mode: "disabled"}
	mgr, _ := NewManager(nil, cfg)
	policy := &SandboxPolicy{Name: "mytest"}
	proc := mgr.NewProcess(context.Background(), policy, "echo", "hello")

	if proc.PolicyName() != "mytest" {
		t.Errorf("PolicyName = %q", proc.PolicyName())
	}
	if proc.Backend() != BackendNone {
		t.Errorf("Backend = %v", proc.Backend())
	}
	cmd := proc.Command()
	if !strings.Contains(cmd, "echo") || !strings.Contains(cmd, "hello") {
		t.Errorf("Command = %q", cmd)
	}
}

// ============================================================
// Process.SetDir / SetStdin
// ============================================================

func TestProcess_Setters(t *testing.T) {
	cfg := &Config{Mode: "disabled"}
	mgr, _ := NewManager(nil, cfg)
	policy := &SandboxPolicy{Name: "test"}
	proc := mgr.NewProcess(context.Background(), policy, "echo")

	proc.SetDir("/tmp")
	if proc.cmd.Dir != "/tmp" {
		t.Errorf("Dir = %q", proc.cmd.Dir)
	}

	r := strings.NewReader("test input")
	proc.SetStdin(r)
	if proc.cmd.Stdin != r {
		t.Error("Stdin not set")
	}
}

// ============================================================
// Process.CombinedOutput — disabled sandbox should execute directly
// ============================================================

func TestProcess_CombinedOutput_NoSandbox(t *testing.T) {
	cfg := &Config{Mode: "disabled"}
	mgr, _ := NewManager(nil, cfg)
	policy := &SandboxPolicy{Name: "test", InheritEnv: []string{"PATH"}}

	proc := mgr.NewProcess(context.Background(), policy, "echo", "sandbox_test_output")
	output, err := proc.CombinedOutput()
	if err != nil {
		t.Fatalf("CombinedOutput: %v", err)
	}
	if !strings.Contains(string(output), "sandbox_test_output") {
		t.Errorf("output = %q", string(output))
	}
}

// ============================================================
// Manager seccomp-only mode (preferred_backend = seccomp-only)
// ============================================================

func TestManager_SeccompOnlyBackend(t *testing.T) {
	cfg := &Config{
		Mode:             "enabled",
		PreferredBackend: "seccomp-only",
	}
	mgr, _ := NewManager(nil, cfg)
	if mgr.ActiveBackend() != BackendNone {
		t.Errorf("backend = %v, want none (seccomp-only)", mgr.ActiveBackend())
	}
}

// ============================================================
// Audit Logger Tests
// ============================================================

func TestAuditLogger_Disabled(t *testing.T) {
	// Empty path → disabled
	al, err := NewAuditLogger("")
	if err != nil {
		t.Fatalf("NewAuditLogger(\"\") error: %v", err)
	}
	if al.Enabled() {
		t.Error("audit logger with empty path should be disabled")
	}
	// All methods should be no-ops
	al.LogExec(BackendBwrap, "standard", "echo test", "/tmp", "success", "")
	al.LogViolation(BackendBwrap, "standard", "rm -rf /", "/tmp", "path blocked")
	al.LogUserAction("rm -rf /", "cancel", "user denied")
	al.LogBypass("echo test", "approved")
	al.LogInit(BackendBwrap, true, "test")
	al.Close()
}

func TestAuditLogger_Enabled(t *testing.T) {
	logPath := t.TempDir() + "/audit.log"
	al, err := NewAuditLogger(logPath)
	if err != nil {
		t.Fatalf("NewAuditLogger error: %v", err)
	}
	defer al.Close()

	if !al.Enabled() {
		t.Error("audit logger should be enabled")
	}

	al.LogExec(BackendBwrap, "standard", "echo hello", "/data", "success", "")
	al.LogViolation(BackendBwrap, "strict", "rm -rf /", "/data", "path not in policy")
	al.LogUserAction("rm -rf /", "cancel", "user denied")
	al.LogBypass("echo test", "user approved L0 risk=high")
	al.LogInit(BackendBwrap, true, "mode=auto")

	al.Close()

	// Verify file has content
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	content := string(data)

	// Check each event type is logged
	for _, want := range []string{"EXEC", "VIOLATION", "USER_ACTION", "BYPASS", "INIT"} {
		if !strings.Contains(content, want) {
			t.Errorf("audit log missing event type %q", want)
		}
	}
	// Check command content is logged
	if !strings.Contains(content, "echo hello") {
		t.Error("audit log missing command content")
	}
	if !strings.Contains(content, "rm -rf /") {
		t.Error("audit log missing violation command")
	}
}

func TestAuditLogger_NilSafe(t *testing.T) {
	// Nil audit logger should not panic
	var al *AuditLogger
	al.Log(AuditEvent{Type: AuditEventExec})
	al.LogExec(BackendBwrap, "standard", "echo test", "/tmp", "success", "")
	al.Close()
}

func TestManager_AuditLog(t *testing.T) {
	// Manager without audit config returns disabled logger
	mgr, _ := NewManager(nil, nil)
	al := mgr.AuditLog()
	if al.Enabled() {
		t.Error("default manager should have disabled audit logger")
	}
}

func TestManager_AuditLog_Enabled(t *testing.T) {
	logPath := t.TempDir() + "/audit.log"
	cfg := &Config{
		Mode:             "enabled",
		PreferredBackend: "seccomp-only",
		AuditLogPath:     logPath,
	}
	mgr, err := NewManager(nil, cfg)
	if err != nil {
		t.Fatalf("NewManager error: %v", err)
	}
	defer mgr.Close()

	al := mgr.AuditLog()
	if !al.Enabled() {
		t.Error("manager with audit_log_path should have enabled audit logger")
	}

	al.LogExec(BackendNone, "standard", "ls -la", "/tmp", "success", "")

	mgr.Close()

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	if !strings.Contains(string(data), "EXEC") {
		t.Error("audit log should contain EXEC event")
	}
}

func TestManager_GetWorkDir(t *testing.T) {
	// Default: returns cwd
	mgr, _ := NewManager(nil, nil)
	wd := mgr.GetWorkDir()
	if wd == "" || wd == "." {
		t.Error("GetWorkDir should return a real path when no config")
	}

	// With config
	cfg := &Config{
		Mode:    "enabled",
		WorkDir: "/custom/workdir",
	}
	mgr2, _ := NewManager(nil, cfg)
	if mgr2.GetWorkDir() != "/custom/workdir" {
		t.Errorf("GetWorkDir = %q, want /custom/workdir", mgr2.GetWorkDir())
	}
}

func TestManager_UserFriendlyStatus(t *testing.T) {
	// Disabled
	cfg := &Config{Mode: "disabled"}
	mgr, _ := NewManager(nil, cfg)
	msg, isWarn := mgr.UserFriendlyStatus()
	if !isWarn {
		t.Error("disabled should be warning")
	}
	if !strings.Contains(msg, "禁用") {
		t.Errorf("disabled message = %q, want containing 禁用", msg)
	}

	// Nil manager
	var nilMgr *Manager
	msg, isWarn = nilMgr.UserFriendlyStatus()
	if !isWarn {
		t.Error("nil manager should be warning")
	}
	if !strings.Contains(msg, "未初始化") {
		t.Errorf("nil message = %q, want containing 未初始化", msg)
	}
}

func TestManager_Close(t *testing.T) {
	// Close without audit logger should not panic
	mgr, _ := NewManager(nil, nil)
	if err := mgr.Close(); err != nil {
		t.Errorf("Close error: %v", err)
	}

	// Close with audit logger
	logPath := t.TempDir() + "/audit.log"
	cfg := &Config{Mode: "enabled", PreferredBackend: "seccomp-only", AuditLogPath: logPath}
	mgr2, _ := NewManager(nil, cfg)
	if err := mgr2.Close(); err != nil {
		t.Errorf("Close with audit error: %v", err)
	}
}

// ============================================================
// Fallback Backend Tests (issue #12)
// ============================================================

// TestProcessSetBackendOverride verifies the per-process backend override used
// by the ActionFallbackBackend confirmation choice: execution routes to the
// override backend and Backend() reports it, while the manager's active
// backend stays untouched.
//
// 平台语义分叉（CI 回归教训，issue #12）：生产路径从不使用零值后端
// （selectBackend 用 DetectBwrap 解析出的路径构造，且经 caps.BwrapAvailable
// 门控）；这里用 NewBwrapBackendWithSharedTmp("", "") 模拟「备用后端在当前
// 平台不可用」。Linux 真实实现的 WrapCommand 会把 cmd.Path 换成 bwrap 路径，
// 空路径必须 fail-closed 报错（绝不能静默降级为裸执行）；darwin 桩的
// WrapCommand 是 no-op，命令直接执行成功。
func TestProcessSetBackendOverride(t *testing.T) {
	cfg := &Config{Mode: "disabled"}
	mgr, err := NewManager(nil, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	fb := NewBwrapBackendWithSharedTmp("", "")
	proc := mgr.NewProcess(context.Background(), PolicyStandard(t.TempDir(), nil), "echo", "override_ok")
	proc.SetBackend(fb)

	// ① 覆盖路由断言（跨平台一致）。
	if got := proc.Backend(); got != BackendBwrap {
		t.Errorf("proc.Backend() = %q after SetBackend, want %q", got, BackendBwrap)
	}
	// The override must not leak into the manager (disabled mode → none).
	if got := mgr.ActiveBackend(); got != BackendNone {
		t.Errorf("SetBackend mutated the manager's active backend: %q (disabled mode)", got)
	}

	// ② 执行语义断言（按平台分叉，见函数注释）。
	out, err := proc.CombinedOutput()
	if runtime.GOOS == "linux" {
		// 不可用的 bwrap 后端（空路径）必须 fail-closed，且错误可读
		// （WrapCommand 空路径守卫），而不是 exec: no command。
		if err == nil {
			t.Fatalf("unusable override backend must fail closed on linux, got success: %q", out)
		}
		if !strings.Contains(err.Error(), "bwrap") {
			t.Errorf("expected bwrap-specific error for unconfigured backend, got: %v", err)
		}
	} else {
		// darwin 等非 Linux 平台：桩不包装命令，直接执行成功。
		if err != nil {
			t.Fatalf("execution with override backend failed: %v", err)
		}
		if !strings.Contains(string(out), "override_ok") {
			t.Errorf("output = %q, want containing %q", out, "override_ok")
		}
	}
}

// TestProcessBackendWithoutOverride verifies that without an explicit override
// a process keeps using the manager's active backend (regression guard for
// the override path added in issue #12).
func TestProcessBackendWithoutOverride(t *testing.T) {
	cfg := &Config{Mode: "disabled"}
	mgr, err := NewManager(nil, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	proc := mgr.NewProcess(context.Background(), PolicyStandard(t.TempDir(), nil), "echo", "no_override")
	if got, want := proc.Backend(), mgr.ActiveBackend(); got != want {
		t.Errorf("proc.Backend() = %q, want manager active backend %q", got, want)
	}
}

// TestManagerFallbackBackendWithoutBwrap verifies FallbackBackend stays nil
// when no fallback exists (manager without an active FS backend), mirroring
// HasFallbackBackend so the confirmation menu and execution path agree.
func TestManagerFallbackBackendWithoutBwrap(t *testing.T) {
	cfg := &Config{Mode: "disabled"}
	mgr, err := NewManager(nil, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	if mgr.HasFallbackBackend() {
		t.Skip("this platform reports a fallback backend; nil-case cannot be exercised here")
	}
	if got := mgr.FallbackBackend(); got != nil {
		t.Errorf("FallbackBackend() = %v, want nil when HasFallbackBackend() is false", got)
	}
}
