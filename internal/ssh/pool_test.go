package ssh

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/tuxbuddy/ai-agent/internal/sshtest"
)

// newTestPool 基于测试服务器构造池（密码认证 + 指纹钉扎）。
func newTestPool(t *testing.T, srv *sshtest.Server, mutate func(*Config)) *Pool {
	t.Helper()
	cfg := &Config{
		Enabled:           true,
		User:              "root",
		Password:          srv.Password,
		CommandTimeoutSec: 5,
		ConnectTimeoutSec: 5,
		IdleTTLSec:        1,
	}
	cfg.HostKey.PinnedFingerprints = []string{srv.Fingerprint}
	if mutate != nil {
		mutate(cfg)
	}
	pool, err := NewPool(cfg)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	t.Cleanup(pool.Close)
	stop := pool.StartReaper()
	t.Cleanup(stop)
	return pool
}

func TestPoolDialReuseMetrics(t *testing.T) {
	// 核心验收：连接复用有可观测指标（建立次数 / 复用次数）。
	srv := sshtest.NewServer(t)
	pool := newTestPool(t, srv, nil)
	ctx := context.Background()

	target, err := ParseTarget(fmt.Sprintf("root@%s", srv.Addr))
	if err != nil {
		t.Fatal(err)
	}

	// 首次 Acquire → dial_count=1, reuse_count=0。
	pc1, err := pool.Acquire(ctx, target)
	if err != nil {
		t.Fatalf("首次拨号失败: %v", err)
	}
	if pc1.Reused() {
		t.Error("首次 Acquire 不应命中复用")
	}

	// 释放后再次 Acquire → 命中复用（同一 TCP 连接）。
	pc1.Release()
	pc2, err := pool.Acquire(ctx, target)
	if err != nil {
		t.Fatalf("二次获取失败: %v", err)
	}
	if !pc2.Reused() {
		t.Error("第二次 Acquire 应命中复用")
	}
	// 并发共享（SSH 多路复用）：不释放 pc2 再 Acquire 一次 → 仍复用。
	pc3, err := pool.Acquire(ctx, target)
	if err != nil {
		t.Fatalf("三次获取失败: %v", err)
	}
	if !pc3.Reused() {
		t.Error("并发共享应命中复用")
	}

	snap := pool.Snapshot()
	if snap.DialCount != 1 {
		t.Errorf("dial_count = %d，期望 1", snap.DialCount)
	}
	if snap.ReuseCount != 2 {
		t.Errorf("reuse_count = %d，期望 2（pc2 + pc3）", snap.ReuseCount)
	}
	if snap.ActiveConns != 1 {
		t.Errorf("active = %d，期望 1（同一池条目）", snap.ActiveConns)
	}
	if snap.IdleConns != 0 {
		t.Errorf("idle = %d，期望 0（条目被 pc2/pc3 持有）", snap.IdleConns)
	}
	if st, ok := snap.PerTarget[target.Key()]; !ok || st.DialCount != 1 {
		t.Errorf("分目标明细缺失或不符: %+v", snap.PerTarget)
	}

	pc2.Release()
	pc3.Release()

	// 全部释放 → idle=1。
	snap = pool.Snapshot()
	if snap.IdleConns != 1 || snap.ActiveConns != 0 {
		t.Errorf("释放后 active=%d idle=%d，期望 0/1", snap.ActiveConns, snap.IdleConns)
	}

	// 空闲 TTL（配置 1s，reaper 半秒巡检）→ 回收 → closed≥1, idle=0。
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		snap = pool.Snapshot()
		if snap.IdleConns == 0 && snap.ClosedCount >= 1 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	snap = pool.Snapshot()
	if snap.IdleConns != 0 || snap.ClosedCount < 1 {
		t.Errorf("TTL 回收未发生: idle=%d closed=%d", snap.IdleConns, snap.ClosedCount)
	}
}

func TestPoolDialFailureCounted(t *testing.T) {
	// 连不上的目标 → dial_fail 计数 + 明确错误。
	srv := sshtest.NewServer(t)
	pool := newTestPool(t, srv, nil)

	// 端口固定用 1（本进程未监听的 loopback 端口）。
	target, _ := ParseTarget("root@127.0.0.1:1")
	_, err := pool.Acquire(context.Background(), target)
	if err == nil {
		t.Fatal("应拨号失败")
	}
	if !strings.Contains(err.Error(), "连接失败") {
		t.Errorf("错误应说明连接失败: %v", err)
	}
	snap := pool.Snapshot()
	if snap.DialFailures != 1 || snap.DialCount != 0 {
		t.Errorf("dial_fail=%d dial=%d，期望 1/0", snap.DialFailures, snap.DialCount)
	}
}

func TestPoolAuthFailureCounted(t *testing.T) {
	// 密码错误 → 握手失败（auth failure 计入 dial_fail）。
	srv := sshtest.NewServer(t)
	pool := newTestPool(t, srv, func(c *Config) {
		c.Password = "wrong-password"
	})
	target, _ := ParseTarget(fmt.Sprintf("root@%s", srv.Addr))
	_, err := pool.Acquire(context.Background(), target)
	if err == nil || !strings.Contains(err.Error(), "握手失败") {
		t.Fatalf("认证失败应报握手错误: %v", err)
	}
	if got := pool.Snapshot().DialFailures; got != 1 {
		t.Errorf("dial_fail = %d，期望 1", got)
	}
}

func TestPoolTargetValidationRefused(t *testing.T) {
	// 池入口统一校验（ParseTarget 口径）：非法目标不拨号。
	srv := sshtest.NewServer(t)
	pool := newTestPool(t, srv, nil)
	bad, _ := ParseTarget("root@db,root@db") // 自环
	if _, err := pool.Acquire(context.Background(), bad); err == nil {
		t.Fatal("自环目标应被拒绝")
	}
	// 完全绕过 ParseTarget 的构造（防御：Key 校验兜底）。
	raw := SshTarget{Host: "", Port: 22}
	if _, err := pool.Acquire(context.Background(), raw); err == nil {
		t.Fatal("空 host 目标应被拒绝")
	}
}

func TestPoolMetricsLoggerEmits(t *testing.T) {
	// 周期指标日志：直接调用 LogSnapshot 保证不 panic（日志断言靠
	// logger 的测试注入面，这里验证可安全调用）。
	srv := sshtest.NewServer(t)
	pool := newTestPool(t, srv, nil)
	pool.LogSnapshot()
	stop := pool.StartMetricsLogger(50 * time.Millisecond)
	time.Sleep(120 * time.Millisecond)
	stop()
}
