package tools

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/permissions"
)

// Test_PermissionAudit_DisabledByDefault locks in the invariant that
// the audit writer is an opt-in feature: the hot path must be a no-op
// unless SetPermissionAuditLog was called.
func Test_PermissionAudit_DisabledByDefault(t *testing.T) {
	// Ensure any test earlier in the run didn't leak state.
	_ = ClosePermissionAuditLog()

	// Call the decision-level audit — this must not panic and must not
	// create any files in the CWD.
	dec := BashDecision{
		Behavior: permissions.BehaviorAllow,
		Path:     PathReadOnlyAllow,
		Reason:   "read-only",
	}
	auditPermissionDecision(dec, "ls", false)

	// Sanity: the singleton is nil.
	permAuditMu.RLock()
	w := permAuditCurrent
	permAuditMu.RUnlock()
	if w != nil {
		t.Fatalf("expected no audit writer installed, got %+v", w)
	}
}

// Test_PermissionAudit_WritesJSONL is the happy path: enable the
// writer, record a few decisions, then parse the file back and assert
// each line is a valid record with the expected fields.
func Test_PermissionAudit_WritesJSONL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.log")

	if err := SetPermissionAuditLog(path, "new"); err != nil {
		t.Fatalf("SetPermissionAuditLog: %v", err)
	}
	t.Cleanup(func() { _ = ClosePermissionAuditLog() })

	cases := []struct {
		dec        BashDecision
		cmd        string
		useSandbox bool
	}{
		{
			dec: BashDecision{
				Behavior: permissions.BehaviorAllow,
				Path:     PathReadOnlyAllow,
				Reason:   "read-only: ls",
			},
			cmd:        "ls -la /tmp",
			useSandbox: false,
		},
		{
			dec: BashDecision{
				Behavior: permissions.BehaviorDeny,
				Path:     PathSecurityBlock,
				Reason:   "security violation: LD_PRELOAD",
			},
			cmd:        "LD_PRELOAD=/tmp/x.so ls",
			useSandbox: false,
		},
		{
			dec: BashDecision{
				Behavior: permissions.BehaviorAsk,
				Path:     PathDefaultAsk,
				Reason:   "no rule matched",
			},
			cmd:        "npm install lodash",
			useSandbox: true,
		},
	}

	for _, c := range cases {
		auditPermissionDecision(c.dec, c.cmd, c.useSandbox)
	}

	// Close to flush (Close is idempotent; test needs deterministic read).
	if err := ClosePermissionAuditLog(); err != nil {
		t.Fatalf("ClosePermissionAuditLog: %v", err)
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open audit file: %v", err)
	}
	defer f.Close()

	var records []PermissionAuditRecord
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var rec PermissionAuditRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			t.Fatalf("bad JSONL line %q: %v", string(line), err)
		}
		records = append(records, rec)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan: %v", err)
	}

	if got, want := len(records), len(cases); got != want {
		t.Fatalf("record count = %d, want %d", got, want)
	}

	for i, r := range records {
		c := cases[i]
		if r.Decision != string(c.dec.Behavior) {
			t.Errorf("[%d] decision = %q, want %q", i, r.Decision, c.dec.Behavior)
		}
		if r.Path != string(c.dec.Path) {
			t.Errorf("[%d] path = %q, want %q", i, r.Path, c.dec.Path)
		}
		if r.Reason != c.dec.Reason {
			t.Errorf("[%d] reason = %q, want %q", i, r.Reason, c.dec.Reason)
		}
		if r.UseSandbox != c.useSandbox {
			t.Errorf("[%d] use_sandbox = %v, want %v", i, r.UseSandbox, c.useSandbox)
		}
		if r.Mode != "new" {
			t.Errorf("[%d] mode = %q, want %q", i, r.Mode, "new")
		}
		if r.CmdHash == "" {
			t.Errorf("[%d] cmd_hash empty", i)
		}
		if r.CmdPreview == "" {
			t.Errorf("[%d] cmd_preview empty", i)
		}
		// Timestamp must parse as RFC3339Nano (sortable / structured).
		if !strings.Contains(r.Timestamp, "T") {
			t.Errorf("[%d] timestamp not RFC3339Nano-ish: %q", i, r.Timestamp)
		}
	}
}

// Test_PermissionAudit_ReplaceWriter ensures calling
// SetPermissionAuditLog again switches the target file cleanly and
// doesn't leak fds on the old one.
func Test_PermissionAudit_ReplaceWriter(t *testing.T) {
	dir := t.TempDir()
	path1 := filepath.Join(dir, "a.log")
	path2 := filepath.Join(dir, "b.log")

	if err := SetPermissionAuditLog(path1, "new"); err != nil {
		t.Fatalf("install #1: %v", err)
	}
	t.Cleanup(func() { _ = ClosePermissionAuditLog() })

	dec := BashDecision{Behavior: permissions.BehaviorAllow, Path: PathReadOnlyAllow}
	auditPermissionDecision(dec, "ls", false)

	if err := SetPermissionAuditLog(path2, "new"); err != nil {
		t.Fatalf("install #2: %v", err)
	}
	auditPermissionDecision(dec, "pwd", false)

	for _, p := range []string{path1, path2} {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		if len(b) == 0 {
			t.Errorf("%s: expected non-empty audit file", p)
		}
	}
}

// Test_PermissionAudit_DisabledByEmptyPath ensures passing "" is the
// documented way to turn the writer off at runtime.
func Test_PermissionAudit_DisabledByEmptyPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.log")

	if err := SetPermissionAuditLog(path, "new"); err != nil {
		t.Fatalf("install: %v", err)
	}
	if err := SetPermissionAuditLog("", "new"); err != nil {
		t.Fatalf("disable: %v", err)
	}

	// After disable, audit must not write anything.
	auditPermissionDecision(
		BashDecision{Behavior: permissions.BehaviorAllow, Path: PathReadOnlyAllow},
		"echo hi", false)

	// The previously-written file should still exist but contain no
	// lines (we closed before writing anything); or it may contain
	// zero bytes since we disabled before any audit call. Either way
	// the post-disable call must not create a new file in an unknown
	// location — verify the singleton is cleared.
	permAuditMu.RLock()
	w := permAuditCurrent
	permAuditMu.RUnlock()
	if w != nil {
		t.Errorf("expected singleton cleared after disable, got %+v", w)
	}
}
