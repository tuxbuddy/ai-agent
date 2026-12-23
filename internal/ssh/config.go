package ssh

import (
	"fmt"
	"os"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/tuxbuddy/ai-agent/pkg/logger"
)

// Module logger（与仓库其他包一致的模块化日志）。
var log = logger.Default().WithModule("ssh")

// Config SSH 连接池配置（config.yaml `ssh` 段的直译）。
type Config struct {
	// Enabled 总开关；false（默认）时不注册 host_diag / host_exec 工具。
	Enabled bool `json:"enabled,omitempty" yaml:"enabled,omitempty"`

	// User 默认登录用户（目标串未带 user@ 时生效；仍空则取本地当前用户）。
	User string `json:"user,omitempty" yaml:"user,omitempty"`

	// PrivateKeyPath 私钥文件路径（PEM）。与 Password 二选一，同时给出
	// 时先试公钥再试密码。
	PrivateKeyPath string `json:"private_key_path,omitempty" yaml:"private_key_path,omitempty"`
	// Password 密码认证（自动化场景不推荐持久化在配置里，建议密钥）。
	Password string `json:"password,omitempty" yaml:"password,omitempty"`

	// HostKey 主机钥匙策略。
	HostKey HostKeyPolicyJSON `json:"host_key,omitempty" yaml:"host_key,omitempty"`

	// IdleTTLSec 空闲连接回收秒数（引用计数归零后计时）。<=0 用默认 120s。
	IdleTTLSec int `json:"idle_ttl_sec,omitempty" yaml:"idle_ttl_sec,omitempty"`

	// ConnectTimeoutSec 单跳 TCP+握手超时秒数。<=0 用默认 10s。
	ConnectTimeoutSec int `json:"connect_timeout_sec,omitempty" yaml:"connect_timeout_sec,omitempty"`

	// Concurrency 多主机批诊断的并发上限。<=0 用默认 4。
	Concurrency int `json:"concurrency,omitempty" yaml:"concurrency,omitempty"`

	// CommandTimeoutSec 单条远端命令超时秒数。<=0 用默认 30s。
	CommandTimeoutSec int `json:"command_timeout_sec,omitempty" yaml:"command_timeout_sec,omitempty"`
}

// HostKeyPolicyJSON 是 HostKeyPolicy 的 JSON 形态（拆开避免内部包类型
// 直接暴露进配置文件契约）。
type HostKeyPolicyJSON struct {
	// KnownHostsFiles known_hosts 路径列表；空 = ~/.ssh/known_hosts。
	KnownHostsFiles []string `json:"known_hosts_files,omitempty" yaml:"known_hosts_files,omitempty"`
	// PinnedFingerprints 指纹钉扎（"SHA256:..."），命中即接受。
	PinnedFingerprints []string `json:"pinned_fingerprints,omitempty" yaml:"pinned_fingerprints,omitempty"`
	// AcceptNew 放行首见未知钥匙（默认 false，fail closed）。
	AcceptNew bool `json:"accept_new_host_keys,omitempty" yaml:"accept_new_host_keys,omitempty"`
}

// DefaultIdleTTL / DefaultConnectTimeout / DefaultConcurrency /
// DefaultCommandTimeout 集中定义默认值，测试与文档对齐。
const (
	DefaultIdleTTL        = 120 * time.Second
	DefaultConnectTimeout = 10 * time.Second
	DefaultConcurrency    = 4
	DefaultCommandTimeout = 30 * time.Second
)

// idleTTL / connectTimeout / concurrency / commandTimeout 是包内取生效值的
// 小包装（集中 <=0 回落默认值的口径）。
func (c *Config) idleTTL() time.Duration {
	if c.IdleTTLSec <= 0 {
		return DefaultIdleTTL
	}
	return time.Duration(c.IdleTTLSec) * time.Second
}

func (c *Config) connectTimeout() time.Duration {
	if c.ConnectTimeoutSec <= 0 {
		return DefaultConnectTimeout
	}
	return time.Duration(c.ConnectTimeoutSec) * time.Second
}

func (c *Config) concurrency() int {
	if c.Concurrency <= 0 {
		return DefaultConcurrency
	}
	return c.Concurrency
}

func (c *Config) commandTimeout() time.Duration {
	if c.CommandTimeoutSec <= 0 {
		return DefaultCommandTimeout
	}
	return time.Duration(c.CommandTimeoutSec) * time.Second
}

// hostKeyPolicy 把 JSON 形态翻译为运行时策略。
func (c *Config) hostKeyPolicy() HostKeyPolicy {
	return HostKeyPolicy{
		KnownHostsFiles:    c.HostKey.KnownHostsFiles,
		PinnedFingerprints: c.HostKey.PinnedFingerprints,
		AcceptNew:          c.HostKey.AcceptNew,
	}
}

// loadSigner 加载私钥 signer；未配置返回 nil。
func (c *Config) loadSigner() (ssh.Signer, error) {
	if c.PrivateKeyPath == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(c.PrivateKeyPath)
	if err != nil {
		return nil, fmt.Errorf("读取私钥 %s: %w", c.PrivateKeyPath, err)
	}
	signer, err := ssh.ParsePrivateKey(pem)
	if err != nil {
		return nil, fmt.Errorf("解析私钥 %s: %w", c.PrivateKeyPath, err)
	}
	return signer, nil
}

// authMethods 按顺序装配认证方法（公钥优先，密码兜底）。
func (c *Config) authMethods() ([]ssh.AuthMethod, error) {
	methods := make([]ssh.AuthMethod, 0, 2)
	if signer, err := c.loadSigner(); err != nil {
		return nil, err
	} else if signer != nil {
		methods = append(methods, ssh.PublicKeys(signer))
	}
	if c.Password != "" {
		methods = append(methods, ssh.Password(c.Password))
	}
	if len(methods) == 0 {
		return nil, fmt.Errorf("ssh 认证未配置：需要 private_key_path 或 password")
	}
	return methods, nil
}
