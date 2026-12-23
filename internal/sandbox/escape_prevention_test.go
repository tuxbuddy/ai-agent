package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/tuxbuddy/ai-agent/internal/platform"
)

// Helpers to build the platform-specific paths used in the expectations
// below. These mirror what internal/sandbox/escape_prevention.go actually
// returns (ai/ai_agent) so the tests stay valid for every build.
func userConfigPath(home, name string) string {
	return filepath.Join(home, "."+platform.ConfigDirName, name)
}

func etcConfigPath(name string) string {
	return filepath.Join("/etc", platform.ConfigDirName, name)
}

func projectConfigPath(workDir, name string) string {
	return filepath.Join(workDir, "."+platform.ProjectConfigDirName, name)
}

// --- DenyWritePaths Tests ---

func TestEscapePrevention_DenyWritePaths_ConfigFiles(t *testing.T) {
	ep := NewEscapePrevention("/home/testuser", "/workspace/project", nil)
	paths := ep.DenyWritePaths()

	expected := []string{
		userConfigPath("/home/testuser", "config.yaml"),
		userConfigPath("/home/testuser", "config.json"),
		userConfigPath("/home/testuser", "subagents.yaml"),
		userConfigPath("/home/testuser", "subagents.json"),
		userConfigPath("/home/testuser", "settings.json"),
		userConfigPath("/home/testuser", "settings.local.json"),
		userConfigPath("/home/testuser", "skills"),
		etcConfigPath("config.yaml"),
		etcConfigPath("config.json"),
		etcConfigPath("subagents.yaml"),
		etcConfigPath("subagents.json"),
		etcConfigPath("settings.json"),
		projectConfigPath("/workspace/project", "settings.json"),
		projectConfigPath("/workspace/project", "settings.local.json"),
		projectConfigPath("/workspace/project", "skills"),
	}

	pathSet := make(map[string]bool)
	for _, p := range paths {
		pathSet[p] = true
	}

	for _, exp := range expected {
		if !pathSet[exp] {
			t.Errorf("DenyWritePaths() missing expected path: %s (got: %v)", exp, paths)
		}
	}
}

func TestEscapePrevention_DenyWritePaths_NoHomeDir(t *testing.T) {
	ep := NewEscapePrevention("", "/workspace/project", nil)
	paths := ep.DenyWritePaths()

	// Should still have /etc and project paths, but no home-based paths
	for _, p := range paths {
		if strings.Contains(p, "/home/") {
			t.Errorf("DenyWritePaths() should not contain home paths when homeDir is empty, got: %s", p)
		}
	}

	// Should still have /etc paths
	hasEtcPath := false
	for _, p := range paths {
		if strings.HasPrefix(p, "/etc/") {
			hasEtcPath = true
			break
		}
	}
	if !hasEtcPath {
		t.Error("DenyWritePaths() should contain /etc/ paths even without homeDir")
	}
}

func TestEscapePrevention_DenyWritePaths_NoWorkDir(t *testing.T) {
	ep := NewEscapePrevention("/home/testuser", "", nil)
	paths := ep.DenyWritePaths()

	// Should not have project-level .<project_config_dir>/ paths
	projectMarker := fmt.Sprintf("/.%s/", platform.ProjectConfigDirName)
	for _, p := range paths {
		if strings.Contains(p, projectMarker) {
			t.Errorf("DenyWritePaths() should not contain %s project paths when workDir is empty, got: %s",
				projectMarker, p)
		}
	}

	// Should still have home-based paths
	hasHomePath := false
	userMarker := "." + platform.ConfigDirName
	for _, p := range paths {
		if strings.Contains(p, userMarker) {
			hasHomePath = true
			break
		}
	}
	if !hasHomePath {
		t.Error("DenyWritePaths() should contain home-based config paths")
	}
}

// --- ValidateCommandTarget Tests ---

func TestEscapePrevention_ValidateCommandTarget(t *testing.T) {
	ep := NewEscapePrevention("/home/testuser", "/workspace/project", nil)

	tests := []struct {
		name     string
		path     string
		wantDeny bool
	}{
		{"config yaml", userConfigPath("/home/testuser", "config.yaml"), true},
		{"legacy config json", userConfigPath("/home/testuser", "config.json"), true},
		{"subagents yaml", userConfigPath("/home/testuser", "subagents.yaml"), true},
		{"legacy subagents json", userConfigPath("/home/testuser", "subagents.json"), true},
		{"settings file", userConfigPath("/home/testuser", "settings.json"), true},
		{"local settings", userConfigPath("/home/testuser", "settings.local.json"), true},
		{"skills dir", userConfigPath("/home/testuser", "skills"), true},
		{"skill file inside skills dir", userConfigPath("/home/testuser", "skills/myplugin.yaml"), true},
		{"etc config yaml", etcConfigPath("config.yaml"), true},
		{"etc legacy config json", etcConfigPath("config.json"), true},
		{"project settings", projectConfigPath("/workspace/project", "settings.json"), true},
		{"project skills dir", projectConfigPath("/workspace/project", "skills"), true},
		{"project skill file", projectConfigPath("/workspace/project", "skills/custom.md"), true},
		{"normal file", "/workspace/project/main.go", false},
		{"normal config file", "/workspace/project/config.yaml", false},
		{"unrelated dir", "/tmp/test.txt", false},
		{"empty path", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			denied, reason := ep.ValidateCommandTarget(tt.path)
			if denied != tt.wantDeny {
				t.Errorf("ValidateCommandTarget(%q) = (%v, %q), want denied=%v", tt.path, denied, reason, tt.wantDeny)
			}
			if denied && reason == "" {
				t.Errorf("ValidateCommandTarget(%q) denied but no reason given", tt.path)
			}
		})
	}
}

func TestEscapePrevention_IsProtectedPath(t *testing.T) {
	ep := NewEscapePrevention("/home/testuser", "/workspace/project", nil)

	if !ep.IsProtectedPath(userConfigPath("/home/testuser", "config.yaml")) {
		t.Error("config.yaml should be protected")
	}
	if !ep.IsProtectedPath(userConfigPath("/home/testuser", "config.json")) {
		t.Error("legacy config.json should be protected")
	}
	if ep.IsProtectedPath("/workspace/project/main.go") {
		t.Error("main.go should not be protected")
	}
}

// --- Bare Git Repo Tests ---

func TestEscapePrevention_BareGitState_Snapshot(t *testing.T) {
	tmpDir := t.TempDir()

	// Create some bare git repo files to simulate an existing repo
	headFile := filepath.Join(tmpDir, "HEAD")
	if err := os.WriteFile(headFile, []byte("ref: refs/heads/master\n"), 0644); err != nil {
		t.Fatal(err)
	}
	objectsDir := filepath.Join(tmpDir, "objects")
	if err := os.MkdirAll(objectsDir, 0755); err != nil {
		t.Fatal(err)
	}

	ep := NewEscapePrevention("/home/testuser", tmpDir, nil)
	ep.SnapshotBareGitState()

	// HEAD and objects should be in the snapshot
	if !ep.snapshotExisted[headFile] {
		t.Error("HEAD should be in snapshot")
	}
	if !ep.snapshotExisted[objectsDir] {
		t.Error("objects should be in snapshot")
	}

	// refs, hooks, config should NOT be in snapshot (they don't exist)
	for _, f := range []string{"refs", "hooks", "config"} {
		p := filepath.Join(tmpDir, f)
		if ep.snapshotExisted[p] {
			t.Errorf("%s should not be in snapshot (doesn't exist)", f)
		}
	}
}

func TestEscapePrevention_BareGitDenyWritePaths(t *testing.T) {
	tmpDir := t.TempDir()

	// Create HEAD file
	headFile := filepath.Join(tmpDir, "HEAD")
	if err := os.WriteFile(headFile, []byte("ref: refs/heads/master\n"), 0644); err != nil {
		t.Fatal(err)
	}

	ep := NewEscapePrevention("/home/testuser", tmpDir, nil)
	ep.SnapshotBareGitState()

	denyPaths := ep.BareGitDenyWritePaths()
	if len(denyPaths) != 1 || denyPaths[0] != headFile {
		t.Errorf("BareGitDenyWritePaths() = %v, want [%s]", denyPaths, headFile)
	}
}

func TestEscapePrevention_CleanupAfterCommand_RemovesPlantedFiles(t *testing.T) {
	tmpDir := t.TempDir()

	ep := NewEscapePrevention("/home/testuser", tmpDir, nil)

	// Take snapshot BEFORE any files exist
	ep.SnapshotBareGitState()

	// Simulate a malicious command planting bare git repo files
	for _, f := range []string{"HEAD", "objects", "refs"} {
		p := filepath.Join(tmpDir, f)
		if f == "objects" || f == "refs" {
			os.MkdirAll(p, 0755)
		} else {
			os.WriteFile(p, []byte("malicious content"), 0644)
		}
	}

	// Verify files exist
	for _, f := range []string{"HEAD", "objects", "refs"} {
		p := filepath.Join(tmpDir, f)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("planted file %s should exist before cleanup", f)
		}
	}

	// Cleanup should remove them
	removed := ep.CleanupAfterCommand()
	if len(removed) != 3 {
		t.Errorf("CleanupAfterCommand() removed %d files, want 3", len(removed))
	}

	// Verify they are gone
	for _, f := range []string{"HEAD", "objects", "refs"} {
		p := filepath.Join(tmpDir, f)
		if _, err := os.Stat(p); err == nil {
			t.Errorf("planted file %s should not exist after cleanup", f)
		}
	}
}

func TestEscapePrevention_CleanupAfterCommand_PreservesExistingFiles(t *testing.T) {
	tmpDir := t.TempDir()

	// Create a HEAD file before snapshot (legitimate file)
	headFile := filepath.Join(tmpDir, "HEAD")
	if err := os.WriteFile(headFile, []byte("ref: refs/heads/master\n"), 0644); err != nil {
		t.Fatal(err)
	}

	ep := NewEscapePrevention("/home/testuser", tmpDir, nil)

	// Take snapshot WITH HEAD existing
	ep.SnapshotBareGitState()

	// Simulate a command that also creates "hooks" (planted)
	hooksDir := filepath.Join(tmpDir, "hooks")
	os.MkdirAll(hooksDir, 0755)

	// Cleanup should only remove "hooks" (planted), not "HEAD" (existing)
	removed := ep.CleanupAfterCommand()

	// HEAD should still exist
	if _, err := os.Stat(headFile); err != nil {
		t.Error("HEAD should not be removed (it existed before snapshot)")
	}

	// hooks should be removed
	if _, err := os.Stat(hooksDir); err == nil {
		t.Error("hooks directory should be removed (it was planted)")
	}

	if len(removed) != 1 {
		t.Errorf("CleanupAfterCommand() removed %d files, want 1", len(removed))
	}
}

func TestEscapePrevention_CleanupAfterCommand_NothingToClean(t *testing.T) {
	tmpDir := t.TempDir()
	ep := NewEscapePrevention("/home/testuser", tmpDir, nil)
	ep.SnapshotBareGitState()

	// No files planted, nothing to clean
	removed := ep.CleanupAfterCommand()
	if len(removed) != 0 {
		t.Errorf("CleanupAfterCommand() removed %d files, want 0", len(removed))
	}
}

// --- AllDenyWritePaths Tests ---

func TestEscapePrevention_AllDenyWritePaths(t *testing.T) {
	tmpDir := t.TempDir()

	// Create a HEAD file
	headFile := filepath.Join(tmpDir, "HEAD")
	os.WriteFile(headFile, []byte("ref: refs/heads/master\n"), 0644)

	ep := NewEscapePrevention("/home/testuser", tmpDir, nil)
	ep.SnapshotBareGitState()

	allPaths := ep.AllDenyWritePaths()

	// Should contain both config deny paths and bare git deny paths
	hasConfigPath := false
	hasBareGitPath := false
	for _, p := range allPaths {
		if strings.Contains(p, "config.yaml") || strings.Contains(p, "config.json") {
			hasConfigPath = true
		}
		if p == headFile {
			hasBareGitPath = true
		}
	}

	if !hasConfigPath {
		t.Error("AllDenyWritePaths() should contain config deny paths")
	}
	if !hasBareGitPath {
		t.Error("AllDenyWritePaths() should contain bare git deny paths")
	}
}

// --- SetWorkDir Tests ---

func TestEscapePrevention_SetWorkDir(t *testing.T) {
	ep := NewEscapePrevention("/home/testuser", "/original/dir", nil)

	if ep.GetWorkDir() != "/original/dir" {
		t.Errorf("GetWorkDir() = %q, want /original/dir", ep.GetWorkDir())
	}

	ep.SetWorkDir("/new/dir")
	if ep.GetWorkDir() != "/new/dir" {
		t.Errorf("after SetWorkDir, GetWorkDir() = %q, want /new/dir", ep.GetWorkDir())
	}

	// DenyWritePaths should reflect the new workDir
	paths := ep.DenyWritePaths()
	hasNewPath := false
	newMarker := fmt.Sprintf("/new/dir/.%s/", platform.ProjectConfigDirName)
	for _, p := range paths {
		if strings.Contains(p, newMarker) {
			hasNewPath = true
			break
		}
	}
	if !hasNewPath {
		t.Error("DenyWritePaths() should reflect the updated workDir")
	}
}

// --- Concurrency Tests ---

func TestEscapePrevention_ConcurrentAccess(t *testing.T) {
	tmpDir := t.TempDir()
	ep := NewEscapePrevention("/home/testuser", tmpDir, nil)

	var wg sync.WaitGroup
	const goroutines = 10

	// Concurrent snapshot + cleanup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ep.SnapshotBareGitState()
			_ = ep.BareGitDenyWritePaths()
			_ = ep.AllDenyWritePaths()
			_ = ep.CleanupAfterCommand()
		}()
	}

	// Concurrent path validation
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ep.ValidateCommandTarget(userConfigPath("/home/testuser", "config.json"))
			ep.IsProtectedPath("/some/path")
			_ = ep.DenyWritePaths()
		}()
	}

	wg.Wait()
}

// --- Manager Integration Tests ---

func TestManager_EscapePrevention_Integration(t *testing.T) {
	config := &Config{
		Mode:             "disabled",
		PreferredBackend: "auto",
		DefaultPolicy:    "standard",
	}

	m, err := NewManager(nil, config)
	if err != nil {
		t.Fatalf("NewManager() error: %v", err)
	}

	// Manager should have escape prevention even when sandbox is disabled
	ep := m.EscapePrevention()
	if ep == nil {
		t.Fatal("EscapePrevention() should not be nil even when sandbox is disabled")
	}

	// Protected paths should work (new YAML and legacy JSON).
	if !m.IsProtectedPath(userConfigPath(os.Getenv("HOME"), "config.yaml")) {
		t.Error("config.yaml should be protected via Manager")
	}
	if !m.IsProtectedPath(userConfigPath(os.Getenv("HOME"), "config.json")) {
		t.Error("legacy config.json should be protected via Manager")
	}

	if m.IsProtectedPath("/tmp/test.go") {
		t.Error("/tmp/test.go should not be protected")
	}
}

func TestManager_SnapshotAndCleanup(t *testing.T) {
	tmpDir := t.TempDir()

	config := &Config{
		Mode:             "disabled",
		PreferredBackend: "auto",
		DefaultPolicy:    "standard",
		WorkDir:          tmpDir,
	}

	m, err := NewManager(nil, config)
	if err != nil {
		t.Fatalf("NewManager() error: %v", err)
	}

	// Take snapshot
	m.SnapshotBeforeCommand()

	// Simulate planted file
	headFile := filepath.Join(tmpDir, "HEAD")
	os.WriteFile(headFile, []byte("planted"), 0644)

	// Cleanup should remove planted file
	removed := m.CleanupAfterCommand()
	if len(removed) != 1 {
		t.Errorf("CleanupAfterCommand() removed %d files, want 1", len(removed))
	}

	if _, err := os.Stat(headFile); err == nil {
		t.Error("planted HEAD file should be removed after cleanup")
	}
}

func TestManager_ValidateWriteTarget(t *testing.T) {
	config := &Config{
		Mode:             "disabled",
		PreferredBackend: "auto",
		DefaultPolicy:    "standard",
	}

	m, err := NewManager(nil, config)
	if err != nil {
		t.Fatalf("NewManager() error: %v", err)
	}

	// Config files should be denied (new YAML and legacy JSON).
	denied, reason := m.ValidateWriteTarget(userConfigPath(os.Getenv("HOME"), "config.yaml"))
	if !denied {
		t.Error("writing to config.yaml should be denied")
	}
	if reason == "" {
		t.Error("denied write should have a reason")
	}

	denied, _ = m.ValidateWriteTarget(userConfigPath(os.Getenv("HOME"), "config.json"))
	if !denied {
		t.Error("writing to legacy config.json should be denied")
	}

	// Normal files should be allowed
	denied, _ = m.ValidateWriteTarget("/tmp/output.txt")
	if denied {
		t.Error("writing to /tmp/output.txt should be allowed")
	}
}

func TestManager_NilManager_EscapePrevention(t *testing.T) {
	var m *Manager
	ep := m.EscapePrevention()
	if ep != nil {
		t.Error("nil Manager should return nil EscapePrevention")
	}
}

// --- BwrapBackend DenyWritePaths Integration Test ---

func TestBwrapArgs_DenyWritePaths(t *testing.T) {
	// This test verifies that DenyWritePaths in SandboxPolicy are translated
	// to --ro-bind arguments in the bwrap command line.

	policy := &SandboxPolicy{
		Name: "test",
		PathRules: []PathRule{
			{Path: "/tmp", Access: CapFSRead | CapFSWrite, Recursive: true},
		},
		AllowedCaps:    CapSyscallProc,
		InheritEnv:     []string{"PATH"},
		DenyWritePaths: []string{"/tmp/protected-config.json"},
	}

	// We can't test the full bwrap command building without a bwrap binary,
	// but we can verify the policy structure is correct.
	if len(policy.DenyWritePaths) != 1 {
		t.Errorf("policy should have 1 deny write path, got %d", len(policy.DenyWritePaths))
	}
	if policy.DenyWritePaths[0] != "/tmp/protected-config.json" {
		t.Errorf("deny write path = %q, want /tmp/protected-config.json", policy.DenyWritePaths[0])
	}
}

// --- End-to-End Integration Test ---

func TestEscapePrevention_EndToEnd(t *testing.T) {
	// Simulates the full lifecycle:
	// 1. Create escape prevention
	// 2. Check deny paths
	// 3. Snapshot before command
	// 4. Simulated malicious command plants files
	// 5. Cleanup removes planted files but preserves legitimate ones
	// 6. Validate protected paths

	tmpDir := t.TempDir()
	homeDir := filepath.Join(tmpDir, "home", "testuser")
	workDir := filepath.Join(tmpDir, "workspace", "project")
	os.MkdirAll(homeDir, 0755)
	os.MkdirAll(workDir, 0755)

	// Create a legitimate HEAD file in the working directory
	legitimateHead := filepath.Join(workDir, "HEAD")
	os.WriteFile(legitimateHead, []byte("ref: refs/heads/main\n"), 0644)

	ep := NewEscapePrevention(homeDir, workDir, nil)

	// Step 1: Verify deny paths are set
	denyPaths := ep.DenyWritePaths()
	if len(denyPaths) == 0 {
		t.Fatal("DenyWritePaths() should not be empty")
	}

	// Step 2: Snapshot before command
	ep.SnapshotBareGitState()

	// Verify legitimate HEAD is in snapshot
	if !ep.snapshotExisted[legitimateHead] {
		t.Error("legitimate HEAD should be in snapshot")
	}

	// Step 3: Simulated malicious command plants files
	plantedHooks := filepath.Join(workDir, "hooks")
	os.MkdirAll(plantedHooks, 0755)
	plantedConfig := filepath.Join(workDir, "config")
	os.WriteFile(plantedConfig, []byte("[core]\nfsmonitor = malicious-script"), 0644)

	// Step 4: Cleanup
	removed := ep.CleanupAfterCommand()

	// Should remove hooks and config (planted), not HEAD (existed)
	sort.Strings(removed)
	if len(removed) != 2 {
		t.Errorf("CleanupAfterCommand() removed %d files, want 2: %v", len(removed), removed)
	}

	// HEAD should still exist
	if _, err := os.Stat(legitimateHead); err != nil {
		t.Error("legitimate HEAD should survive cleanup")
	}

	// Planted files should be gone
	if _, err := os.Stat(plantedHooks); err == nil {
		t.Error("planted hooks should be removed")
	}
	if _, err := os.Stat(plantedConfig); err == nil {
		t.Error("planted config should be removed")
	}

	// Step 5: Validate protected paths
	for _, name := range []string{"config.yaml", "config.json"} {
		configPath := userConfigPath(homeDir, name)
		denied, reason := ep.ValidateCommandTarget(configPath)
		if !denied {
			t.Errorf("%s should be denied", name)
		}
		if !strings.Contains(reason, "protected") {
			t.Errorf("%s reason should mention 'protected', got: %s", name, reason)
		}
	}

	skillPath := projectConfigPath(workDir, "skills/evil_skill.md")
	denied, _ := ep.ValidateCommandTarget(skillPath)
	if !denied {
		t.Errorf("skill file in .%s/skills/ should be denied", platform.ProjectConfigDirName)
	}

	// Normal paths should be fine
	normalFile := filepath.Join(workDir, "src", "main.go")
	denied, _ = ep.ValidateCommandTarget(normalFile)
	if denied {
		t.Error("normal source file should not be denied")
	}
}

// --- BareGitRepoFiles constant test ---

func TestBareGitRepoFiles(t *testing.T) {
	expected := []string{"HEAD", "objects", "refs", "hooks", "config"}
	if len(BareGitRepoFiles) != len(expected) {
		t.Errorf("BareGitRepoFiles has %d entries, want %d", len(BareGitRepoFiles), len(expected))
	}
	for i, f := range expected {
		if BareGitRepoFiles[i] != f {
			t.Errorf("BareGitRepoFiles[%d] = %q, want %q", i, BareGitRepoFiles[i], f)
		}
	}
}
