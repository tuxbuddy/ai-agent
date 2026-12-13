package ssh

import (
	"fmt"
	"net"
	"os"
	"path/filepath"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// HostKeyPolicy 主机钥匙策略（fail closed）：
//
//   - 指纹钉扎（PinnedFingerprints，"SHA256:..." 形态）命中 → 接受。
//   - known_hosts 命中 → 接受。
//   - 未知（known_hosts 无该主机）→ **默认拒绝**；AcceptNew=true 时
//     放行首见钥匙（显式配置放宽；变更的钥匙仍然拒绝）。
//   - 钥匙变更（known_hosts 有记录但钥匙不匹配）→ 一律拒绝（无论
//     AcceptNew），这是对 MITM 的最后防线。
//
// 跳板链场景下，该回调对链路每一跳的 ssh.NewClientConn 都会生效——
// 包括经由 direct-tcpip 隧道拨出的末端目标（hostname 按 ParseTarget
// 口径传入），因此跳板路由同样经过目标校验（issue #4 验收第 3 条）。
type HostKeyPolicy struct {
	// KnownHostsFiles known_hosts 文件路径列表；空 = ~/.ssh/known_hosts
	// （不存在时视为空表——全部走「未知」分支按默认拒绝）。
	KnownHostsFiles []string
	// PinnedFingerprints 指纹钉扎白名单（ssh.FingerprintSHA256 形态，
	// "SHA256:base64"）。命中即接受，优先级最高。适合无法预置
	// known_hosts 的自动化场景。
	PinnedFingerprints []string
	// AcceptNew 放行「首见」未知钥匙（known_hosts 无记录）。默认 false
	// （fail closed）。钥匙变更不受此开关影响，始终拒绝。
	AcceptNew bool
}

// defaultKnownHostsPath 返回 ~/.ssh/known_hosts；home 不可用时返回空串。
func defaultKnownHostsPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".ssh", "known_hosts")
}

// Callback 生成 x/crypto/ssh 的 HostKeyCallback。
func (p HostKeyPolicy) Callback() (ssh.HostKeyCallback, error) {
	pinned := make(map[string]bool, len(p.PinnedFingerprints))
	for _, fp := range p.PinnedFingerprints {
		pinned[fp] = true
	}

	files := p.KnownHostsFiles
	if len(files) == 0 {
		if def := defaultKnownHostsPath(); def != "" {
			files = []string{def}
		}
	}
	// 过滤不存在的文件：knownhosts.New 对缺失文件直接报错，而运维
	// 语义应是「没有记录 → 未知 → 按策略处理」。
	existing := make([]string, 0, len(files))
	for _, f := range files {
		if _, err := os.Stat(f); err == nil {
			existing = append(existing, f)
		}
	}
	var kh ssh.HostKeyCallback
	if len(existing) > 0 {
		var err error
		kh, err = knownhosts.New(existing...)
		if err != nil {
			return nil, fmt.Errorf("加载 known_hosts 失败: %w", err)
		}
	}

	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		// 1) 指纹钉扎优先（显式信任清单）。
		fp := ssh.FingerprintSHA256(key)
		if pinned[fp] {
			return nil
		}

		// 2) known_hosts 判定。
		if kh != nil {
			err := kh(hostname, remote, key)
			if err == nil {
				return nil
			}
			var kErr *knownhosts.KeyError
			if asKeyError(err, &kErr) {
				if len(kErr.Want) > 0 {
					// 钥匙变更：一律拒绝（AcceptNew 不豁免）。
					return fmt.Errorf("主机 %s 的 host key 与 known_hosts 记录不匹配（疑似变更，拒绝连接）", hostname)
				}
				// Want 为空 = known_hosts 无该主机记录（首见）。
				if p.AcceptNew {
					return nil
				}
				return fmt.Errorf("主机 %s 的 host key 未知（known_hosts 无记录）且未启用 accept_new_host_keys，拒绝连接（指纹 %s）",
					hostname, fp)
			}
			return err
		}

		// 3) 无 known_hosts：未知 → 默认拒绝，AcceptNew 放行。
		if p.AcceptNew {
			return nil
		}
		return fmt.Errorf("主机 %s 的 host key 未知（无 known_hosts）且未启用 accept_new_host_keys，拒绝连接（指纹 %s）",
			hostname, fp)
	}, nil
}

// asKeyError 用类型断言而非 errors.As 的原因是 knownhosts.KeyError
// 以指针形态返回且包内无包装层；断言语义等价且避免反射开销。
func asKeyError(err error, target **knownhosts.KeyError) bool {
	if e, ok := err.(*knownhosts.KeyError); ok {
		*target = e
		return true
	}
	return false
}
