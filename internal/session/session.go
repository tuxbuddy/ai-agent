// Package session provides session management for conversation persistence.
package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/tuxbuddy/ai-agent/internal/llm"
	"github.com/tuxbuddy/ai-agent/internal/platform"
	"github.com/tuxbuddy/ai-agent/pkg/logger"
)

// Module logger for session package.
var log *logger.Logger

func init() {
	log = logger.Default().WithModule("session")
}

// SetLogger sets the logger for the session package.
func SetLogger(l *logger.Logger) {
	log = l.WithModule("session")
}

// GetDefaultSessionDir returns the default directory for storing sessions.
// Sessions are stored under ~/.local/share/<platform>_agent/sessions/
// This follows the XDG Base Directory Specification for user data.
func GetDefaultSessionDir() string {
	// Try XDG_DATA_HOME first (usually ~/.local/share)
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		// Fall back to ~/.local/share
		home, err := os.UserHomeDir()
		if err != nil {
			// Last resort: use /tmp
			return filepath.Join("/tmp", platform.ConfigDirName, "sessions")
		}
		dataHome = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dataHome, platform.ConfigDirName, "sessions")
}

// Session represents a conversation session.
type Session struct {
	ID        string        `json:"id"`
	Title     string        `json:"title"`
	CreatedAt time.Time     `json:"created_at"`
	UpdatedAt time.Time     `json:"updated_at"`
	Messages  []llm.Content `json:"messages"`
}

// SessionSummary represents a brief summary of a session for listing.
type SessionSummary struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	MessageCount int       `json:"message_count"`
}

// SessionIndex holds the index of all sessions.
type SessionIndex struct {
	Sessions       []SessionSummary `json:"sessions"`
	CurrentSession string           `json:"current_session"`
}

// Manager handles session persistence and management.
type Manager struct {
	mu             sync.RWMutex
	sessionDir     string
	currentSession *Session
	index          *SessionIndex
}

// NewManager creates a new session manager.
func NewManager(baseDir string) (*Manager, error) {
	if baseDir == "" {
		baseDir = GetDefaultSessionDir()
	}

	// Ensure session directory exists
	if err := os.MkdirAll(baseDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create session directory: %w", err)
	}

	m := &Manager{
		sessionDir: baseDir,
	}

	// Load index
	if err := m.loadIndex(); err != nil {
		log.Warn("Failed to load session index, creating new: %v", err)
		m.index = &SessionIndex{
			Sessions: []SessionSummary{},
		}
	}

	return m, nil
}

// loadIndex loads the session index from disk.
func (m *Manager) loadIndex() error {
	indexPath := filepath.Join(m.sessionDir, "index.json")
	data, err := os.ReadFile(indexPath)
	if err != nil {
		if os.IsNotExist(err) {
			m.index = &SessionIndex{Sessions: []SessionSummary{}}
			return nil
		}
		return err
	}

	var index SessionIndex
	if err := json.Unmarshal(data, &index); err != nil {
		return err
	}

	m.index = &index
	return nil
}

// saveIndex saves the session index to disk atomically.
func (m *Manager) saveIndex() error {
	indexPath := filepath.Join(m.sessionDir, "index.json")
	data, err := json.MarshalIndent(m.index, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal session index: %w", err)
	}
	if err := writeFileAtomic(indexPath, data, 0644); err != nil {
		return fmt.Errorf("write session index %s: %w", indexPath, err)
	}
	return nil
}

// writeFileAtomic writes data to path atomically by first writing to a
// sibling temp file in the same directory and then renaming it into
// place. This guarantees that a crash, OOM kill, or power loss midway
// through the write cannot leave a partially-written / corrupt JSON
// file on disk (which would later make loadIndex / loadSessionLocked
// hard-fail with a json: unexpected end-of-file).
//
// The temp file is created in the same directory so that os.Rename is
// atomic on POSIX (rename(2) is atomic only within a single filesystem).
//
// If anything fails after the temp file is created, it is best-effort
// removed so we don't leak partial files into the sessions/ directory.
func writeFileAtomic(path string, data []byte, perm os.FileMode) (retErr error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		if retErr != nil {
			// Best-effort cleanup; don't shadow the original error.
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	// fsync so that the rename below cannot expose a file whose data
	// blocks haven't been flushed to disk yet (some filesystems don't
	// guarantee data ordering through rename otherwise).
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("fsync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename %s -> %s: %w", tmpName, path, err)
	}
	return nil
}

// generateSessionID generates a unique session ID based on timestamp and random suffix.
func generateSessionID() string {
	// Use nanosecond precision to avoid collisions
	return time.Now().Format("20060102_150405.000000000")
}

// generateTitle generates a title from the first user message.
// Truncation is rune-safe to avoid splitting a multi-byte UTF-8
// codepoint (e.g. CJK characters) and emitting an invalid sequence in
// the index.
func generateTitle(messages []llm.Content) string {
	const maxRunes = 50
	const ellipsisAt = 47
	for _, msg := range messages {
		if msg.Role == "user" {
			for _, part := range msg.Parts {
				if part.Text == "" {
					continue
				}
				title := strings.TrimSpace(part.Text)
				// Replace newlines with spaces — multi-line titles wreak
				// havoc on history listings.
				title = strings.ReplaceAll(title, "\n", " ")
				title = strings.ReplaceAll(title, "\r", " ")
				if utf8.RuneCountInString(title) <= maxRunes {
					return title
				}
				// Truncate by runes, not bytes.
				runes := []rune(title)
				return string(runes[:ellipsisAt]) + "..."
			}
		}
	}
	return "New Session"
}

// NewSession creates a new session.
// Note: The session is not saved to disk until it has actual content (messages).
// This prevents empty "New Session" entries from accumulating.
func (m *Manager) NewSession() *Session {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Save current session if exists and has content
	if m.currentSession != nil {
		log.Debug("NewSession: current session %s has %d messages", m.currentSession.ID, len(m.currentSession.Messages))
		if len(m.currentSession.Messages) > 0 {
			log.Info("NewSession: saving current session %s before creating new", m.currentSession.ID)
			if err := m.saveSessionLocked(m.currentSession); err != nil {
				// Log but don't abort — we still want to let the user
				// start a fresh session even if the previous one failed
				// to persist. The error has already been recorded for
				// post-hoc debugging.
				log.Error("NewSession: failed to save outgoing session %s: %v", m.currentSession.ID, err)
			}
		}
	}

	session := &Session{
		ID:        generateSessionID(),
		Title:     "New Session",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
		Messages:  []llm.Content{},
	}

	m.currentSession = session
	// Only update index reference, don't save to disk yet (empty session)
	m.index.CurrentSession = session.ID

	log.Info("Created new session: %s (not saved yet - waiting for content)", session.ID)
	return session
}

// GetCurrentSession returns the current session, creating one if needed.
// Note: New sessions are not persisted until they have content.
func (m *Manager) GetCurrentSession() *Session {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.currentSession != nil {
		return m.currentSession
	}

	// Try to load the last session from index
	if m.index.CurrentSession != "" {
		session, err := m.loadSessionLocked(m.index.CurrentSession)
		if err == nil {
			m.currentSession = session
			return session
		}
		log.Warn("Failed to load current session %s: %v", m.index.CurrentSession, err)
	}

	// Create new session if none exists (not saved until it has content)
	session := &Session{
		ID:        generateSessionID(),
		Title:     "New Session",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
		Messages:  []llm.Content{},
	}

	m.currentSession = session
	m.index.CurrentSession = session.ID
	// Don't save index here - empty session

	return session
}

// loadSessionLocked loads a session from disk (caller must hold lock).
func (m *Manager) loadSessionLocked(sessionID string) (*Session, error) {
	sessionPath := filepath.Join(m.sessionDir, sessionID+".json")
	data, err := os.ReadFile(sessionPath)
	if err != nil {
		return nil, err
	}

	var session Session
	if err := json.Unmarshal(data, &session); err != nil {
		return nil, err
	}

	return &session, nil
}

// LoadSession loads a session by ID.
func (m *Manager) LoadSession(sessionID string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Save current session first
	if m.currentSession != nil && len(m.currentSession.Messages) > 0 {
		if err := m.saveSessionLocked(m.currentSession); err != nil {
			log.Error("LoadSession: failed to save outgoing session %s: %v", m.currentSession.ID, err)
		}
	}

	session, err := m.loadSessionLocked(sessionID)
	if err != nil {
		return nil, err
	}

	m.currentSession = session
	m.index.CurrentSession = sessionID
	if err := m.saveIndex(); err != nil {
		log.Warn("LoadSession: failed to persist updated index: %v", err)
	}

	log.Info("Loaded session: %s", sessionID)
	return session, nil
}

// saveSessionLocked saves a session to disk (caller must hold lock).
//
// The session JSON is written atomically (tmp file + rename) so that an
// interrupted process cannot leave a half-written / corrupt
// <session_id>.json behind that would later make loadSessionLocked fail
// with a json.UnmarshalError.
func (m *Manager) saveSessionLocked(session *Session) error {
	if session == nil {
		return nil
	}

	log.Debug("saveSessionLocked: saving session %s with %d messages", session.ID, len(session.Messages))

	// Update title if needed
	if session.Title == "New Session" && len(session.Messages) > 0 {
		session.Title = generateTitle(session.Messages)
	}

	session.UpdatedAt = time.Now()

	sessionPath := filepath.Join(m.sessionDir, session.ID+".json")
	data, err := json.MarshalIndent(session, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal session %s: %w", session.ID, err)
	}

	if err := writeFileAtomic(sessionPath, data, 0644); err != nil {
		return fmt.Errorf("write session %s: %w", session.ID, err)
	}

	// Update index
	m.updateIndexEntry(session)
	log.Debug("saveSessionLocked: updated index, now has %d sessions", len(m.index.Sessions))
	return m.saveIndex()
}

// SaveSession saves the current session.
// Only saves if the session has actual content (messages).
func (m *Manager) SaveSession() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.currentSession == nil {
		log.Debug("SaveSession: no current session")
		return nil
	}

	// Don't save empty sessions
	if len(m.currentSession.Messages) == 0 {
		log.Debug("SaveSession: skipping empty session %s", m.currentSession.ID)
		return nil
	}

	log.Debug("SaveSession: saving session %s with %d messages", m.currentSession.ID, len(m.currentSession.Messages))
	return m.saveSessionLocked(m.currentSession)
}

// updateIndexEntry updates or adds a session entry in the index.
func (m *Manager) updateIndexEntry(session *Session) {
	summary := SessionSummary{
		ID:           session.ID,
		Title:        session.Title,
		CreatedAt:    session.CreatedAt,
		UpdatedAt:    session.UpdatedAt,
		MessageCount: len(session.Messages),
	}

	// Find and update existing entry, or add new
	found := false
	for i, s := range m.index.Sessions {
		if s.ID == session.ID {
			m.index.Sessions[i] = summary
			found = true
			break
		}
	}

	if !found {
		m.index.Sessions = append(m.index.Sessions, summary)
	}

	// Sort by UpdatedAt descending
	sort.Slice(m.index.Sessions, func(i, j int) bool {
		return m.index.Sessions[i].UpdatedAt.After(m.index.Sessions[j].UpdatedAt)
	})
}

// AddMessage adds a message to the current session.
func (m *Manager) AddMessage(content llm.Content) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.currentSession == nil {
		return
	}

	m.currentSession.Messages = append(m.currentSession.Messages, content)
	m.currentSession.UpdatedAt = time.Now()

	// Update title from first user message
	if m.currentSession.Title == "New Session" {
		m.currentSession.Title = generateTitle(m.currentSession.Messages)
	}
}

// SetMessages replaces all messages in the current session.
func (m *Manager) SetMessages(messages []llm.Content) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.currentSession == nil {
		log.Warn("SetMessages: no current session")
		return
	}

	log.Debug("SetMessages: setting %d messages to session %s (was %d)", len(messages), m.currentSession.ID, len(m.currentSession.Messages))
	m.currentSession.Messages = messages
	m.currentSession.UpdatedAt = time.Now()

	// Only update title if it's still the default "New Session"
	// This ensures we always use the first user message as the title
	if m.currentSession.Title == "New Session" && len(messages) > 0 {
		m.currentSession.Title = generateTitle(messages)
	}
}

// GetMessages returns all messages from the current session.
func (m *Manager) GetMessages() []llm.Content {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.currentSession == nil {
		return nil
	}

	// Return a copy to avoid race conditions
	messages := make([]llm.Content, len(m.currentSession.Messages))
	copy(messages, m.currentSession.Messages)
	return messages
}

// ListSessions returns all session summaries.
func (m *Manager) ListSessions() []SessionSummary {
	m.mu.RLock()
	defer m.mu.RUnlock()

	// Return a copy
	summaries := make([]SessionSummary, len(m.index.Sessions))
	copy(summaries, m.index.Sessions)
	return summaries
}

// DeleteSession deletes a session by ID.
//
// Index consistency: the in-memory index entry is removed FIRST, then
// persisted, then the on-disk session file is unlinked. This ordering
// ensures that if the file unlink fails (or we crash after it), the
// index never references a non-existent file. A leftover orphan
// <session_id>.json on disk is harmless — listing only reads the index.
func (m *Manager) DeleteSession(sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Snapshot index in case we need to roll back.
	prevSessions := make([]SessionSummary, len(m.index.Sessions))
	copy(prevSessions, m.index.Sessions)
	prevCurrent := m.index.CurrentSession

	// Remove from index
	removed := false
	for i, s := range m.index.Sessions {
		if s.ID == sessionID {
			m.index.Sessions = append(m.index.Sessions[:i], m.index.Sessions[i+1:]...)
			removed = true
			break
		}
	}
	if !removed && (m.currentSession == nil || m.currentSession.ID != sessionID) {
		// Nothing to do — neither in index nor current.
		return nil
	}

	// If deleted current session, clear it
	if m.currentSession != nil && m.currentSession.ID == sessionID {
		m.currentSession = nil
		m.index.CurrentSession = ""
	}

	// Persist updated index first; if this fails, roll back so we don't
	// silently lose entries from the user's :history list.
	if err := m.saveIndex(); err != nil {
		m.index.Sessions = prevSessions
		m.index.CurrentSession = prevCurrent
		return fmt.Errorf("persist index after delete: %w", err)
	}

	// Now remove the session file from disk. A leftover file here is
	// not a correctness issue (the index no longer references it), but
	// log it so an operator can clean up if disk space is a concern.
	sessionPath := filepath.Join(m.sessionDir, sessionID+".json")
	if err := os.Remove(sessionPath); err != nil && !os.IsNotExist(err) {
		log.Warn("DeleteSession: index updated but failed to remove %s: %v", sessionPath, err)
	}

	log.Info("Deleted session: %s", sessionID)
	return nil
}

// DeleteAllSessions deletes all sessions.
func (m *Manager) DeleteAllSessions() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Delete all session files
	for _, s := range m.index.Sessions {
		sessionPath := filepath.Join(m.sessionDir, s.ID+".json")
		os.Remove(sessionPath)
	}

	// Clear index
	m.index.Sessions = []SessionSummary{}
	m.index.CurrentSession = ""
	m.currentSession = nil

	log.Info("Deleted all sessions")
	return m.saveIndex()
}

// GetCurrentSessionID returns the current session ID.
func (m *Manager) GetCurrentSessionID() string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.currentSession != nil {
		return m.currentSession.ID
	}
	return ""
}

// Close saves the current session and cleans up.
func (m *Manager) Close() error {
	return m.SaveSession()
}

// ExportFormat specifies the format for exporting sessions.
type ExportFormat string

const (
	ExportFormatMarkdown ExportFormat = "markdown"
	ExportFormatJSON     ExportFormat = "json"
)

// ExportSession exports a session to a file.
// If sessionID is empty, exports the current session.
// If filePath is empty, generates a default path based on session ID.
func (m *Manager) ExportSession(sessionID string, filePath string, format ExportFormat) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var session *Session
	var err error

	if sessionID == "" {
		session = m.currentSession
		if session == nil {
			return "", fmt.Errorf("no current session to export")
		}
	} else {
		session, err = m.loadSessionLocked(sessionID)
		if err != nil {
			return "", fmt.Errorf("failed to load session %s: %w", sessionID, err)
		}
	}

	// Generate default file path if not provided
	if filePath == "" {
		ext := ".md"
		if format == ExportFormatJSON {
			ext = ".json"
		}
		filePath = filepath.Join(m.sessionDir, "export_"+session.ID+ext)
	}

	// Ensure parent directory exists
	if err := os.MkdirAll(filepath.Dir(filePath), 0755); err != nil {
		return "", fmt.Errorf("failed to create export directory: %w", err)
	}

	var content []byte
	switch format {
	case ExportFormatJSON:
		content, err = m.exportSessionJSON(session)
	case ExportFormatMarkdown:
		fallthrough
	default:
		content, err = m.exportSessionMarkdown(session)
	}

	if err != nil {
		return "", fmt.Errorf("failed to generate export content: %w", err)
	}

	if err := writeFileAtomic(filePath, content, 0644); err != nil {
		return "", fmt.Errorf("failed to write export file: %w", err)
	}

	log.Info("Exported session %s to %s", session.ID, filePath)
	return filePath, nil
}

// exportSessionJSON exports a session as JSON.
func (m *Manager) exportSessionJSON(session *Session) ([]byte, error) {
	return json.MarshalIndent(session, "", "  ")
}

// exportSessionMarkdown exports a session as Markdown with thinking steps and tool calls.
func (m *Manager) exportSessionMarkdown(session *Session) ([]byte, error) {
	var sb strings.Builder

	// Header
	sb.WriteString("# Session Export\n\n")
	sb.WriteString(fmt.Sprintf("**Session ID:** %s\n", session.ID))
	sb.WriteString(fmt.Sprintf("**Title:** %s\n", session.Title))
	sb.WriteString(fmt.Sprintf("**Created:** %s\n", session.CreatedAt.Format("2006-01-02 15:04:05")))
	sb.WriteString(fmt.Sprintf("**Updated:** %s\n", session.UpdatedAt.Format("2006-01-02 15:04:05")))
	sb.WriteString(fmt.Sprintf("**Messages:** %d\n\n", len(session.Messages)))
	sb.WriteString("---\n\n")

	// Messages
	for i, msg := range session.Messages {
		sb.WriteString(fmt.Sprintf("## Message %d (%s)\n\n", i+1, msg.Role))

		for _, part := range msg.Parts {
			// Thinking/Reasoning
			if part.Thought != "" {
				sb.WriteString("### 💭 Thinking\n\n")
				sb.WriteString("```\n")
				sb.WriteString(part.Thought)
				sb.WriteString("\n```\n\n")
			}

			// Regular text
			if part.Text != "" {
				sb.WriteString("### 📝 Content\n\n")
				sb.WriteString(part.Text)
				sb.WriteString("\n\n")
			}

			// Function call
			if part.FunctionCall != nil {
				sb.WriteString("### 🔧 Tool Call\n\n")
				sb.WriteString(fmt.Sprintf("**Tool:** `%s`\n\n", part.FunctionCall.Name))
				if len(part.FunctionCall.Args) > 0 {
					sb.WriteString("**Arguments:**\n```json\n")
					argsJSON, _ := json.MarshalIndent(part.FunctionCall.Args, "", "  ")
					sb.WriteString(string(argsJSON))
					sb.WriteString("\n```\n\n")
				}
			}

			// Function response
			if part.FunctionResponse != nil {
				sb.WriteString("### 📋 Tool Result\n\n")
				sb.WriteString(fmt.Sprintf("**Tool:** `%s`\n\n", part.FunctionResponse.Name))
				if len(part.FunctionResponse.Response) > 0 {
					sb.WriteString("**Response:**\n```json\n")
					respJSON, _ := json.MarshalIndent(part.FunctionResponse.Response, "", "  ")
					sb.WriteString(string(respJSON))
					sb.WriteString("\n```\n\n")
				}
			}
		}

		sb.WriteString("---\n\n")
	}

	return []byte(sb.String()), nil
}

// GetSession returns a session by ID without affecting the current session.
func (m *Manager) GetSession(sessionID string) (*Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.loadSessionLocked(sessionID)
}

// GetSessionByIndex returns a session by its 1-based index in the list.
// Index 1 is the most recent session.
func (m *Manager) GetSessionByIndex(index int) (*Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if index < 1 || index > len(m.index.Sessions) {
		return nil, fmt.Errorf("invalid session index %d (valid range: 1-%d)", index, len(m.index.Sessions))
	}

	// Index is 1-based, convert to 0-based
	sessionID := m.index.Sessions[index-1].ID
	return m.loadSessionLocked(sessionID)
}

// GetSessionIDByIndex returns the session ID by its 1-based index.
// Returns empty string if index is invalid.
func (m *Manager) GetSessionIDByIndex(index int) string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if index < 1 || index > len(m.index.Sessions) {
		return ""
	}
	return m.index.Sessions[index-1].ID
}

// GetSessionCount returns the total number of sessions.
func (m *Manager) GetSessionCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.index.Sessions)
}
