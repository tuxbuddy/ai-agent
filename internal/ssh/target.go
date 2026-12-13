// Package ssh 提供多主机终端与故障诊断上下文能力（issue #4）：
//
//   - 统一目标解析：SshTarget + ParseTarget 是全仓库唯一的 SSH 目标
//     解析路径——主机资产节点、host_diag/host_exec 工具参数、跳板链
//     校验一律先经它，杜绝第二条解析口径（issue #4 验收第 3 条）。
//   - 连接池：按目标（含跳板链）复用 *ssh.Client，引用计数 + 空闲
//     TTL 回收，dial/reuse/active 指标经 Snapshot() 暴露并周期打日志。
//   - 跳板机（ProxyJump）链路：首跳起逐跳 direct-tcpip 隧道；每一跳
//     的目标都走 ParseTarget 校验，主机钥匙校验（known_hosts / 指纹
//     钉扎）覆盖链路末端（默认拒绝未知主机钥匙，可配置放宽首见）。
//   - 多主机诊断：host_diag（只读批命令，bounded 并发）+ host_exec
//     （任意远程执行，默认变更类 = 需审批）两个工具经同一注册表与
//     确认管线。
//
// 出于职责边界，本包不做任何本地 shell 执行；远端命令的只读性判定
// 复用 internal/tools 的只读验证器（由工具层调用）。
package ssh

import (
	"fmt"
	"os/user"
	"strconv"
	"strings"
)

// DefaultSSHPort 是未显式给出端口时的默认端口。
const DefaultSSHPort = 22

// SshTarget 是一条 SSH 目标（user@host:port）+ 可选跳板链的统一形态。
// Jumps 按首跳在前的顺序排列；Jumps[len-1] 的下一跳即 Host。
type SshTarget struct {
	// User 登录用户；空串表示回落到本地当前用户（拨号时解析）。
	User string
	// Host 主机名或 IP（不含端口）。
	Host string
	// Port 端口；0 表示未指定（拨号时取 DefaultSSHPort）。
	Port int
	// Jumps 跳板链（ProxyJump 语义），每跳也是完整 SshTarget。
	Jumps []SshTarget
}

// ParseTarget 解析统一的 SSH 目标串，是本仓库唯一的目标解析入口。
//
// 接受形态（对齐 OpenSSH 习惯）：
//
//	host                     → 当前用户 @ host:22
//	user@host                → user@host:22
//	user@host:2222           → user@host:2222
//	jump1,jump2,final        → 跳板链（-J 语义：逗号分隔，最后一个是
//	                           真实目标；每跳各自可带 user/port）
//
// 任何形态错误（空 host、非法端口、空跳板段、含空白）都返回错误——
// 调用方（工具参数、跳板校验、池键）不允许自带解析逻辑。
func ParseTarget(spec string) (SshTarget, error) {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" {
		return SshTarget{}, fmt.Errorf("ssh 目标为空")
	}
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return SshTarget{}, fmt.Errorf("ssh 目标 %q 含空白字符", spec)
	}

	// 跳板链：逗号分隔；最后一段是真实目标。
	parts := strings.Split(trimmed, ",")
	finalPart := parts[len(parts)-1]
	final, err := parseSingleTarget(finalPart)
	if err != nil {
		return SshTarget{}, fmt.Errorf("目标段 %q: %w", finalPart, err)
	}
	if len(parts) == 1 {
		return final, nil
	}
	jumps := make([]SshTarget, 0, len(parts)-1)
	for i, p := range parts[:len(parts)-1] {
		jump, err := parseSingleTarget(p)
		if err != nil {
			return SshTarget{}, fmt.Errorf("跳板段 %d %q: %w", i+1, p, err)
		}
		jumps = append(jumps, jump)
	}
	final.Jumps = jumps
	return final, nil
}

// parseSingleTarget 解析单段 user@host:port（不含跳板链语义）。
func parseSingleTarget(part string) (SshTarget, error) {
	segment := strings.TrimSpace(part)
	if segment == "" {
		return SshTarget{}, fmt.Errorf("为空")
	}

	t := SshTarget{}
	// user 部分（第一个 @ 之前；IPv6 字面量不带 user@ 时不会误切——
	// 裸 IPv6 必须写 [::1] 或 host 形态，含 @ 的裸 IPv6 非法）。
	at := strings.Index(segment, "@")
	if at >= 0 {
		t.User = strings.TrimSpace(segment[:at])
		if t.User == "" {
			return SshTarget{}, fmt.Errorf("user@host 形态中 user 为空: %q", segment)
		}
		segment = segment[at+1:]
	}

	// [IPv6]:port 形态。
	if strings.HasPrefix(segment, "[") {
		close := strings.Index(segment, "]")
		if close < 0 {
			return SshTarget{}, fmt.Errorf("IPv6 字面量缺少右括号: %q", segment)
		}
		t.Host = segment[1:close]
		rest := segment[close+1:]
		if rest != "" {
			if !strings.HasPrefix(rest, ":") {
				return SshTarget{}, fmt.Errorf("] 之后应为端口: %q", segment)
			}
			port, err := parsePort(rest[1:])
			if err != nil {
				return SshTarget{}, err
			}
			t.Port = port
		}
	} else if strings.Count(segment, ":") == 1 {
		// host:port（IPv4/主机名；裸 IPv6 有多个冒号，不落入此分支）。
		i := strings.Index(segment, ":")
		port, err := parsePort(segment[i+1:])
		if err != nil {
			return SshTarget{}, err
		}
		t.Host = segment[:i]
		t.Port = port
	} else {
		// host（或裸 IPv6）。
		t.Host = segment
	}

	if t.Host == "" {
		return SshTarget{}, fmt.Errorf("host 为空: %q", part)
	}
	return t, nil
}

// parsePort 解析并校验端口（1-65535）。
func parsePort(s string) (int, error) {
	port, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("端口 %q 非数字", s)
	}
	if port < 1 || port > 65535 {
		return 0, fmt.Errorf("端口 %d 超出范围(1-65535)", port)
	}
	return port, nil
}

// EffectiveUser 返回登录用户：显式 User 优先，否则本地当前用户。
func (t SshTarget) EffectiveUser() string {
	if t.User != "" {
		return t.User
	}
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return ""
}

// EffectivePort 返回端口（未指定时 22）。
func (t SshTarget) EffectivePort() int {
	if t.Port > 0 {
		return t.Port
	}
	return DefaultSSHPort
}

// Addr 返回 host:port 拨号地址（host 含冒号时按 IPv6 加方括号）。
func (t SshTarget) Addr() string {
	host := t.Host
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return host + ":" + strconv.Itoa(t.EffectivePort())
}

// String 返回规范化形态 user@host:port（不含跳板链）。
func (t SshTarget) String() string {
	user := t.User
	if user == "" {
		user = t.EffectiveUser()
	}
	return fmt.Sprintf("%s@%s", user, t.Addr())
}

// Key 返回池键：目标本身 + 完整跳板链的规范化串（链不同 = 池项不同，
// 因为复用必须整条链路一致）。
func (t SshTarget) Key() string {
	var b strings.Builder
	b.WriteString(t.String())
	for _, j := range t.Jumps {
		b.WriteString("%via=")
		b.WriteString(j.String())
	}
	return b.String()
}

// Chain 返回从首跳到目标的全链路切片（[jump1, jump2, ..., final]）。
// 每一跳都经 ParseTarget 同一口径生成，因此天然过校验。
func (t SshTarget) Chain() []SshTarget {
	chain := make([]SshTarget, 0, len(t.Jumps)+1)
	chain = append(chain, t.Jumps...)
	leaf := t
	leaf.Jumps = nil
	chain = append(chain, leaf)
	return chain
}

// Validate 校验目标与整条跳板链的语义完整性（host 非空、端口合法、
// 链上无环——同链路自环会造成 direct-tcpip 自拨）。
func (t SshTarget) Validate() error {
	seen := map[string]bool{}
	for i, hop := range t.Chain() {
		if hop.Host == "" {
			return fmt.Errorf("链路第 %d 跳 host 为空", i+1)
		}
		if hop.EffectivePort() < 1 || hop.EffectivePort() > 65535 {
			return fmt.Errorf("链路第 %d 跳端口非法: %d", i+1, hop.Port)
		}
		key := hop.Host + ":" + strconv.Itoa(hop.EffectivePort())
		if seen[key] {
			return fmt.Errorf("跳板链存在自环: %s", key)
		}
		seen[key] = true
	}
	return nil
}
