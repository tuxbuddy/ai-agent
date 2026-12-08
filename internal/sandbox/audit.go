package sandbox

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// AuditEventType defines the type of sandbox audit event.
type AuditEventType string

const (
	AuditEventExec      AuditEventType = "EXEC"        // Command execution
	AuditEventViolation AuditEventType = "VIOLATION"   // Sandbox violation
	AuditEventAction    AuditEventType = "USER_ACTION" // User action on violation
	AuditEventPolicy    AuditEventType = "POLICY"      // Policy selection/change
	AuditEventInit      AuditEventType = "INIT"        // Sandbox initialization
	AuditEventBypass    AuditEventType = "BYPASS"      // Sandbox bypassed
)

// AuditEvent represents a single audit log entry.
type AuditEvent struct {
	Timestamp time.Time      `json:"timestamp"`
	Type      AuditEventType `json:"type"`
	Backend   BackendType    `json:"backend"`
	Policy    string         `json:"policy"`
	Command   string         `json:"command"`
	WorkDir   string         `json:"work_dir"`
	Result    string         `json:"result"` // success/denied/error
	Detail    string         `json:"detail"`
}

// AuditLogger records sandbox audit events to a dedicated log file.
// It is designed to be separate from the application log for security review.
type AuditLogger struct {
	mu      sync.Mutex
	file    *os.File
	enabled bool
}

// NewAuditLogger creates a new audit logger writing to the specified file.
// If logPath is empty, audit logging is disabled (no-op).
func NewAuditLogger(logPath string) (*AuditLogger, error) {
	if logPath == "" {
		return &AuditLogger{enabled: false}, nil
	}

	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return nil, fmt.Errorf("failed to open audit log file %s: %w", logPath, err)
	}

	al := &AuditLogger{
		file:    f,
		enabled: true,
	}

	// Write header on first creation
	al.writeRaw(fmt.Sprintf("# Sandbox Audit Log - started %s\n",
		time.Now().Format(time.RFC3339)))

	return al, nil
}

// Log writes an audit event.
func (al *AuditLogger) Log(event AuditEvent) {
	if al == nil || !al.enabled {
		return
	}
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	line := al.formatEvent(event)
	al.writeRaw(line)
}

// LogExec records a command execution event.
func (al *AuditLogger) LogExec(backend BackendType, policy, command, workDir, result, detail string) {
	al.Log(AuditEvent{
		Type:    AuditEventExec,
		Backend: backend,
		Policy:  policy,
		Command: command,
		WorkDir: workDir,
		Result:  result,
		Detail:  detail,
	})
}

// LogViolation records a sandbox violation event.
func (al *AuditLogger) LogViolation(backend BackendType, policy, command, workDir, detail string) {
	al.Log(AuditEvent{
		Type:    AuditEventViolation,
		Backend: backend,
		Policy:  policy,
		Command: command,
		WorkDir: workDir,
		Result:  "denied",
		Detail:  detail,
	})
}

// LogUserAction records the user's response to a violation.
func (al *AuditLogger) LogUserAction(command, action, detail string) {
	al.Log(AuditEvent{
		Type:    AuditEventAction,
		Command: command,
		Result:  action,
		Detail:  detail,
	})
}

// LogBypass records when sandbox is bypassed.
func (al *AuditLogger) LogBypass(command, reason string) {
	al.Log(AuditEvent{
		Type:    AuditEventBypass,
		Command: command,
		Result:  "bypassed",
		Detail:  reason,
	})
}

// LogInit records sandbox initialization.
func (al *AuditLogger) LogInit(backend BackendType, seccomp bool, detail string) {
	al.Log(AuditEvent{
		Type:    AuditEventInit,
		Backend: backend,
		Result:  fmt.Sprintf("seccomp=%v", seccomp),
		Detail:  detail,
	})
}

// Close closes the audit log file.
func (al *AuditLogger) Close() error {
	if al == nil || !al.enabled || al.file == nil {
		return nil
	}
	al.mu.Lock()
	defer al.mu.Unlock()
	return al.file.Close()
}

// Enabled returns whether audit logging is active.
func (al *AuditLogger) Enabled() bool {
	return al != nil && al.enabled
}

// formatEvent formats an audit event as a single log line.
func (al *AuditLogger) formatEvent(e AuditEvent) string {
	ts := e.Timestamp.Format("2006-01-02 15:04:05.000")
	// Sanitize command (truncate very long commands, replace newlines)
	cmd := strings.ReplaceAll(e.Command, "\n", "\\n")
	if len(cmd) > 500 {
		cmd = cmd[:497] + "..."
	}
	detail := strings.ReplaceAll(e.Detail, "\n", "\\n")

	return fmt.Sprintf("%s [%-11s] backend=%-8s policy=%-12s result=%-10s workdir=%s cmd=%q detail=%s\n",
		ts, e.Type, e.Backend, e.Policy, e.Result, e.WorkDir, cmd, detail)
}

// writeRaw writes a raw string to the audit log.
func (al *AuditLogger) writeRaw(line string) {
	al.mu.Lock()
	defer al.mu.Unlock()
	if al.file != nil {
		al.file.WriteString(line)
	}
}
