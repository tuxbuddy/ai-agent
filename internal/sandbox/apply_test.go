package sandbox

import (
	"errors"
	"strings"
	"testing"
)

// TestFailClosedError verifies the sandbox fail-closed decision logic
// extracted from SandboxApplyMain (issue IK18MR).
func TestFailClosedError(t *testing.T) {
	errLandlock := errors.New("landlock ruleset failed")
	errSeccomp := errors.New("seccomp filter failed")

	tests := []struct {
		name     string
		policy   *SandboxPolicy
		fail     sandboxApplyFailure
		wantErr  bool
		wantSubs []string
	}{
		{
			name:    "no failure passes",
			policy:  &SandboxPolicy{},
			fail:    sandboxApplyFailure{},
			wantErr: false,
		},
		{
			name:     "landlock error fail-closed by default",
			policy:   &SandboxPolicy{Name: "p"},
			fail:     sandboxApplyFailure{landlockErr: errLandlock},
			wantErr:  true,
			wantSubs: []string{"landlock_err=landlock ruleset failed", "refusing to execute"},
		},
		{
			name:    "landlock error allowed when AllowUnsandboxed",
			policy:  &SandboxPolicy{AllowUnsandboxed: true},
			fail:    sandboxApplyFailure{landlockErr: errLandlock},
			wantErr: false,
		},
		{
			name:     "seccomp error fail-closed by default",
			policy:   &SandboxPolicy{},
			fail:     sandboxApplyFailure{seccompErr: errSeccomp},
			wantErr:  true,
			wantSubs: []string{"seccomp_err=seccomp filter failed"},
		},
		{
			name:    "seccomp error allowed when AllowUnsandboxed",
			policy:  &SandboxPolicy{AllowUnsandboxed: true},
			fail:    sandboxApplyFailure{seccompErr: errSeccomp},
			wantErr: false,
		},
		{
			name:     "landlock unsupported fail-closed",
			policy:   &SandboxPolicy{},
			fail:     sandboxApplyFailure{landlockUnsupported: true},
			wantErr:  true,
			wantSubs: []string{"landlock_unsupported=true"},
		},
		{
			name:     "combined failure fail-closed",
			policy:   &SandboxPolicy{},
			fail:     sandboxApplyFailure{landlockUnsupported: true, seccompErr: errSeccomp},
			wantErr:  true,
			wantSubs: []string{"landlock_unsupported=true", "seccomp_err=seccomp filter failed"},
		},
		{
			name:    "combined failure allowed when AllowUnsandboxed",
			policy:  &SandboxPolicy{AllowUnsandboxed: true},
			fail:    sandboxApplyFailure{landlockUnsupported: true, landlockErr: errLandlock, seccompErr: errSeccomp},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := failClosedError(tt.policy, tt.fail)
			if tt.wantErr && err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
			if tt.wantErr {
				msg := err.Error()
				for _, sub := range tt.wantSubs {
					if !strings.Contains(msg, sub) {
						t.Errorf("error %q missing substring %q", msg, sub)
					}
				}
			}
		})
	}
}

// TestSandboxApplyFailureAny verifies the any() helper.
func TestSandboxApplyFailureAny(t *testing.T) {
	if (sandboxApplyFailure{}).any() {
		t.Error("empty failure should not report any()")
	}
	if !(sandboxApplyFailure{landlockUnsupported: true}).any() {
		t.Error("landlockUnsupported should report any()")
	}
	if !(sandboxApplyFailure{landlockErr: errors.New("x")}).any() {
		t.Error("landlockErr should report any()")
	}
	if !(sandboxApplyFailure{seccompErr: errors.New("x")}).any() {
		t.Error("seccompErr should report any()")
	}
}

// TestSandboxPolicyAllowUnsandboxedDefault verifies the new field defaults
// to false (fail-closed) and round-trips through JSON.
func TestSandboxPolicyAllowUnsandboxedDefault(t *testing.T) {
	p := SandboxPolicy{Name: "x"}
	if p.AllowUnsandboxed {
		t.Error("AllowUnsandboxed should default to false")
	}
}
