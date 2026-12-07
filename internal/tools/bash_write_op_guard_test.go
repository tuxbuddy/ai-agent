package tools

import (
	"strings"
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/permissions"
)

// TestWriteOpGuard_DangerousPathHard covers the unconditional-ask
// branch: even with a `Bash(rm:*)` allow rule, rm /etc/passwd must ask.
// This exercises the dangerous-removal-path check.
func TestWriteOpGuard_DangerousPathHard(t *testing.T) {
	engine := newEngineWithRules(permissions.PermissionRule{
		Source:   permissions.SourceUser,
		Behavior: permissions.BehaviorAllow,
		ToolName: "Bash",
		Content:  "rm:*",
	})
	c := NewBashPermissionChecker(engine, true)
	c.WorkspaceRoot = "/data/workspace/ai-agent"

	cases := []struct {
		name string
		cmd  string
	}{
		{"rm in /etc", "rm /etc/passwd"},
		{"rm -rf /", "rm -rf /"},
		{"rm under /boot", "rm /boot/grub/grub.cfg"},
		{"rm under /usr", "rm /usr/bin/ls"},
		{"rmdir /etc", "rmdir /etc/foo"},
		{"mv into /etc", "mv file /etc/shadow"},
		{"cp into /root", "cp x /root/y"},
		{"timeout-wrapped rm", "timeout 5 rm /etc/hosts"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := c.Check(tc.cmd, true /* sandbox on */)
			if dec.Behavior != permissions.BehaviorAsk {
				t.Fatalf("cmd=%q: expected ask, got %v (path=%s reason=%s)",
					tc.cmd, dec.Behavior, dec.Path, dec.Reason)
			}
			if dec.Path != PathDangerousPathAsk {
				t.Fatalf("cmd=%q: expected path=%s, got %s",
					tc.cmd, PathDangerousPathAsk, dec.Path)
			}
		})
	}
}

// TestWriteOpGuard_WorkspaceEscapeSoft covers the soft branch:
// sandbox auto-allow is blocked for ALL destructive writes (inside or
// outside the workspace), but an explicit allow rule still wins.
// The "inside vs escape" distinction only shows up in the Reason
// string, not in the decision itself.
func TestWriteOpGuard_WorkspaceEscapeSoft(t *testing.T) {
	ws := "/data/workspace/ai-agent"

	// Without allow rule → ask (sandbox cannot auto-allow), workspace-escape.
	t.Run("sandbox alone does not auto-allow out-of-workspace", func(t *testing.T) {
		c := NewBashPermissionChecker(nil, true)
		c.WorkspaceRoot = ws
		dec := c.Check("rm /tmp/foo", true)
		if dec.Behavior != permissions.BehaviorAsk {
			t.Fatalf("expected ask, got %v (path=%s)", dec.Behavior, dec.Path)
		}
		if dec.Path != PathWorkspaceEscapeAsk {
			t.Fatalf("expected path=%s, got %s", PathWorkspaceEscapeAsk, dec.Path)
		}
	})

	// Without allow rule, workspace-local rm → still ask (default policy:
	// destructive writes always confirm, even in-workspace).
	t.Run("sandbox alone does not auto-allow in-workspace rm", func(t *testing.T) {
		c := NewBashPermissionChecker(nil, true)
		c.WorkspaceRoot = ws
		dec := c.Check("rm "+ws+"/VERSION", true)
		if dec.Behavior != permissions.BehaviorAsk {
			t.Fatalf("expected ask, got %v (path=%s reason=%s)",
				dec.Behavior, dec.Path, dec.Reason)
		}
		if dec.Path != PathWorkspaceEscapeAsk {
			t.Fatalf("expected path=%s, got %s", PathWorkspaceEscapeAsk, dec.Path)
		}
	})

	// With allow rule → allow (user opted in).
	t.Run("explicit allow rule still wins", func(t *testing.T) {
		engine := newEngineWithRules(permissions.PermissionRule{
			Source:   permissions.SourceUser,
			Behavior: permissions.BehaviorAllow,
			ToolName: "Bash",
			Content:  "rm:*",
		})
		c := NewBashPermissionChecker(engine, true)
		c.WorkspaceRoot = ws
		dec := c.Check("rm /tmp/foo", true)
		if dec.Behavior != permissions.BehaviorAllow {
			t.Fatalf("expected allow (allow rule wins), got %v (path=%s reason=%s)",
				dec.Behavior, dec.Path, dec.Reason)
		}
	})
}

// TestWriteOpGuard_InsideWorkspaceSandboxDoesNotAutoAllow documents
// the intentional behavior that motivated this guard: a workspace-local
// rm under sandbox is NOT auto-allowed by default — the default policy
// also confirms destructive writes.
func TestWriteOpGuard_InsideWorkspaceSandboxDoesNotAutoAllow(t *testing.T) {
	c := NewBashPermissionChecker(nil, true)
	c.WorkspaceRoot = "/data/workspace/ai-agent"
	dec := c.Check("rm /data/workspace/ai-agent/VERSION", true)
	if dec.Behavior != permissions.BehaviorAsk {
		t.Fatalf("expected ask (destructive write not auto-allowed), got %v (path=%s reason=%s)",
			dec.Behavior, dec.Path, dec.Reason)
	}
	if dec.Path != PathWorkspaceEscapeAsk {
		t.Fatalf("expected path=%s, got %s", PathWorkspaceEscapeAsk, dec.Path)
	}
}

// TestWriteOpGuard_NoWorkspaceNoSoftCheck: when WorkspaceRoot is
// empty, the soft check is disabled but the hard check still runs.
// This keeps legacy callers working while still blocking catastrophic
// targets.
func TestWriteOpGuard_NoWorkspaceNoSoftCheck(t *testing.T) {
	c := NewBashPermissionChecker(nil, true)
	// WorkspaceRoot intentionally empty.

	// /tmp/foo has no hard-deny overlap → sandbox auto-allow goes through.
	dec := c.Check("rm /tmp/foo", true)
	if dec.Behavior != permissions.BehaviorAllow {
		t.Fatalf("soft check must be disabled when WorkspaceRoot=\"\": got %v",
			dec.Behavior)
	}

	// /etc/passwd is still hard-denied.
	dec2 := c.Check("rm /etc/passwd", true)
	if dec2.Behavior != permissions.BehaviorAsk || dec2.Path != PathDangerousPathAsk {
		t.Fatalf("hard check must still run: got %v (path=%s)",
			dec2.Behavior, dec2.Path)
	}
}

// TestWriteOpGuard_MvCpFlagsForceAsk verifies that mv/cp with ANY flag
// (including --target-directory=) are treated as hard-ask, because
// simple path extraction cannot safely handle flag-altered destinations.
func TestWriteOpGuard_MvCpFlagsForceAsk(t *testing.T) {
	engine := newEngineWithRules(permissions.PermissionRule{
		Source:   permissions.SourceUser,
		Behavior: permissions.BehaviorAllow,
		ToolName: "Bash",
		Content:  "mv:*",
	})
	c := NewBashPermissionChecker(engine, true)
	c.WorkspaceRoot = "/data/workspace"

	cases := []struct {
		name string
		cmd  string
	}{
		{"mv --target-directory", "mv --target-directory=/etc a b"},
		{"mv -t", "mv -t /etc a b"},
		{"cp -r", "cp -r src /etc/x"},
		{"cp --parents", "cp --parents src dest"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := c.Check(tc.cmd, true)
			if dec.Behavior != permissions.BehaviorAsk {
				t.Fatalf("cmd=%q: expected ask, got %v (path=%s reason=%s)",
					tc.cmd, dec.Behavior, dec.Path, dec.Reason)
			}
			if dec.Path != PathDangerousPathAsk {
				t.Fatalf("cmd=%q: expected path=%s, got %s",
					tc.cmd, PathDangerousPathAsk, dec.Path)
			}
		})
	}

	// Regression: plain `mv src dst` inside workspace still allowed.
	t.Run("plain mv is allowed by rule", func(t *testing.T) {
		dec := c.Check("mv /data/workspace/a /data/workspace/b", true)
		if dec.Behavior != permissions.BehaviorAllow {
			t.Fatalf("expected allow, got %v (path=%s reason=%s)",
				dec.Behavior, dec.Path, dec.Reason)
		}
	})
}

// TestWriteOpGuard_SedInPlace: sed -i is a write op; sed without -i is read.
func TestWriteOpGuard_SedInPlace(t *testing.T) {
	c := NewBashPermissionChecker(nil, true)
	c.WorkspaceRoot = "/data/workspace"

	// sed -i on /etc/hosts — hard ask.
	dec := c.Check(`sed -i 's/a/b/' /etc/hosts`, true)
	if dec.Behavior != permissions.BehaviorAsk || dec.Path != PathDangerousPathAsk {
		t.Fatalf("sed -i /etc/hosts: expected path_dangerous_ask, got %v/%s (reason=%s)",
			dec.Behavior, dec.Path, dec.Reason)
	}

	// sed -i outside workspace — soft ask (blocks sandbox auto-allow).
	dec2 := c.Check(`sed -i 's/a/b/' /tmp/x.txt`, true)
	if dec2.Behavior != permissions.BehaviorAsk || dec2.Path != PathWorkspaceEscapeAsk {
		t.Fatalf("sed -i /tmp/x.txt: expected path_workspace_escape_ask, got %v/%s (reason=%s)",
			dec2.Behavior, dec2.Path, dec2.Reason)
	}

	// sed (no -i) is read-only, gets the read-only fast path.
	dec3 := c.Check(`sed 's/a/b/' /etc/hosts`, true)
	if dec3.Path != PathReadOnlyAllow {
		// sed without -i is considered read-only by readonly_validator;
		// if readonly_validator classifies it differently, sandbox
		// auto-allow picks it up (also fine). Either allow path is OK.
		if dec3.Behavior != permissions.BehaviorAllow {
			t.Fatalf("sed no -i: expected allow, got %v (path=%s)",
				dec3.Behavior, dec3.Path)
		}
	}
}

// TestWriteOpGuard_CompoundShortCircuitsOnHard: in a compound command,
// a hard finding anywhere forces ask.
func TestWriteOpGuard_CompoundShortCircuitsOnHard(t *testing.T) {
	engine := newEngineWithRules(permissions.PermissionRule{
		Source:   permissions.SourceUser,
		Behavior: permissions.BehaviorAllow,
		ToolName: "Bash",
		Content:  "rm:*",
	})
	c := NewBashPermissionChecker(engine, true)
	c.WorkspaceRoot = "/data/workspace/ai-agent"

	// ls is read-only BUT the compound contains rm /etc/x — hard ask.
	// (Note: the compound evaluator already runs segment-by-segment;
	// we rely on CheckCompoundWriteOps covering every segment.)
	dec := c.Check("ls && rm /etc/passwd", true)
	if dec.Behavior != permissions.BehaviorAsk {
		t.Fatalf("expected ask, got %v (path=%s reason=%s)",
			dec.Behavior, dec.Path, dec.Reason)
	}
	if dec.Path != PathDangerousPathAsk {
		t.Fatalf("expected %s, got %s", PathDangerousPathAsk, dec.Path)
	}
	if !strings.Contains(dec.Reason, "/etc/passwd") {
		t.Fatalf("reason should mention offending path, got: %s", dec.Reason)
	}
}

// TestWriteOpGuard_RegressionReadOnlyUnaffected: read-only commands
// are still auto-allowed via Step 1; the write-op guard must not
// interfere with them.
func TestWriteOpGuard_RegressionReadOnlyUnaffected(t *testing.T) {
	c := NewBashPermissionChecker(nil, false)
	c.WorkspaceRoot = "/data/workspace/ai-agent"
	dec := c.Check("ls /etc", false)
	if dec.Path != PathReadOnlyAllow {
		t.Fatalf("ls /etc should still be read-only allow, got path=%s",
			dec.Path)
	}
}

// TestWriteOpGuard_DenyRuleStillWins: a user deny rule on rm must
// remain the winner (more restrictive than ask).
func TestWriteOpGuard_DenyRuleStillWins(t *testing.T) {
	engine := newEngineWithRules(permissions.PermissionRule{
		Source:   permissions.SourceUser,
		Behavior: permissions.BehaviorDeny,
		ToolName: "Bash",
		Content:  "rm:*",
	})
	c := NewBashPermissionChecker(engine, true)
	c.WorkspaceRoot = "/data/workspace/ai-agent"

	// Even for a workspace-local target, deny rule wins over allow.
	dec := c.Check("rm /data/workspace/ai-agent/foo", true)
	if dec.Behavior != permissions.BehaviorDeny {
		t.Fatalf("expected deny (rule wins), got %v", dec.Behavior)
	}
	// And for a hard-deny path too.
	dec2 := c.Check("rm /etc/passwd", true)
	if dec2.Behavior != permissions.BehaviorDeny {
		t.Fatalf("expected deny on /etc/passwd, got %v", dec2.Behavior)
	}
}
