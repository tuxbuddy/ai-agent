// Package platform provides platform-specific configuration that is injected at build time.
package platform

import (
	"os"
	"strconv"
	"strings"
	"sync"
)

// osLookupEnv is wrapped so tests can stub it if needed.
var osLookupEnv = os.LookupEnv

// Build-time variables - injected via ldflags
// Example: go build -ldflags "-X github.com/tuxbuddy/tuxai-agent/internal/platform.Name=ubuntu"
var (
	// Name is the build-time platform identifier. Empty (default) means
	// auto-detect from /etc/os-release at runtime — the agent supports
	// Ubuntu / Debian / CentOS / Rocky / OpenCloudOS / Anolis 等.
	Name = ""

	// AgentName is the display name of the agent
	AgentName = "tuxai-agent"

	// AgentDescription is a short description of the agent
	AgentDescription = "TuxAI Agent"

	// ConfigDirName is the base name used for per-user / system config
	// directories. Examples:
	//   ~/.<ConfigDirName>/            user home
	//   /etc/<ConfigDirName>/          site-wide system config
	//   /usr/share/<ConfigDirName>/    shipped assets (skills, templates)
	ConfigDirName = "tuxai_agent"

	// ProjectConfigDirName is the per-project config directory name (lives
	// next to the project source, typically dot-prefixed). Examples:
	//   <project-root>/.<ProjectConfigDirName>/settings.json
	//   <project-root>/.<ProjectConfigDirName>/skills/<name>/SKILL.md
	ProjectConfigDirName = "tuxai"

	// ServiceName is the systemd service name
	ServiceName = "tuxai-agent"

	// BinaryName is the CLI command name
	BinaryName = "tuxai"

	// EnvPrefix is the prefix used for platform-specific environment
	// variables exposed to the user (e.g. "TUXAI_UI", "TUXAI_NO_MOUSE",
	// "TUXAI_SYSTEM_SKILLS_DIR"). Code that reads these variables should use
	// EnvVar() below.
	EnvPrefix = "TUXAI"
)

// PlatformOpenCloudOS is the OpenCloudOS platform identifier (build-time Name value).
const PlatformOpenCloudOS = "opencloudos"

// EnvVar returns the fully-qualified environment variable name for the
// current build. Example: EnvVar("UI") returns "TUXAI_UI".
func EnvVar(name string) string {
	return EnvPrefix + "_" + name
}

// LookupEnvCompat returns the value of an environment variable for the
// current platform (EnvPrefix + "_" + name). The second return value matches
// os.LookupEnv's semantics.
func LookupEnvCompat(name string) (string, bool) {
	return osLookupEnv(EnvVar(name))
}

// GetenvCompat is the convenience wrapper around LookupEnvCompat for the
// common "just give me the value" case.
func GetenvCompat(name string) string {
	v, _ := LookupEnvCompat(name)
	return v
}

// osReleasePath 可在测试中替换为临时文件。
var osReleasePath = "/etc/os-release"

// DistroInfo 是 /etc/os-release 的解析结果。
type DistroInfo struct {
	ID         string   // ID，如 ubuntu / debian / opencloudos / rocky
	Like       []string // ID_LIKE 拆分，如 [debian]
	PrettyName string   // PRETTY_NAME
	VersionID  string   // VERSION_ID
}

// FamiliarID 返回归一化发行族：优先 ID，其次 ID_LIKE 第一个。
func (d DistroInfo) FamiliarID() string {
	if d.ID != "" {
		return d.ID
	}
	if len(d.Like) > 0 {
		return d.Like[0]
	}
	return ""
}

// IsDebianFamily / IsRHELFamily 按 ID 与 ID_LIKE 判定发行族。
// ubuntu/debian/mint/kali 等归 debian；rhel/centos/rocky/alma/fedora/
// opencloudos/anolis/openeuler 等归 rhel。
func (d DistroInfo) IsDebianFamily() bool {
	return familyMatch(d, []string{"debian", "ubuntu"})
}

func (d DistroInfo) IsRHELFamily() bool {
	return familyMatch(d, []string{"rhel", "fedora", "centos", "rocky", "almalinux",
		"opencloudos", "anolis", "openeuler", "amzn"})
}

func familyMatch(d DistroInfo, families []string) bool {
	for _, id := range append([]string{d.ID}, d.Like...) {
		for _, fam := range families {
			if id == fam {
				return true
			}
		}
	}
	return false
}

// PackageManager 返回该发行族的包管理器：apt / dnf（新）/ yum（老）/ unknown。
// 判定顺序：debian 族 → apt；rhel 族按 VERSION_ID 大版本（dnf 自 rhel8/centos8 起）。
func (d DistroInfo) PackageManager() string {
	if d.IsDebianFamily() {
		return "apt"
	}
	if d.IsRHELFamily() {
		if major, _, ok := cutMajor(d.VersionID); ok && major < 8 {
			// centos 7 / rhel 7 老平台仍是 yum。
			return "yum"
		}
		return "dnf"
	}
	return "unknown"
}

func cutMajor(v string) (int, string, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, "", false
	}
	if i := strings.IndexByte(v, '.'); i >= 0 {
		v = v[:i]
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, "", false
	}
	return n, v, true
}

var (
	distroOnce sync.Once
	distroInfo DistroInfo
)

// DetectDistro 解析 /etc/os-release（结果进程内缓存）；文件不存在返回零值。
func DetectDistro() DistroInfo {
	distroOnce.Do(func() {
		distroInfo = parseOSRelease(osReleasePath)
	})
	return distroInfo
}

// ResetDistroCache 供测试在替换 osReleasePath 后重建缓存。
func ResetDistroCache() {
	distroOnce = sync.Once{}
	distroInfo = DistroInfo{}
}

func parseOSRelease(path string) DistroInfo {
	data, err := os.ReadFile(path)
	if err != nil {
		return DistroInfo{}
	}
	var info DistroInfo
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"'`)
		switch k {
		case "ID":
			info.ID = strings.ToLower(strings.TrimSpace(v))
		case "ID_LIKE":
			for _, id := range strings.Fields(v) {
				info.Like = append(info.Like, strings.ToLower(id))
			}
		case "PRETTY_NAME":
			info.PrettyName = v
		case "VERSION_ID":
			info.VersionID = strings.TrimSpace(v)
		}
	}
	return info
}

// GetSystemPromptAddition returns platform-specific system prompt additions.
// 优先使用构建期注入的 Name（如 opencloudos）；否则运行时按 /etc/os-release
// 生成发行版上下文；检测失败时退化为通用 POSIX 提示。
func GetSystemPromptAddition() string {
	if Name != "" {
		return distroPrompt(DistroInfo{ID: Name, PrettyName: Name})
	}
	info := DetectDistro()
	if info.FamiliarID() == "" {
		return genericPrompt()
	}
	return distroPrompt(info)
}

func distroPrompt(info DistroInfo) string {
	pm := info.PackageManager()
	pkg := map[string][2]string{
		"apt": {"apt search <package>", "sudo apt update && sudo apt install <package>"},
		"dnf": {"dnf search <package>", "sudo dnf install <package>"},
		"yum": {"yum search <package>", "sudo yum install <package>"},
		"unknown": {"<package-manager> search <package>",
			"<package-manager> install <package>"},
	}[pm]
	var b strings.Builder
	b.WriteString("## Platform Context\n\n")
	pretty := info.PrettyName
	if pretty == "" {
		pretty = info.FamiliarID()
	}
	b.WriteString("You are running on **" + pretty + "**.\n\n")
	b.WriteString("### Distro-Specific Knowledge:\n")
	switch {
	case pm == "apt":
		b.WriteString("- Package manager: apt/dpkg (Debian family)\n")
		b.WriteString("- Release info: `cat /etc/os-release`, `lsb_release -a`\n")
	case pm == "dnf" || pm == "yum":
		b.WriteString("- Package manager: " + pm + "/rpm (RHEL family)\n")
		b.WriteString("- Release info: `cat /etc/os-release`, `uname -r`\n")
	default:
		b.WriteString("- Package manager: detect via /etc/os-release before installing\n")
	}
	b.WriteString("- Service management: `systemctl status/start/stop <service>`\n\n")
	b.WriteString("### Common Commands:\n")
	b.WriteString("- Package search: `" + pkg[0] + "`\n")
	b.WriteString("- Package install: `" + pkg[1] + "`\n")
	b.WriteString("- Kernel info: `uname -r`\n\n")
	b.WriteString("When helping users, prefer this distro's package manager and conventions.\n")
	return b.String()
}

func genericPrompt() string {
	return `## Platform Context

You are running on a POSIX-like Linux system.

### Distro-Specific Knowledge:
- Detect the distribution via ` + "`cat /etc/os-release`" + ` before using a package manager
- Debian/Ubuntu family: apt/dpkg; RHEL family: dnf/yum/rpm
- Service management: ` + "`systemctl status/start/stop <service>`" + `

When helping users, detect the distro first, then use its native package manager.
`
}
