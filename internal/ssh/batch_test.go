package ssh

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/tuxbuddy/ai-agent/internal/sshtest"
)

// TestJumpChainAcceptAndDeny 核心验收：跳板机链路经过目标校验测试。
//
// accept：jumphost → 目标 链路可达，末端 exec 输出正确，跳板侧记录了
//
//	direct-tcpip 转发（ProxyJump 语义真实发生）。
//
// deny：目标钥匙未在钉扎清单 → 链路在末端 host key 校验处被拒绝。
func TestJumpChainAcceptAndDeny(t *testing.T) {
	jump := sshtest.NewServer(t)
	final := sshtest.NewServer(t)
	pool := newTestPool(t, jump, nil)
	ctx := context.Background()

	// accept：两端指纹都在钉扎清单。
	target, err := ParseTarget(fmt.Sprintf("root@%s,root@%s", jump.Addr, final.Addr))
	if err != nil {
		t.Fatalf("跳板链解析失败: %v", err)
	}
	// 池默认只钉扎了 jump 的指纹；补上 final 的指纹。
	addPinnedFingerprint(t, pool, final.Fingerprint)

	pc, err := pool.Acquire(ctx, target)
	if err != nil {
		t.Fatalf("跳板链拨号应成功: %v", err)
	}
	if pc.Reused() {
		t.Error("首拨不应命中复用")
	}
	// 跳板侧应记录到 final 的 direct-tcpip 转发。
	dials := jump.Dials()
	if len(dials) == 0 || !strings.Contains(dials[0], hostOf(final.Addr)) {
		t.Errorf("跳板未发生转发: %v", dials)
	}
	// 末端应可执行命令（会话/通道复用同一链路）。
	out, err := runProbe(pc, "echo-from-final")
	if err != nil {
		t.Fatalf("末端执行失败: %v", err)
	}
	if !strings.Contains(out, "echo-from-final") {
		t.Errorf("末端输出异常: %q (jump.dials=%v final.execs=%v)", out, jump.Dials(), final.Execs())
	}
	// 池键应区分链路：同目标不同链不复用。
	direct, _ := ParseTarget(fmt.Sprintf("root@%s", final.Addr))
	if direct.Key() == target.Key() {
		t.Error("链路不同池键必须不同")
	}
	pc.Release()

	// deny：把 final 从钉扎清单挪走 → 新链路拨号在末端校验处拒绝。
	pool2 := newTestPool(t, jump, nil) // 只钉扎 jump 指纹
	_, err = pool2.Acquire(ctx, target)
	if err == nil {
		t.Fatal("末端未知 host key 必须拒绝（跳板路由同样过目标校验）")
	}
	if !strings.Contains(err.Error(), "握手失败") && !strings.Contains(err.Error(), "host key") {
		t.Errorf("拒绝原因应指向 host key 校验: %v", err)
	}
	// deny 路径不得在跳板侧留下成功转发记录之外的状态（允许已有拒绝
	// 记录，但不允许池中出现条目）。
	if snap := pool2.Snapshot(); len(snap.PerTarget) != 0 {
		t.Errorf("失败链路不应入池: %+v", snap.PerTarget)
	}
}

// TestMultiJumpChain 验证两跳链路（jump1 → jump2 → final）。
func TestMultiJumpChain(t *testing.T) {
	jump1 := sshtest.NewServer(t)
	jump2 := sshtest.NewServer(t)
	final := sshtest.NewServer(t)

	pool := newTestPool(t, jump1, nil)
	addPinnedFingerprint(t, pool, jump2.Fingerprint)
	addPinnedFingerprint(t, pool, final.Fingerprint)

	target, err := ParseTarget(fmt.Sprintf("root@%s,root@%s,root@%s", jump1.Addr, jump2.Addr, final.Addr))
	if err != nil {
		t.Fatal(err)
	}
	pc, err := pool.Acquire(context.Background(), target)
	if err != nil {
		t.Fatalf("两跳链路拨号失败: %v", err)
	}
	defer pc.Release()

	// jump1 → jump2 与 jump2 → final 两次转发都必须发生。
	dials := jump1.Dials()
	if len(dials) == 0 || !strings.Contains(dials[0], hostOf(jump2.Addr)) {
		t.Errorf("第一跳未转发到 jump2: %v", dials)
	}
	dials2 := jump2.Dials()
	if len(dials2) == 0 || !strings.Contains(dials2[0], hostOf(final.Addr)) {
		t.Errorf("第二跳未转发到 final: %v", dials2)
	}
	if _, err := runProbe(pc, "multi-jump"); err != nil {
		t.Fatalf("末端执行失败: %v", err)
	}
}

// TestBatchMultiHostSummary 核心验收：一次会话内对多个节点发起诊断并汇总。
func TestBatchMultiHostSummary(t *testing.T) {
	hostA := sshtest.NewServer(t)
	hostB := sshtest.NewServer(t)

	// 池配置以 hostA 的指纹钉扎为基线，补上 hostB。
	pool := newTestPool(t, hostA, nil)
	addPinnedFingerprint(t, pool, hostB.Fingerprint)

	targets := []SshTarget{
		{Host: "127.0.0.1", Port: portOf(hostA.Addr), User: "root"},
		{Host: "127.0.0.1", Port: portOf(hostB.Addr), User: "root"},
	}
	commands := []string{"uptime", "df -h /"}

	summary, err := pool.RunDiagnosticBatch(context.Background(), targets, commands, 4)
	if err != nil {
		t.Fatalf("批诊断失败: %v", err)
	}
	if summary.TotalTargets != 2 || summary.Succeeded != 2 || summary.Failed != 0 {
		t.Errorf("汇总不符: %+v", summary)
	}
	if summary.Concurrency != 2 {
		t.Errorf("并发上限应为 min(4, targets)=2: %d", summary.Concurrency)
	}
	for i, res := range summary.Results {
		if res.Err != "" {
			t.Errorf("目标 %d 结果含错误: %s", i, res.Err)
		}
		if res.ExitCode != 0 {
			t.Errorf("目标 %d 退出码 = %d", i, res.ExitCode)
		}
		if res.Reused {
			t.Errorf("目标 %d 不应命中复用（首拨）", i)
		}
		// 输出应按命令分段（"$ uptime" 与 "$ df -h /" 都在）。
		if !strings.Contains(res.Output, "$ uptime") || !strings.Contains(res.Output, "$ df -h /") {
			t.Errorf("目标 %d 输出缺命令分段: %q", i, res.Output)
		}
	}
	// 两台主机的 exec 都真实发生。
	if got := len(hostA.Execs()) + len(hostB.Execs()); got != 4 { // 2 targets × 2 commands
		t.Errorf("exec 次数 = %d，期望 4", got)
	}

	// 第二轮：连接已入池 → 汇总标记 reused。
	summary2, err := pool.RunDiagnosticBatch(context.Background(), targets, commands, 4)
	if err != nil {
		t.Fatalf("第二轮批诊断失败: %v", err)
	}
	if summary2.ReusedConns != 2 {
		t.Errorf("第二轮复用数 = %d，期望 2（认证+通道复用）", summary2.ReusedConns)
	}
}

// TestBatchPartialFailure 部分目标失败时汇总仍完整（诊断要看全貌）。
func TestBatchPartialFailure(t *testing.T) {
	hostA := sshtest.NewServer(t)
	pool := newTestPool(t, hostA, nil)

	targets := []SshTarget{
		{Host: "127.0.0.1", Port: portOf(hostA.Addr), User: "root"},
		{Host: "127.0.0.1", Port: 1, User: "root"}, // 不可达
	}
	summary, err := pool.RunDiagnosticBatch(context.Background(), targets, []string{"uptime"}, 2)
	if err != nil {
		t.Fatalf("批诊断不应因单目标失败而整体失败: %v", err)
	}
	if summary.Succeeded != 1 || summary.Failed != 1 {
		t.Errorf("1 成功 1 失败，得到 %d/%d", summary.Succeeded, summary.Failed)
	}
	if !strings.Contains(summary.Results[1].Err, "连接失败") {
		t.Errorf("失败结果应说明原因: %q", summary.Results[1].Err)
	}
}

// --- 辅助 ---

// addPinnedFingerprint 给池热补一枚钉扎指纹（测试多服务器场景）。
func addPinnedFingerprint(t *testing.T, pool *Pool, fp string) {
	t.Helper()
	pool.mu.Lock()
	defer pool.mu.Unlock()
	fps := append(pool.cfg.HostKey.PinnedFingerprints, fp)
	pool.cfg.HostKey.PinnedFingerprints = fps
	cb, err := pool.cfg.hostKeyPolicy().Callback()
	if err != nil {
		t.Fatalf("重建 host key 回调: %v", err)
	}
	pool.hostCB = cb
}

// runProbe 在池连接上执行一条命令（直接复用池的 runOne）。
func runProbe(pc *PooledConn, marker string) (string, error) {
	_, out, err := pc.pool.runOne(context.Background(), pc.Client(), marker)
	return out, err
}

func hostOf(addr string) string {
	i := strings.LastIndex(addr, ":")
	if i < 0 {
		return addr
	}
	return addr[:i]
}

func portOf(addr string) int {
	i := strings.LastIndex(addr, ":")
	if i < 0 {
		return 0
	}
	n := 0
	for _, c := range addr[i+1:] {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}
