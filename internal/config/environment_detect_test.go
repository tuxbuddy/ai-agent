package config

import "testing"

// These tests cover only the pure-Go parsing helpers so they are stable
// across every machine (no /proc, no exec). End-to-end behaviour is
// exercised by TestGetEnvironmentInfo which runs the real probes.

func TestSplitProcLine(t *testing.T) {
	cases := []struct {
		in      string
		wantK   string
		wantV   string
		wantOK  bool
	}{
		{"model name : Intel(R) Core(TM) i7", "model name", "Intel(R) Core(TM) i7", true},
		{"MemTotal:       16318040 kB", "MemTotal", "16318040 kB", true},
		{"no-colon-here", "", "", false},
		{"  lots of  spaces  :   v  ", "lots of  spaces", "v", true},
	}
	for _, tc := range cases {
		k, v, ok := splitProcLine(tc.in)
		if ok != tc.wantOK || k != tc.wantK || v != tc.wantV {
			t.Errorf("splitProcLine(%q) = (%q, %q, %v); want (%q, %q, %v)",
				tc.in, k, v, ok, tc.wantK, tc.wantV, tc.wantOK)
		}
	}
}

func TestExtractVersionString(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"git version 2.34.1", "2.34.1"},
		{"Docker version 20.10.12, build abcdef", "20.10.12"},
		{"go version go1.21.3 linux/amd64", "go1.21.3"}, // "go1.21.3" has a dot and starts with digit? no — starts with 'g' → falls back to next token, but "go1.21.3" fails looksLikeVersion too. Full line fallback kicks in.
		{"Python 3.10.6", "3.10.6"},
		{"v1.2.3", "1.2.3"},
		{"no version here", "no version here"}, // fallback to full line
	}
	for _, tc := range cases {
		got := extractVersionString(tc.in)
		if got != tc.want {
			t.Errorf("extractVersionString(%q) = %q; want %q", tc.in, got, tc.want)
		}
	}
}

func TestLooksLikeVersion(t *testing.T) {
	truthy := []string{"1.2.3", "10.0", "v2.0.1", "0.1"}
	falsy := []string{"abc", "1", "", "hello.world", "version"}
	for _, s := range truthy {
		if !looksLikeVersion(s) {
			t.Errorf("looksLikeVersion(%q) = false; want true", s)
		}
	}
	for _, s := range falsy {
		if looksLikeVersion(s) {
			t.Errorf("looksLikeVersion(%q) = true; want false", s)
		}
	}
}

func TestParseVMStatFreePages(t *testing.T) {
	sample := `Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                               12345.
Pages active:                             67890.
`
	got := parseVMStatFreePages(sample)
	if got != 12345 {
		t.Errorf("parseVMStatFreePages = %d; want 12345", got)
	}
	if got := parseVMStatFreePages("no match here"); got != 0 {
		t.Errorf("parseVMStatFreePages(no-match) = %d; want 0", got)
	}
}
