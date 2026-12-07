package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/session"
)

func TestNewHistoryView(t *testing.T) {
	hv := NewHistoryView()
	if hv == nil {
		t.Fatal("NewHistoryView returned nil")
	}
	if hv.IsVisible() {
		t.Error("New history view should not be visible")
	}
}

func TestHistoryViewShowHide(t *testing.T) {
	hv := NewHistoryView()

	sessions := []session.SessionSummary{
		{ID: "1", Title: "Test Session 1", CreatedAt: time.Now(), UpdatedAt: time.Now()},
		{ID: "2", Title: "Test Session 2", CreatedAt: time.Now(), UpdatedAt: time.Now()},
	}

	hv.Show(sessions, "1")
	if !hv.IsVisible() {
		t.Error("History view should be visible after Show")
	}

	hv.Hide()
	if hv.IsVisible() {
		t.Error("History view should not be visible after Hide")
	}
}

func TestHistoryViewNavigation(t *testing.T) {
	hv := NewHistoryView()
	hv.SetSize(80, 24)

	sessions := []session.SessionSummary{
		{ID: "1", Title: "Session 1", CreatedAt: time.Now(), UpdatedAt: time.Now()},
		{ID: "2", Title: "Session 2", CreatedAt: time.Now(), UpdatedAt: time.Now()},
		{ID: "3", Title: "Session 3", CreatedAt: time.Now(), UpdatedAt: time.Now()},
	}

	hv.Show(sessions, "")

	// Initial selection should be 0
	if hv.GetSelectedIndex() != 0 {
		t.Errorf("Expected initial selection 0, got %d", hv.GetSelectedIndex())
	}

	// Move down
	hv.MoveDown()
	if hv.GetSelectedIndex() != 1 {
		t.Errorf("Expected selection 1 after MoveDown, got %d", hv.GetSelectedIndex())
	}

	// Move down again
	hv.MoveDown()
	if hv.GetSelectedIndex() != 2 {
		t.Errorf("Expected selection 2 after MoveDown, got %d", hv.GetSelectedIndex())
	}

	// Move down at end (should stay at 2)
	hv.MoveDown()
	if hv.GetSelectedIndex() != 2 {
		t.Errorf("Expected selection 2 at end, got %d", hv.GetSelectedIndex())
	}

	// Move up
	hv.MoveUp()
	if hv.GetSelectedIndex() != 1 {
		t.Errorf("Expected selection 1 after MoveUp, got %d", hv.GetSelectedIndex())
	}

	// Move up to top
	hv.MoveUp()
	hv.MoveUp()
	if hv.GetSelectedIndex() != 0 {
		t.Errorf("Expected selection 0 at top, got %d", hv.GetSelectedIndex())
	}
}

func TestHistoryViewGetSelectedSession(t *testing.T) {
	hv := NewHistoryView()
	hv.SetSize(80, 24)

	sessions := []session.SessionSummary{
		{ID: "1", Title: "Session 1", CreatedAt: time.Now(), UpdatedAt: time.Now()},
		{ID: "2", Title: "Session 2", CreatedAt: time.Now(), UpdatedAt: time.Now()},
	}

	hv.Show(sessions, "")

	selected := hv.GetSelectedSession()
	if selected == nil {
		t.Fatal("GetSelectedSession returned nil")
	}
	if selected.ID != "1" {
		t.Errorf("Expected selected ID '1', got %q", selected.ID)
	}

	hv.MoveDown()
	selected = hv.GetSelectedSession()
	if selected.ID != "2" {
		t.Errorf("Expected selected ID '2', got %q", selected.ID)
	}
}

func TestHistoryViewHandleKey(t *testing.T) {
	hv := NewHistoryView()
	hv.SetSize(80, 24)

	sessions := []session.SessionSummary{
		{ID: "1", Title: "Session 1", CreatedAt: time.Now(), UpdatedAt: time.Now()},
	}
	hv.Show(sessions, "")

	tests := []struct {
		key      string
		expected string
	}{
		{"enter", "select"},
		{"d", "delete"},
		{"D", "delete_all"},
		{"esc", "close"},
		{"q", "close"},
		{"up", ""},
		{"down", ""},
		{"k", ""},
		{"j", ""},
	}

	for _, tt := range tests {
		action := hv.HandleKey(tt.key)
		if action != tt.expected {
			t.Errorf("HandleKey(%q) = %q, expected %q", tt.key, action, tt.expected)
		}
	}
}

func TestHistoryViewRender(t *testing.T) {
	hv := NewHistoryView()
	hv.SetSize(80, 24)

	// Test empty sessions
	hv.Show([]session.SessionSummary{}, "")
	content := hv.Render()
	if !strings.Contains(content, "No sessions yet") {
		t.Error("Empty sessions should show 'No sessions yet'")
	}

	// Test with sessions
	sessions := []session.SessionSummary{
		{ID: "1", Title: "Test Session", CreatedAt: time.Now(), UpdatedAt: time.Now()},
	}
	hv.Show(sessions, "1")
	content = hv.Render()
	if !strings.Contains(content, "Test Session") {
		t.Error("Render should contain session title")
	}
	if !strings.Contains(content, "History") {
		t.Error("Render should contain 'History' header")
	}
}

func TestHistoryViewCurrentSessionMarker(t *testing.T) {
	hv := NewHistoryView()
	hv.SetSize(80, 24)

	sessions := []session.SessionSummary{
		{ID: "1", Title: "Session 1", CreatedAt: time.Now(), UpdatedAt: time.Now()},
		{ID: "2", Title: "Session 2", CreatedAt: time.Now(), UpdatedAt: time.Now()},
	}

	// Show with session 1 as current
	hv.Show(sessions, "1")
	content := hv.Render()
	
	// The current session should have a marker
	if !strings.Contains(content, "▸") {
		t.Error("Current session should have a marker")
	}
}

func TestTruncateString(t *testing.T) {
	tests := []struct {
		input    string
		maxLen   int
		expected string
	}{
		{"short", 10, "short"},
		{"exactly10c", 10, "exactly10c"},
		{"this is a long string", 10, "this is..."},
		{"ab", 3, "ab"},
		{"abc", 3, "abc"},
		{"abcd", 3, "abc"},
	}

	for _, tt := range tests {
		result := truncateString(tt.input, tt.maxLen)
		if result != tt.expected {
			t.Errorf("truncateString(%q, %d) = %q, expected %q", tt.input, tt.maxLen, result, tt.expected)
		}
	}
}
