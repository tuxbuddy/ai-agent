package ssh

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// testPubKey 生成一对测试钥匙，返回 signer、公钥与 SHA256 指纹。
func testPubKey(t *testing.T) (ssh.Signer, ssh.PublicKey, string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("生成钥匙: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	pub := signer.PublicKey()
	return signer, pub, ssh.FingerprintSHA256(pub)
}

// fakeRemote 满足回调的 net.Addr 参数。
type fakeRemote string

func (f fakeRemote) Network() string { return "tcp" }
func (f fakeRemote) String() string  { return string(f) }

var _ net.Addr = fakeRemote("127.0.0.1:22")

// writeKnownHosts 把若干 (hostname, key) 写成 known_hosts 形态文件。
// hostname 用 "host:port" 形态（对齐 knownhosts 的 Normalize 口径）。
func writeKnownHosts(t *testing.T, entries ...struct {
	Host string
	Key  ssh.PublicKey
}) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "known_hosts")
	var lines string
	for _, e := range entries {
		lines += knownhosts.Line([]string{e.Host}, e.Key) + "\n"
	}
	if err := os.WriteFile(path, []byte(lines), 0600); err != nil {
		t.Fatalf("写 known_hosts: %v", err)
	}
	return path
}

func TestHostKeyPolicyPinnedAccept(t *testing.T) {
	_, pub, fp := testPubKey(t)
	policy := HostKeyPolicy{PinnedFingerprints: []string{fp}}
	cb, err := policy.Callback()
	if err != nil {
		t.Fatalf("Callback: %v", err)
	}
	if err := cb("web-01:22", fakeRemote("127.0.0.1:22"), pub); err != nil {
		t.Errorf("钉扎指纹应接受: %v", err)
	}
	// 其他钥匙不在钉扎清单且无 known_hosts → 拒绝（fail closed）。
	_, pub2, _ := testPubKey(t)
	if err := cb("other:22", fakeRemote("127.0.0.2:22"), pub2); err == nil {
		t.Error("未知钥匙应默认拒绝")
	}
}

func TestHostKeyPolicyKnownHostsAccept(t *testing.T) {
	_, pub, _ := testPubKey(t)
	path := writeKnownHosts(t, struct {
		Host string
		Key  ssh.PublicKey
	}{"web-01:22", pub})
	policy := HostKeyPolicy{KnownHostsFiles: []string{path}}
	cb, err := policy.Callback()
	if err != nil {
		t.Fatalf("Callback: %v", err)
	}
	if err := cb("web-01:22", fakeRemote("127.0.0.1:22"), pub); err != nil {
		t.Errorf("known_hosts 命中应接受: %v", err)
	}
}

func TestHostKeyPolicyChangedKeyAlwaysRefused(t *testing.T) {
	// known_hosts 记录钥匙 A，实际来钥匙 B：即便 AcceptNew 也必须拒绝。
	_, pubA, _ := testPubKey(t)
	_, pubB, _ := testPubKey(t)
	path := writeKnownHosts(t, struct {
		Host string
		Key  ssh.PublicKey
	}{"web-01:22", pubA})
	policy := HostKeyPolicy{KnownHostsFiles: []string{path}, AcceptNew: true}
	cb, err := policy.Callback()
	if err != nil {
		t.Fatalf("Callback: %v", err)
	}
	err = cb("web-01:22", fakeRemote("127.0.0.1:22"), pubB)
	if err == nil {
		t.Fatal("钥匙变更必须拒绝")
	}
	if !containsAll(err.Error(), "不匹配", "known_hosts") {
		t.Errorf("错误信息应说明钥匙变更: %v", err)
	}
}

func TestHostKeyPolicyUnknownDefaultRefuse(t *testing.T) {
	_, pub, _ := testPubKey(t)
	_, pubOther, _ := testPubKey(t)
	// 记录里只有「别的主机」的钥匙：对 web-01:22 而言是首见（unknown），
	// 而不是钥匙变更——这正是两种失败模式的区分测试点。
	path := writeKnownHosts(t, struct {
		Host string
		Key  ssh.PublicKey
	}{"other-host:22", pubOther})

	policy := HostKeyPolicy{KnownHostsFiles: []string{path}}
	cb, err := policy.Callback()
	if err != nil {
		t.Fatalf("Callback: %v", err)
	}
	if err := cb("web-01:22", fakeRemote("127.0.0.1:22"), pub); err == nil {
		t.Fatal("未知 host key 默认必须拒绝（fail closed）")
	}

	// 配置放宽：AcceptNew 放行首见。
	policy.AcceptNew = true
	cb2, _ := policy.Callback()
	if err := cb2("web-01:22", fakeRemote("127.0.0.1:22"), pub); err != nil {
		t.Errorf("AcceptNew 应放行首见钥匙: %v", err)
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}
