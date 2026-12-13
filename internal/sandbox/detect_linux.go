//go:build linux

package sandbox

import (
	"os"
	"os/exec"
	"strings"

	"github.com/tuxbuddy/ai-agent/internal/platform"
	"golang.org/x/sys/unix"
)

// init 把沙箱后端的实时探测结果注入平台能力清单（issue #5）。
// 静态清单只声明「Linux 具备该机制」，本注册把结论精化为
// 「当前系统实际可用」；platform.Inventory() 首次查询时执行
// （缓存一次），与 NewManager 的探测互不干扰。
func init() {
	platform.SetProbe(platform.CapSandboxBwrap, func() (bool, string) {
		path, ok := DetectBwrap()
		if !ok {
			if path != "" {
				return false, "bwrap 存在但探测失败（用户命名空间被禁用?）"
			}
			return false, "bubblewrap 未安装"
		}
		return true, ""
	})
	platform.SetProbe(platform.CapSandboxLandlock, func() (bool, string) {
		if DetectLandlock() <= 0 {
			return false, "Landlock 不可用（kernel < 5.13 或被禁用）"
		}
		return true, ""
	})
	platform.SetProbe(platform.CapSandboxSeccomp, func() (bool, string) {
		if !DetectSeccomp() {
			return false, "seccomp 不可用"
		}
		return true, ""
	})
	platform.SetProbe(platform.CapFSBoundary, func() (bool, string) {
		// 文件系统边界 = bwrap 或 Landlock 任一可用即成立。
		if _, ok := DetectBwrap(); ok {
			return true, ""
		}
		if DetectLandlock() > 0 {
			return true, ""
		}
		return false, "bubblewrap 与 Landlock 均不可用，文件系统写入无隔离边界"
	})
}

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
