package tools

import (
	"os"
	"testing"
)

// Phase 5 — readonly-only sandbox wrapping.
//
// These tests lock in the new contract: only read-only commands should be
// wrapped by the bwrap sandbox. Write commands must run via execDirect so
// they don't trip EPERM inside bwrap and pop a user-facing violation UI.

func TestShouldWrapInSandbox_ReadOnlyCommandsWrapped(t *testing.T) {
	cases := []string{
		"ls",
		"ls -la /tmp",
		"cat /etc/hostname",
		"pwd",
		"git status",
		"git log --oneline -10",
		"grep -r foo /tmp",
		"wc -l /etc/hosts",
		"find /tmp -name '*.log' -type f",
		"echo hello",
		"head -n 5 /etc/hosts",
		"tail -n 5 /etc/hosts",
	}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			if !shouldWrapInSandbox(cmd) {
				t.Errorf("expected %q to be wrapped in sandbox (readonly) but it wasn't", cmd)
			}
		})
	}
}

func TestShouldWrapInSandbox_WriteCommandsBypass(t *testing.T) {
	// These are the commands that used to explode under Phase 1-4's all-wrap
	// model. They must NOT be wrapped post-Phase-5.
	cases := []string{
		"python3 -m pip install dataclasses",
		"pip install --user requests",
		"npm install lodash",
		"yarn add react",
		"go build ./...",
		"go install ./cmd/foo",
		"make install",
		"rm -rf /tmp/scratch",
		"mkdir -p /tmp/out",
		"touch /tmp/x",
		"cp a.txt b.txt",
		"mv a.txt b.txt",
		"apt-get install -y curl",
		"yum install -y nginx",
	}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			if shouldWrapInSandbox(cmd) {
				t.Errorf("expected %q NOT to be wrapped in sandbox (write command) but it was", cmd)
			}
		})
	}
}

func TestShouldWrapInSandbox_ShellSubstitutionNotWrapped(t *testing.T) {
	// Commands with command-substitution or other non-statically-reasonable
	// shell meta are deliberately refused by IsReadOnlyCommand (it can't
	// prove they're safe). Post-Phase-5 that translates to "don't wrap":
	// they fall through to execDirect where the permission layer already
	// asked the user. This matches the "false-negative is cheap" invariant
	// documented in §5.5.
	cases := []string{
		"echo $(whoami)",
		"ls `pwd`",
		"cat <(echo hi)",
		"echo hello > /tmp/out.txt", // redirect = write
	}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			if shouldWrapInSandbox(cmd) {
				t.Errorf("expected %q NOT to be wrapped (non-readonly) but it was", cmd)
			}
		})
	}
}

func TestShouldWrapInSandbox_EnvOverrideRestoresAllWrap(t *testing.T) {
	// TUXAI_SANDBOX_WRAP_ALL=1 is an undocumented escape hatch for regression
	// testing the Phase 1-4 all-wrap model. Verify it still works.
	prev, had := os.LookupEnv("TUXAI_SANDBOX_WRAP_ALL")
	t.Cleanup(func() {
		if had {
			os.Setenv("TUXAI_SANDBOX_WRAP_ALL", prev)
		} else {
			os.Unsetenv("TUXAI_SANDBOX_WRAP_ALL")
		}
	})

	os.Setenv("TUXAI_SANDBOX_WRAP_ALL", "1")

	// A clearly-write command must now be wrapped.
	if !shouldWrapInSandbox("pip install foo") {
		t.Error("TUXAI_SANDBOX_WRAP_ALL=1 should force wrapping even for write commands")
	}

	// Unset: back to readonly-only.
	os.Unsetenv("TUXAI_SANDBOX_WRAP_ALL")
	if shouldWrapInSandbox("pip install foo") {
		t.Error("without TUXAI_SANDBOX_WRAP_ALL, write command should not be wrapped")
	}
}
