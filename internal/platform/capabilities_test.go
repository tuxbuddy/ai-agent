package platform

// capabilities_test.go — 平台能力清单测试（issue #5）。
//
// 测试原则：断言「行为」而非「宿主环境」。除本机 GOOS 的冒烟断言外，
// 核心用例直接对 staticInventory 的三个 GOOS 分支做表驱动校验，使测试
// 在 linux/darwin CI 矩阵上行为一致，不依赖 /proc 或 bwrap 是否安装。

import (
	"bytes"
	"runtime"
	"strings"
	"testing"

	"github.com/tuxbuddy/ai-agent/pkg/logger"
)

// allCapabilityNames 是清单必须覆盖的能力标识全集。
var allCapabilityNames = []string{
	CapSandboxBwrap,
	CapSandboxLandlock,
	CapSandboxSeccomp,
	CapFSBoundary,
	CapPTY,
	CapSignals,
}

// TestStaticInventoryShape 校验三个 GOOS 分支的清单形状：
// 条目齐全、无重复、unsupported 必带原因、supported 不带原因。
// 平台结论本身按 issue #5 的能力边界断言（linux 全量具备；
// darwin 沙箱/文件系统边界缺失但 PTY/信号可用）。
func TestStaticInventoryShape(t *testing.T) {
	tests := []struct {
		goos    string
		wantSup map[string]bool
	}{
		{
			goos: "linux",
			wantSup: map[string]bool{
				CapSandboxBwrap:    true,
				CapSandboxLandlock: true,
				CapSandboxSeccomp:  true,
				CapFSBoundary:      true,
				CapPTY:             true,
				CapSignals:         true,
			},
		},
		{
			goos: "darwin",
			wantSup: map[string]bool{
				CapSandboxBwrap:    false,
				CapSandboxLandlock: false,
				CapSandboxSeccomp:  false,
				CapFSBoundary:      false,
				CapPTY:             true,
				CapSignals:         true,
			},
		},
		{
			// 未知平台：全部显式 unsupported，不伪造能力。
			goos: "plan9",
			wantSup: map[string]bool{
				CapSandboxBwrap:    false,
				CapSandboxLandlock: false,
				CapSandboxSeccomp:  false,
				CapFSBoundary:      false,
				CapPTY:             false,
				CapSignals:         false,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.goos, func(t *testing.T) {
			inv := staticInventory(tt.goos)
			seen := make(map[string]bool, len(inv))
			if len(inv) != len(allCapabilityNames) {
				t.Fatalf("staticInventory(%s): got %d entries, want %d", tt.goos, len(inv), len(allCapabilityNames))
			}
			for _, c := range inv {
				if seen[c.Name] {
					t.Errorf("duplicate capability %q", c.Name)
				}
				seen[c.Name] = true
				want, ok := tt.wantSup[c.Name]
				if !ok {
					t.Errorf("unexpected capability %q", c.Name)
					continue
				}
				if c.Supported != want {
					t.Errorf("%s: Supported=%v, want %v", c.Name, c.Supported, want)
				}
				if !c.Supported && strings.TrimSpace(c.Reason) == "" {
					t.Errorf("%s: unsupported 但缺少显式原因（issue #5 要求）", c.Name)
				}
				if c.Supported && c.Reason != "" {
					t.Errorf("%s: supported 时 Reason 应为空，got %q", c.Name, c.Reason)
				}
			}
		})
	}
}

// TestInventoryCoversAllCapabilities 校验真实 Inventory()（当前 GOOS）
// 覆盖全部能力标识且条目形状合法。
func TestInventoryCoversAllCapabilities(t *testing.T) {
	ResetCapabilitiesForTest()
	inv := Inventory()
	if len(inv) != len(allCapabilityNames) {
		t.Fatalf("Inventory() has %d entries, want %d", len(inv), len(allCapabilityNames))
	}
	seen := make(map[string]bool)
	prev := ""
	for _, c := range inv {
		if seen[c.Name] {
			t.Errorf("duplicate capability %q", c.Name)
		}
		seen[c.Name] = true
		if c.Name < prev {
			t.Errorf("inventory not sorted by name: %q after %q", c.Name, prev)
		}
		prev = c.Name
		if !c.Supported && strings.TrimSpace(c.Reason) == "" {
			t.Errorf("%s: unsupported 但缺少原因", c.Name)
		}
	}
	for _, name := range allCapabilityNames {
		if !seen[name] {
			t.Errorf("Inventory() missing capability %q", name)
		}
	}
}

// TestProbeRefinesInventory 校验探针精化行为：探针返回 false 时，
// 即便静态结论 supported，清单也必须翻转为 unsupported 并保留原因。
// （在无探针注册的裸环境下静态结论不应被篡改。）
func TestProbeRefinesInventory(t *testing.T) {
	ResetCapabilitiesForTest()
	SetProbe(CapPTY, func() (bool, string) {
		return false, "探针注入：PTY 探测失败（测试桩）"
	})
	inv := Inventory()
	var found *Capability
	for i := range inv {
		if inv[i].Name == CapPTY {
			found = &inv[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("Inventory() missing %q", CapPTY)
	}
	if found.Supported {
		t.Errorf("%s: 探针返回 false 后仍标记 supported", CapPTY)
	}
	if !strings.Contains(found.Reason, "测试桩") {
		t.Errorf("%s: Reason=%q 未保留探针原因", CapPTY, found.Reason)
	}
}

// TestProbeSuccessKeepsSupported 校验探针成功时清单保持 supported 且原因清空。
func TestProbeSuccessKeepsSupported(t *testing.T) {
	ResetCapabilitiesForTest()
	SetProbe(CapSignals, func() (bool, string) { return true, "sigaction ok" })
	for _, c := range Inventory() {
		if c.Name == CapSignals && !c.Supported {
			t.Errorf("%s: 探针成功后应保持 supported", CapSignals)
		}
	}
}

// TestFormatUnsupported 校验显式 unsupported 标记的渲染：
// 缺失能力带 [UNSUPPORTED:<name>] 前缀与原因；支持/未知能力返回空串。
func TestFormatUnsupported(t *testing.T) {
	ResetCapabilitiesForTest()
	// 探针必须在首次 Inventory() 前注册（见 SetProbe 文档）：
	// 强制 pty 为 unsupported，不依赖宿主平台实际状态。
	SetProbe(CapPTY, func() (bool, string) { return false, "测试桩原因" })
	if got := FormatUnsupported("no.such.capability"); got != "" {
		t.Errorf("未知能力 FormatUnsupported=%q, want 空串", got)
	}
	got := FormatUnsupported(CapPTY)
	if !strings.HasPrefix(got, "[UNSUPPORTED:"+CapPTY+"]") {
		t.Errorf("FormatUnsupported(%s)=%q, 缺少 [UNSUPPORTED:%s] 标记", CapPTY, got, CapPTY)
	}
	if !strings.Contains(got, "测试桩原因") {
		t.Errorf("FormatUnsupported(%s)=%q, 缺少原因", CapPTY, got)
	}
}

// TestIsSupportedUnknownIsFalse 校验 fail-closed 查询语义：
// 未知能力一律不可用，宁可误报缺失也不伪造可用。
func TestIsSupportedUnknownIsFalse(t *testing.T) {
	ResetCapabilitiesForTest()
	if IsSupported("no.such.capability") {
		t.Error("未知能力 IsSupported 应返回 false")
	}
}

// TestSummaryLineContainsAllCapabilities 校验单行摘要包含 goos 与全部能力标识。
func TestSummaryLineContainsAllCapabilities(t *testing.T) {
	ResetCapabilitiesForTest()
	line := SummaryLine()
	if !strings.Contains(line, "goos="+runtime.GOOS) {
		t.Errorf("SummaryLine 缺少 goos=%s: %s", runtime.GOOS, line)
	}
	for _, name := range allCapabilityNames {
		if !strings.Contains(line, name) {
			t.Errorf("SummaryLine 缺少能力 %q: %s", name, line)
		}
	}
	if strings.Count(line, "\n") != 0 {
		t.Errorf("SummaryLine 应为单行: %q", line)
	}
}

// TestLogStartupCapabilities 校验启动日志：注入 buffer 日志器后，
// LogStartupCapabilities 恰好写入一行 SummaryLine。
func TestLogStartupCapabilities(t *testing.T) {
	ResetCapabilitiesForTest()
	var buf bytes.Buffer
	prev := log
	log = logger.NewWithWriter(&buf, logger.LevelInfo, "platform-test")
	t.Cleanup(func() { log = prev })

	LogStartupCapabilities()
	out := buf.String()
	if !strings.Contains(out, SummaryLine()) {
		t.Errorf("启动日志未包含 SummaryLine: %q", out)
	}
	if strings.Count(strings.TrimRight(out, "\n"), "\n") != 0 {
		t.Errorf("启动日志应为单行: %q", out)
	}
}

// TestHostInventorySmoke 当前宿主 GOOS 的冒烟断言：无论在 linux 还是
// darwin 上跑，PTY/信号能力（清单静态结论）都必须可用——这两个能力
// 是两种 CI 平台的共同基线。沙箱能力不做宿主断言（Linux 上取决于
// 探针/安装状态，darwin 上由静态清单覆盖，已在表驱动用例中验证）。
func TestHostInventorySmoke(t *testing.T) {
	ResetCapabilitiesForTest()
	switch runtime.GOOS {
	case "linux", "darwin":
		for _, name := range []string{CapPTY, CapSignals} {
			if !IsSupported(name) {
				t.Errorf("宿主 %s: %s 应可用（平台基线）", runtime.GOOS, name)
			}
		}
	default:
		t.Skipf("平台 %s 不在本测试基线内", runtime.GOOS)
	}
}
