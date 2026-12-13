// capabilities.go — 平台能力清单（issue #5）。
//
// 落地「不伪造能力、缺失能力显式标记 unsupported」原则：所有能力按
// GOOS 声明可用性，缺失时必须携带明确的 unsupported 原因，供三处消费：
//
//  1. 启动日志：main.go 调 LogStartupCapabilities() 输出一行摘要；
//  2. 命令拒绝错误消息：tools.sandboxUnavailableErrorDetail 追加
//     FormatUnsupported 标记，让模型/用户看到能力边界而非静默降级；
//  3. 程序化查询：Inventory() / Get() / IsSupported()。
//
// 设计约束：
//   - 本包不得 import internal/sandbox（方向反了会成环：sandbox 已
//     import 本包）。Linux 上沙箱后端的实时探测结果由 sandbox 包经
//     SetProbe 注入；未注入时按 GOOS 静态结论呈现。
//   - 清单按 GOOS 表达「平台边界」（如 darwin 没有 Landlock/seccomp），
//     「安装与否」这类运行时事实交给探针精化，二者不混淆。

package platform

import (
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/tuxbuddy/ai-agent/pkg/logger"
)

// log 是本包日志器；由 applog.Init 经 SetLogger 注入（app → platform）。
// 为 nil 时 LogStartupCapabilities 静默跳过。
var log *logger.Logger

// SetLogger sets the logger for the platform package.
func SetLogger(l *logger.Logger) { log = l }

// 能力标识（稳定字符串，供日志/错误消息/测试引用）。
const (
	// CapSandboxBwrap — bubblewrap 文件系统沙箱后端（Linux 用户命名空间）。
	CapSandboxBwrap = "sandbox.bwrap"
	// CapSandboxLandlock — Landlock LSM 文件系统访问控制（kernel 5.13+）。
	CapSandboxLandlock = "sandbox.landlock"
	// CapSandboxSeccomp — seccomp 系统调用过滤。
	CapSandboxSeccomp = "sandbox.seccomp"
	// CapFSBoundary — 文件系统写入边界隔离（bwrap/landlock 的统称）。
	// 缺失时依赖 path_guard 逻辑检查 + fail-closed 拒绝兜底。
	CapFSBoundary = "fs.boundary"
	// CapPTY — PTY 终端会话（creack/pty，Linux/BSD/macOS 均支持）。
	CapPTY = "pty"
	// CapSignals — SIGTERM/SIGHUP/SIGWINCH 信号处理（会话落盘前刷新）。
	CapSignals = "signals"
)

// Capability 是能力清单的单一条目。
type Capability struct {
	// Name 是稳定标识，见上方 Cap* 常量。
	Name string
	// Supported 表示当前平台是否具备该能力。
	Supported bool
	// Reason 是 Supported==false 时的显式缺失原因；true 时为空。
	Reason string
}

// probeFunc 是运行时探针签名：返回 (可用性, 说明)。
// 说明在可用时通常是被探测到的路径/ABI，不可用时是缺失原因。
type probeFunc func() (bool, string)

var (
	capsMu        sync.RWMutex
	probes        = map[string]probeFunc{} // 探针注册表（sandbox 包注入）
	inventory     []Capability             // 首次 Inventory() 后缓存
	inventoryOnce sync.Once
)

// SetProbe 注册某能力的运行时探针，精化静态清单（如 Linux 上实际
// 探测 bwrap 是否安装）。重复注册以后者为准；必须在首次 Inventory()
// 调用前注册才保证生效。
func SetProbe(name string, fn probeFunc) {
	capsMu.Lock()
	defer capsMu.Unlock()
	probes[name] = fn
}

// ResetCapabilitiesForTest 供测试重建缓存与探针表（仅测试使用）。
func ResetCapabilitiesForTest() {
	capsMu.Lock()
	defer capsMu.Unlock()
	probes = map[string]probeFunc{}
	inventory = nil
	inventoryOnce = sync.Once{}
}

// Inventory 返回当前平台的能力清单（进程内缓存）。
// 静态 GOOS 结论先落地，再由已注册探针精化可用性；探针失败按
// unsupported 处理并保留探针给出的原因。
func Inventory() []Capability {
	capsMu.RLock()
	probesCopy := make(map[string]probeFunc, len(probes))
	for k, v := range probes {
		probesCopy[k] = v
	}
	capsMu.RUnlock()

	inventoryOnce.Do(func() {
		inv := staticInventory(runtime.GOOS)
		for i := range inv {
			fn, ok := probesCopy[inv[i].Name]
			if !ok {
				continue
			}
			// 探针结论覆盖静态结论：可用则保持 supported 并清空原因；
			// 不可用则翻转 supported（静态 supported 只代表「平台具备
			// 该机制」，实际可用性以探针为准）并保留探针给出的原因。
			ok2, detail := fn()
			if ok2 {
				inv[i].Supported = true
				inv[i].Reason = ""
			} else {
				inv[i].Supported = false
				if detail != "" {
					inv[i].Reason = detail
				}
			}
		}
		sort.Slice(inv, func(a, b int) bool { return inv[a].Name < inv[b].Name })
		capsMu.Lock()
		inventory = inv
		capsMu.Unlock()
	})

	capsMu.RLock()
	defer capsMu.RUnlock()
	out := make([]Capability, len(inventory))
	copy(out, inventory)
	return out
}

// Get 按名称查询单项能力；未知能力返回 (条目, false)。
func Get(name string) (Capability, bool) {
	for _, c := range Inventory() {
		if c.Name == name {
			return c, true
		}
	}
	return Capability{Name: name}, false
}

// IsSupported 查询某能力当前平台是否可用；未知能力视为不支持
// （fail-closed：宁可误报缺失也不伪造可用）。
func IsSupported(name string) bool {
	c, ok := Get(name)
	return ok && c.Supported
}

// FormatUnsupported 渲染显式 unsupported 标记，供命令拒绝错误消息引用。
// 能力缺失时返回形如
//
//	[UNSUPPORTED:sandbox.bwrap] darwin 无 bubblewrap/用户命名空间沙箱
//
// 的单行标记；能力存在或未知时返回空串（不打扰正常错误文本）。
func FormatUnsupported(name string) string {
	c, ok := Get(name)
	if !ok || c.Supported {
		return ""
	}
	return fmt.Sprintf("[UNSUPPORTED:%s] %s", c.Name, c.Reason)
}

// SummaryLine 渲染单行启动日志摘要，形如：
//
//	platform capabilities: goos=darwin arch=arm64 fs.boundary=unsupported pty=supported ...
//	（unsupported 条目附原因，截断在单行内）
func SummaryLine() string {
	inv := Inventory()
	parts := make([]string, 0, len(inv)+2)
	parts = append(parts,
		fmt.Sprintf("goos=%s arch=%s", runtime.GOOS, runtime.GOARCH))
	for _, c := range inv {
		if c.Supported {
			parts = append(parts, c.Name+"=supported")
			continue
		}
		parts = append(parts, c.Name+"=unsupported("+c.Reason+")")
	}
	return "platform capabilities: " + strings.Join(parts, " ")
}

// LogStartupCapabilities 把 SummaryLine 写入应用日志（一行）。
// logger 未初始化时静默跳过——能力日志不能阻塞启动。
func LogStartupCapabilities() {
	if log == nil {
		return
	}
	log.Info("%s", SummaryLine())
}

// staticInventory 按 GOOS 给出静态平台边界。
// 结论必须是「平台事实」而非猜测：darwin 没有 Landlock/seccomp/
// bubblewrap 所依赖的 Linux 命名空间机制，因此显式 unsupported。
func staticInventory(goos string) []Capability {
	switch goos {
	case "linux":
		// 静态结论 = 平台机制存在；bwrap 安装 / Landlock ABI 等运行时
		// 事实由 sandbox 包注册的探针精化（见 detect_linux.go 的 init）。
		return []Capability{
			{Name: CapSandboxBwrap, Supported: true},
			{Name: CapSandboxLandlock, Supported: true},
			{Name: CapSandboxSeccomp, Supported: true},
			{Name: CapFSBoundary, Supported: true},
			{Name: CapPTY, Supported: true},
			{Name: CapSignals, Supported: true},
		}
	case "darwin":
		return []Capability{
			{Name: CapSandboxBwrap, Supported: false,
				Reason: "darwin 无 Linux 用户命名空间，bubblewrap 不可用"},
			{Name: CapSandboxLandlock, Supported: false,
				Reason: "Landlock 是 Linux 专有 LSM（kernel 5.13+），darwin 不可用"},
			{Name: CapSandboxSeccomp, Supported: false,
				Reason: "seccomp 是 Linux 专有机制，darwin 不可用"},
			{Name: CapFSBoundary, Supported: false,
				Reason: "darwin 无文件系统隔离后端，仅剩路径守卫与 fail-closed 拒绝兜底"},
			{Name: CapPTY, Supported: true},
			{Name: CapSignals, Supported: true},
		}
	default:
		// 未知平台：全部显式标记 unsupported，不伪造任何能力。
		reason := "平台 " + goos + " 未验证，能力显式标记 unsupported"
		return []Capability{
			{Name: CapSandboxBwrap, Supported: false, Reason: reason},
			{Name: CapSandboxLandlock, Supported: false, Reason: reason},
			{Name: CapSandboxSeccomp, Supported: false, Reason: reason},
			{Name: CapFSBoundary, Supported: false, Reason: reason},
			{Name: CapPTY, Supported: false, Reason: reason},
			{Name: CapSignals, Supported: false, Reason: reason},
		}
	}
}
