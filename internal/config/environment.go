package config

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/tuxbuddy/tuxai-agent/pkg/logger"

	"github.com/tuxbuddy/tuxai-agent/internal/platform"
)

var log *logger.Logger

func init() {
	log = logger.Default().WithModule("config")
}

// SetLogger sets the logger for the config package
func SetLogger(l *logger.Logger) {
	log = l.WithModule("config")
}

// EnvironmentInfo contains information about the runtime environment
type EnvironmentInfo struct {
	OS           string // Operating system name (linux, darwin, windows)
	OSVersion    string // OS version/distribution
	Architecture string // CPU architecture (amd64, arm64, etc.)
	Shell        string // Default shell (bash, zsh, sh, etc.)
	HomeDir      string // User home directory
	WorkingDir   string // Current working directory
	User         string // Current user name
	Hostname     string // Hostname

	// Extended system information
	KernelVersion  string            // Kernel version (e.g., 5.4.0-42-generic)
	CPUInfo        *CPUInfo          // CPU information
	MemoryInfo     *MemoryInfo       // Memory information
	InstalledTools map[string]string // Key tools with versions (docker, git, python, etc.)
}

// CPUInfo contains CPU-related information
type CPUInfo struct {
	Model   string // CPU model name
	Cores   int    // Number of CPU cores
	Threads int    // Number of CPU threads (logical processors)
}

// MemoryInfo contains memory-related information
type MemoryInfo struct {
	TotalMB int64 // Total memory in MB
	FreeMB  int64 // Free memory in MB (approximate)
}

// GetEnvironmentInfo collects information about the current runtime environment
func GetEnvironmentInfo() *EnvironmentInfo {
	env := &EnvironmentInfo{
		OS:             runtime.GOOS,
		Architecture:   runtime.GOARCH,
		InstalledTools: make(map[string]string),
	}

	// Get OS version/distribution
	env.OSVersion = detectOSVersion()

	// Get kernel version
	env.KernelVersion = detectKernelVersion()

	// Get shell
	env.Shell = detectShell()

	// Get home directory
	if home, err := os.UserHomeDir(); err == nil {
		env.HomeDir = home
	}

	// Get current working directory
	if cwd, err := os.Getwd(); err == nil {
		env.WorkingDir = cwd
	}

	// Get current user
	if user := os.Getenv("USER"); user != "" {
		env.User = user
	} else if user := os.Getenv("USERNAME"); user != "" {
		env.User = user
	}

	// Get hostname
	if hostname, err := os.Hostname(); err == nil {
		env.Hostname = hostname
	}

	// Get CPU info
	env.CPUInfo = detectCPUInfo()

	// Get memory info
	env.MemoryInfo = detectMemoryInfo()

	// Detect installed tools
	env.InstalledTools = detectInstalledTools()

	return env
}

// LogEnvironmentInfo logs the environment information (should be called after logger is initialized)
func (e *EnvironmentInfo) LogEnvironmentInfo() {
	log.Info("Environment info: OS=%s, Kernel=%s, Arch=%s, Shell=%s, User=%s@%s, WorkDir=%s",
		e.OSVersion, e.KernelVersion, e.Architecture, e.Shell, e.User, e.Hostname, e.WorkingDir)
}

// detectOSVersion attempts to detect the OS version/distribution
func detectOSVersion() string {
	switch runtime.GOOS {
	case "linux":
		return detectLinuxDistribution()
	case "darwin":
		return detectMacOSVersion()
	case "windows":
		return detectWindowsVersion()
	default:
		return runtime.GOOS
	}
}

// detectLinuxDistribution detects Linux distribution
func detectLinuxDistribution() string {
	// Try to read /etc/os-release (most modern distributions)
	if data, err := os.ReadFile("/etc/os-release"); err == nil {
		lines := strings.Split(string(data), "\n")
		var name, version string
		for _, line := range lines {
			if strings.HasPrefix(line, "PRETTY_NAME=") {
				// Extract full name
				pretty := strings.TrimPrefix(line, "PRETTY_NAME=")
				pretty = strings.Trim(pretty, "\"")
				return pretty
			}
			if strings.HasPrefix(line, "NAME=") {
				name = strings.TrimPrefix(line, "NAME=")
				name = strings.Trim(name, "\"")
			}
			if strings.HasPrefix(line, "VERSION=") {
				version = strings.TrimPrefix(line, "VERSION=")
				version = strings.Trim(version, "\"")
			}
		}
		if name != "" {
			if version != "" {
				return fmt.Sprintf("%s %s", name, version)
			}
			return name
		}
	}

	// Try lsb_release command
	if output, err := exec.Command("lsb_release", "-d").Output(); err == nil {
		line := string(output)
		if idx := strings.Index(line, ":"); idx != -1 {
			return strings.TrimSpace(line[idx+1:])
		}
	}

	// Fallback to generic Linux
	return "Linux"
}

// detectMacOSVersion detects macOS version
func detectMacOSVersion() string {
	if output, err := exec.Command("sw_vers", "-productVersion").Output(); err == nil {
		version := strings.TrimSpace(string(output))
		return fmt.Sprintf("macOS %s", version)
	}
	return "macOS"
}

// detectWindowsVersion detects Windows version
func detectWindowsVersion() string {
	if output, err := exec.Command("cmd", "/c", "ver").Output(); err == nil {
		return strings.TrimSpace(string(output))
	}
	return "Windows"
}

// detectKernelVersion detects the kernel version
func detectKernelVersion() string {
	switch runtime.GOOS {
	case "linux", "darwin":
		if output, err := exec.Command("uname", "-r").Output(); err == nil {
			return strings.TrimSpace(string(output))
		}
	case "windows":
		// Windows kernel version is included in the OS version
		return ""
	}
	return ""
}

// detectShell returns "bash" as the only supported shell
func detectShell() string {
	return "bash"
}

// FormatEnvironmentPrompt formats environment information for inclusion in system prompt
func (e *EnvironmentInfo) FormatEnvironmentPrompt() string {
	var sb strings.Builder

	sb.WriteString("## Environment Information\n\n")
	sb.WriteString("You are running in the following environment:\n\n")

	// OS information
	sb.WriteString(fmt.Sprintf("- **Operating System**: %s", e.OSVersion))
	if e.Architecture != "" {
		sb.WriteString(fmt.Sprintf(" (%s)", e.Architecture))
	}
	sb.WriteString("\n")

	// Kernel version
	if e.KernelVersion != "" {
		sb.WriteString(fmt.Sprintf("- **Kernel**: %s\n", e.KernelVersion))
	}

	// Shell information
	if e.Shell != "" {
		sb.WriteString(fmt.Sprintf("- **Shell**: %s\n", e.Shell))
	}

	// User and hostname
	if e.User != "" {
		sb.WriteString(fmt.Sprintf("- **User**: %s", e.User))
		if e.Hostname != "" {
			sb.WriteString(fmt.Sprintf("@%s", e.Hostname))
		}
		sb.WriteString("\n")
	}

	// Working directory
	if e.WorkingDir != "" {
		sb.WriteString(fmt.Sprintf("- **Current Directory**: %s\n", e.WorkingDir))
	}

	// CPU information
	if e.CPUInfo != nil {
		if e.CPUInfo.Model != "" {
			sb.WriteString(fmt.Sprintf("- **CPU**: %s (%d cores, %d threads)\n",
				e.CPUInfo.Model, e.CPUInfo.Cores, e.CPUInfo.Threads))
		} else if e.CPUInfo.Cores > 0 {
			sb.WriteString(fmt.Sprintf("- **CPU**: %d cores, %d threads\n",
				e.CPUInfo.Cores, e.CPUInfo.Threads))
		}
	}

	// Memory information
	if e.MemoryInfo != nil && e.MemoryInfo.TotalMB > 0 {
		totalGB := float64(e.MemoryInfo.TotalMB) / 1024
		if e.MemoryInfo.FreeMB > 0 {
			freeGB := float64(e.MemoryInfo.FreeMB) / 1024
			sb.WriteString(fmt.Sprintf("- **Memory**: %.1f GB total, %.1f GB available\n", totalGB, freeGB))
		} else {
			sb.WriteString(fmt.Sprintf("- **Memory**: %.1f GB total\n", totalGB))
		}
	}

	// Installed tools
	if len(e.InstalledTools) > 0 {
		sb.WriteString("\n**Installed Tools**:\n")
		// Order tools for consistent output
		toolOrder := []string{"git", "docker", "python3", "python", "node", "go", "java", "kubectl", "systemctl"}
		seen := make(map[string]bool, len(toolOrder))
		for _, tool := range toolOrder {
			if version, ok := e.InstalledTools[tool]; ok {
				sb.WriteString(fmt.Sprintf("- %s: %s\n", tool, version))
				seen[tool] = true
			}
		}
		// Add any tools not in the predefined order
		for tool, version := range e.InstalledTools {
			if !seen[tool] {
				sb.WriteString(fmt.Sprintf("- %s: %s\n", tool, version))
			}
		}
	}

	sb.WriteString("\n")

	// Add OS-specific guidance. 显式 OS（darwin/windows）优先——测试与跨平台
	// 场景会构造 e.OS；其余按 /etc/os-release 判定发行族（platform 包进程内
	// 缓存），OSVersion 字符串仅作回退——Ubuntu/Debian 等此前完全没有指引。
	pkgMgr := platform.DetectDistro().PackageManager()
	switch {
	case e.OS == "darwin":
		sb.WriteString("**Important Notes**:\n")
		sb.WriteString("- Use `brew` for package management (if installed)\n")
		sb.WriteString("- Use `launchctl` for service management\n\n")
	case e.OS == "windows":
		sb.WriteString("**Important Notes**:\n")
		sb.WriteString("- Use PowerShell or Command Prompt for commands\n")
		sb.WriteString("- Path separators use backslash (\\)\n\n")
	case pkgMgr == "apt" ||
		strings.Contains(strings.ToLower(e.OSVersion), "ubuntu") ||
		strings.Contains(strings.ToLower(e.OSVersion), "debian"):
		sb.WriteString("**Important Notes**:\n")
		sb.WriteString("- Use `apt`/`dpkg` for package management\n")
		sb.WriteString("- Use `systemctl` for service management\n\n")
	case pkgMgr == "dnf" || pkgMgr == "yum" ||
		strings.Contains(strings.ToLower(e.OSVersion), "opencloudos") ||
		strings.Contains(strings.ToLower(e.OSVersion), "centos") ||
		strings.Contains(strings.ToLower(e.OSVersion), "rhel") ||
		strings.Contains(strings.ToLower(e.OSVersion), "red hat"):
		sb.WriteString("**Important Notes**:\n")
		sb.WriteString("- Use `yum` or `dnf` for package management\n")
		sb.WriteString("- Use `systemctl` for service management\n\n")
	}

	sb.WriteString("**Response Guidelines**:\n")
	sb.WriteString("- Keep responses concise and practical\n")
	sb.WriteString("- Provide commands that work in the current environment\n")
	sb.WriteString("- Use absolute paths when referencing the working directory\n")
	sb.WriteString("- Explain complex operations briefly but clearly\n")
	sb.WriteString("- Focus on solutions that work on this specific OS\n\n")

	return sb.String()
}

// GetOSType returns a simplified OS type (linux, macos, windows)
func (e *EnvironmentInfo) GetOSType() string {
	switch e.OS {
	case "darwin":
		return "macos"
	case "linux":
		return "linux"
	case "windows":
		return "windows"
	default:
		return e.OS
	}
}
