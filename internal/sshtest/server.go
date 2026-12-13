// Package sshtest 提供进程内 SSH 测试服务器（issue #4）。
//
// 仅测试使用：在 127.0.0.1 随机端口上提供
//   - session/exec 通道：回放固定形态输出 "OUT(<host>):<command>\n"，退出码可配；
//   - direct-tcpip 通道：转发到目标地址（供 ProxyJump 跳板链测试）。
//
// 认证：密码固定 "test-password"。主机钥匙：ed25519 测试钥匙（进程内
// 随机生成），指纹经 FingerprintSHA256 返回给调用方做钉扎/known_hosts
// 测试。不依赖任何外部网络。
package sshtest

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

// TestPassword 测试服务器的固定密码。
const TestPassword = "test-password"

// Server 一个进程内 SSH 服务器实例。
type Server struct {
	Addr        string // 127.0.0.1:<随机端口>
	Fingerprint string // 主机钥匙指纹（SHA256 形态）
	Password    string

	Host string // 对外宣称的主机名（host key 回调看到的 hostname 用 Addr）

	mu       sync.Mutex
	execs    []string // 记录收到的 exec 命令
	dials    []string // 记录 direct-tcpip 目标
	ExitCode int      // exec 返回的退出码（默认 0）

	listener net.Listener
	hostKey  ssh.Signer
	closed   bool

	t *testing.T
}

// NewServer 起一个测试服务器（t.Cleanup 自动关闭）。
func NewServer(t *testing.T) *Server {
	t.Helper()
	// 进程内随机生成 ed25519 主机钥匙（无需持久化测试钥匙）。
	_, hostKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("生成测试主机钥匙: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(hostKey)
	if err != nil {
		t.Fatalf("构造 signer: %v", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}

	s := &Server{
		Addr:        listener.Addr().String(),
		Fingerprint: ssh.FingerprintSHA256(signer.PublicKey()),
		Password:    TestPassword,
		listener:    listener,
		hostKey:     signer,
		t:           t,
	}
	t.Cleanup(s.Close)

	cfg := &ssh.ServerConfig{
		PasswordCallback: func(conn ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if string(password) == TestPassword {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("密码错误")
		},
	}
	cfg.AddHostKey(signer)

	go s.acceptLoop(cfg)
	return s
}

// Execs 返回已收到的 exec 命令（快照）。
func (s *Server) Execs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.execs...)
}

// Dials 返回已收到的 direct-tcpip 转发目标（快照）。
func (s *Server) Dials() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.dials...)
}

// Close 关闭服务器（幂等）。
func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	_ = s.listener.Close()
}

// recordExec / recordDial 线程安全记录。
func (s *Server) recordExec(cmd string) {
	s.mu.Lock()
	s.execs = append(s.execs, cmd)
	s.mu.Unlock()
}

func (s *Server) recordDial(addr string) {
	s.mu.Lock()
	s.dials = append(s.dials, addr)
	s.mu.Unlock()
}

func (s *Server) acceptLoop(cfg *ssh.ServerConfig) {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.serveConn(conn, cfg)
	}
}

// serveConn 处理单条连接：握手 + 通道分发。
func (s *Server) serveConn(conn net.Conn, cfg *ssh.ServerConfig) {
	srvConn, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		_ = conn.Close()
		return
	}
	defer srvConn.Close()
	go ssh.DiscardRequests(reqs)
	for newChan := range chans {
		go s.handleChannel(newChan)
	}
}

// handleChannel 分发 session / direct-tcpip 通道。
func (s *Server) handleChannel(newChan ssh.NewChannel) {
	switch newChan.ChannelType() {
	case "session":
		s.handleSession(newChan)
	case "direct-tcpip":
		s.handleDirectTCPIP(newChan)
	default:
		_ = newChan.Reject(ssh.UnknownChannelType, "unsupported")
	}
}

// handleSession 处理 exec：回放 "OUT(<addr>):<command>"，发 exit-status。
//
// 语义对齐真实 sshd：写完输出与 exit-status 后**不主动 close 通道**，
// 继续留在请求循环里等客户端关闭（x/crypto client 的 stdout 读取
// goroutine 在 exec 回复之后才启动——若服务端在 exit-status 后立刻
// close，快路径上数据可能在读取者启动前被判关闭丢弃，输出偶发为空）。
// 通道的生命周期：客户端 Wait() 拿到 exit-status → session.Close()
// → 本端 inReqs 关闭 → 循环退出 → defer 关闭。
func (s *Server) handleSession(newChan ssh.NewChannel) {
	ch, inReqs, err := newChan.Accept()
	if err != nil {
		return
	}
	defer ch.Close()
	for req := range inReqs {
		if req.Type != "exec" {
			continue
		}
		var payload struct{ Command string }
		if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
			_ = req.Reply(false, nil)
			continue
		}
		s.recordExec(payload.Command)
		_ = req.Reply(req.WantReply, nil)

		out := fmt.Sprintf("OUT(%s):%s\n", s.Addr, payload.Command)
		_, _ = ch.Write([]byte(out))

		s.mu.Lock()
		code := uint32(s.ExitCode)
		s.mu.Unlock()
		status := struct{ Status uint32 }{code}
		_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(status))
		// 语义对齐真实 sshd：输出 + exit-status 后立即关闭通道。
		return
	}
}

// handleDirectTCPIP 处理跳板转发：解析目标并 net.Dial 后双向拷贝。
func (s *Server) handleDirectTCPIP(newChan ssh.NewChannel) {
	var payload struct {
		DestAddr   string
		DestPort   uint32
		SourceAddr string
		SourcePort uint32
	}
	if err := ssh.Unmarshal(newChan.ExtraData(), &payload); err != nil {
		_ = newChan.Reject(ssh.ConnectionFailed, "bad payload")
		return
	}
	dst := net.JoinHostPort(payload.DestAddr, fmt.Sprintf("%d", payload.DestPort))
	s.recordDial(dst)

	outbound, err := net.Dial("tcp", dst)
	if err != nil {
		_ = newChan.Reject(ssh.ConnectionFailed, fmt.Sprintf("dial %s: %v", dst, err))
		return
	}
	ch, _, err := newChan.Accept()
	if err != nil {
		_ = outbound.Close()
		return
	}
	n1c := make(chan int64, 1)
	n2c := make(chan int64, 1)
	go func() {
		defer ch.Close()
		defer outbound.Close()
		n, _ := io.Copy(ch, outbound)
		n1c <- n
	}()
	go func() {
		defer ch.Close()
		defer outbound.Close()
		n, _ := io.Copy(outbound, ch)
		n2c <- n
	}()
	go func() {
		n1, n2 := <-n1c, <-n2c
		s.t.Logf("[tunnel %s->%s] copied(outbound->client)=%d copied(client->outbound)=%d", s.Addr, dst, n1, n2)
	}()
}
