package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/session"

	"github.com/charmbracelet/lipgloss"
)

// HistoryView represents the session history list view.
type HistoryView struct {
	sessions       []session.SessionSummary
	selectedIndex  int
	width          int
	height         int
	scrollOffset   int
	visible        bool
	currentSession string // Current active session ID
}

// NewHistoryView creates a new history view.
func NewHistoryView() *HistoryView {
	return &HistoryView{
		sessions:      []session.SessionSummary{},
		selectedIndex: 0,
		scrollOffset:  0,
		visible:       false,
	}
}

// Show displays the history view with the given sessions.
func (h *HistoryView) Show(sessions []session.SessionSummary, currentSessionID string) {
	h.sessions = sessions
	h.currentSession = currentSessionID
	h.selectedIndex = 0
	h.scrollOffset = 0
	h.visible = true
}

// Hide hides the history view.
func (h *HistoryView) Hide() {
	h.visible = false
}

// IsVisible returns whether the history view is visible.
func (h *HistoryView) IsVisible() bool {
	return h.visible
}

// SetSize sets the view dimensions.
func (h *HistoryView) SetSize(width, height int) {
	h.width = width
	h.height = height
}

// MoveUp moves the selection up.
func (h *HistoryView) MoveUp() {
	if h.selectedIndex > 0 {
		h.selectedIndex--
		h.adjustScroll()
	}
}

// MoveDown moves the selection down.
func (h *HistoryView) MoveDown() {
	if h.selectedIndex < len(h.sessions)-1 {
		h.selectedIndex++
		h.adjustScroll()
	}
}

// adjustScroll adjusts scroll offset to keep selection visible.
func (h *HistoryView) adjustScroll() {
	visibleItems := h.getVisibleItemCount()
	if h.selectedIndex < h.scrollOffset {
		h.scrollOffset = h.selectedIndex
	} else if h.selectedIndex >= h.scrollOffset+visibleItems {
		h.scrollOffset = h.selectedIndex - visibleItems + 1
	}
}

// getVisibleItemCount returns the number of items that can be displayed.
func (h *HistoryView) getVisibleItemCount() int {
	// Reserve space for header, footer, and borders
	available := h.height - 6
	// Each item takes 2 lines (title + date)
	return available / 2
}

// GetSelectedSession returns the currently selected session.
func (h *HistoryView) GetSelectedSession() *session.SessionSummary {
	if h.selectedIndex >= 0 && h.selectedIndex < len(h.sessions) {
		return &h.sessions[h.selectedIndex]
	}
	return nil
}

// GetSelectedIndex returns the current selection index.
func (h *HistoryView) GetSelectedIndex() int {
	return h.selectedIndex
}

// HandleKey handles keyboard input and returns an action.
// Returns: action string ("select", "delete", "delete_all", "close", "")
func (h *HistoryView) HandleKey(key string) string {
	switch key {
	case "up", "k":
		h.MoveUp()
	case "down", "j":
		h.MoveDown()
	case "enter":
		return "select"
	case "d":
		return "delete"
	case "D":
		return "delete_all"
	case "esc", "q":
		return "close"
	case "pgup":
		for i := 0; i < 5; i++ {
			h.MoveUp()
		}
	case "pgdown":
		for i := 0; i < 5; i++ {
			h.MoveDown()
		}
	}
	return ""
}

// Render renders the history view.
func (h *HistoryView) Render() string {
	if !h.visible {
		return ""
	}

	// Styles
	titleStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("255")).
		Background(lipgloss.Color("62")).
		Padding(0, 1)

	deleteAllStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("255")).
		Background(lipgloss.Color("196")).
		Padding(0, 1)

	borderStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("62")).
		Padding(0, 1)

	selectedStyle := lipgloss.NewStyle().
		Background(lipgloss.Color("62")).
		Foreground(lipgloss.Color("255"))

	normalStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("252"))

	dateStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("240"))

	currentMarker := lipgloss.NewStyle().
		Foreground(lipgloss.Color("120")).
		Bold(true)

	helpStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("240"))

	// Build content
	var sb strings.Builder

	// Header
	header := titleStyle.Render("History")
	deleteAll := deleteAllStyle.Render("🗑 Delete all")
	headerLine := lipgloss.JoinHorizontal(
		lipgloss.Center,
		header,
		strings.Repeat(" ", max(0, h.width-lipgloss.Width(header)-lipgloss.Width(deleteAll)-6)),
		deleteAll,
	)
	sb.WriteString(headerLine)
	sb.WriteString("\n\n")

	if len(h.sessions) == 0 {
		sb.WriteString(normalStyle.Render("  No sessions yet"))
		sb.WriteString("\n")
	} else {
		// Group sessions by date
		groups := h.groupSessionsByDate()
		visibleItems := h.getVisibleItemCount()
		itemIndex := 0
		displayedCount := 0

		for _, group := range groups {
			if displayedCount >= visibleItems {
				break
			}

			// Check if we should show this group
			groupEnd := itemIndex + len(group.sessions)

			if groupEnd <= h.scrollOffset {
				itemIndex = groupEnd
				continue
			}

			// Date header
			if itemIndex >= h.scrollOffset {
				sb.WriteString(dateStyle.Render(group.label))
				sb.WriteString("\n")
			}

			for _, sess := range group.sessions {
				if itemIndex < h.scrollOffset {
					itemIndex++
					continue
				}
				if displayedCount >= visibleItems {
					break
				}

				// Session item
				isSelected := itemIndex == h.selectedIndex
				isCurrent := sess.ID == h.currentSession

				// Build line with index number for easy reference
				indexStr := fmt.Sprintf("%2d. ", itemIndex+1) // 1-based index
				indexWidth := 4

				prefix := ""
				prefixWidth := 0
				if isCurrent {
					prefix = "▸"
					prefixWidth = 1
				}

				title := truncateString(sess.Title, h.width-14)
				titleWidth := lipgloss.Width(title)
				
				// Calculate padding needed
				targetWidth := h.width - 4
				paddingNeeded := targetWidth - indexWidth - prefixWidth - titleWidth
				if paddingNeeded < 0 {
					paddingNeeded = 0
				}
				padding := strings.Repeat(" ", paddingNeeded)

				indexStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("244"))

				if isSelected {
					// For selected item, apply style to the whole padded line
					if isCurrent {
						line := indexStr + currentMarker.Render(prefix) + title + padding
						sb.WriteString(selectedStyle.Render(line))
					} else {
						line := indexStr + prefix + title + padding
						sb.WriteString(selectedStyle.Render(line))
					}
				} else {
					if isCurrent {
						sb.WriteString(indexStyle.Render(indexStr) + currentMarker.Render(prefix) + normalStyle.Render(title))
					} else {
						sb.WriteString(indexStyle.Render(indexStr) + normalStyle.Render(prefix+title))
					}
				}
				sb.WriteString("\n")

				itemIndex++
				displayedCount++
			}
		}
	}

	// Footer with help
	sb.WriteString("\n")
	help := helpStyle.Render("↑/↓ Navigate • Enter Select • d Delete • D Delete All • Esc Close")
	sb.WriteString(help)

	// Apply border
	content := borderStyle.Width(h.width - 4).Render(sb.String())

	return content
}

// sessionGroup represents a group of sessions by date.
type sessionGroup struct {
	label    string
	sessions []session.SessionSummary
}

// groupSessionsByDate groups sessions by relative date.
func (h *HistoryView) groupSessionsByDate() []sessionGroup {
	if len(h.sessions) == 0 {
		return nil
	}

	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	yesterday := today.AddDate(0, 0, -1)
	lastWeek := today.AddDate(0, 0, -7)

	groups := make(map[string]*sessionGroup)
	order := []string{}

	for _, sess := range h.sessions {
		sessDate := time.Date(sess.UpdatedAt.Year(), sess.UpdatedAt.Month(), sess.UpdatedAt.Day(), 0, 0, 0, 0, sess.UpdatedAt.Location())

		var label string
		switch {
		case sessDate.Equal(today):
			label = "Today"
		case sessDate.Equal(yesterday):
			label = "Yesterday"
		case sessDate.After(lastWeek):
			label = fmt.Sprintf("%d days ago", int(today.Sub(sessDate).Hours()/24))
		default:
			label = sess.UpdatedAt.Format("Jan 2, 2006")
		}

		if _, ok := groups[label]; !ok {
			groups[label] = &sessionGroup{label: label, sessions: []session.SessionSummary{}}
			order = append(order, label)
		}
		groups[label].sessions = append(groups[label].sessions, sess)
	}

	result := make([]sessionGroup, 0, len(order))
	for _, label := range order {
		result = append(result, *groups[label])
	}

	return result
}

// truncateString truncates a string to the given display width.
func truncateString(s string, maxLen int) string {
	width := lipgloss.Width(s)
	if width <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	// For strings with multi-byte characters, we need to truncate carefully
	runes := []rune(s)
	for i := len(runes) - 1; i >= 0; i-- {
		truncated := string(runes[:i]) + "..."
		if lipgloss.Width(truncated) <= maxLen {
			return truncated
		}
	}
	return "..."
}

// max returns the maximum of two integers.
func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
