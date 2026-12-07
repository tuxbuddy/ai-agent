//go:build linux

package sandbox

import (
	"os"
	"os/exec"
	"strings"

	"golang.org/x/sys/unix"
)

// DetectLandlock checks Landlock support and returns the ABI version.
// Returns 0 if Landlock is not supported.
func DetectLandlock() int {
	// Use LANDLOCK_CREATE_RULESET_VERSION flag to get ABI version.
	// Pass nil attr and size=0 with the VERSION flag to query ABI version.
	version, err := landlockCreateRuleset(nil, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if err != nil {
		return 0
	}
	return version
}

// BwrapFeatures describes which optional features the installed bwrap supports.
type BwrapFeatures struct {
	ClearEnv bool // --clearenv (available since bwrap 0.5.0)
}

// DetectBwrap checks if bwrap (bubblewrap) is available and functional.
// Returns the path to bwrap binary and whether it works.
func DetectBwrap() (string, bool) {
	path, err := exec.LookPath("bwrap")
	if err != nil {
		return "", false
	}

	// Verify bwrap actually works (user namespace might be disabled)
	cmd := exec.Command(path, "--ro-bind", "/", "/", "--", "true")
	if err := cmd.Run(); err != nil {
		return path, false
	}

	return path, true
}

// DetectBwrapFeatures probes which optional bwrap flags are supported.
func DetectBwrapFeatures(bwrapPath string) BwrapFeatures {
	var f BwrapFeatures
	// Test --clearenv support (added in bwrap 0.5.0)
	cmd := exec.Command(bwrapPath, "--ro-bind", "/", "/", "--clearenv", "--", "true")
	if err := cmd.Run(); err == nil {
		f.ClearEnv = true
	}
	return f
}

// DetectUserNamespace checks if unprivileged user namespaces are available.
func DetectUserNamespace() bool {
	// Method 1: read sysctl
	data, err := os.ReadFile("/proc/sys/kernel/unprivileged_userns_clone")
	if err == nil {
		return strings.TrimSpace(string(data)) == "1"
	}

	// Method 2: read max_user_namespaces
	data, err = os.ReadFile("/proc/sys/user/max_user_namespaces")
	if err == nil {
		return strings.TrimSpace(string(data)) != "0"
	}

	// Method 3: actually try it (most reliable)
	cmd := exec.Command("unshare", "--user", "--", "true")
	return cmd.Run() == nil
}

// DetectSeccomp checks if seccomp is available on the current system.
func DetectSeccomp() bool {
	// Check /proc/sys/kernel/seccomp/actions_avail or try prctl
	_, err := os.ReadFile("/proc/sys/kernel/seccomp/actions_avail")
	if err == nil {
		return true
	}

	// Fallback: check boot config
	data, err := os.ReadFile("/proc/config.gz")
	if err == nil {
		return strings.Contains(string(data), "CONFIG_SECCOMP=y")
	}

	// Most modern kernels (3.5+) support seccomp, assume true
	return true
}

// DetectSystemCapabilities probes the current system and returns complete capabilities.
func DetectSystemCapabilities() *SystemCapabilities {
	caps := &SystemCapabilities{
		SeccompAvailable: DetectSeccomp(),
	}

	caps.LandlockABI = DetectLandlock()

	bwrapPath, bwrapOK := DetectBwrap()
	caps.BwrapAvailable = bwrapOK
	caps.BwrapPath = bwrapPath
	caps.UserNSAvailable = DetectUserNamespace()

	// Determine active backend (preference order: bwrap > none)
	// Landlock is preserved but not auto-selected due to high kernel requirements (5.13+).
	if caps.BwrapAvailable {
		caps.ActiveBackend = BackendBwrap
	} else {
		caps.ActiveBackend = BackendNone
	}

	return caps
}
