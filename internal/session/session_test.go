package session

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/llm"
)

func TestNewManager(t *testing.T) {
	// Create temp directory
	tmpDir, err := os.MkdirTemp("", "session_test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	sessionDir := filepath.Join(tmpDir, "sessions")
	manager, err := NewManager(sessionDir)
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	if manager == nil {
		t.Fatal("Manager is nil")
	}

	// Check directory was created
	if _, err := os.Stat(sessionDir); os.IsNotExist(err) {
		t.Error("Session directory was not created")
	}
}

func TestNewSession(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "session_test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	manager, err := NewManager(filepath.Join(tmpDir, "sessions"))
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	session := manager.NewSession()
	if session == nil {
		t.Fatal("Session is nil")
	}

	if session.ID == "" {
		t.Error("Session ID is empty")
	}

	if session.Title != "New Session" {
		t.Errorf("Expected title 'New Session', got %q", session.Title)
	}

	if session.CreatedAt.IsZero() {
		t.Error("CreatedAt is zero")
	}
}

func TestAddMessage(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "session_test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	manager, err := NewManager(filepath.Join(tmpDir, "sessions"))
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	_ = manager.NewSession()

	// Add a user message
	msg := llm.Content{
		Role: "user",
		Parts: []llm.Part{
			{Text: "Hello, this is a test message"},
		},
	}
	manager.AddMessage(msg)

	messages := manager.GetMessages()
	if len(messages) != 1 {
		t.Fatalf("Expected 1 message, got %d", len(messages))
	}

	if messages[0].Role != "user" {
		t.Errorf("Expected role 'user', got %q", messages[0].Role)
	}

	// Check title was updated
	session := manager.GetCurrentSession()
	if session.Title == "New Session" {
		t.Error("Title was not updated from message")
	}
}

func TestSaveAndLoadSession(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "session_test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	sessionDir := filepath.Join(tmpDir, "sessions")
	manager, err := NewManager(sessionDir)
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	session := manager.NewSession()
	sessionID := session.ID

	// Add messages
	manager.AddMessage(llm.Content{
		Role:  "user",
		Parts: []llm.Part{{Text: "Test message 1"}},
	})
	manager.AddMessage(llm.Content{
		Role:  "model",
		Parts: []llm.Part{{Text: "Test response 1"}},
	})

	// Save session
	if err := manager.SaveSession(); err != nil {
		t.Fatalf("Failed to save session: %v", err)
	}

	// Create new manager to simulate restart
	manager2, err := NewManager(sessionDir)
	if err != nil {
		t.Fatalf("Failed to create second manager: %v", err)
	}

	// Load session
	loadedSession, err := manager2.LoadSession(sessionID)
	if err != nil {
		t.Fatalf("Failed to load session: %v", err)
	}

	if loadedSession.ID != sessionID {
		t.Errorf("Expected session ID %q, got %q", sessionID, loadedSession.ID)
	}

	if len(loadedSession.Messages) != 2 {
		t.Errorf("Expected 2 messages, got %d", len(loadedSession.Messages))
	}
}

func TestListSessions(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "session_test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	manager, err := NewManager(filepath.Join(tmpDir, "sessions"))
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	// Create multiple sessions
	session1 := manager.NewSession()
	manager.AddMessage(llm.Content{
		Role:  "user",
		Parts: []llm.Part{{Text: "First session message"}},
	})
	if err := manager.SaveSession(); err != nil {
		t.Fatalf("Failed to save session1: %v", err)
	}

	time.Sleep(100 * time.Millisecond) // Ensure different timestamps

	session2 := manager.NewSession()
	manager.AddMessage(llm.Content{
		Role:  "user",
		Parts: []llm.Part{{Text: "Second session message"}},
	})
	if err := manager.SaveSession(); err != nil {
		t.Fatalf("Failed to save session2: %v", err)
	}

	// List sessions
	summaries := manager.ListSessions()
	if len(summaries) != 2 {
		t.Fatalf("Expected 2 sessions, got %d", len(summaries))
	}

	// Should be sorted by UpdatedAt descending (newest first)
	if summaries[0].ID != session2.ID {
		t.Error("Sessions not sorted correctly - newest should be first")
	}
	if summaries[1].ID != session1.ID {
		t.Error("Sessions not sorted correctly - oldest should be last")
	}
}

func TestDeleteSession(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "session_test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	manager, err := NewManager(filepath.Join(tmpDir, "sessions"))
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	session := manager.NewSession()
	sessionID := session.ID
	manager.AddMessage(llm.Content{
		Role:  "user",
		Parts: []llm.Part{{Text: "Test message"}},
	})
	manager.SaveSession()

	// Delete session
	if err := manager.DeleteSession(sessionID); err != nil {
		t.Fatalf("Failed to delete session: %v", err)
	}

	// Verify deleted
	summaries := manager.ListSessions()
	for _, s := range summaries {
		if s.ID == sessionID {
			t.Error("Session was not deleted from index")
		}
	}
}

func TestDeleteAllSessions(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "session_test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	manager, err := NewManager(filepath.Join(tmpDir, "sessions"))
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	// Create multiple sessions
	manager.NewSession()
	manager.AddMessage(llm.Content{
		Role:  "user",
		Parts: []llm.Part{{Text: "Message 1"}},
	})
	manager.SaveSession()

	manager.NewSession()
	manager.AddMessage(llm.Content{
		Role:  "user",
		Parts: []llm.Part{{Text: "Message 2"}},
	})
	manager.SaveSession()

	// Delete all
	if err := manager.DeleteAllSessions(); err != nil {
		t.Fatalf("Failed to delete all sessions: %v", err)
	}

	summaries := manager.ListSessions()
	if len(summaries) != 0 {
		t.Errorf("Expected 0 sessions, got %d", len(summaries))
	}
}

func TestGenerateTitle(t *testing.T) {
	tests := []struct {
		name     string
		messages []llm.Content
		expected string
	}{
		{
			name:     "empty messages",
			messages: []llm.Content{},
			expected: "New Session",
		},
		{
			name: "short message",
			messages: []llm.Content{
				{Role: "user", Parts: []llm.Part{{Text: "Hello"}}},
			},
			expected: "Hello",
		},
		{
			name: "long message truncated",
			messages: []llm.Content{
				{Role: "user", Parts: []llm.Part{{Text: "This is a very long message that should be truncated to fit within the title limit"}}},
			},
			expected: "This is a very long message that should be trun...",
		},
		{
			name: "model message ignored",
			messages: []llm.Content{
				{Role: "model", Parts: []llm.Part{{Text: "Model response"}}},
			},
			expected: "New Session",
		},
		{
			name: "first user message used",
			messages: []llm.Content{
				{Role: "model", Parts: []llm.Part{{Text: "Model response"}}},
				{Role: "user", Parts: []llm.Part{{Text: "User question"}}},
			},
			expected: "User question",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := generateTitle(tt.messages)
			if result != tt.expected {
				t.Errorf("Expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestGetCurrentSession(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "session_test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	sessionDir := filepath.Join(tmpDir, "sessions")
	manager, err := NewManager(sessionDir)
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	// First call should create a new session
	session1 := manager.GetCurrentSession()
	if session1 == nil {
		t.Fatal("GetCurrentSession returned nil")
	}

	// Second call should return the same session
	session2 := manager.GetCurrentSession()
	if session1.ID != session2.ID {
		t.Error("GetCurrentSession returned different sessions")
	}
}

func TestSessionPersistenceAcrossRestarts(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "session_test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	sessionDir := filepath.Join(tmpDir, "sessions")

	// First manager instance
	manager1, err := NewManager(sessionDir)
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	session := manager1.GetCurrentSession()
	sessionID := session.ID

	manager1.AddMessage(llm.Content{
		Role:  "user",
		Parts: []llm.Part{{Text: "Persistent message"}},
	})
	manager1.SaveSession()
	manager1.Close()

	// Second manager instance (simulating restart)
	manager2, err := NewManager(sessionDir)
	if err != nil {
		t.Fatalf("Failed to create second manager: %v", err)
	}

	// GetCurrentSession should load the previous session
	restoredSession := manager2.GetCurrentSession()
	if restoredSession.ID != sessionID {
		t.Errorf("Expected session ID %q, got %q", sessionID, restoredSession.ID)
	}

	messages := manager2.GetMessages()
	if len(messages) != 1 {
		t.Fatalf("Expected 1 message, got %d", len(messages))
	}

	if messages[0].Parts[0].Text != "Persistent message" {
		t.Errorf("Message content mismatch")
	}
}

func TestExportSessionMarkdown(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "session_test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	manager, err := NewManager(filepath.Join(tmpDir, "sessions"))
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	// Create session with various content types
	manager.NewSession()

	// Add user message
	manager.AddMessage(llm.Content{
		Role:  "user",
		Parts: []llm.Part{{Text: "What's the weather?"}},
	})

	// Add model response with thinking and tool call
	manager.AddMessage(llm.Content{
		Role: "model",
		Parts: []llm.Part{
			{Thought: "I need to check the weather API"},
			{FunctionCall: &llm.FunctionCall{
				Name: "get_weather",
				Args: map[string]interface{}{"city": "Beijing"},
				ID:   "call_1",
			}},
		},
	})

	// Add tool response
	manager.AddMessage(llm.Content{
		Role: "tool",
		Parts: []llm.Part{
			{FunctionResponse: &llm.FunctionResponse{
				Name:     "get_weather",
				Response: map[string]interface{}{"temp": "25°C", "condition": "sunny"},
				ID:       "call_1",
			}},
		},
	})

	// Add final model response
	manager.AddMessage(llm.Content{
		Role:  "model",
		Parts: []llm.Part{{Text: "The weather in Beijing is sunny with 25°C."}},
	})

	// Save and export
	manager.SaveSession()

	exportPath := filepath.Join(tmpDir, "export_test.md")
	resultPath, err := manager.ExportSession("", exportPath, ExportFormatMarkdown)
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}

	if resultPath != exportPath {
		t.Errorf("Expected path %q, got %q", exportPath, resultPath)
	}

	// Read and verify content
	content, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatalf("Failed to read export file: %v", err)
	}

	contentStr := string(content)

	// Verify header
	if !contains(contentStr, "# Session Export") {
		t.Error("Missing header")
	}

	// Verify thinking is included
	if !contains(contentStr, "Thinking") {
		t.Error("Missing thinking section")
	}
	if !contains(contentStr, "check the weather API") {
		t.Error("Missing thinking content")
	}

	// Verify tool call is included
	if !contains(contentStr, "Tool Call") {
		t.Error("Missing tool call section")
	}
	if !contains(contentStr, "get_weather") {
		t.Error("Missing tool name")
	}

	// Verify tool result is included
	if !contains(contentStr, "Tool Result") {
		t.Error("Missing tool result section")
	}
	if !contains(contentStr, "sunny") {
		t.Error("Missing tool result content")
	}
}

func TestExportSessionJSON(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "session_test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	manager, err := NewManager(filepath.Join(tmpDir, "sessions"))
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	manager.NewSession()
	manager.AddMessage(llm.Content{
		Role: "model",
		Parts: []llm.Part{
			{Thought: "Test thinking"},
			{Text: "Test response"},
		},
	})
	manager.SaveSession()

	exportPath := filepath.Join(tmpDir, "export_test.json")
	_, err = manager.ExportSession("", exportPath, ExportFormatJSON)
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}

	content, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatalf("Failed to read export file: %v", err)
	}

	contentStr := string(content)

	// Verify JSON structure contains thought
	if !contains(contentStr, `"thought"`) {
		t.Error("Missing thought field in JSON")
	}
	if !contains(contentStr, "Test thinking") {
		t.Error("Missing thinking content in JSON")
	}
}

func TestExportSpecificSession(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "session_test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	manager, err := NewManager(filepath.Join(tmpDir, "sessions"))
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	// Create first session
	session1 := manager.NewSession()
	manager.AddMessage(llm.Content{
		Role:  "user",
		Parts: []llm.Part{{Text: "Session 1 message"}},
	})
	manager.SaveSession()
	session1ID := session1.ID

	// Create second session
	time.Sleep(10 * time.Millisecond) // Ensure different timestamp
	manager.NewSession()
	manager.AddMessage(llm.Content{
		Role:  "user",
		Parts: []llm.Part{{Text: "Session 2 message"}},
	})
	manager.SaveSession()

	// Export first session while second is current
	exportPath := filepath.Join(tmpDir, "session1_export.md")
	_, err = manager.ExportSession(session1ID, exportPath, ExportFormatMarkdown)
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}

	content, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatalf("Failed to read export file: %v", err)
	}

	contentStr := string(content)
	if !contains(contentStr, "Session 1 message") {
		t.Error("Export should contain session 1 content")
	}
	if contains(contentStr, "Session 2 message") {
		t.Error("Export should not contain session 2 content")
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > 0 && containsHelper(s, substr))
}

func containsHelper(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
