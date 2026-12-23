package ssh

import (
	"context"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
)

// Pool 按 SshTarget（含跳板链）复用 *ssh.Client 的连接池。
//
// 复用语义（issue #4：SSH 会话复用 = 认证 + 通道复用）：
//   - 池键 = SshTarget.Key()（目标 + 完整跳板链规范化串——链不同不复用）。
//   - Acquire：池内已有连接（无论引用计数是否为 0）直接复用并 +1
//     引用（SSH 多路复用天然支持并发通道）→ reuse_count++；
//     否则整链新拨 → dial_count++。
//   - Release：引用 -1；归零进入空闲态，空闲超过 IdleTTL 由后台
//     回收器整链关闭并移除（closed 计数 +1）。
//   - 指标经 Snapshot() 同步读取，并可选周期打一行日志。
//
// 池不是进程单例：由装配方（agent 初始化）按配置创建一个并注入工具。
type Pool struct {
	cfg     *Config
	methods []ssh.AuthMethod
	hostCB  ssh.HostKeyCallback

	mu    sync.Mutex
	conns map[string]*poolEntry

	// 指标（atomic：读路径无锁）。
	dialOK   atomic.Int64
	dialFail atomic.Int64
	reuse    atomic.Int64
	closed   atomic.Int64

	reapOnce sync.Once
	stopCh   chan struct{}
	stopOnce sync.Once
}

// poolEntry 池内条目：一条已认证的末端连接 + 整链中间跳客户端
// （回收时一并关闭，避免跳板隧道泄漏）+ 引用计数 + 空闲时刻。
type poolEntry struct {
	target     SshTarget
	client     *ssh.Client // 链路末端（真实目标）
	jumpCls    []*ssh.Client
	refs       int
	idleAt     time.Time // 最近一次引用归零的时刻；refs>0 时无意义
	dialCount  int64     // 本条目建立的连接数（恒为 1，除非双检合并）
	reuseCount int64     // 本条目被复用的次数
}

// NewPool 校验配置并构建连接池（认证缺失/known_hosts 不可读在此显式
// 报错，而不是第一次拨号时才炸）。
func NewPool(cfg *Config) (*Pool, error) {
	if cfg == nil {
		return nil, fmt.Errorf("ssh 配置为空")
	}
	methods, err := cfg.authMethods()
	if err != nil {
		return nil, err
	}
	hostCB, err := cfg.hostKeyPolicy().Callback()
	if err != nil {
		return nil, err
	}
	return &Pool{
		cfg:     cfg,
		methods: methods,
		hostCB:  hostCB,
		conns:   make(map[string]*poolEntry),
		stopCh:  make(chan struct{}),
	}, nil
}

// StartReaper 启动空闲回收器（幂等）。返回停止函数（幂等）。
func (p *Pool) StartReaper() (stop func()) {
	p.reapOnce.Do(func() {
		go func() {
			ttl := p.cfg.idleTTL()
			interval := ttl / 2
			if interval < time.Second {
				interval = time.Second
			}
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-p.stopCh:
					return
				case <-ticker.C:
					p.reapIdle(ttl)
				}
			}
		}()
	})
	return func() { p.stopOnce.Do(func() { close(p.stopCh) }) }
}

// reapIdle 关闭空闲超时的条目（整链关闭）。
func (p *Pool) reapIdle(ttl time.Duration) {
	p.mu.Lock()
	var dead []*poolEntry
	for key, e := range p.conns {
		if e.refs == 0 && time.Since(e.idleAt) >= ttl {
			dead = append(dead, e)
			delete(p.conns, key)
		}
	}
	p.mu.Unlock()
	for _, e := range dead {
		p.closeEntry(e)
		log.Debug("空闲回收: %s", e.target.String())
	}
}

// closeEntry 关闭整链（中间跳先关，末端最后关）并计数。
func (p *Pool) closeEntry(e *poolEntry) {
	for _, jc := range e.jumpCls {
		_ = jc.Close()
	}
	_ = e.client.Close()
	p.closed.Add(1)
}

// Acquire 取一条到 target 的连接（复用或新拨），引用计数 +1。
// 调用方必须 Release。
func (p *Pool) Acquire(ctx context.Context, target SshTarget) (*PooledConn, error) {
	if err := target.Validate(); err != nil {
		return nil, fmt.Errorf("目标校验失败: %w", err)
	}
	key := target.Key()

	p.mu.Lock()
	if e, ok := p.conns[key]; ok {
		e.refs++
		e.reuseCount++
		p.reuse.Add(1)
		p.mu.Unlock()
		return &PooledConn{pool: p, key: key, entry: e, target: target, reused: true}, nil
	}
	p.mu.Unlock()

	client, jumps, err := p.dialChain(ctx, target)
	if err != nil {
		p.dialFail.Add(1)
		return nil, err
	}
	p.dialOK.Add(1)

	p.mu.Lock()
	// 双检：拨号期间另一 goroutine 可能已放入同键条目（并发首拨）。
	// 直接覆盖会造成旧条目泄漏——复用已有条目，关闭我们多余的整链。
	if e, ok := p.conns[key]; ok {
		p.mu.Unlock()
		closeChain(jumps, client)
		e.refs++
		e.reuseCount++
		p.reuse.Add(1)
		return &PooledConn{pool: p, key: key, entry: e, target: target, reused: true}, nil
	}
	entry := &poolEntry{target: target, client: client, jumpCls: jumps, refs: 1, dialCount: 1}
	p.conns[key] = entry
	p.mu.Unlock()

	return &PooledConn{pool: p, key: key, entry: entry, target: target}, nil
}

// PooledConn 一次 Acquire 的租约。
type PooledConn struct {
	pool   *Pool
	key    string
	entry  *poolEntry
	target SshTarget
	reused bool
}

// Client 返回底层末端 *ssh.Client（会话/通道由此开）。
func (pc *PooledConn) Client() *ssh.Client { return pc.entry.client }

// Reused 报告本次 Acquire 是否命中复用。
func (pc *PooledConn) Reused() bool { return pc.reused }

// Target 返回目标（含跳板链）。
func (pc *PooledConn) Target() SshTarget { return pc.target }

// Release 归还租约；引用归零进入空闲态（等待 TTL 回收）。
func (pc *PooledConn) Release() {
	p := pc.pool
	p.mu.Lock()
	e, ok := p.conns[pc.key]
	if !ok {
		p.mu.Unlock()
		// 已被回收器移除：整链兜底关闭。
		closeChain(pc.entry.jumpCls, pc.entry.client)
		p.closed.Add(1)
		return
	}
	e.refs--
	if e.refs <= 0 {
		e.refs = 0
		e.idleAt = time.Now()
	}
	p.mu.Unlock()
}

// CloseIdle 立即关闭全部空闲条目（运维/测试用）。
func (p *Pool) CloseIdle() int {
	p.mu.Lock()
	var dead []*poolEntry
	for key, e := range p.conns {
		if e.refs == 0 {
			dead = append(dead, e)
			delete(p.conns, key)
		}
	}
	p.mu.Unlock()
	for _, e := range dead {
		p.closeEntry(e)
	}
	return len(dead)
}

// Close 停止回收器并关闭池内所有连接（含活跃引用——进程退出语义）。
func (p *Pool) Close() {
	if stop := p.StartReaper(); stop != nil {
		stop()
	}
	p.mu.Lock()
	all := make([]*poolEntry, 0, len(p.conns))
	for key, e := range p.conns {
		all = append(all, e)
		delete(p.conns, key)
	}
	p.mu.Unlock()
	for _, e := range all {
		p.closeEntry(e)
	}
}

// TargetStats 单目标计数（含跳板链口径）。
type TargetStats struct {
	DialCount  int64 `json:"dial_count" yaml:"dial_count"`
	ReuseCount int64 `json:"reuse_count" yaml:"reuse_count"`
	Active     int   `json:"active" yaml:"active"`
}

// Snapshot 指标快照（dial_count / reuse_count / active 全局与分目标，
// 附失败与关闭计数）。读路径无锁争抢（计数走 atomic）。
func (p *Pool) Snapshot() Snapshot {
	p.mu.Lock()
	perTarget := make(map[string]TargetStats, len(p.conns))
	active := 0
	idle := 0
	for key, e := range p.conns {
		if e.refs > 0 {
			active++
		} else {
			idle++
		}
		st := perTarget[key]
		st.DialCount = e.dialCount
		st.ReuseCount = e.reuseCount
		if e.refs > 0 {
			st.Active++
		}
		perTarget[key] = st
	}
	p.mu.Unlock()

	return Snapshot{
		DialCount:    p.dialOK.Load(),
		DialFailures: p.dialFail.Load(),
		ReuseCount:   p.reuse.Load(),
		ClosedCount:  p.closed.Load(),
		ActiveConns:  active,
		IdleConns:    idle,
		PerTarget:    perTarget,
	}
}

// Snapshot 指标快照。
type Snapshot struct {
	// DialCount 建立次数（成功新拨）。
	DialCount int64 `json:"dial_count" yaml:"dial_count"`
	// DialFailures 拨号失败次数（认证/网络/校验）。
	DialFailures int64 `json:"dial_failures" yaml:"dial_failures"`
	// ReuseCount 复用次数。
	ReuseCount int64 `json:"reuse_count" yaml:"reuse_count"`
	// ClosedCount 被回收/关闭的连接数。
	ClosedCount int64 `json:"closed_count" yaml:"closed_count"`
	// ActiveConns 引用计数 > 0 的连接数。
	ActiveConns int `json:"active" yaml:"active"`
	// IdleConns 空闲待回收连接数。
	IdleConns int `json:"idle" yaml:"idle"`
	// PerTarget 分目标明细（键含跳板链）。
	PerTarget map[string]TargetStats `json:"per_target,omitempty" yaml:"per_target,omitempty"`
}

// LogSnapshot 打一行指标摘要日志。
func (p *Pool) LogSnapshot() {
	s := p.Snapshot()
	log.Info("ssh 池指标: dial=%d reuse=%d active=%d idle=%d dial_fail=%d closed=%d",
		s.DialCount, s.ReuseCount, s.ActiveConns, s.IdleConns, s.DialFailures, s.ClosedCount)
}

// StartMetricsLogger 周期打池指标日志。返回停止函数（池关闭时亦自动停）。
func (p *Pool) StartMetricsLogger(interval time.Duration) (stop func()) {
	if interval <= 0 {
		interval = time.Minute
	}
	done := make(chan struct{})
	var once sync.Once
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-p.stopCh:
				return
			case <-done:
				return
			case <-ticker.C:
				p.LogSnapshot()
			}
		}
	}()
	return func() { once.Do(func() { close(done) }) }
}

// closeChain 整链关闭（中间跳先、末端后）。链路任意环节为 nil 时跳过。
func closeChain(jumps []*ssh.Client, final *ssh.Client) {
	for _, jc := range jumps {
		if jc != nil {
			_ = jc.Close()
		}
	}
	if final != nil {
		_ = final.Close()
	}
}

// clientConfig 构造单跳的 ssh.ClientConfig。
func (p *Pool) clientConfig(hop SshTarget) (*ssh.ClientConfig, error) {
	user := hop.User
	if user == "" {
		user = p.cfg.User
	}
	if user == "" {
		user = hop.EffectiveUser()
	}
	return &ssh.ClientConfig{
		User:            user,
		Auth:            p.methods,
		HostKeyCallback: p.hostCB,
		Timeout:         p.cfg.connectTimeout(),
		// 兼容：极老设备只支持 CBC/弱 KEX 时由运维显式放宽，这里不降级。
		HostKeyAlgorithms: nil,
	}, nil
}

// dialChain 按链路拨号：首跳直连，其后逐跳经 direct-tcpip 隧道。
// 每一跳的 hostname 按链路顺序传给 host key 回调（末端目标同样过
// 校验——跳板场景的目标校验测试覆盖此路径）。
// 返回末端客户端与中间跳客户端列表（整链回收用）。
func (p *Pool) dialChain(ctx context.Context, target SshTarget) (*ssh.Client, []*ssh.Client, error) {
	chain := target.Chain()

	var jumps []*ssh.Client // 已建立的中间跳（含首跳）
	var prev *ssh.Client
	for i, hop := range chain {
		cc, err := p.clientConfig(hop)
		if err != nil {
			closeChain(jumps, prev)
			return nil, nil, fmt.Errorf("第 %d 跳 %s 认证配置: %w", i+1, hop.String(), err)
		}

		var conn net.Conn
		if prev == nil {
			d := net.Dialer{Timeout: p.cfg.connectTimeout()}
			c, derr := d.DialContext(ctx, "tcp", hop.Addr())
			if derr != nil {
				closeChain(jumps, prev)
				return nil, nil, fmt.Errorf("第 %d 跳 %s 连接失败: %w", i+1, hop.String(), derr)
			}
			conn = c
		} else {
			c, cerr := dialThrough(ctx, prev, hop, p.cfg.connectTimeout())
			if cerr != nil {
				closeChain(jumps, prev)
				return nil, nil, fmt.Errorf("第 %d 跳 %s 经跳板直连失败: %w", i+1, hop.String(), cerr)
			}
			conn = c
		}

		c, chans, reqs, aerr := ssh.NewClientConn(conn, hop.Addr(), cc)
		if aerr != nil {
			_ = conn.Close()
			closeChain(jumps, prev)
			return nil, nil, fmt.Errorf("第 %d 跳 %s SSH 握手失败: %w", i+1, hop.String(), aerr)
		}
		client := ssh.NewClient(c, chans, reqs)
		if i < len(chain)-1 {
			jumps = append(jumps, client)
		}
		prev = client
	}
	if prev == nil {
		return nil, nil, fmt.Errorf("空链路")
	}
	return prev, jumps, nil
}

// dialThrough 在 prev 客户端上开 direct-tcpip 通道拨到 hop，返回隧道
// 连接（等价 OpenSSH ProxyJump 的转发行为）。
func dialThrough(ctx context.Context, prev *ssh.Client, hop SshTarget, timeout time.Duration) (net.Conn, error) {
	// direct-tcpip 通道载荷：目标地址/端口 + 侧向标识（源地址用
	// 127.0.0.1:0 占位，与 OpenSSH 客户端一致）。
	msg := struct {
		DestAddr   string
		DestPort   uint32
		SourceAddr string
		SourcePort uint32
	}{hop.Host, uint32(hop.EffectivePort()), "127.0.0.1", 0}

	ch, reqs, err := prev.OpenChannel("direct-tcpip", ssh.Marshal(msg))
	if err != nil {
		return nil, err
	}
	go ssh.DiscardRequests(reqs)
	// ssh.Channel 不实现 net.Conn（缺 Addr/Deadline 方法），包一层。
	return &chanConn{ch: ch}, nil
}

// chanConn 把 ssh.Channel 适配为 net.Conn（供 ssh.NewClientConn 使用）。
// Deadline 方法为 no-op：x/crypto/ssh 通道无超时原语，超时语义由
// 上层（连接超时在 TCP 拨号、命令超时在会话层）承担。
type chanConn struct {
	ch ssh.Channel
}

func (c *chanConn) Read(b []byte) (int, error)       { return c.ch.Read(b) }
func (c *chanConn) Write(b []byte) (int, error)      { return c.ch.Write(b) }
func (c *chanConn) Close() error                     { return c.ch.Close() }
func (c *chanConn) LocalAddr() net.Addr              { return chanAddr{} }
func (c *chanConn) RemoteAddr() net.Addr             { return chanAddr{} }
func (c *chanConn) SetDeadline(time.Time) error      { return nil }
func (c *chanConn) SetReadDeadline(time.Time) error  { return nil }
func (c *chanConn) SetWriteDeadline(time.Time) error { return nil }

// chanAddr 满足 net.Addr 的占位地址（隧道场景无真实可指对端）。
type chanAddr struct{}

func (chanAddr) Network() string { return "ssh-direct-tcpip" }
func (chanAddr) String() string  { return "direct-tcpip" }
