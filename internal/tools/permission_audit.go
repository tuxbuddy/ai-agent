package tools

// permission_audit.go implements the JSONL writer for bash permission
// decisions (SecurityConfig.AuditLog in the config file).
//
// Design goals
// ------------
//   * One line per decision, strict JSONL — easy to `jq` / `grep` /
//     feed into log pipelines, no parser needed.
//   * Best-effort writes: a failing audit log must NEVER block a
//     permission decision. On open/write error we fall back to stderr
//     via the standard package logger and keep going.
//   * Process-level singleton, enabled once at startup through
//     SetPermissionAuditLog. This avoids threading an *AuditLogger
//     through every BashPermissionChecker constructor (there are many
//     call sites, most in tests) while still making the default a
//     no-op — the singleton is nil unless explicitly installed.
//   * All methods are nil-safe so tests never need to touch it.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/oagentkit/guardx/logredact"
	"github.com/oekit/pkg/stringx"
)

// PermissionAuditRecord is the on-disk shape of one decision line.
//
// Field names are deliberately short and stable — downstream log
// pipelines key on them. Adding fields is OK; renaming/removing is a
// breaking change.
type PermissionAuditRecord struct {
	// Timestamp in RFC3339Nano for sortability and sub-second ordering.
	Timestamp string `json:"ts"`
	// Decision: "allow" | "ask" | "deny".
	Decision string `json:"decision"`
	// Path is the 6-step pipeline branch that produced the decision
	// (e.g. "readonly_allow", "rule_deny", "security_block").
	Path string `json:"path"`
	// Reason is a short human-readable explanation.
	Reason string `json:"reason,omitempty"`
	// CmdHash is the short sha256 fingerprint — safe to persist.
	CmdHash string `json:"cmd_hash"`
	// CmdPreview is the first 64 runes of the command (whitespace
	// collapsed). We include this because a bare hash is useless when
	// operators need to understand what actually ran; if you must omit
	// it for privacy reasons, strip post-hoc in your log pipeline.
	CmdPreview string `json:"cmd_preview"`
	// UseSandbox reflects whether the command was going to be wrapped
	// by bwrap at decision time.
	UseSandbox bool `json:"use_sandbox"`
	// Mode is the resolved SecurityConfig mode ("new" post Phase-4 B,
	// retained for forward compatibility with older analysis scripts).
	Mode string `json:"mode,omitempty"`
	// MatchedRule, when set, identifies the user rule that produced
	// the decision (rule_allow / rule_deny / rule_ask paths).
	MatchedRule string `json:"matched_rule,omitempty"`
}

// permissionAuditWriter is the singleton JSONL writer.
//
// We keep this unexported: callers go through SetPermissionAuditLog /
// auditPermissionDecision. The nil-zero value is a valid "disabled"
// state so zero initialization just works.
type permissionAuditWriter struct {
	mu   sync.Mutex
	file *os.File
	path string
	mode string // resolved SecurityConfig mode, embedded in every record
}

var (
	permAuditMu      sync.RWMutex
	permAuditCurrent *permissionAuditWriter
)

// SetPermissionAuditLog installs (or replaces) the process-wide audit
// log writer. Passing an empty path disables audit logging.
//
// It is safe to call from any goroutine; a previously installed writer
// is closed before the new one takes over. On open failure we log a
// warning through the package logger and leave the singleton nil so
// the decision path remains a no-op.
//
// `mode` is the resolved SecurityConfig mode string (e.g. "new"); it
// is stamped on every record for offline correlation with the config
// in effect.
func SetPermissionAuditLog(path, mode string) error {
	permAuditMu.Lock()
	defer permAuditMu.Unlock()

	// Close whatever is there first — we don't want two writers open
	// on the same fd on Linux after a config reload.
	if permAuditCurrent != nil {
		_ = permAuditCurrent.close()
		permAuditCurrent = nil
	}

	if path == "" {
		return nil
	}

	resolved, err := expandAuditPath(path)
	if err != nil {
		bashPermLog.Warn("audit log path %q unusable: %v — audit disabled", path, err)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(resolved), 0o755); err != nil {
		bashPermLog.Warn("audit log dir create failed for %q: %v — audit disabled", resolved, err)
		return err
	}
	// O_APPEND is essential: multiple goroutines write short lines
	// atomically on Linux/Darwin as long as each Write fits in
	// PIPE_BUF, which a single JSONL record comfortably does.
	f, err := os.OpenFile(resolved, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		bashPermLog.Warn("audit log open failed for %q: %v — audit disabled", resolved, err)
		return err
	}

	permAuditCurrent = &permissionAuditWriter{
		file: f,
		path: resolved,
		mode: mode,
	}
	bashPermLog.Info("permission audit log enabled → %s (mode=%s)", resolved, mode)
	return nil
}

// ClosePermissionAuditLog flushes & closes the current writer (if any).
// Intended for process shutdown paths; ordinary runtime doesn't need it.
func ClosePermissionAuditLog() error {
	permAuditMu.Lock()
	defer permAuditMu.Unlock()
	if permAuditCurrent == nil {
		return nil
	}
	err := permAuditCurrent.close()
	permAuditCurrent = nil
	return err
}

// auditPermissionDecision records one decision line. Safe to call when
// no audit log is configured (it is then a no-op).
//
// The function is intentionally tiny and cheap so we can call it on
// every decision without worrying about the hot-path cost.
func auditPermissionDecision(dec BashDecision, command string, useSandbox bool) {
	permAuditMu.RLock()
	w := permAuditCurrent
	permAuditMu.RUnlock()
	if w == nil {
		return
	}

	rec := PermissionAuditRecord{
		Timestamp:  time.Now().UTC().Format(time.RFC3339Nano),
		Decision:   string(dec.Behavior),
		Path:       string(dec.Path),
		Reason:     dec.Reason,
		CmdHash:    hashCommand(command),
		CmdPreview: previewCommand(command),
		UseSandbox: useSandbox,
		Mode:       w.mode,
	}
	if dec.MatchedRule != nil {
		// PermissionRule.String is usually "Bash(pattern)"; if absent,
		// fall back to the pattern field so we never write the empty
		// string and lose the audit value.
		rec.MatchedRule = fmt.Sprintf("%v", dec.MatchedRule)
	}

	w.write(rec)
}

// write marshals and appends one record. On error we degrade to the
// package logger instead of propagating, because a failing audit log
// must not turn into a failed user command.
func (w *permissionAuditWriter) write(rec PermissionAuditRecord) {
	line, err := json.Marshal(rec)
	if err != nil {
		// Essentially unreachable (PermissionAuditRecord has only
		// trivially-marshalable fields) but guard anyway.
		bashPermLog.Warn("audit marshal failed: %v", err)
		return
	}
	// 凭据脱敏（oagentkit/guardx/logredact）：记录里的命令/路径/参数可能
	// 携带连接串、token 等敏感面，落盘前统一打码。
	line = logredact.RedactJSON(line)
	line = append(line, '\n')

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return
	}
	if _, err := w.file.Write(line); err != nil {
		bashPermLog.Warn("audit write failed (%s): %v — line dropped: %s",
			w.path, err, truncateForLog(string(line)))
	}
}

func (w *permissionAuditWriter) close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

// expandAuditPath expands a leading "~" and returns a clean absolute path.
// We keep expansion narrow — no env substitution — so the configured
// path stays predictable across users/hosts.
func expandAuditPath(p string) (string, error) {
	if len(p) >= 2 && p[0] == '~' && (p[1] == '/' || (runtime.GOOS == "windows" && p[1] == '\\')) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve ~: %w", err)
		}
		p = filepath.Join(home, p[2:])
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}

// truncateForLog keeps the package log lean on audit errors.
func truncateForLog(s string) string {
	if out, truncated := stringx.TruncBytes(s, 200); truncated {
		return out + "…"
	}
	return s
}
