package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/permissions"
	"github.com/tuxbuddy/tuxai-agent/internal/platform"
	"github.com/tuxbuddy/tuxai-agent/internal/tools"
)

// --- Helpers ---------------------------------------------------------------

func newNewModeHandler(t *testing.T, engine *permissions.RuleEngine, callback ConfirmationCallback) *AsyncConfirmationHandler {
	t.Helper()
	h := NewAsyncConfirmationHandler(callback)
	h.SetTimeout(2 * time.Second)
	p := tools.DefaultConfirmationPolicy()
	// Post Phase-4: Mode field is gone; the pipeline is always the
	// 6-step flow. We still force AutoAllowIfSandboxed
	// off so tests can deterministically exercise ask/deny paths without
	// a live sandbox.
	p.AutoAllowIfSandboxed = false
	p.RuleEngine = engine
	h.SetPolicy(p)
	return h
}

// --- Phase 3-T2: deny path short-circuits the callback ---------------------

func TestRequestConfirmation_NewMode_DenyShortCircuits(t *testing.T) {
	engine := permissions.NewRuleEngine(permissions.ModeDefault)
	engine.AddRule(permissions.PermissionRule{
		Source:   permissions.SourceUser,
		Behavior: permissions.BehaviorDeny,
		ToolName: "Bash",
		Content:  "rm:*",
	})

	callbackCalled := false
	h := newNewModeHandler(t, engine, func(ConfirmationRequest) ConfirmationResponse {
		callbackCalled = true
		return ConfirmationResponse{Approved: true}
	})

	resp, err := h.RequestConfirmation(context.Background(), &tools.ToolCall{
		Name:       "execute_command",
		Parameters: map[string]interface{}{"command": "rm -rf /tmp/foo"},
	}, 1)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if callbackCalled {
		t.Fatalf("callback must NOT be called for policy-denied command")
	}
	if resp.Approved {
		t.Fatalf("expected Approved=false")
	}
	if resp.RejectReason == "" || !strings.Contains(resp.RejectReason, "Policy denied") {
		t.Fatalf("expected RejectReason to carry decision reason, got %q", resp.RejectReason)
	}
}

// --- Phase 3-T1/T2: allow path short-circuits too ---------------------------

func TestRequestConfirmation_NewMode_ReadOnlyAllowShortCircuits(t *testing.T) {
	callbackCalled := false
	h := newNewModeHandler(t, nil, func(ConfirmationRequest) ConfirmationResponse {
		callbackCalled = true
		return ConfirmationResponse{Approved: true}
	})

	resp, err := h.RequestConfirmation(context.Background(), &tools.ToolCall{
		Name:       "execute_command",
		Parameters: map[string]interface{}{"command": "ls -la"},
	}, 1)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if callbackCalled {
		t.Fatalf("callback must NOT be called when pipeline allows")
	}
	if !resp.Approved {
		t.Fatalf("expected Approved=true for read-only command")
	}
}

// --- Phase 3-T1: ask path carries BashDecision to the callback -------------

func TestRequestConfirmation_NewMode_AskCarriesBashDecision(t *testing.T) {
	var captured ConfirmationRequest
	var h *AsyncConfirmationHandler
	h = newNewModeHandler(t, nil, func(req ConfirmationRequest) ConfirmationResponse {
		captured = req
		// Respond immediately via the pending channel so the test doesn't block.
		go func() {
			_ = h.Respond(req.ID, ConfirmationResponse{Approved: false})
		}()
		return ConfirmationResponse{}
	})

	_, _ = h.RequestConfirmation(context.Background(), &tools.ToolCall{
		Name:       "execute_command",
		Parameters: map[string]interface{}{"command": "make build"},
	}, 1)

	if captured.BashDecision == nil {
		t.Fatalf("expected BashDecision to be populated in new-mode ask path")
	}
	if captured.BashDecision.Behavior != permissions.BehaviorAsk {
		t.Fatalf("expected BehaviorAsk, got %v", captured.BashDecision.Behavior)
	}
	if captured.BashDecision.Path != tools.PathDefaultAsk {
		t.Fatalf("expected PathDefaultAsk, got %s", captured.BashDecision.Path)
	}
}

// --- Phase 3-T1: legacy-mode test removed in Phase 4 (B-option) ------------
//
// Legacy mode no longer exists; BashDecision is always populated for bash
// tools, so the old "legacy mode leaves BashDecision nil" contract was
// dropped along with the SecurityMode enum.

// --- Phase 3-T3: AddToWhitelist persists new-mode allow rule ---------------

func TestAddToWhitelist_NewMode_PersistsAllowRule(t *testing.T) {
	// Redirect user settings dir into a tempdir via HOME override so
	// DefaultUserSettingsPath writes into isolated scratch space.
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	engine := permissions.NewRuleEngine(permissions.ModeDefault)
	h := newNewModeHandler(t, engine, nil)

	h.AddToWhitelist("execute_command", map[string]interface{}{
		"command": "git status",
	})

	// 1. In-memory: legacy WhitelistedCommands still gets base cmd (back-compat).
	if !h.policy.WhitelistedCommands["git"] {
		t.Errorf("expected in-memory WhitelistedCommands to include 'git' for back-compat")
	}

	// 2. settings.json: Bash(git:*) allow rule was written.
	path := permissions.DefaultUserSettingsPath()
	if path == "" {
		t.Skip("no user settings path resolvable in this test env")
	}
	// Sanity: path is inside our tempdir.
	if !strings.HasPrefix(path, tmp) {
		t.Fatalf("expected settings path under %s, got %s (agent=%s)", tmp, path, platform.ConfigDirName)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("expected settings.json to be written, err=%v", err)
	}
	var s permissions.Settings
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, string(data))
	}
	found := false
	for _, r := range s.Permissions.Allow {
		if r == "Bash(git:*)" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected Bash(git:*) in Allow rules, got %v", s.Permissions.Allow)
	}

	// 3. Engine updated in-memory.
	dec := engine.Evaluate("Bash", "git status")
	if dec.Behavior != permissions.BehaviorAllow {
		t.Errorf("engine should evaluate 'git status' as Allow after AddToWhitelist, got %v", dec.Behavior)
	}
}

// --- Phase 3-T3: AddToWhitelist refuses to persist dangerous broad rule ----

func TestAddToWhitelist_NewMode_RefusesDangerousBroadRule(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	engine := permissions.NewRuleEngine(permissions.ModeDefault)
	h := newNewModeHandler(t, engine, nil)

	h.AddToWhitelist("execute_command", map[string]interface{}{
		"command": "python -c 'import os; os.system(\"rm -rf /\")'",
	})

	// In-memory legacy whitelist still gets 'python' (keeps UX consistent
	// for those running in legacy mode alongside), but settings.json must
	// NOT have a Bash(python:*) rule.
	path := permissions.DefaultUserSettingsPath()
	if path == "" {
		t.Skip("no user settings path resolvable")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		// File may simply not exist — that's the success case.
		if os.IsNotExist(err) {
			return
		}
		t.Fatalf("read err: %v", err)
	}
	var s permissions.Settings
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	for _, r := range s.Permissions.Allow {
		if strings.Contains(r, "python") {
			t.Errorf("expected no python allow rule to be persisted, found %q", r)
		}
	}
}

// --- Phase 3-T5: approval does not elevate sandbox behaviour --------------
//
// A user who approves a command via the pty 'yes' button must NOT cause
// the sandbox to be bypassed. Post Phase-4 (B-option) the UserApprovalInfo
// struct only carries `Approved bool` — the old `RiskLevel` field used to
// signal sandbox bypass was removed along with the RiskLevel type. This
// test locks down the new invariant: buildApprovedContext injects
// Approved=true and nothing else.

func TestBuildApprovedContext_ApprovedOnly(t *testing.T) {
	h := newNewModeHandler(t, nil, nil)
	exec := &ConfirmableToolExecutor{handler: h}

	ctx := exec.buildApprovedContext(context.Background(), tools.ToolCall{
		Name:       "execute_command",
		Parameters: map[string]interface{}{"command": "rm -rf /tmp/whatever"},
	})
	info := tools.UserApprovalFromContext(ctx)
	if info == nil {
		t.Fatalf("expected UserApprovalInfo in ctx")
	}
	if !info.Approved {
		t.Fatalf("expected Approved=true")
	}
}

// Ensure we don't regress: filepath.Join works with tmp dir resolution.
var _ = filepath.Join
