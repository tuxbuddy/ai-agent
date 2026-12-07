package ui

import (
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// NotificationType represents the type of notification
type NotificationType string

const (
	NotificationInfo    NotificationType = "info"
	NotificationSuccess NotificationType = "success"
	NotificationWarning NotificationType = "warning"
	NotificationError   NotificationType = "error"
	NotificationLoading NotificationType = "loading"
)

// Notification represents a notification message
type Notification struct {
	Message   string
	Type      NotificationType
	Timestamp time.Time
	Duration  time.Duration // How long to show (0 = until cleared)
}

// NotificationManager manages notifications for the UI
type NotificationManager struct {
	current     *Notification
	queue       []*Notification
	mu          sync.Mutex
	clearTimer  *time.Timer
	loadingDots int
}

// NewNotificationManager creates a new notification manager
func NewNotificationManager() *NotificationManager {
	return &NotificationManager{
		queue: make([]*Notification, 0),
	}
}

// Set sets the current notification
func (nm *NotificationManager) Set(message string, notifType NotificationType) {
	nm.mu.Lock()
	defer nm.mu.Unlock()

	// Stop any existing timer
	if nm.clearTimer != nil {
		nm.clearTimer.Stop()
	}

	nm.current = &Notification{
		Message:   message,
		Type:      notifType,
		Timestamp: time.Now(),
	}

	// Auto-clear non-loading notifications after 5 seconds
	if notifType != NotificationLoading {
		nm.clearTimer = time.AfterFunc(5*time.Second, func() {
			nm.Clear()
		})
	}
}

// SetWithDuration sets a notification with a specific duration
func (nm *NotificationManager) SetWithDuration(message string, notifType NotificationType, duration time.Duration) {
	nm.mu.Lock()
	defer nm.mu.Unlock()

	if nm.clearTimer != nil {
		nm.clearTimer.Stop()
	}

	nm.current = &Notification{
		Message:   message,
		Type:      notifType,
		Timestamp: time.Now(),
		Duration:  duration,
	}

	if duration > 0 {
		nm.clearTimer = time.AfterFunc(duration, func() {
			nm.Clear()
		})
	}
}

// Clear clears the current notification
func (nm *NotificationManager) Clear() {
	nm.mu.Lock()
	defer nm.mu.Unlock()

	nm.current = nil
	if nm.clearTimer != nil {
		nm.clearTimer.Stop()
		nm.clearTimer = nil
	}
}

// Get returns the current notification
func (nm *NotificationManager) Get() *Notification {
	nm.mu.Lock()
	defer nm.mu.Unlock()
	return nm.current
}

// HasNotification returns whether there's an active notification
func (nm *NotificationManager) HasNotification() bool {
	nm.mu.Lock()
	defer nm.mu.Unlock()
	return nm.current != nil
}

// UpdateLoadingAnimation updates the loading animation dots
func (nm *NotificationManager) UpdateLoadingAnimation() {
	nm.mu.Lock()
	defer nm.mu.Unlock()
	nm.loadingDots = (nm.loadingDots + 1) % 4
}

// GetLoadingDots returns the current loading dots string
func (nm *NotificationManager) GetLoadingDots() string {
	nm.mu.Lock()
	defer nm.mu.Unlock()
	dots := ""
	for i := 0; i < nm.loadingDots; i++ {
		dots += "."
	}
	return dots
}

// Render renders the notification as a styled string
func (nm *NotificationManager) Render(width int) string {
	nm.mu.Lock()
	defer nm.mu.Unlock()

	if nm.current == nil {
		return ""
	}

	var style lipgloss.Style
	var icon string

	switch nm.current.Type {
	case NotificationInfo:
		style = lipgloss.NewStyle().
			Foreground(lipgloss.Color("39")).
			Background(lipgloss.Color("234"))
		icon = "ℹ"
	case NotificationSuccess:
		style = lipgloss.NewStyle().
			Foreground(lipgloss.Color("82")).
			Background(lipgloss.Color("234"))
		icon = "✓"
	case NotificationWarning:
		style = lipgloss.NewStyle().
			Foreground(lipgloss.Color("214")).
			Background(lipgloss.Color("234"))
		icon = "⚠"
	case NotificationError:
		style = lipgloss.NewStyle().
			Foreground(lipgloss.Color("196")).
			Background(lipgloss.Color("234"))
		icon = "✗"
	case NotificationLoading:
		style = lipgloss.NewStyle().
			Foreground(lipgloss.Color("214")).
			Background(lipgloss.Color("234"))
		dots := ""
		for i := 0; i < nm.loadingDots; i++ {
			dots += "."
		}
		icon = "◐" + dots
	default:
		style = lipgloss.NewStyle().
			Foreground(lipgloss.Color("252")).
			Background(lipgloss.Color("234"))
		icon = "•"
	}

	message := icon + " " + nm.current.Message
	return style.Width(width).Render(message)
}

// NotificationTickMsg is sent to update loading animation
type NotificationTickMsg struct{}

// NotificationClearMsg is sent to clear notification
type NotificationClearMsg struct{}

// TickNotification returns a command that ticks the notification animation
func TickNotification() tea.Cmd {
	return tea.Tick(300*time.Millisecond, func(t time.Time) tea.Msg {
		return NotificationTickMsg{}
	})
}

// MCPLoadingState represents the loading state of an MCP server
type MCPLoadingState struct {
	Name    string
	Status  string // "loading", "success", "error"
	Message string
}

// MCPLoadingTracker tracks MCP server loading states
type MCPLoadingTracker struct {
	states map[string]*MCPLoadingState
	mu     sync.Mutex
}

// NewMCPLoadingTracker creates a new MCP loading tracker
func NewMCPLoadingTracker() *MCPLoadingTracker {
	return &MCPLoadingTracker{
		states: make(map[string]*MCPLoadingState),
	}
}

// StartLoading marks a server as loading
func (t *MCPLoadingTracker) StartLoading(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.states[name] = &MCPLoadingState{
		Name:   name,
		Status: "loading",
	}
}

// SetSuccess marks a server as successfully loaded
func (t *MCPLoadingTracker) SetSuccess(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if state, ok := t.states[name]; ok {
		state.Status = "success"
	}
}

// SetError marks a server as failed
func (t *MCPLoadingTracker) SetError(name string, err string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if state, ok := t.states[name]; ok {
		state.Status = "error"
		state.Message = err
	}
}

// Clear removes a server from tracking
func (t *MCPLoadingTracker) Clear(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.states, name)
}

// ClearAll clears all states
func (t *MCPLoadingTracker) ClearAll() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.states = make(map[string]*MCPLoadingState)
}

// GetStates returns all current states
func (t *MCPLoadingTracker) GetStates() []*MCPLoadingState {
	t.mu.Lock()
	defer t.mu.Unlock()

	states := make([]*MCPLoadingState, 0, len(t.states))
	for _, state := range t.states {
		states = append(states, state)
	}
	return states
}

// IsLoading returns whether any server is still loading
func (t *MCPLoadingTracker) IsLoading() bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	for _, state := range t.states {
		if state.Status == "loading" {
			return true
		}
	}
	return false
}

// GetSummary returns a summary of loading states
func (t *MCPLoadingTracker) GetSummary() (loading, success, failed int) {
	t.mu.Lock()
	defer t.mu.Unlock()

	for _, state := range t.states {
		switch state.Status {
		case "loading":
			loading++
		case "success":
			success++
		case "error":
			failed++
		}
	}
	return
}
