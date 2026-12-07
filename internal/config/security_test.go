package config

import "testing"

func TestSecurityConfig_ResolveAutoAllowIfSandboxed(t *testing.T) {
	tr, fl := true, false
	cases := []struct {
		name string
		cfg  *SecurityConfig
		want bool
	}{
		{"nil config → true (default)", nil, true},
		{"missing field → true (default)", &SecurityConfig{}, true},
		{"explicit true", &SecurityConfig{AutoAllowIfSandboxed: &tr}, true},
		{"explicit false", &SecurityConfig{AutoAllowIfSandboxed: &fl}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.cfg.ResolveAutoAllowIfSandboxed(); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
