package ssh

import (
	"strings"
	"testing"
)

func TestParseTarget(t *testing.T) {
	cases := []struct {
		in      string
		user    string
		host    string
		port    int
		jumps   int
		wantErr bool
	}{
		{"host", "", "host", 0, 0, false},
		{"root@web-01", "root", "web-01", 0, 0, false},
		{"root@web-01:2222", "root", "web-01", 2222, 0, false},
		{"192.168.1.5", "", "192.168.1.5", 0, 0, false},
		{"[::1]:22", "", "::1", 22, 0, false},
		{"2001:db8::1", "", "2001:db8::1", 0, 0, false}, // 裸 IPv6（无冒号端口歧义）
		{"j@jh:22,root@db:3389", "root", "db", 3389, 1, false},
		{"j1@h1,j2@h2,root@final:2200", "root", "final", 2200, 2, false},
		{"", "", "", 0, 0, true},
		{"  ", "", "", 0, 0, true},
		{"host:0", "", "", 0, 0, true},
		{"host:99999", "", "", 0, 0, true},
		{"host:abc", "", "", 0, 0, true},
		{"user@:22", "", "", 0, 0, true},
		{"@host", "", "", 0, 0, true},
		{"host extra", "", "", 0, 0, true},
		{"j@,root@db", "", "", 0, 0, true}, // 空跳板段
		{"[::1", "", "", 0, 0, true},
	}
	for _, tc := range cases {
		tgt, err := ParseTarget(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseTarget(%q) 期望报错，得到 %+v", tc.in, tgt)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseTarget(%q) 意外报错: %v", tc.in, err)
			continue
		}
		if tgt.User != tc.user || tgt.Host != tc.host || tgt.Port != tc.port || len(tgt.Jumps) != tc.jumps {
			t.Errorf("ParseTarget(%q) = user=%q host=%q port=%d jumps=%d，期望 user=%q host=%q port=%d jumps=%d",
				tc.in, tgt.User, tgt.Host, tgt.Port, len(tgt.Jumps), tc.user, tc.host, tc.port, tc.jumps)
		}
	}
}

func TestTargetAddrAndString(t *testing.T) {
	tgt, err := ParseTarget("root@web-01:2222")
	if err != nil {
		t.Fatal(err)
	}
	if tgt.Addr() != "web-01:2222" {
		t.Errorf("Addr = %q", tgt.Addr())
	}
	if tgt.String() != "root@web-01:2222" {
		t.Errorf("String = %q", tgt.String())
	}
	// 未指定端口/用户 → 补全默认。
	tgt2, _ := ParseTarget("host")
	if tgt2.EffectivePort() != DefaultSSHPort {
		t.Errorf("EffectivePort = %d", tgt2.EffectivePort())
	}
	// IPv6 拨号地址加方括号。
	tgt3, _ := ParseTarget("[::1]:22")
	if tgt3.Addr() != "[::1]:22" {
		t.Errorf("IPv6 Addr = %q", tgt3.Addr())
	}
}

func TestTargetKeyIncludesChain(t *testing.T) {
	withJump, _ := ParseTarget("j@jh,root@db")
	direct, _ := ParseTarget("root@db")
	// 同一目标、不同跳板链 → 池键必须不同（链不同不复用）。
	if withJump.Key() == direct.Key() {
		t.Errorf("跳板链不同应产生不同池键: %q vs %q", withJump.Key(), direct.Key())
	}
	if !strings.Contains(withJump.Key(), "via=") {
		t.Errorf("池键应包含跳板标记: %q", withJump.Key())
	}
}

func TestTargetChain(t *testing.T) {
	tgt, err := ParseTarget("j1@h1,j2@h2,root@final:2200")
	if err != nil {
		t.Fatal(err)
	}
	chain := tgt.Chain()
	if len(chain) != 3 {
		t.Fatalf("链路长度 = %d，期望 3", len(chain))
	}
	if chain[0].Host != "h1" || chain[1].Host != "h2" || chain[2].Host != "final" {
		t.Errorf("链路顺序错误: %v", chain)
	}
	// 链上每跳不应再嵌套 Jumps（扁平化）。
	for i, hop := range chain {
		if len(hop.Jumps) != 0 {
			t.Errorf("链路第 %d 跳不应带嵌套 Jumps", i)
		}
	}
}

func TestTargetValidate(t *testing.T) {
	// 自环链路必须拒绝（会造成 direct-tcpip 自拨）。
	loop, err := ParseTarget("root@db,root@db")
	if err != nil {
		t.Fatal(err)
	}
	if err := loop.Validate(); err == nil {
		t.Error("自环跳板链应校验失败")
	}
	ok, _ := ParseTarget("j@jh,root@db")
	if err := ok.Validate(); err != nil {
		t.Errorf("合法链路不应报错: %v", err)
	}
}
