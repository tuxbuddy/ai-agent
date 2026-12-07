package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlatformDefaults(t *testing.T) {
	if Name != "" {
		t.Errorf("Default platform should be empty (runtime auto-detect), got %s", Name)
	}

	if AgentName != "tuxai-agent" {
		t.Errorf("Default agent name should be tuxai-agent, got %s", AgentName)
	}

	if ConfigDirName != "tuxai_agent" {
		t.Errorf("Default config dir should be tuxai_agent, got %s", ConfigDirName)
	}

	if BinaryName != "tuxai" {
		t.Errorf("Default binary name should be tuxai, got %s", BinaryName)
	}
}

func writeOSRelease(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "os-release")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write os-release: %v", err)
	}
	return path
}

func withOSRelease(t *testing.T, content string) {
	t.Helper()
	old := osReleasePath
	osReleasePath = writeOSRelease(t, content)
	ResetDistroCache()
	t.Cleanup(func() {
		osReleasePath = old
		ResetDistroCache()
	})
}

func TestGetSystemPromptAdditionAutoDetect(t *testing.T) {
	withOSRelease(t, `NAME="Ubuntu"
VERSION="24.04.1 LTS (Noble Numbat)"
ID=ubuntu
ID_LIKE=debian
PRETTY_NAME="Ubuntu 24.04.1 LTS"
VERSION_ID="24.04"
`)
	prompt := GetSystemPromptAddition()
	if !strings.Contains(prompt, "Ubuntu 24.04.1 LTS") {
		t.Errorf("System prompt should mention PRETTY_NAME, got: %s", prompt)
	}
	if !strings.Contains(prompt, "apt/dpkg (Debian family)") {
		t.Errorf("Ubuntu prompt should mention apt, got: %s", prompt)
	}
}

func TestGetSystemPromptAdditionRHELFamily(t *testing.T) {
	withOSRelease(t, `NAME="Rocky Linux"
ID="rocky"
ID_LIKE="rhel centos fedora"
VERSION_ID="9.5"
PRETTY_NAME="Rocky Linux 9.5"
`)
	prompt := GetSystemPromptAddition()
	if !strings.Contains(prompt, "dnf/rpm (RHEL family)") {
		t.Errorf("Rocky 9 prompt should mention dnf, got: %s", prompt)
	}
}

func TestPackageManagerCentOS7UsesYum(t *testing.T) {
	withOSRelease(t, `ID="centos"
ID_LIKE="rhel fedora"
VERSION_ID="7.9.2009"
PRETTY_NAME="CentOS Linux 7 (Core)"
`)
	if got := DetectDistro().PackageManager(); got != "yum" {
		t.Errorf("centos 7 should map to yum, got %s", got)
	}
}

func TestPackageManagerOpenCloudOS(t *testing.T) {
	withOSRelease(t, `ID="opencloudos"
ID_LIKE="rhel fedora centos"
VERSION_ID="9"
PRETTY_NAME="OpenCloudOS 9"
`)
	prompt := GetSystemPromptAddition()
	if !strings.Contains(prompt, "OpenCloudOS 9") || !strings.Contains(prompt, "dnf/rpm") {
		t.Errorf("OpenCloudOS prompt should mention distro and dnf, got: %s", prompt)
	}
}

func TestGetSystemPromptAdditionFallbackGeneric(t *testing.T) {
	withOSRelease(t, "")
	prompt := GetSystemPromptAddition()
	if !strings.Contains(prompt, "/etc/os-release") {
		t.Errorf("Unknown distro prompt should instruct detection, got: %s", prompt)
	}
}

func TestDetectDistroDebian(t *testing.T) {
	withOSRelease(t, `ID=debian
ID_LIKE=""
VERSION_ID="12"
PRETTY_NAME="Debian GNU/Linux 12 (bookworm)"
`)
	info := DetectDistro()
	if !info.IsDebianFamily() || info.IsRHELFamily() {
		t.Errorf("debian should be debian-family only: %+v", info)
	}
	if got := info.PackageManager(); got != "apt" {
		t.Errorf("debian package manager should be apt, got %s", got)
	}
}

func TestDetectDistroMissingFile(t *testing.T) {
	withOSReleasePathMissing(t)
	info := DetectDistro()
	if info.FamiliarID() != "" {
		t.Errorf("missing os-release should yield empty info, got %+v", info)
	}
	if got := info.PackageManager(); got != "unknown" {
		t.Errorf("missing os-release package manager should be unknown, got %s", got)
	}
}

func withOSReleasePathMissing(t *testing.T) {
	t.Helper()
	old := osReleasePath
	osReleasePath = filepath.Join(t.TempDir(), "does-not-exist")
	ResetDistroCache()
	t.Cleanup(func() {
		osReleasePath = old
		ResetDistroCache()
	})
}

func TestBuildTimeNameOverridesDetection(t *testing.T) {
	withOSRelease(t, `ID=ubuntu`)
	old := Name
	Name = PlatformOpenCloudOS
	t.Cleanup(func() { Name = old })
	prompt := GetSystemPromptAddition()
	if !strings.Contains(prompt, "opencloudos") {
		t.Errorf("Build-time Name should override detection, got: %s", prompt)
	}
}
