package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/ansi"
	"github.com/tuxbuddy/tuxai-agent/internal/sandbox"
	"github.com/tuxbuddy/tuxai-agent/internal/session"
	"github.com/tuxbuddy/tuxai-agent/internal/terminal"
	"github.com/tuxbuddy/tuxai-agent/internal/tools"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"
)

// AutoCopyDelay is the delay before auto-copying selected text to clipboard
const AutoCopyDelay = 300 * time.Millisecond

// autoCopyMsg is sent after the auto-copy delay to trigger clipboard copy
type autoCopyMsg struct {
	copyID int // ID to verify the selection hasn't changed
}

// handleMouseMsg handles mouse events and maintains in-app selection state
func (m *Model) handleMouseMsg(msg tea.MouseMsg) tea.Cmd {
	// Check for modifier keys - if Shift is held, skip processing to allow
	// the outer terminal to handle selection (for nested terminal compatibility)
	if msg.Shift {
		m.logger.Debug("Mouse event with Shift held - skipping to allow outer terminal selection")
		return nil
	}

	// Scroll with mouse wheel regardless of selection mode
	switch msg.Action {
	case tea.MouseActionPress:
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			m.viewport.ScrollUp(3)
			return nil
		case tea.MouseButtonWheelDown:
			m.viewport.ScrollDown(3)
			return nil
		}
	}

	// Auto-enter selection mode on left press within viewport
	point, ok := m.mouseToDocumentPoint(msg)
	if !ok {
		return nil
	}

	// Debug: Log mouse coordinates and line content
	if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
		m.logger.Debug("Mouse press: X=%d, Y=%d -> Point: Row=%d, Col=%d (YOffset=%d)",
			msg.X, msg.Y, point.Row, point.Col, m.viewport.YOffset)
		// Log the actual line content at that row
		lines := strings.Split(m.lastViewportContent, "\n")
		if point.Row >= 0 && point.Row < len(lines) {
			lineRaw := lines[point.Row]
			lineStripped := stripANSI(lineRaw)
			m.logger.Debug("Line %d content: stripped=%q, raw_len=%d", point.Row, lineStripped, len(lineRaw))
			// Show character at clicked position
			runes := []rune(lineStripped)
			if point.Col >= 0 && point.Col < len(runes) {
				m.logger.Debug("Char at col %d: '%c'", point.Col, runes[point.Col])
			}
		}
	}

	// If there's an existing selection, a fresh click elsewhere will clear it
	if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && m.selectionState.HasSelection && !m.selectionState.Selecting {
		m.selectionMode = false
		m.selectionState = SelectionState{}
		m.updateViewport()
	}

	switch msg.Action {
	case tea.MouseActionPress:
		if msg.Button == tea.MouseButtonLeft {
			if !m.selectionMode {
				m.selectionMode = true
				m.selectionState = SelectionState{}
			}
			m.beginSelection(point)
			m.updateViewport()
		}
	case tea.MouseActionMotion:
		if m.selectionState.Selecting {
			m.updateSelection(point)
			m.updateViewport()
		}
	case tea.MouseActionRelease:
		if msg.Button == tea.MouseButtonLeft && m.selectionState.Selecting {
			m.endSelection(point)
			m.updateViewport()
			// Schedule auto-copy after delay
			return m.scheduleAutoCopy()
		}
	}

	return nil
}

// mouseToDocumentPoint converts a mouse event (viewport-relative) to document coordinates.
// Returns false when the event falls outside the viewport area.
func (m *Model) mouseToDocumentPoint(msg tea.MouseMsg) (SelectionPoint, bool) {
	if m.viewport.Height <= 0 {
		return SelectionPoint{}, false
	}

	// Limit to viewport vertical bounds (viewport is rendered at the top of the layout)
	if msg.Y < 0 || msg.Y >= m.viewport.Height {
		return SelectionPoint{}, false
	}

	row := m.viewport.YOffset + msg.Y
	col := msg.X

	// Note: Do NOT adjust col here for left margin.
	// Each line may have different leading spaces (header has none, output has 2, etc.)
	// The applySelectionHighlight function will handle per-line indent adjustment.

	return SelectionPoint{Row: row, Col: col}, true
}

// beginSelection starts a new selection anchored at the given point.
func (m *Model) beginSelection(p SelectionPoint) {
	m.selectionState.Anchor = p
	m.selectionState.Active = p
	m.selectionState.Selecting = true
	m.selectionState.HasSelection = true
	m.normalizeSelection()
}

// updateSelection updates the active point while dragging.
func (m *Model) updateSelection(p SelectionPoint) {
	m.selectionState.Active = p
	m.selectionState.HasSelection = true
	m.normalizeSelection()
}

// endSelection finalizes the selection.
func (m *Model) endSelection(p SelectionPoint) {
	m.selectionState.Active = p
	m.selectionState.Selecting = false
	m.selectionState.HasSelection = true
	m.normalizeSelection()
}

// normalizeSelection computes ordered start/end from anchor/active.
func (m *Model) normalizeSelection() {
	start := m.selectionState.Anchor
	end := m.selectionState.Active

	if end.Row < start.Row || (end.Row == start.Row && end.Col < start.Col) {
		start, end = end, start
	}

	m.selectionState.Start = start
	m.selectionState.End = end
}

// scheduleAutoCopy schedules an auto-copy after AutoCopyDelay.
// Returns a tea.Cmd that will send an autoCopyMsg after the delay.
func (m *Model) scheduleAutoCopy() tea.Cmd {
	m.selectionState.AutoCopyID++
	copyID := m.selectionState.AutoCopyID
	return tea.Tick(AutoCopyDelay, func(t time.Time) tea.Msg {
		return autoCopyMsg{copyID: copyID}
	})
}

// handleAutoCopy processes the auto-copy message and copies selection to clipboard.
// It verifies the copyID matches to avoid copying stale selections.
func (m *Model) handleAutoCopy(msg autoCopyMsg) {
	m.logger.Debug("handleAutoCopy called: copyID=%d, stateID=%d, HasSelection=%v, Selecting=%v",
		msg.copyID, m.selectionState.AutoCopyID, m.selectionState.HasSelection, m.selectionState.Selecting)
	// Ignore if selection has changed (ID mismatch) or no longer valid
	if msg.copyID != m.selectionState.AutoCopyID || !m.selectionState.HasSelection || m.selectionState.Selecting {
		m.logger.Debug("handleAutoCopy: skipping due to state mismatch")
		return
	}
	// Skip if selection is empty (single click without drag)
	if m.isSelectionEmpty() {
		m.logger.Debug("handleAutoCopy: skipping empty selection")
		return
	}
	// Perform the copy
	m.logger.Debug("handleAutoCopy: calling copySelectionToClipboard")
	m.copySelectionToClipboard()
}

// isSelectionEmpty checks if the selection covers zero characters (e.g., single click)
func (m *Model) isSelectionEmpty() bool {
	start := m.selectionState.Start
	end := m.selectionState.End
	// Same point = empty selection
	return start.Row == end.Row && start.Col == end.Col
}

// applySelectionHighlight overlays inverse-video on selected cells within the viewport content.
// Optimized to only process lines within the visible viewport area.
func (m *Model) applySelectionHighlight(content string) string {
	if !m.selectionMode || !m.selectionState.HasSelection {
		return content
	}

	lines := strings.Split(content, "\n")
	startRow := m.selectionState.Start.Row
	endRow := m.selectionState.End.Row

	// Optimization: Only process lines within viewport bounds
	viewportStart := m.viewport.YOffset
	viewportEnd := viewportStart + m.viewport.Height
	if viewportEnd > len(lines) {
		viewportEnd = len(lines)
	}

	// Skip if selection is entirely outside viewport
	if endRow < viewportStart || startRow >= viewportEnd {
		return content
	}

	// Only process visible lines that are within selection
	processStart := startRow
	if processStart < viewportStart {
		processStart = viewportStart
	}
	processEnd := endRow
	if processEnd >= viewportEnd {
		processEnd = viewportEnd - 1
	}

	for i := processStart; i <= processEnd; i++ {
		if i < 0 || i >= len(lines) {
			continue
		}

		// Determine selection span for this line
		lineStart := 0
		lineEnd := int(1e9) // treat as infinity
		lineWidth := displayWidth(lines[i])

		switch {
		case startRow == endRow:
			lineStart = m.selectionState.Start.Col
			lineEnd = m.selectionState.End.Col + 1
		case i == startRow:
			lineStart = m.selectionState.Start.Col
			lineEnd = lineWidth // fully cover start line to its end
		case i == endRow:
			lineStart = 0
			lineEnd = m.selectionState.End.Col + 1
		}

		// Note: No indent adjustment needed here.
		// Mouse coordinates are now absolute screen positions (not content-relative),
		// so lineStart/lineEnd directly correspond to visual columns.

		// Clamp to visible line width
		if lineEnd > lineWidth {
			lineEnd = lineWidth
		}
		if lineEnd < lineStart {
			lineEnd = lineStart
		}

		lines[i] = highlightLine(lines[i], lineStart, lineEnd)
	}

	return strings.Join(lines, "\n")
}

// tabWidth calculates the display width of a tab character at a given column position.
// In terminals, tabs typically advance to the next 8-column boundary.
func tabWidth(col int) int {
	return 8 - (col % 8)
}

// runeDisplayWidth returns the display width of a rune at a given column position.
// This properly handles tabs (which expand to next 8-column boundary) and other special characters.
func runeDisplayWidth(r rune, col int) int {
	if r == '\t' {
		return tabWidth(col)
	}
	w := runewidth.RuneWidth(r)
	if w <= 0 {
		w = 1
	}
	return w
}

// highlightLine applies inverse video between [startCol, endCol) in display columns, preserving ANSI.
// It handles ANSI reset sequences (like \x1b[0m) by re-enabling inverse video after each reset
// to ensure the selection highlight is maintained across colored text.
// It also handles carriage return (\r) by resetting the column position to simulate terminal behavior.
// Tab characters are handled specially: only expanded to spaces when partially selected.
func highlightLine(line string, startCol, endCol int) string {
	if startCol >= endCol {
		return line
	}

	runes := []rune(line)
	var b strings.Builder
	col := 0
	inSel := false
	i := 0

	for i < len(runes) {
		// Preserve ANSI sequences as zero-width
		if runes[i] == '\x1b' {
			next := advanceANSI(runes, i)
			seq := string(runes[i:next])
			b.WriteString(seq)

			// If we're in selection and this is a reset sequence, re-enable inverse video
			// because reset sequences (like \x1b[0m) will clear all attributes including inverse
			if inSel && isANSIResetSequence(seq) {
				b.WriteString(ansi.CursorInverseOn)
			}

			i = next
			continue
		}

		r := runes[i]

		// Handle carriage return: reset column position to 0 (simulate terminal behavior)
		// This is important because PTY output may contain \r which moves cursor to line start
		if r == '\r' {
			// If we were in selection, close it before the \r
			if inSel {
				b.WriteString(ansi.CursorInverseOff)
				inSel = false
			}
			b.WriteRune(r)
			col = 0 // Reset column to beginning of line
			i++
			continue
		}

		// Handle Tab specially - NEVER expand tabs to spaces for display
		// Tab is treated as an atomic unit: either fully highlighted or not at all
		if r == '\t' {
			w := tabWidth(col)
			tabStart := col

			// Decide if tab should be highlighted:
			// - Tab is highlighted only if selection covers the START of the tab (tabStart >= startCol)
			// - If selection starts after tabStart (in the middle of tab's visual space),
			//   the tab is NOT highlighted because user intends to select content after the tab
			shouldHighlight := tabStart >= startCol && tabStart < endCol

			if shouldHighlight && !inSel {
				b.WriteString(ansi.CursorInverseOn)
				inSel = true
			} else if !shouldHighlight && inSel {
				b.WriteString(ansi.CursorInverseOff)
				inSel = false
			}

			b.WriteRune('\t') // Always output original tab character
			col += w
			i++
			continue
		}

		// Use column-aware width calculation for proper handling
		w := runeDisplayWidth(r, col)

		overlap := col < endCol && col+w > startCol
		if overlap && !inSel {
			b.WriteString(ansi.CursorInverseOn)
			inSel = true
		} else if !overlap && inSel {
			b.WriteString(ansi.CursorInverseOff)
			inSel = false
		}

		b.WriteRune(r)
		col += w
		i++
	}

	if inSel {
		b.WriteString(ansi.CursorInverseOff)
	}

	return b.String()
}

// isANSIResetSequence checks if an ANSI sequence is a "reset" that clears all attributes.
// Common reset sequences: \x1b[0m, \x1b[m, \x1b[00m
// These are SGR (Select Graphic Rendition) sequences that reset attributes to default.
func isANSIResetSequence(seq string) bool {
	if len(seq) < 3 {
		return false
	}
	// Must start with ESC [
	if seq[0] != '\x1b' || seq[1] != '[' {
		return false
	}
	// Must end with 'm' (SGR command)
	if seq[len(seq)-1] != 'm' {
		return false
	}
	// The content between [ and m should be empty or contain only 0s and ;
	// Examples: [m, [0m, [00m, [0;0m
	content := seq[2 : len(seq)-1]
	if content == "" || content == "0" || content == "00" {
		return true
	}
	// Check for patterns like "0;0" - all zeros and semicolons
	for _, c := range content {
		if c != '0' && c != ';' {
			return false
		}
	}
	return true
}

// leadingSpaceWidth computes visual width of leading spaces (ignoring ANSI).
func leadingSpaceWidth(line string) int {
	width := 0
	runes := []rune(line)
	i := 0
	for i < len(runes) {
		if runes[i] == '\x1b' {
			i = advanceANSI(runes, i)
			continue
		}

		if runes[i] == ' ' || runes[i] == '\t' {
			width += runewidth.RuneWidth(runes[i])
			i++
			continue
		}
		break
	}
	return width
}

// displayWidth returns visible width of a line (ANSI ignored, \r handled).
// This simulates terminal behavior where \r resets the column position.
// Tab characters are expanded to their proper display width (to next 8-column boundary).
func displayWidth(s string) int {
	clean := stripANSI(s)
	col := 0
	for _, r := range clean {
		if r == '\r' {
			col = 0
			continue
		}
		col += runeDisplayWidth(r, col)
	}
	return col
}

// sliceDisplay returns substring of s between startCol (inclusive) and endCol (exclusive) by display width.
// This handles \r by simulating terminal behavior: content after \r overwrites content before it.
// Tab characters are handled specially: if selection starts in the middle of a tab's visual space,
// the tab is skipped entirely (no spaces copied). Tabs are only included if selection starts at or before the tab.
func sliceDisplay(s string, startCol, endCol int) string {
	if endCol <= startCol {
		return ""
	}

	runes := []rune(stripANSI(s))

	// For \r handling: we need to track what actually gets displayed
	// Build a list of display segments, later ones overwrite earlier ones at same position
	type segment struct {
		col   int
		width int
		r     rune
	}
	segments := make([]segment, 0, len(runes))
	col := 0

	for _, r := range runes {
		if r == '\r' {
			col = 0
			continue
		}
		w := runeDisplayWidth(r, col)
		segments = append(segments, segment{col: col, width: w, r: r})
		col += w
	}

	// Now process segments in order, handling overwrites
	// Use a slice-based approach for efficiency
	maxCol := col
	if maxCol == 0 && len(segments) == 0 {
		return ""
	}

	// Limit maxCol to reasonable size for buffer allocation
	if maxCol > endCol {
		maxCol = endCol
	}
	if maxCol > 10000 {
		maxCol = 10000 // Safety limit
	}

	// Build display buffer
	type cellInfo struct {
		r         rune
		isFromTab bool
		tabStart  int
	}
	display := make([]cellInfo, maxCol)

	for _, seg := range segments {
		if seg.col >= maxCol {
			continue
		}
		if seg.r == '\t' {
			for j := 0; j < seg.width && seg.col+j < maxCol; j++ {
				display[seg.col+j] = cellInfo{r: ' ', isFromTab: true, tabStart: seg.col}
			}
		} else {
			display[seg.col] = cellInfo{r: seg.r, isFromTab: false}
			// Clear positions that this wide char overwrites
			for j := 1; j < seg.width && seg.col+j < maxCol; j++ {
				display[seg.col+j] = cellInfo{}
			}
		}
	}

	// Extract the requested range
	var b strings.Builder
	actualStart := startCol
	if actualStart < 0 {
		actualStart = 0
	}
	actualEnd := endCol
	if actualEnd > len(display) {
		actualEnd = len(display)
	}

	// Track which tabs to skip (selection starts in middle of tab)
	firstTabChecked := false
	skipFirstTab := false
	firstTabStart := -1

	for c := actualStart; c < actualEnd; c++ {
		cell := display[c]
		if cell.r == 0 {
			continue
		}

		if cell.isFromTab {
			if !firstTabChecked && cell.tabStart < startCol {
				// This is the first tab and selection starts in middle of it
				skipFirstTab = true
				firstTabStart = cell.tabStart
				firstTabChecked = true
			}
			if skipFirstTab && cell.tabStart == firstTabStart {
				continue
			}
			b.WriteRune(' ')
		} else {
			firstTabChecked = true // Non-tab character, no need to check further
			b.WriteRune(cell.r)
		}
	}

	return b.String()
}

// advanceANSI returns the index just after an ANSI escape sequence starting at idx.
func advanceANSI(runes []rune, idx int) int {
	if idx >= len(runes) {
		return idx
	}
	i := idx + 1 // skip ESC
	for i < len(runes) {
		r := runes[i]
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '\\' {
			i++
			break
		}
		i++
	}
	if i > len(runes) {
		i = len(runes)
	}
	return i
}

// extractSelectionText slices the last viewport content by selection range (plain text, no ANSI).
func (m *Model) extractSelectionText(content string) string {
	if !m.selectionState.HasSelection {
		return ""
	}
	lines := strings.Split(content, "\n")
	startRow := m.selectionState.Start.Row
	endRow := m.selectionState.End.Row
	m.logger.Debug("extractSelectionText: startRow=%d, endRow=%d, totalLines=%d", startRow, endRow, len(lines))
	if startRow >= len(lines) {
		return ""
	}
	if endRow >= len(lines) {
		endRow = len(lines) - 1
	}

	var parts []string
	for i := startRow; i <= endRow; i++ {
		line := lines[i]

		lineStart := 0
		lineEnd := int(1e9)
		switch {
		case startRow == endRow:
			lineStart = m.selectionState.Start.Col
			lineEnd = m.selectionState.End.Col + 1
		case i == startRow:
			lineStart = m.selectionState.Start.Col
		case i == endRow:
			lineEnd = m.selectionState.End.Col + 1
		}

		// Note: No indent adjustment needed - mouse coordinates are absolute screen positions

		m.logger.Debug("extractSelectionText: line %d, lineStart=%d, lineEnd=%d, lineLen=%d", i, lineStart, lineEnd, len(line))
		piece := sliceDisplay(line, lineStart, lineEnd)
		parts = append(parts, piece)
	}

	return strings.Join(parts, "\n")
}

// copySelectionToClipboard sends selected text to system clipboard using multiple methods:
// 1. OSC52 via bubbletea's render pipeline (for nested terminal emulators)
// 2. OSC52 directly to /dev/tty (for standard terminals)
// 3. Local clipboard commands (pbcopy, xclip, etc.)
func (m *Model) copySelectionToClipboard() {
	m.logger.Debug("copySelectionToClipboard: start")
	if !m.selectionState.HasSelection {
		m.setNotification("No selection to copy", "error")
		return
	}

	// Skip silently if selection is empty (single click)
	if m.isSelectionEmpty() {
		return
	}

	m.logger.Debug("copySelectionToClipboard: extracting text, viewportContent len=%d", len(m.lastViewportContent))
	text := m.extractSelectionText(m.lastViewportContent)
	m.logger.Debug("copySelectionToClipboard: extracted text len=%d", len(text))
	if text == "" {
		// Selection covers only whitespace or ANSI codes - skip silently
		return
	}

	isTmux := os.Getenv("TMUX") != ""

	// Method 1: Build OSC52 sequence to send via render pipeline
	// This ensures the sequence goes through bubbletea's stdout, which may be
	// necessary for nested terminal emulators to intercept it
	osc52Seq, truncated := terminal.BuildOSC52Sequence(text, isTmux, terminal.MaxCopyBytes)
	m.pendingOSC52 = osc52Seq
	m.logger.Debug("copySelectionToClipboard: queued OSC52 via render pipeline (%d bytes)", len(osc52Seq))

	// Method 2: Also try direct methods (tty/stdout + local commands) as fallback
	// These run in parallel - if either succeeds, the copy works
	go func() {
		_, _, err := terminal.CopyToClipboard(text, isTmux, terminal.MaxCopyBytes)
		if err != nil {
			m.logger.Debug("copySelectionToClipboard: direct copy methods failed: %v", err)
		} else {
			m.logger.Debug("copySelectionToClipboard: direct copy methods succeeded")
		}
	}()

	copied := len([]byte(text))
	if truncated {
		copied = terminal.MaxCopyBytes
	}
	msg := fmt.Sprintf("Copied %d chars, %d bytes%s", len([]rune(text)), copied, map[bool]string{true: " (truncated)"}[truncated])
	m.setNotification(msg, "success")

	// Clear selection after copy
	m.selectionMode = false
	m.selectionState = SelectionState{}
	m.updateViewport()
}

// handleKeyMsg handles keyboard events
func (m *Model) handleKeyMsg(msg tea.KeyMsg) tea.Cmd {
	// Full-screen mode: forward all keys to PTY except exit shortcuts
	if m.interactiveMode == InteractiveModeFullScreen {
		return m.handleFullScreenKeyMsg(msg)
	}

	// REPL mode: forward all keys to PTY (Direct IO)
	// CRITICAL: Always forward keys in REPL mode, regardless of currentBlock state
	if m.interactiveMode == InteractiveModeREPL {
		return m.handleREPLKeyMsg(msg)
	}

	// Running command mode: forward keys to PTY for interactive prompts (like tuxai chat Y/n)
	// This handles the case where a command is running but not yet detected as REPL
	// (e.g., command_not_found_handle triggering tuxai chat)
	if m.useCommandTracker && m.commandTracker.IsRunning() && m.currentBlock != nil {
		return m.handleRunningCommandKeyMsg(msg)
	}

	// MCP Editor mode: handle all keys in MCP editor
	if m.mcpEditor != nil && m.mcpEditor.IsVisible() {
		return m.handleMCPEditorKeyMsg(msg)
	}

	// SubAgents Editor mode: handle all keys in SubAgents editor
	if m.subagentsEditor != nil && m.subagentsEditor.IsVisible() {
		return m.handleSubagentsEditorKeyMsg(msg)
	}

	// SubAgents Config Page mode: handle all keys in SubAgents config page
	if m.subagentsConfigPage != nil && m.subagentsConfigPage.IsVisible() {
		return m.handleSubagentsConfigPageKeyMsg(msg)
	}

	// LLM Config Page mode: handle all keys in LLM config page
	if m.llmConfigPage != nil && m.llmConfigPage.IsVisible() {
		return m.handleLLMConfigPageKeyMsg(msg)
	}

	// Config page mode: handle all keys in config page
	if m.configPage != nil && m.configPage.IsVisible() {
		return m.handleConfigPageKeyMsg(msg)
	}

	// Selection mode shortcuts
	if m.selectionState.HasSelection {
		switch msg.String() {
		case "ctrl+c":
			// Ctrl+C copies selection (manual copy, in addition to auto-copy)
			m.copySelectionToClipboard()
			return nil
		case "esc":
			// Esc clears selection
			m.selectionMode = false
			m.selectionState = SelectionState{}
			m.updateViewport()
			return nil
		}
	}

	// Global hotkeys
	switch msg.String() {
	case "ctrl+shift+m":
		// Toggle mouse capture mode for nested terminal compatibility
		m.mouseEnabled = !m.mouseEnabled
		if m.mouseEnabled {
			m.setNotification("Mouse capture enabled (scroll works, selection is in-app)", "success")
			return func() tea.Msg { return tea.EnableMouseCellMotion() }
		}
		m.setNotification("Mouse capture disabled (outer terminal selection enabled, use keyboard to scroll)", "success")
		return func() tea.Msg { return tea.DisableMouse() }

	case "ctrl+d":
		// Ctrl+D behavior depends on state:
		// - If agent is processing: cancel task first (don't exit)
		// - If confirmation dialog is active: deny and close
		// - Otherwise: quit the application
		if m.isAgentProcessing {
			m.cancelAgentTask()
			return nil
		}
		if m.confirmationDialog != nil && m.confirmationDialog.IsActive() {
			m.handleConfirmationResponse(ConfirmationStateDenied)
			return nil
		}
		if m.sandboxConfirmDialog != nil && m.sandboxConfirmDialog.IsActive() {
			m.handleSandboxConfirmResponse(sandbox.ActionCancel)
			return nil
		}
		// No active task, safe to quit
		m.Cleanup()
		return tea.Quit

	case "esc":
		// Esc cancels agent task or closes confirmation dialog
		if m.isAgentProcessing {
			m.cancelAgentTask()
			return nil
		}
		if m.confirmationDialog != nil && m.confirmationDialog.IsActive() {
			m.handleConfirmationResponse(ConfirmationStateDenied)
			return nil
		}
		if m.sandboxConfirmDialog != nil && m.sandboxConfirmDialog.IsActive() {
			m.handleSandboxConfirmResponse(sandbox.ActionCancel)
			return nil
		}
		return nil

	case "ctrl+c":
		// Ctrl+C without selection: no-op (reserved for copy)
		// Note: Ctrl+C does NOT reject confirmation dialog - use Esc or N instead
		return nil

	case "ctrl+e":
		// Toggle expand/collapse for ALL collapsible blocks at once
		m.toggleSelectedCollapsibleBlock()
		return nil

	case "ctrl+a":
		// Toggle agent mode (only if not in interactive mode AND input is empty)
		// When input has content, let ctrl+a go to textarea for "go to line start"
		if m.interactiveMode == InteractiveModeNone {
			if m.input.Value() == "" {
				// Input is empty, toggle agent mode
				m.agentMode = !m.agentMode
				if m.agentMode {
					m.input.Placeholder = "# "
					m.currentPrompt = "# "
					m.logger.Info("Agent mode enabled")
				} else {
					m.input.Placeholder = "$ "
					m.currentPrompt = "$ "
					m.logger.Info("Agent mode disabled")
				}
			}
			// Always let ctrl+a pass through to textarea for cursor movement
			// (when input has content, cursor moves to line start)
		}
		return nil

	case "ctrl+s":
		// Optional: Ctrl+S now just clears selection
		m.selectionMode = false
		m.selectionState = SelectionState{}
		m.updateViewport()
		m.logger.Info("Selection cleared")
		return nil

	case "ctrl+up", "ctrl+k":
		m.viewport.ScrollUp(1)
		return nil

	case "ctrl+down", "ctrl+j":
		m.viewport.ScrollDown(1)
		return nil

	case "pgup", "ctrl+b":
		m.viewport.PageUp()
		return nil

	case "pgdown", "ctrl+f":
		m.viewport.PageDown()
		return nil

	case "home", "ctrl+home":
		m.viewport.GotoTop()
		return nil

	case "end", "ctrl+end":
		m.viewport.GotoBottom()
		return nil

	case "up":
		// Navigate to previous command in history
		return m.handleHistoryUp()

	case "down":
		// Navigate to next command in history
		return m.handleHistoryDown()

	case "tab":
		// Trigger shell completion
		return m.handleTabCompletion()

	case "enter":
		return m.handleEnterKey()
	}

	return nil
}

// handleFullScreenKeyMsg handles keyboard events in full-screen mode
func (m *Model) handleFullScreenKeyMsg(msg tea.KeyMsg) tea.Cmd {
	keyStr := msg.String()

	// Filter out OSC (Operating System Command) responses from terminal
	// When vim sends OSC queries (like \x1b]10;?\a for foreground color),
	// the terminal responds with OSC sequences that bubbletea parses as key events.
	// These responses look like "]10;rgb:xxxx/xxxx/xxxx" or "]11;rgb:xxxx/xxxx/xxxx"
	// We should NOT forward these to the full-screen program as they are terminal responses.
	if isOSCResponse(keyStr) {
		return nil
	}

	// Forward all keys to PTY (including ESC)
	var data []byte
	switch keyStr {
	case "esc":
		data = []byte{27} // ESC
	case "ctrl+c":
		data = []byte{3} // ETX
	case "ctrl+d":
		data = []byte{4} // EOT
	case "ctrl+z":
		data = []byte{26} // SUB (suspend)
	case "ctrl+l":
		data = []byte{12} // FF (clear screen)
	case "ctrl+u":
		data = []byte{21} // NAK (kill line)
	case "ctrl+w":
		data = []byte{23} // ETB (kill word)
	case "enter":
		data = []byte{'\r'}
	case "tab":
		data = []byte{'\t'}
	case "backspace":
		data = []byte{127}
	case "delete":
		data = ansi.KeyDelete
	case "up":
		data = ansi.KeyUp
	case "down":
		data = ansi.KeyDown
	case "right":
		data = ansi.KeyRight
	case "left":
		data = ansi.KeyLeft
	case "home":
		data = ansi.KeyHome
	case "end":
		data = ansi.KeyEnd
	case "pgup":
		data = ansi.KeyPageUp
	case "pgdown":
		data = ansi.KeyPageDown
	case "insert":
		data = ansi.KeyInsert
	case "f1":
		data = ansi.KeyF1
	case "f2":
		data = ansi.KeyF2
	case "f3":
		data = ansi.KeyF3
	case "f4":
		data = ansi.KeyF4
	case "f5":
		data = ansi.KeyF5
	case "f6":
		data = ansi.KeyF6
	case "f7":
		data = ansi.KeyF7
	case "f8":
		data = ansi.KeyF8
	case "f9":
		data = ansi.KeyF9
	case "f10":
		data = ansi.KeyF10
	case "f11":
		data = ansi.KeyF11
	case "f12":
		data = ansi.KeyF12
	default:
		// For regular characters and other keys
		if len(msg.Runes) > 0 {
			data = []byte(string(msg.Runes))
		} else if len(keyStr) == 1 {
			data = []byte(keyStr)
		}
	}

	if len(data) > 0 {
		_, err := m.pty.File.Write(data)
		if err != nil {
			m.logger.Error("Failed to write to PTY in full-screen mode: %v", err)
		}
	}

	return nil
}

// isOSCResponse checks if the key string looks like an OSC (Operating System Command) response
// from the terminal. These are responses to queries like:
// - \x1b]10;?\a (query foreground color) -> response: \x1b]10;rgb:xxxx/xxxx/xxxx\x1b\\
// - \x1b]11;?\a (query background color) -> response: \x1b]11;rgb:xxxx/xxxx/xxxx\x1b\\
// - \x1b]4;N;?\a (query color N) -> response: \x1b]4;N;rgb:xxxx/xxxx/xxxx\x1b\\
// When bubbletea parses these, they may appear as key strings containing patterns like:
// "]10;rgb:", "]11;rgb:", "rgb:", "ffff/", etc.
func isOSCResponse(keyStr string) bool {
	// Check for common OSC response patterns
	// These patterns indicate terminal color query responses
	if strings.Contains(keyStr, "rgb:") {
		return true
	}
	if strings.Contains(keyStr, ";rgb") {
		return true
	}
	// Pattern like "ffff/ffff/ffff" (hex color values)
	if strings.Contains(keyStr, "/") && len(keyStr) > 4 {
		// Check if it looks like a color value (contains hex-like patterns)
		parts := strings.Split(keyStr, "/")
		if len(parts) >= 2 {
			isHexLike := true
			for _, part := range parts {
				// Check if part looks like hex (contains only hex chars)
				cleaned := strings.TrimLeft(part, "0123456789abcdefABCDEF;:]")
				if len(cleaned) > len(part)/2 {
					isHexLike = false
					break
				}
			}
			if isHexLike {
				return true
			}
		}
	}
	// Check for OSC sequence start that wasn't fully parsed
	if strings.HasPrefix(keyStr, "]") && (strings.Contains(keyStr, ";") || strings.Contains(keyStr, ":")) {
		return true
	}
	return false
}

// handleREPLKeyMsg handles keyboard events in REPL mode (Direct IO)
// Keys are forwarded directly to PTY, except for special exit sequences
func (m *Model) handleREPLKeyMsg(msg tea.KeyMsg) tea.Cmd {
	keyStr := msg.String()

	// Special handling for Ctrl+C and Ctrl+D
	switch keyStr {
	case "ctrl+c":
		// Send Ctrl+C to PTY to interrupt current operation
		_, err := m.pty.File.Write([]byte{3}) // ASCII ETX
		if err != nil {
			m.logger.Error("Failed to send Ctrl+C to PTY: %v", err)
		}
		return nil

	case "ctrl+d":
		// Send Ctrl+D (EOF) to PTY - this typically exits the REPL
		_, err := m.pty.File.Write([]byte{4}) // ASCII EOT
		if err != nil {
			m.logger.Error("Failed to send Ctrl+D to PTY: %v", err)
		}
		m.logger.Debug("Sent Ctrl+D to REPL")
		return nil
	}

	// Forward all other keys directly to PTY (same as full-screen mode)
	var data []byte
	switch keyStr {
	case "esc":
		data = []byte{27}
	case "ctrl+z":
		data = []byte{26}
	case "ctrl+l":
		data = []byte{12}
	case "ctrl+u":
		data = []byte{21}
	case "ctrl+w":
		data = []byte{23}
	case "enter":
		data = []byte{'\r'}
	case "tab":
		data = []byte{'\t'}
	case "backspace":
		data = []byte{127}
	case "delete":
		data = ansi.KeyDelete
	case "up":
		data = ansi.KeyUp
	case "down":
		data = ansi.KeyDown
	case "right":
		data = ansi.KeyRight
	case "left":
		data = ansi.KeyLeft
	case "home":
		data = ansi.KeyHome
	case "end":
		data = ansi.KeyEnd
	case "pgup":
		data = ansi.KeyPageUp
	case "pgdown":
		data = ansi.KeyPageDown
	default:
		// For regular characters
		if len(msg.Runes) > 0 {
			data = []byte(string(msg.Runes))
		} else if len(keyStr) == 1 {
			data = []byte(keyStr)
		}
	}

	if len(data) > 0 {
		_, err := m.pty.File.Write(data)
		if err != nil {
			m.logger.Error("Failed to write to PTY in REPL mode: %v", err)
		}
	}

	return nil
}

// handleRunningCommandKeyMsg handles keyboard events when a command is running
// This is used for interactive prompts (like tuxai chat Y/n) that appear during command execution
// before the command is detected as REPL mode
func (m *Model) handleRunningCommandKeyMsg(msg tea.KeyMsg) tea.Cmd {
	keyStr := msg.String()

	// Special handling for Ctrl+C - interrupt the running command
	if keyStr == "ctrl+c" {
		_, err := m.pty.File.Write([]byte{3}) // ASCII ETX
		if err != nil {
			m.logger.Error("Failed to send Ctrl+C to PTY: %v", err)
		}
		m.logger.Debug("Sent Ctrl+C to running command")
		return nil
	}

	// Forward other keys to PTY for interactive prompts
	var data []byte
	switch keyStr {
	case "enter":
		data = []byte{'\r'}
	case "backspace":
		data = []byte{127}
	case "tab":
		data = []byte{'\t'}
	case "up":
		data = ansi.KeyUp
	case "down":
		data = ansi.KeyDown
	case "left":
		data = ansi.KeyLeft
	case "right":
		data = ansi.KeyRight
	case "home":
		data = ansi.KeyHome
	case "end":
		data = ansi.KeyEnd
	case "delete":
		data = ansi.KeyDelete
	case "esc":
		data = []byte{27}
	case "ctrl+d":
		data = []byte{4} // ASCII EOT
	case "ctrl+u":
		data = []byte{21} // Kill line
	case "ctrl+w":
		data = []byte{23} // Kill word
	case "ctrl+l":
		data = []byte{12} // Clear screen
	default:
		// For regular characters (Y/n responses, etc.)
		if len(msg.Runes) > 0 {
			data = []byte(string(msg.Runes))
		} else if len(keyStr) == 1 {
			data = []byte(keyStr)
		}
	}

	if len(data) > 0 {
		_, err := m.pty.File.Write(data)
		if err != nil {
			m.logger.Error("Failed to write to PTY for running command: %v", err)
		}
		m.logger.Debug("Forwarded key to running command: %q", keyStr)
	}

	return nil
}

// handleEnterKey handles the Enter key press
func (m *Model) handleEnterKey() tea.Cmd {
	input := m.input.Value()

	// Normal command/agent mode processing
	input = strings.TrimSpace(input)

	// Empty input, just reset
	if input == "" {
		m.input.Reset()
		m.resetHistoryNavigation()
		return nil
	}

	m.logger.Debug("handleEnterKey: input=%q, agentMode=%v", input, m.agentMode)

	// Check for slash commands first
	if strings.HasPrefix(input, "/") {
		return m.handleSlashCommand(input)
	}

	// Check if it's an agent mode input or starts with #
	isAgentInput := m.agentMode || strings.HasPrefix(input, "#")

	if isAgentInput {
		// Remove # prefix if present
		if strings.HasPrefix(input, "#") {
			input = strings.TrimPrefix(input, "#")
			input = strings.TrimSpace(input)
		}

		if input == "" {
			m.input.Reset()
			m.resetHistoryNavigation()
			return nil
		}

		// Check if there's an unfinished agent task
		if m.hasUnfinishedAgentTask() {
			m.logger.Warn("Cannot submit new agent request: unfinished task exists")
			// Create an info block to notify user
			infoBlock := NewInfoBlock(m.nextBlockID, "⚠️ There is an unfinished task. Please wait for it to complete before submitting a new request.")
			m.nextBlockID++
			m.blocks = append(m.blocks, infoBlock)
			m.updateViewportWithForceBottom(true) // Force scroll to bottom on input submit
			m.input.Reset()
			m.resetHistoryNavigation()
			return nil
		}

		m.logger.Info("Agent request: %q", input)

		// Create agent block
		block := NewAgentBlock(m.nextBlockID, input)
		m.nextBlockID++
		m.blocks = append(m.blocks, block)
		m.currentBlock = block

		// Trim blocks if exceeds max
		if len(m.blocks) > m.maxBlocks {
			m.blocks = m.blocks[len(m.blocks)-m.maxBlocks:]
		}

		m.updateViewportWithForceBottom(true) // Force scroll to bottom on input submit
		m.input.Reset()
		m.resetHistoryNavigation()

		// Send message to agent asynchronously
		if m.mockMode {
			m.logger.Debug("Using mock agent")
			// Use mock agent for UI testing
			m.isAgentProcessing = true
			m.updateSizes() // Update viewport size for agent processing mode
			return SendMockAgentMessage(input, block)
		} else if m.agent != nil {
			m.logger.Debug("Sending to SmartOpsAgent with streaming")
			// Create cancellable context for this agent task
			// Include the current working directory from PTY
			m.updateCurrentWorkDir()
			ctx := context.Background()
			if m.currentWorkDir != "" {
				ctx = context.WithValue(ctx, tools.ContextKeyWorkDir, m.currentWorkDir)
				m.logger.Debug("Agent context work_dir: %s", m.currentWorkDir)
			}
			m.agentCtx, m.agentCancel = context.WithCancel(ctx)
			m.isAgentProcessing = true
			m.updateSizes() // Update viewport size for agent processing mode
			// Create progress channel for streaming updates
			m.agentProgressChan = make(chan tea.Msg, 100)
			// Start both the streaming agent call and the progress listener
			return tea.Batch(
				SendAgentMessageStreamWithContext(m.agent, input, m.agentProgressChan, m.agentCtx),
				StartAgentStreamListener(m.agentProgressChan),
			)
		} else {
			m.logger.Warn("Agent not initialized")
			block.SetOutput("! Agent not initialized")
			block.MarkError()
			m.updateViewportWithForceBottom(true) // Force scroll to bottom on input submit
			return nil
		}
	} else {
		// Command mode
		// Check if command is complete using validator
		if !m.inputValidator.IsCommandComplete(input) {
			// Command is incomplete, insert newline manually
			// (textarea's Enter key is disabled, so we handle it here)
			m.logger.Debug("Command incomplete, inserting newline: %q", input)
			m.input.InsertString("\n")
			return nil
		}

		// Intercept 'exit' command to quit the application gracefully
		// This prevents bash from exiting while the TUI remains running
		trimmedInput := strings.TrimSpace(input)
		if trimmedInput == "exit" || strings.HasPrefix(trimmedInput, "exit ") {
			m.logger.Info("Exit command detected, quitting application")
			m.input.Reset()
			m.Cleanup()
			return tea.Quit
		}

		m.logger.Info("Executing command: %q", input)

		// Add command to history (avoid duplicates of the last command)
		m.addToHistory(input)

		// Create command block
		block := NewCommandBlock(m.nextBlockID, m.currentPrompt, input)
		m.nextBlockID++
		m.blocks = append(m.blocks, block)
		m.currentBlock = block

		// NOTE: Interactive mode detection is now fully dynamic
		// Full-screen mode is detected from ANSI sequences in output
		// REPL mode is detected via command tracker when command runs longer than threshold

		// Trim blocks if exceeds max
		if len(m.blocks) > m.maxBlocks {
			m.blocks = m.blocks[len(m.blocks)-m.maxBlocks:]
		}

		m.updateViewportWithForceBottom(true) // Force scroll to bottom on input submit
		m.input.Reset()
		m.resetHistoryNavigation()

		// Reset the detector for output scanning
		m.interactiveDetector.ResetScan()

		// Mark command as pending (waiting for preexec signal)
		if m.useCommandTracker {
			m.commandTracker.MarkPending()
		}

		// NOTE: We no longer use emulator mode for regular commands
		// Emulator mode is only used for REPL/full-screen modes
		// This preserves ANSI color codes in command output
		m.emulatorMode = true
		// Reset terminal emulator for this command
		if m.pty != nil && m.pty.Emulator != nil {
			m.pty.Emulator.Reset()
		}
		// Reset command output buffer
		m.commandOutputBuffer.Reset()
		// Send command to PTY (shell will trigger preexec hook if tracker enabled)
		_, err := m.pty.File.Write([]byte(input + "\r"))
		if err != nil {
			block.SetOutput(fmt.Sprintf("Error: %v", err))
			block.MarkError()
			m.currentBlock = nil
			m.interactiveMode = InteractiveModeNone
			if m.useCommandTracker {
				m.commandTracker.Reset()
			}
			m.updateViewport()
		}

		return nil
	}
}

// handleSlashCommand handles slash commands like /new, /history, /help
func (m *Model) handleSlashCommand(input string) tea.Cmd {
	m.input.Reset()
	m.resetHistoryNavigation()
	m.addToHistory(input)

	// Parse command
	parts := strings.Fields(input)
	if len(parts) == 0 {
		return nil
	}

	cmd := strings.ToLower(parts[0])
	args := parts[1:]
	m.logger.Debug("Slash command: %s, args: %v", cmd, args)

	switch {
	case MatchCommand(cmd, CmdNew):
		m.newSession()
		return nil

	case MatchCommand(cmd, CmdHistory):
		m.showHistoryView()
		return nil

	case MatchCommand(cmd, CmdExport):
		m.handleExportCommand(args)
		return nil

	case MatchCommand(cmd, CmdHelp):
		m.showSlashCommandHelp()
		return nil

	case MatchCommand(cmd, CmdClear):
		// Clear screen (keep session)
		m.blocks = m.blocks[:0]
		m.updateViewportWithForceBottom(true) // Force scroll to bottom on input submit
		return nil

	case MatchCommand(cmd, CmdMCP):
		m.handleMCPCommand(args)
		return nil

	case MatchCommand(cmd, CmdSubagents):
		m.handleSubagentsCommand(args)
		return nil

	case MatchCommand(cmd, CmdSkills):
		m.handleSkillsCommand(args)
		return nil

	case MatchCommand(cmd, CmdLLM):
		m.handleLLMCommand(args)
		return nil

	case MatchCommand(cmd, CmdMemory):
		m.handleMemoryCommand(args)
		return nil

	case MatchCommand(cmd, CmdExit):
		// Exit the application gracefully
		m.logger.Info("Exit command via slash command")
		m.input.Reset()
		m.Cleanup()
		return tea.Quit

	default:
		// Unknown command
		infoBlock := NewInfoBlock(m.nextBlockID, fmt.Sprintf("Unknown command: %s\nType %s for available commands", cmd, CmdHelp))
		m.nextBlockID++
		m.blocks = append(m.blocks, infoBlock)
		m.updateViewportWithForceBottom(true) // Force scroll to bottom on input submit
		return nil
	}
}

// showHistoryView displays the session history view
func (m *Model) showHistoryView() {
	if m.sessionManager == nil {
		infoBlock := NewInfoBlock(m.nextBlockID, "Session manager not available")
		m.nextBlockID++
		m.blocks = append(m.blocks, infoBlock)
		m.updateViewportWithForceBottom(true) // Force scroll to bottom on input submit
		return
	}

	sessions := m.sessionManager.ListSessions()
	currentID := m.sessionManager.GetCurrentSessionID()
	m.historyView.SetSize(m.width, m.height-4)
	m.historyView.Show(sessions, currentID)
	m.updateViewportWithForceBottom(true) // Force scroll to bottom on input submit
}

// showSlashCommandHelp displays help for slash commands
func (m *Model) showSlashCommandHelp() {
	helpText := GenerateHelpText()
	infoBlock := NewInfoBlock(m.nextBlockID, helpText)
	m.nextBlockID++
	m.blocks = append(m.blocks, infoBlock)
	m.updateViewportWithForceBottom(true) // Force scroll to bottom on input submit
}

// handleExportCommand handles the /export command.
// Usage: /export [session] [format] [path]
//   - session: Session index (1,2,3...) or ID (default: current session)
//   - format: "md" or "json" (default: md)
//   - path: Output file path (default: auto-generated)
//
// Examples:
//
//	/export                          - Export current session as markdown
//	/export 1                        - Export most recent session (use /history to see index)
//	/export 2 json                   - Export 2nd session as JSON
//	/export 1 md /tmp/out.md         - Export to specific path
func (m *Model) handleExportCommand(args []string) {
	if m.sessionManager == nil {
		infoBlock := NewInfoBlock(m.nextBlockID, "Session manager not available")
		m.nextBlockID++
		m.blocks = append(m.blocks, infoBlock)
		m.updateViewportWithForceBottom(true)
		return
	}

	// Save current session before export to ensure latest content
	m.saveSession()

	// Default values
	var sessionID string
	var format session.ExportFormat = session.ExportFormatMarkdown
	var outputPath string

	// Parse positional arguments: [session] [format] [path]
	argIndex := 0

	// First arg: session (index number or ID)
	if argIndex < len(args) {
		arg := args[argIndex]
		// Check if it's a format specifier (skip session)
		if arg == "json" || arg == "md" || arg == "markdown" {
			// No session specified, this is format
		} else if arg != "" && arg != `""` {
			// Check if it's a number (index)
			if idx, err := strconv.Atoi(arg); err == nil && idx > 0 {
				// It's an index number, convert to session ID
				sessionID = m.sessionManager.GetSessionIDByIndex(idx)
				if sessionID == "" {
					infoBlock := NewInfoBlock(m.nextBlockID, fmt.Sprintf("Invalid session index: %d (use /history to see available sessions)", idx))
					m.nextBlockID++
					m.blocks = append(m.blocks, infoBlock)
					m.updateViewportWithForceBottom(true)
					return
				}
			} else {
				// Assume it's a session ID
				sessionID = arg
			}
			argIndex++
		} else {
			argIndex++ // skip empty arg
		}
	}

	// Second arg: format
	if argIndex < len(args) {
		arg := args[argIndex]
		if arg == "json" {
			format = session.ExportFormatJSON
			argIndex++
		} else if arg == "md" || arg == "markdown" {
			format = session.ExportFormatMarkdown
			argIndex++
		}
	}

	// Third arg: path
	if argIndex < len(args) {
		outputPath = args[argIndex]
	}

	// Perform export
	exportedPath, err := m.sessionManager.ExportSession(sessionID, outputPath, format)
	if err != nil {
		infoBlock := NewInfoBlock(m.nextBlockID, fmt.Sprintf("Export failed: %v", err))
		m.nextBlockID++
		m.blocks = append(m.blocks, infoBlock)
		m.updateViewportWithForceBottom(true)
		return
	}

	// Show success message
	var msg string
	if sessionID == "" {
		msg = fmt.Sprintf("Current session exported to:\n%s", exportedPath)
	} else {
		msg = fmt.Sprintf("Session exported to:\n%s", exportedPath)
	}
	infoBlock := NewInfoBlock(m.nextBlockID, msg)
	m.nextBlockID++
	m.blocks = append(m.blocks, infoBlock)
	m.updateViewportWithForceBottom(true)
}

// addToHistory adds a command to the history
func (m *Model) addToHistory(cmd string) {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return
	}

	// Avoid adding duplicate of the last command
	if len(m.commandHistory) > 0 && m.commandHistory[len(m.commandHistory)-1] == cmd {
		return
	}

	m.commandHistory = append(m.commandHistory, cmd)

	// Trim history if it exceeds max size
	if len(m.commandHistory) > m.maxHistorySize {
		m.commandHistory = m.commandHistory[len(m.commandHistory)-m.maxHistorySize:]
	}

	m.logger.Debug("Added to history: %q (total: %d)", cmd, len(m.commandHistory))
}

// resetHistoryNavigation resets the history navigation state
func (m *Model) resetHistoryNavigation() {
	m.historyIndex = -1
	m.historyTempInput = ""
}

// handleHistoryUp navigates to the previous command in history
func (m *Model) handleHistoryUp() tea.Cmd {
	if len(m.commandHistory) == 0 {
		return nil
	}

	// Save current input if starting to browse history
	if m.historyIndex == -1 {
		m.historyTempInput = m.input.Value()
		m.historyIndex = len(m.commandHistory) - 1
	} else if m.historyIndex > 0 {
		m.historyIndex--
	} else {
		// Already at the oldest command
		return nil
	}

	// Set the input to the history command
	m.input.SetValue(m.commandHistory[m.historyIndex])
	// Move cursor to end of line
	m.input.CursorEnd()

	m.logger.Debug("History up: index=%d, cmd=%q", m.historyIndex, m.commandHistory[m.historyIndex])
	return nil
}

// handleHistoryDown navigates to the next command in history
func (m *Model) handleHistoryDown() tea.Cmd {
	if m.historyIndex == -1 {
		// Not browsing history
		return nil
	}

	if m.historyIndex < len(m.commandHistory)-1 {
		m.historyIndex++
		m.input.SetValue(m.commandHistory[m.historyIndex])
	} else {
		// Return to the original input
		m.historyIndex = -1
		m.input.SetValue(m.historyTempInput)
		m.historyTempInput = ""
	}

	// Move cursor to end of line
	m.input.CursorEnd()

	if m.historyIndex >= 0 {
		m.logger.Debug("History down: index=%d, cmd=%q", m.historyIndex, m.commandHistory[m.historyIndex])
	} else {
		m.logger.Debug("History down: returned to original input")
	}
	return nil
}

// handleTabCompletion handles Tab key for command completion
func (m *Model) handleTabCompletion() tea.Cmd {
	input := m.input.Value()
	if input == "" {
		return nil
	}

	m.logger.Debug("Tab completion requested for: %q", input)

	// Check if this is a slash command - use our own completion
	if strings.HasPrefix(input, "/") {
		return m.handleSlashCommandCompletion(input)
	}

	// Use shell's built-in completion by sending the input + tab to PTY
	// We need to:
	// 1. Send the current input to PTY
	// 2. Send Tab character
	// 3. Capture the completion result

	// For now, use a simpler approach: use compgen for file/command completion
	// This runs in background and updates input when complete
	return m.requestShellCompletion(input)
}

// handleSlashCommandCompletion handles tab completion for slash commands
func (m *Model) handleSlashCommandCompletion(input string) tea.Cmd {
	completions := GetSlashCommandCompletions(input)

	if len(completions) == 0 {
		return nil
	}

	if len(completions) == 1 {
		// Single completion - apply it directly
		m.input.SetValue(completions[0] + " ")
		m.input.CursorEnd()
		return nil
	}

	// Multiple completions - find common prefix and show options
	commonPrefix := findCommonPrefix(completions)
	if commonPrefix != "" && len(commonPrefix) > len(input) {
		m.input.SetValue(commonPrefix)
		m.input.CursorEnd()
	}

	// Show completions in an info block
	var sb strings.Builder
	sb.WriteString("Available commands:\n")
	for _, c := range completions {
		help := GetSlashCommandHelp(c)
		if help != "" {
			sb.WriteString(fmt.Sprintf("  %s - %s\n", c, help))
		} else {
			sb.WriteString(fmt.Sprintf("  %s\n", c))
		}
	}
	m.showInfoBlock(sb.String())

	return nil
}

// requestShellCompletion requests completion from the shell
func (m *Model) requestShellCompletion(partial string) tea.Cmd {
	return func() tea.Msg {
		// Use compgen for basic completion
		// -f for files, -c for commands, -d for directories
		completions := m.getCompletions(partial)
		return CompletionResultMsg{
			Partial:     partial,
			Completions: completions,
		}
	}
}

// CompletionResultMsg is sent when completion results are ready
type CompletionResultMsg struct {
	Partial     string
	Completions []string
}

// getCompletions gets completions for a partial input
func (m *Model) getCompletions(partial string) []string {
	// Parse the input to find what we're completing
	parts := strings.Fields(partial)
	if len(parts) == 0 {
		return nil
	}

	// Check if we're completing a command (first word) or an argument
	isCommand := len(parts) == 1 && !strings.HasSuffix(partial, " ")

	var completions []string

	if isCommand {
		// Complete command names
		completions = m.getCommandCompletions(parts[0])
	} else {
		// Complete file/directory paths
		// Get the last part being typed
		lastPart := ""
		if strings.HasSuffix(partial, " ") {
			lastPart = ""
		} else {
			lastPart = parts[len(parts)-1]
		}
		completions = m.getFileCompletions(lastPart)
	}

	return completions
}

// getCommandCompletions gets command completions
func (m *Model) getCommandCompletions(prefix string) []string {
	// Use compgen -c for command completion
	// This is a simplified version - in production, you'd want to cache PATH
	cmd := fmt.Sprintf("compgen -c %s 2>/dev/null | head -20", prefix)
	return m.runCompgenCommand(cmd)
}

// getFileCompletions gets file/directory completions
func (m *Model) getFileCompletions(prefix string) []string {
	// Use compgen -f for file completion
	cmd := fmt.Sprintf("compgen -f %s 2>/dev/null | head -20", prefix)
	return m.runCompgenCommand(cmd)
}

// runCompgenCommand runs a compgen command and returns results
func (m *Model) runCompgenCommand(cmd string) []string {
	// Execute compgen in a bash subshell
	execCmd := exec.Command("bash", "-c", cmd)

	// Use PTY shell's current working directory for relative path completion
	if m.pty != nil && m.pty.Cmd != nil && m.pty.Cmd.Process != nil {
		cwdLink := fmt.Sprintf("/proc/%d/cwd", m.pty.Cmd.Process.Pid)
		if cwd, err := os.Readlink(cwdLink); err == nil {
			execCmd.Dir = cwd
			m.logger.Debug("compgen using PTY cwd: %s", cwd)
		}
	}

	output, err := execCmd.Output()
	if err != nil {
		m.logger.Debug("compgen error: %v", err)
		return nil
	}

	result := strings.TrimSpace(string(output))
	if result == "" {
		return nil
	}

	lines := strings.Split(result, "\n")
	var completions []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			completions = append(completions, line)
		}
	}

	return completions
}

// handleCompletionResult handles the completion result message
func (m *Model) handleCompletionResult(msg CompletionResultMsg) tea.Cmd {
	if len(msg.Completions) == 0 {
		m.logger.Debug("No completions found for: %q", msg.Partial)
		return nil
	}

	m.logger.Debug("Completions for %q: %v", msg.Partial, msg.Completions)

	// If only one completion, apply it directly
	if len(msg.Completions) == 1 {
		m.applyCompletion(msg.Partial, msg.Completions[0])
		return nil
	}

	// Multiple completions - find common prefix and apply it
	commonPrefix := findCommonPrefix(msg.Completions)
	if commonPrefix != "" && commonPrefix != getLastWord(msg.Partial) {
		m.applyCompletion(msg.Partial, commonPrefix)
	}

	// Show completions in an info block if there are multiple
	if len(msg.Completions) > 1 {
		completionList := strings.Join(msg.Completions, "  ")
		infoBlock := NewInfoBlock(m.nextBlockID, completionList)
		m.nextBlockID++
		m.blocks = append(m.blocks, infoBlock)
		m.updateViewport()
	}

	return nil
}

// applyCompletion applies a completion to the current input
func (m *Model) applyCompletion(partial, completion string) {
	currentInput := m.input.Value()

	// Find the word being completed
	lastWord := getLastWord(partial)

	// Replace the last word with the completion
	if lastWord != "" {
		// Find where the last word starts
		lastWordStart := strings.LastIndex(currentInput, lastWord)
		if lastWordStart >= 0 {
			newInput := currentInput[:lastWordStart] + completion
			m.input.SetValue(newInput)
			m.input.CursorEnd()
			m.logger.Debug("Applied completion: %q -> %q", currentInput, newInput)
		}
	} else {
		// No word being completed, append the completion
		newInput := currentInput + completion
		m.input.SetValue(newInput)
		m.input.CursorEnd()
	}
}

// getLastWord gets the last word from input (for completion)
func getLastWord(input string) string {
	input = strings.TrimRight(input, " ")
	parts := strings.Fields(input)
	if len(parts) == 0 {
		return ""
	}
	return parts[len(parts)-1]
}

// findCommonPrefix finds the common prefix among completions
func findCommonPrefix(completions []string) string {
	if len(completions) == 0 {
		return ""
	}
	if len(completions) == 1 {
		return completions[0]
	}

	prefix := completions[0]
	for _, s := range completions[1:] {
		for len(prefix) > 0 && !strings.HasPrefix(s, prefix) {
			prefix = prefix[:len(prefix)-1]
		}
		if prefix == "" {
			break
		}
	}
	return prefix
}

// enterFullScreenMode enters full-screen TUI mode
// NOTE: This function is called when alternate screen sequences are detected in PTY output
// The command has ALREADY been sent to PTY by handleEnterKey, so we should NOT send it again
func (m *Model) enterFullScreenMode(command string, block *Block) tea.Cmd {
	m.logger.Debug("Entering full-screen mode for: %q, pendingOutput len=%d, current PTY size: %dx%d, terminal size: %dx%d",
		command, len(m.pendingFullScreenOutput), m.lastPtyCols, m.lastPtyRows, m.width, m.height)

	// Set mode and session
	m.interactiveMode = InteractiveModeFullScreen
	m.fullScreenSession = NewFullScreenSession(command, block)
	block.Status = "fullscreen"

	// CRITICAL: Clear currentBlock to prevent PTY output from being added to it
	// All output in full-screen mode goes directly to the terminal
	m.currentBlock = nil

	// Reset detector for output scanning
	m.interactiveDetector.ResetScan()

	// Reset command output buffer to prevent stale content
	m.commandOutputBuffer.Reset()

	// Reset terminal emulator to clear any residual content from previous commands
	if m.pty != nil && m.pty.Emulator != nil {
		m.pty.Emulator.Reset()
	}

	m.input.Reset()
	m.altScreenActive = false
	m.waitingForAltScreenExit = true
	return tea.Sequence(
		func() tea.Msg { return tea.ExitAltScreen() },
		tea.DisableMouse,          // Let full-screen program handle mouse
		scheduleFullScreenReady(), // Write pending output after alt screen exit
	)
}

// doExitFullScreenMode performs the actual cleanup when exiting full-screen mode
// This is called when the full-screen program exits on its own
// Returns tea.Cmd to restore the alternate screen and refresh the UI
func (m *Model) doExitFullScreenMode() tea.Cmd {
	m.logger.Info("Exiting full-screen mode")

	// Mark session as ended and update the associated block
	if m.fullScreenSession != nil {
		m.fullScreenSession.End(0)

		// CRITICAL: Mark the full-screen session's block as completed
		// This ensures the block is properly closed and no new blocks are created
		if m.fullScreenSession.Block != nil {
			m.fullScreenSession.Block.MarkCompleted(0)
		}
	}

	// Reset mode - CRITICAL: must reset emulatorMode to allow proper rendering
	m.interactiveMode = InteractiveModeNone
	m.fullScreenSession = nil
	m.altScreenActive = false
	m.emulatorMode = false            // CRITICAL: reset emulator mode so blocks render correctly
	m.currentBlock = nil              // Clear current block so next command starts fresh
	m.waitingForAltScreenExit = false // Clear this flag in case exit happens during transition
	m.pendingFullScreenOutput = ""    // Clear any pending output

	// Reset command tracker
	if m.useCommandTracker {
		m.commandTracker.Reset()
	}

	// Reset terminal emulator to remove full-screen program's residual content
	if m.pty != nil && m.pty.Emulator != nil {
		m.pty.Emulator.Reset()
	}

	// Clear and reset input
	m.input.Reset()
	m.input.Placeholder = m.currentPrompt
	m.input.Focus()

	// Restore PTY size for normal mode
	m.updateSizes()

	// Update viewport to show blocks again
	m.updateViewport()

	// CRITICAL FIX: When vi exits, it sends \x1b[?1049l to exit alt screen and restore main screen.
	// At this point we are on the MAIN SCREEN. The main screen state may have been modified
	// (cursor position, scroll region, scrollback buffer, etc.) by vi or other programs.
	//
	// When bubbletea re-enters alt screen, it starts from the current main screen state.
	// If main screen has scroll offset, alt screen content will render from wrong position,
	// causing the top lines to be "swallowed" (pushed above visible area).
	//
	// The problem: \x1b[3J (clear scrollback) only affects the CURRENT screen buffer.
	// If we execute it after entering alt screen, it clears alt screen's scrollback (which is empty anyway).
	// We MUST clear main screen's scroll state BEFORE entering alt screen.
	//
	// Solution: On MAIN SCREEN (where we are now), reset terminal state, then enter alt screen.

	// Step 1: Disable ALL mouse tracking modes to prevent stray mouse events from vi
	// (Still on main screen)
	os.Stdout.Write([]byte(ansi.MouseTrackingDisable))

	// Step 2: CRITICAL - Reset main screen state BEFORE entering alt screen
	// We are still on main screen here (vi already exited its alt screen)
	// See ansi.FullScreenExitCleanup for the sequence details:
	// - CursorHome: Move cursor to home position (1,1)
	// - ClearScrollback: Clear scrollback buffer (MUST be on main screen!)
	// - ScrollRegionReset: Reset scroll region to full screen
	// - ClearScreen: Clear entire screen
	os.Stdout.Write([]byte(ansi.FullScreenExitCleanup))

	m.logger.Debug("doExitFullScreenMode: Reset main screen state before entering alt screen")

	// Step 3: Now let bubbletea enter alt screen with a clean main screen state
	return tea.Batch(
		tea.EnterAltScreen,
		tea.ClearScreen,
		tea.EnableMouseCellMotion,
		terminal.ListenPTY(m.pty.File),
	)
}

// enterREPLMode enters REPL/interactive mode using terminal emulator
// Output is processed through the terminal emulator which handles cursor positioning
// and control sequences, then rendered in the viewport with cursor display
func (m *Model) enterREPLMode(command string, block *Block) tea.Cmd {
	m.logger.Info("Entering REPL mode for: %q", command)

	// Set mode
	m.interactiveMode = InteractiveModeREPL
	block.Status = "interactive"

	// NOTE: We don't clear the block's output here anymore
	// The emulator already has the output from before entering REPL mode
	// Clear the command output buffer since we're now in REPL mode
	m.commandOutputBuffer.Reset()

	// Resize terminal emulator for REPL (leave room for viewport and help bar)
	if m.pty != nil && m.pty.Emulator != nil {
		replHeight := m.height - 3 // Reserve space for viewport header and help
		replWidth := m.width - 4   // Match viewport content width
		if replHeight < 5 {
			replHeight = 5
		}
		if replWidth < 40 {
			replWidth = 40
		}
		m.pty.Emulator.Resize(replWidth, replHeight)
		m.logger.Debug("Terminal emulator resized for REPL: %dx%d", replWidth, replHeight)
	}

	// Update PTY size to match terminal emulator
	if m.pty.File != nil {
		replHeight := m.height - 3
		replWidth := m.width - 4
		if replHeight < 5 {
			replHeight = 5
		}
		if replWidth < 40 {
			replWidth = 40
		}
		if err := m.pty.Resize(uint16(replHeight), uint16(replWidth)); err == nil {
			m.lastPtyRows = uint16(replHeight)
			m.lastPtyCols = uint16(replWidth)
		}
	}

	// Clear user input buffer for this REPL session
	m.replUserInput.Reset()

	m.input.Reset()
	m.updateViewport()

	// Continue listening to PTY
	return terminal.ListenPTY(m.pty.File)
}

// doExitREPLMode performs cleanup when exiting REPL mode
// This is called when the REPL exits (precmd signal received)
// It transfers the terminal emulator's final screen content to the history block
func (m *Model) doExitREPLMode() tea.Cmd {
	m.logger.Info("Exiting REPL mode")

	// Transfer terminal emulator's final screen content to the history block
	// Use GetVisibleContent() to get only the current screen (not scrollback with intermediate states)
	if m.currentBlock != nil {
		if m.pty != nil && m.pty.Emulator != nil {
			emulatorContent := m.pty.Emulator.GetVisibleContent()
			// Strip trailing empty lines and shell prompt
			emulatorContent = strings.TrimRight(emulatorContent, "\n\r ")
			if emulatorContent != "" {
				m.currentBlock.SetOutput(emulatorContent)
				m.logger.Debug("Transferred %d bytes from emulator to history block", len(emulatorContent))
			}
		}

		exitCode := 0
		if m.useCommandTracker {
			exitCode = m.commandTracker.GetLastExitCode()
		}
		// Strip shell prompt from output before completing
		m.stripShellPromptFromOutput()
		m.currentBlock.MarkCompleted(exitCode)
		m.currentBlock = nil
	}

	// Reset mode
	m.interactiveMode = InteractiveModeNone
	m.emulatorMode = false

	// Reset command tracker
	if m.useCommandTracker {
		m.commandTracker.Reset()
	}

	// Clear buffers
	m.replUserInput.Reset()

	// Reset terminal emulator
	if m.pty != nil && m.pty.Emulator != nil {
		m.pty.Emulator.Reset()
	}

	// Clear and reset input
	m.input.Reset()
	m.input.Placeholder = m.currentPrompt
	m.input.Focus()

	// Restore PTY size for normal mode
	m.updateSizes()

	// Update viewport to show blocks again
	m.updateViewport()

	// Continue listening to PTY
	return terminal.ListenPTY(m.pty.File)
}

// handlePtyOutput handles PTY output
func (m *Model) handlePtyOutput(output string) tea.Cmd {
	// Collect commands to batch at the end
	var batchCmds []tea.Cmd

	if output != "" {
		// Log raw output for debugging (full output for problem diagnosis)
		m.logger.Debug("PTY output (len=%d): %q", len(output), output)

		// Handle terminal queries that require a response
		// DSR (Device Status Report) - cursor position query: \x1b[6n
		// Shell/readline may send this and wait for response, causing startup delay
		if strings.Contains(output, "\x1b[6n") {
			// Respond with cursor position report: \x1b[row;colR
			// Use position 1;1 (top-left) as a safe default
			response := "\x1b[1;1R"
			if m.pty != nil && m.pty.File != nil {
				m.pty.File.Write([]byte(response))
				m.logger.Debug("Responded to DSR (cursor position query) with: %q", response)
			}
		}

		// Handle background color query: \x1b]11;?\x1b\\ or \x1b]11;?\x07
		// Some shells query this for color scheme detection
		if strings.Contains(output, "\x1b]11;?") {
			// Respond with a dark background color (black)
			response := "\x1b]11;rgb:0000/0000/0000\x1b\\"
			if m.pty != nil && m.pty.File != nil {
				m.pty.File.Write([]byte(response))
				m.logger.Debug("Responded to background color query with: %q", response)
			}
		}

		// Log current state for debugging
		m.logger.Debug("State: useCommandTracker=%v, hooksNotInjected=%v, hooksInitializing=%v, currentBlock=%v",
			m.useCommandTracker, m.hooksNotInjected, m.hooksInitializing, m.currentBlock != nil)

		// NEW: Delayed hooks injection - wait for shell to be fully ready
		// Shell is ready when we see a prompt (ends with $, #, %, or >)
		if m.useCommandTracker && m.hooksNotInjected {
			// If user is already running a command before hooks are injected,
			// we need to handle output without hooks (fallback mode)
			if m.currentBlock != nil && m.currentBlock.Type == BlockTypeCommand {
				m.logger.Debug("Command running before hooks injected, using fallback mode")
				// Disable command tracker for this session since hooks weren't ready
				m.useCommandTracker = false
				// Fall through to normal output processing
			} else {
				// Check if output matches shell prompt pattern
				matched := m.shellPromptPattern.MatchString(output)
				m.logger.Debug("Shell prompt pattern match: %v (pattern checking against output)", matched)
				if matched {
					m.logger.Debug("Shell prompt detected, injecting hooks now")
					m.hooksNotInjected = false
					m.injectShellHooks()
					// Continue listening, hooks will be initialized on next prompt
					return terminal.ListenPTY(m.pty.File)
				} else {
					// Shell not ready yet, continue listening
					m.logger.Debug("Shell not ready yet (no prompt match), waiting...")
					return terminal.ListenPTY(m.pty.File)
				}
			}
		}

		// NEW: Scan for command lifecycle events (preexec/precmd hooks)
		if m.useCommandTracker {
			stateChanged := m.commandTracker.ScanOutput(output)
			if stateChanged {
				if cmd := m.handleCommandStateChange(); cmd != nil {
					// Schedule the command but continue processing output
					batchCmds = append(batchCmds, cmd)
				}
			}

			// If hooks are initializing, check for first precmd signal
			// This indicates shell is ready and we can start processing output
			if m.hooksInitializing {
				if m.commandTracker.IsDone() {
					m.logger.Debug("Hooks initialization complete, shell ready")
					m.hooksInitializing = false
					m.commandTracker.Reset()
				}

				return terminal.ListenPTY(m.pty.File)
			}
		}

		// Full-screen mode: write directly to terminal for proper cursor handling
		if m.interactiveMode == InteractiveModeFullScreen {
			// CRITICAL: If waiting for alt screen exit, buffer the output
			// This prevents writing to stdout while bubbletea is still in alt screen
			if m.waitingForAltScreenExit {
				m.pendingFullScreenOutput += output
				return terminal.ListenPTY(m.pty.File)
			}

			os.Stdout.Write([]byte(output))

			if strings.Contains(output, ansi.AltScreenDisable) ||
				strings.Contains(output, ansi.AltScreenDisableOld) ||
				strings.Contains(output, ansi.AltScreenDisableVariant) {
				m.logger.Info("Detected alternate screen disable, exiting full-screen mode")
				return m.doExitFullScreenMode()
			}

			// Check for terminal reset sequence (some programs use this on exit)
			// ResetTerminal is the RIS (Reset to Initial State) sequence
			if strings.Contains(output, ansi.ResetTerminal) {
				m.logger.Info("Detected terminal reset sequence, exiting full-screen mode")
				return m.doExitFullScreenMode()
			}

			// Check for application cursor mode disable (used by top, htop, etc.)
			// DECCKMDisable disables application cursor keys mode
			if m.fullScreenSession != nil && strings.Contains(output, ansi.DECCKMDisable) {
				m.logger.Info("Detected application cursor mode disable, marking program as exiting")
				m.fullScreenSession.ProgramExiting = true
			}

			// Check for precmd hook signal - this is the most reliable exit detection
			// When the shell sends precmd, it means the full-screen program has exited
			if m.useCommandTracker && m.commandTracker.IsDone() {
				m.logger.Info("Detected precmd hook in full-screen mode, exiting full-screen mode")
				return m.doExitFullScreenMode()
			}

			// Check for shell prompt if program is exiting (detected DECCKMDisable)
			// This handles programs like top that use DECCKM instead of alternate screen
			if m.fullScreenSession != nil && m.fullScreenSession.ProgramExiting {
				if m.detectShellPrompt(output) {
					m.logger.Info("Detected shell prompt after program exit, exiting full-screen mode")
					return m.doExitFullScreenMode()
				}
			}

			// Continue listening
			return terminal.ListenPTY(m.pty.File)
		}

		// REPL mode: process output through terminal emulator for cursor support
		// The terminal emulator handles control sequences and cursor positioning
		if m.interactiveMode == InteractiveModeREPL {
			// Strip hook signals before writing to emulator
			displayOutput := output
			if m.useCommandTracker {
				displayOutput = m.commandTracker.StripHookSignals(output)
			}

			// Write to terminal emulator (handles cursor positioning, line editing, etc.)
			if m.pty != nil && m.pty.Emulator != nil && displayOutput != "" {
				m.pty.Emulator.Write([]byte(displayOutput))
			}

			// Scan for command lifecycle events to detect REPL exit
			if m.useCommandTracker {
				// Note: We already scanned at the beginning of handlePtyOutput
				if m.commandTracker.IsDone() {
					// REPL exited (precmd received)
					m.logger.Info("REPL exited with code %d", m.commandTracker.GetLastExitCode())
					return m.doExitREPLMode()
				}
			}

			// Continue listening
			return terminal.ListenPTY(m.pty.File)
		}

		// NEW: Extract command output based on preexec/precmd signal boundaries
		// This replaces the old command echo filtering logic
		displayOutput := output
		if m.useCommandTracker {
			// SIMPLIFIED APPROACH: Don't try to filter command echo.
			// The command echo is part of normal terminal behavior.
			// We only strip our injected hook signals and shell prompt.
			//
			// This avoids all the complex race conditions around:
			// - preexec arriving before/after command echo
			// - partial PTY reads
			// - PROMPT_COMMAND subcommands (printf, etc.)
			displayOutput = m.commandTracker.StripAllControlSignals(output)

			m.logger.Debug("StripAllControlSignals: input_len=%d, output_len=%d, output=%q",
				len(output), len(displayOutput), displayOutput)
		} else {
			// Fallback: use old StripHookSignals for non-tracker mode
			displayOutput = m.commandTracker.StripHookSignals(output)
		}

		// If we have a current command block, process the output
		if m.currentBlock != nil && m.currentBlock.Type == BlockTypeCommand {
			// Scan output for alternate screen sequences (dynamic detection)
			if !m.interactiveDetector.IsScanComplete() {
				if m.interactiveDetector.ScanOutput([]byte(output)) {
					// Detected full-screen mode from output
					m.logger.Info("Detected full-screen mode from ANSI sequences, output len=%d", len(output))
					trimmedOutput := output
					if idx := strings.Index(output, ansi.AltScreenEnable); idx > 0 {
						m.logger.Info("Trimming %d bytes before alt screen sequence", idx)
						trimmedOutput = output[idx:]
					} else if idx := strings.Index(output, ansi.AltScreenEnableOld); idx > 0 {
						m.logger.Info("Trimming %d bytes before alt screen sequence (old)", idx)
						trimmedOutput = output[idx:]
					} else if idx := strings.Index(output, ansi.AltScreenEnableVariant); idx > 0 {
						m.logger.Info("Trimming %d bytes before alt screen sequence (variant)", idx)
						trimmedOutput = output[idx:]
					}

					m.pendingFullScreenOutput = trimmedOutput
					return m.enterFullScreenMode(m.currentBlock.Input, m.currentBlock)
				}
			}

			// Handle output based on mode
			if m.emulatorMode && displayOutput != "" {
				// In emulator mode: write output to terminal emulator AND save to buffer
				// The emulator is used for display during running commands
				// The buffer preserves ANSI colors for when command completes quickly
				if m.pty != nil && m.pty.Emulator != nil {
					m.pty.Emulator.Write([]byte(displayOutput))
				}
				// Save raw output with ANSI colors to buffer
				m.commandOutputBuffer.WriteString(displayOutput)
				// Debug: Log raw output for analysis
				m.logger.Debug("PTY output raw: %q", displayOutput)
				m.updateViewport()
			} else if displayOutput != "" {
				// Normal mode (not running command): append output directly to block
				m.currentBlock.AppendOutput(displayOutput)
				m.updateViewport()
			}

			// Handle command completion
			if m.useCommandTracker {
				// Command completion driven by precmd hook
				if m.commandTracker.IsDone() && m.interactiveMode == InteractiveModeNone {
					// Command finished (precmd received)
					// Transfer buffered output (with ANSI colors) to block
					if m.emulatorMode {
						bufferedOutput := m.commandOutputBuffer.String()
						bufferedOutput = strings.TrimRight(bufferedOutput, "\n\r ")
						m.currentBlock.SetOutput(bufferedOutput)
						m.logger.Debug("Command completed, transferred %d bytes from buffer to block", len(bufferedOutput))
						m.commandOutputBuffer.Reset()
					}
					// Remove shell prompt from output before completing
					m.stripShellPromptFromOutput()
					exitCode := m.commandTracker.GetLastExitCode()
					m.currentBlock.MarkCompleted(exitCode)
					m.logger.Info("Command completed with exit code %d", exitCode)
					m.currentBlock = nil
					m.commandTracker.Reset()
					m.emulatorMode = false
					// Reset terminal emulator for next command
					if m.pty != nil && m.pty.Emulator != nil {
						m.pty.Emulator.Reset()
					}
					m.updateViewport()
				}
			} else {
				// Fallback: Use old heuristic detection
				m.handlePtyOutputFallback(displayOutput)
			}
		}
	}
	// Continue listening, and batch any scheduled commands
	batchCmds = append(batchCmds, terminal.ListenPTY(m.pty.File))
	return tea.Batch(batchCmds...)
}

// handleCommandStateChange handles command state transitions (preexec/precmd events)
// Returns a tea.Cmd if we need to schedule something (like REPL mode check)
func (m *Model) handleCommandStateChange() tea.Cmd {
	if m.commandTracker.IsRunning() {
		m.logger.Debug("Command started: %s", m.commandTracker.GetCurrentCommand())
		// Schedule a check for REPL mode after the threshold
		// This handles commands like "tail -f" that produce output then go silent
		return scheduleInteractiveModeCheck(m.commandTracker.interactiveThreshold + 100*time.Millisecond)
	} else {
		m.logger.Debug("Command finished: exit code %d", m.commandTracker.GetLastExitCode())
	}
	return nil
}

// checkAndEnterREPLMode checks if a running command should enter REPL mode
// This is called by a timer after the interactive threshold
func (m *Model) checkAndEnterREPLMode() tea.Cmd {
	// Only check if we're in normal mode with a running command
	if m.interactiveMode != InteractiveModeNone {
		return nil
	}
	if !m.useCommandTracker || !m.commandTracker.IsRunning() {
		return nil
	}
	if m.currentBlock == nil || m.currentBlock.Type != BlockTypeCommand {
		return nil
	}

	// Check if the command should enter interactive mode
	mode := m.commandTracker.GetInteractiveMode(m.interactiveDetector)
	switch mode {
	case InteractiveModeREPL:
		m.logger.Info("Timer triggered: command running for %v, entering REPL mode", m.commandTracker.GetRunningDuration())
		return m.enterREPLMode(m.currentBlock.Input, m.currentBlock)
	case InteractiveModeFullScreen:
		m.logger.Info("Timer triggered: entering full-screen mode")
		return m.enterFullScreenMode(m.currentBlock.Input, m.currentBlock)
	}

	return nil
}

// handlePtyOutputFallback handles PTY output using old heuristic detection (fallback)
func (m *Model) handlePtyOutputFallback(_ string) {
	// Get the output to check - prefer commandOutputBuffer if in emulator mode
	var outputToCheck string
	if m.emulatorMode && m.commandOutputBuffer.Len() > 0 {
		outputToCheck = m.commandOutputBuffer.String()
	} else {
		outputToCheck = m.currentBlock.Output
	}

	// If in interactive mode, don't auto-complete on prompt detection
	if m.interactiveMode == InteractiveModeREPL {
		// Check if REPL has exited (shell prompt detected)
		// This happens when user types exit(), quit(), or Ctrl+D
		lines := strings.Split(outputToCheck, "\n")
		if len(lines) > 0 {
			lastLine := strings.TrimSpace(lines[len(lines)-1])
			// Check if last line is a shell prompt (not REPL prompt)
			if m.isShellPrompt(lastLine) {
				m.logger.Info("REPL exited, shell prompt detected: %q", lastLine)
				// Remove the shell prompt from output
				if len(lines) > 1 {
					outputLines := lines[:len(lines)-1]
					for len(outputLines) > 0 && strings.TrimSpace(outputLines[len(outputLines)-1]) == "" {
						outputLines = outputLines[:len(outputLines)-1]
					}
					m.currentBlock.SetOutput(strings.Join(outputLines, "\n"))
				}
				m.currentBlock.MarkCompleted(0)
				m.currentBlock = nil
				m.interactiveMode = InteractiveModeNone
				m.emulatorMode = false
				m.replUserInput.Reset()
				m.input.Placeholder = m.currentPrompt
				m.input.Focus()
			}
		}
		m.updateViewport()
	} else {
		// Check if output contains a new prompt line (indicating command completed)
		// Look for the bash prompt pattern at the end of output
		// Normalize line endings first
		normalized := strings.ReplaceAll(outputToCheck, "\r\n", "\n")
		normalized = strings.ReplaceAll(normalized, "\r", "\n")
		lines := strings.Split(normalized, "\n")
		if len(lines) > 0 {
			// Find the last non-empty line
			lastNonEmptyIdx := -1
			for i := len(lines) - 1; i >= 0; i-- {
				if strings.TrimSpace(lines[i]) != "" {
					lastNonEmptyIdx = i
					break
				}
			}

			if lastNonEmptyIdx >= 0 {
				lastLine := lines[lastNonEmptyIdx]
				// Strip ANSI codes for prompt detection
				cleanLine := stripANSI(lastLine)
				cleanLine = strings.TrimSpace(cleanLine)

				if m.isShellPrompt(cleanLine) {
					m.logger.Debug("Fallback: shell prompt detected: %q", cleanLine)
					// Remove the prompt line from output
					if lastNonEmptyIdx > 0 {
						// Remove the last line (prompt) and any empty trailing lines
						outputLines := lines[:lastNonEmptyIdx]
						// Trim trailing empty lines
						for len(outputLines) > 0 && strings.TrimSpace(outputLines[len(outputLines)-1]) == "" {
							outputLines = outputLines[:len(outputLines)-1]
						}
						m.currentBlock.SetOutput(strings.Join(outputLines, "\n"))
					} else {
						m.currentBlock.SetOutput("")
					}

					m.currentBlock.MarkCompleted(0)
					m.logger.Debug("Command completed (fallback mode)")
					m.currentBlock = nil
					m.emulatorMode = false
					m.commandOutputBuffer.Reset()
				}
			}
		}

		m.updateViewport()
	}
}

// detectShellPrompt checks if output contains a shell prompt
func (m *Model) detectShellPrompt(output string) bool {
	// Look for common shell prompt patterns
	lines := strings.Split(output, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if m.isShellPrompt(line) {
			return true
		}
	}
	return false
}

// isShellPrompt checks if a line looks like a shell prompt (not a REPL prompt)
// Shell prompts typically contain path info like [user@host path]$ or user@host:path$
// REPL prompts are simpler like >>>, >, mysql>, etc.
func (m *Model) isShellPrompt(line string) bool {
	line = strings.TrimSpace(line)
	if line == "" {
		return false
	}

	// Must end with $ or # (shell prompt indicator)
	if !strings.HasSuffix(line, "$ ") && !strings.HasSuffix(line, "# ") &&
		!strings.HasSuffix(line, "$") && !strings.HasSuffix(line, "#") {
		return false
	}

	// Exclude simple REPL prompts
	simplePrompts := []string{"$", "#", "$ ", "# ", ">", ">>> ", "... ", "mysql> ", "sqlite> "}
	for _, p := range simplePrompts {
		if line == p {
			return false
		}
	}

	// Shell prompts have characteristic patterns:
	// 1. [user@host path]$ or [user@host path]#
	if strings.Contains(line, "]$") || strings.Contains(line, "]#") ||
		strings.Contains(line, "]$ ") || strings.Contains(line, "]# ") {
		return true
	}

	// 2. user@host:path$ or user@host:path#
	if strings.Contains(line, "@") && strings.Contains(line, ":") {
		return true
	}

	// 3. Contains path-like patterns (/, ~) before prompt
	if strings.Contains(line, "/") || strings.Contains(line, "~") {
		return true
	}

	return false
}

// stripShellPromptFromOutput removes shell prompt from the end of current block output
// This is called when precmd hook is received, indicating command completion
// The prompt is typically the last line of output
// Also removes trailing empty lines to prevent extra blank lines in output
func (m *Model) stripShellPromptFromOutput() {
	if m.currentBlock == nil {
		return
	}

	output := m.currentBlock.Output
	if output == "" {
		return
	}

	// Normalize line endings: convert \r\n to \n, then split by \n
	// Also handle standalone \r as line separator
	normalized := strings.ReplaceAll(output, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")
	if len(lines) == 0 {
		return
	}

	m.logger.Debug("stripShellPromptFromOutput: %d lines in output", len(lines))

	// First, trim all trailing empty lines
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}

	if len(lines) == 0 {
		m.currentBlock.SetOutput("")
		return
	}

	// Check if the last non-empty line is a shell prompt
	lastLine := lines[len(lines)-1]
	// Strip ANSI codes for prompt detection
	cleanLine := stripANSI(lastLine)
	cleanLine = strings.TrimSpace(cleanLine)

	m.logger.Debug("stripShellPromptFromOutput: lastLine=%q, cleanLine=%q", lastLine, cleanLine)

	if m.isShellPrompt(cleanLine) {
		m.logger.Debug("Stripping shell prompt from output: %q", cleanLine)
		// Remove the prompt line
		lines = lines[:len(lines)-1]
		// Trim any remaining trailing empty lines
		for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
			lines = lines[:len(lines)-1]
		}
	} else {
		m.logger.Debug("stripShellPromptFromOutput: not a shell prompt")
	}

	m.currentBlock.SetOutput(strings.Join(lines, "\n"))
}

// handleWindowResize handles window resize events
func (m *Model) handleWindowResize(msg tea.WindowSizeMsg) {
	m.logger.Debug("Window resize: width=%d, height=%d", msg.Width, msg.Height)
	m.width = msg.Width
	m.height = msg.Height
	m.lastRenderedWidth = msg.Width
	m.lastRenderedHeight = msg.Height
	m.updateSizes()
}

// updateSizes updates viewport and input sizes based on current dimensions
func (m *Model) updateSizes() {
	m.updateSizesWithForceBottom(false)
}

// updateSizesWithForceBottom updates viewport and input sizes with optional force scroll to bottom
func (m *Model) updateSizesWithForceBottom(forceBottom bool) {
	// Full-screen mode: maximize PTY size to FULL terminal size
	// NOTE: We use m.height (not m.height - 1) because vim and other full-screen
	// programs manage their own status bar within their allocated space.
	// Reserving a line here would cause a mismatch between PTY size and terminal size,
	// leading to display issues (e.g., top lines being "swallowed").
	if m.interactiveMode == InteractiveModeFullScreen {
		if m.pty.File != nil {
			ptyHeight := uint16(m.height)
			ptyWidth := uint16(m.width)
			if ptyHeight < 5 {
				ptyHeight = 5
			}
			if ptyWidth < 40 {
				ptyWidth = 40
			}
			if ptyWidth != m.lastPtyCols || ptyHeight != m.lastPtyRows {
				m.logger.Info("updateSizes: Resizing PTY for full-screen mode: %dx%d -> %dx%d",
					m.lastPtyCols, m.lastPtyRows, ptyWidth, ptyHeight)
				if err := m.pty.Resize(ptyHeight, ptyWidth); err == nil {
					m.lastPtyRows = ptyHeight
					m.lastPtyCols = ptyWidth
				}
			}
		}
		return
	}

	// Normal mode sizing
	inputHeight := 3 // Fixed at 3 lines
	helpHeight := 1  // Reserve 1 line for help text
	pathHeight := 1  // Reserve 1 line for path indicator
	// When agent is processing, hide input box to give more space to viewport
	if m.isAgentProcessing {
		inputHeight = 0
		pathHeight = 0 // Also hide path indicator when agent is processing
	}

	availableHeight := m.height - inputHeight - helpHeight - pathHeight
	if m.width != m.lastRenderedWidth || m.height != m.lastRenderedHeight {
		m.logger.Debug("updateSizes: width=%d, height=%d, availableHeight=%d",
			m.width, m.height, availableHeight)
	}

	// Ensure minimum height
	if availableHeight < 5 {
		availableHeight = 5
	}

	// Full width for viewport
	fullWidth := m.width
	if fullWidth < 40 {
		fullWidth = 40
	}

	m.viewport.Width = fullWidth
	m.viewport.Height = availableHeight
	m.input.SetWidth(fullWidth - 4) // Leave some margin
	m.input.SetHeight(inputHeight)

	// Update PTY size
	// PTY width should match the content width used in block rendering (width - 4)
	// This ensures PTY output doesn't get re-wrapped when displayed
	// PTY height uses full terminal height (m.height) because:
	// 1. For normal commands: height doesn't affect rendering - we use viewport for scrolling
	// 2. For full-screen commands: they need the full terminal height
	// 3. Using availableHeight would cause issues when full-screen detection is delayed
	if m.pty.File != nil && fullWidth > 4 {
		ptyWidth := uint16(fullWidth - 4)
		if ptyWidth < 40 {
			ptyWidth = 40
		}
		ptyHeight := uint16(m.height) // Use full terminal height
		if ptyHeight < 5 {
			ptyHeight = 5
		}
		if ptyWidth != m.lastPtyCols || ptyHeight != m.lastPtyRows {
			if err := m.pty.Resize(ptyHeight, ptyWidth); err == nil {
				m.lastPtyRows = ptyHeight
				m.lastPtyCols = ptyWidth
				m.logger.Debug("PTY resized to: rows=%d, cols=%d", ptyHeight, ptyWidth)
			}
		}
	}

	m.updateViewportWithForceBottom(forceBottom)
}

// updateViewport updates the viewport content
// Performance is handled by Block render caching, not by throttling updates
func (m *Model) updateViewport() {
	m.updateViewportWithForceBottom(false)
}

// updateViewportWithForceBottom updates the viewport content with optional force scroll to bottom
// forceBottom: if true, always scroll to bottom regardless of current position
func (m *Model) updateViewportWithForceBottom(forceBottom bool) {
	// Check if user was at bottom before updating content
	// This allows users to scroll up to view history without being forced back to bottom
	wasAtBottom := m.viewport.AtBottom()

	var sb strings.Builder

	// Render all blocks, but skip the current block in emulator/REPL mode
	for _, block := range m.blocks {
		// In REPL mode, don't render the block that's currently in interactive state
		if m.interactiveMode == InteractiveModeREPL && block.Status == "interactive" {
			continue
		}
		// In emulator mode, don't render the current running block (its output is in the emulator)
		if m.emulatorMode && m.currentBlock != nil && block.ID == m.currentBlock.ID {
			continue
		}
		sb.WriteString(block.Render(m.viewport.Width))
		sb.WriteString("\n")
	}

	content := sb.String()
	m.lastViewportContent = content
	if m.selectionMode && m.selectionState.HasSelection {
		content = m.applySelectionHighlight(content)
	}
	m.viewport.SetContent(content)

	// Force scroll to bottom when requested (e.g., after agent task completes)
	// or auto-scroll if user was already at bottom
	if forceBottom || wasAtBottom {
		m.viewport.GotoBottom()
	}
}

// handleMCPEditorKeyMsg handles keyboard events when MCP editor is visible
func (m *Model) handleMCPEditorKeyMsg(msg tea.KeyMsg) tea.Cmd {
	if m.mcpEditor == nil {
		return nil
	}

	// Check if confirm dialog is showing BEFORE handling the key
	wasConfirmShowing := m.mcpEditor.IsConfirmShowing()

	// Handle special keys first
	action := m.mcpEditor.HandleKey(msg.String())

	switch action {
	case "save":
		cfg := m.agent.GetConfig()
		if err := m.mcpEditor.Save(cfg); err != nil {
			m.setNotification(fmt.Sprintf("Save failed: %v", err), "error")
		} else {
			m.setNotification("MCP configuration saved. Use /mcp reload to apply changes.", "success")
		}
		return nil
	case "save_and_close":
		cfg := m.agent.GetConfig()
		if err := m.mcpEditor.Save(cfg); err != nil {
			m.setNotification(fmt.Sprintf("Save failed: %v", err), "error")
		} else {
			m.setNotification("MCP configuration saved. Use /mcp reload to apply changes.", "success")
			m.mcpEditor.Hide()
		}
		return nil
	case "discard":
		m.mcpEditor.Hide()
		return nil
	case "close":
		m.mcpEditor.Hide()
		return nil
	}

	// If confirm dialog was showing, don't pass the key to Update
	// This prevents keys like arrow keys from being added to textarea
	if wasConfirmShowing {
		return nil
	}

	// Let editor handle other keys (typing, navigation, etc.)
	return m.mcpEditor.Update(msg)
}

// handleSubagentsEditorKeyMsg handles keyboard events when SubAgents editor is visible
func (m *Model) handleSubagentsEditorKeyMsg(msg tea.KeyMsg) tea.Cmd {
	if m.subagentsEditor == nil {
		return nil
	}

	// Check if confirm dialog is showing BEFORE handling the key
	wasConfirmShowing := m.subagentsEditor.IsConfirmShowing()

	// Handle special keys first
	action := m.subagentsEditor.HandleKey(msg.String())

	switch action {
	case "save":
		if err := m.subagentsEditor.Save(); err != nil {
			m.setNotification(fmt.Sprintf("Save failed: %v", err), "error")
		} else {
			m.setNotification("SubAgents configuration saved. Restart to apply changes.", "success")
		}
		return nil
	case "save_and_close":
		if err := m.subagentsEditor.Save(); err != nil {
			m.setNotification(fmt.Sprintf("Save failed: %v", err), "error")
		} else {
			m.setNotification("SubAgents configuration saved. Restart to apply changes.", "success")
			m.subagentsEditor.Hide()
		}
		return nil
	case "discard":
		m.subagentsEditor.Hide()
		return nil
	case "close":
		m.subagentsEditor.Hide()
		return nil
	}

	// If confirm dialog was showing, don't pass the key to Update
	// This prevents keys like arrow keys from being added to textarea
	if wasConfirmShowing {
		return nil
	}

	// Let editor handle other keys (typing, navigation, etc.)
	return m.subagentsEditor.Update(msg)
}

// handleSubagentsConfigPageKeyMsg handles keyboard events when SubAgents config page is visible
func (m *Model) handleSubagentsConfigPageKeyMsg(msg tea.KeyMsg) tea.Cmd {
	if m.subagentsConfigPage == nil {
		return nil
	}

	// Check if confirm dialog is showing BEFORE handling the key
	wasConfirmShowing := m.subagentsConfigPage.IsConfirmShowing()

	// Handle special keys first
	action := m.subagentsConfigPage.HandleKey(msg.String())

	switch action {
	case "close":
		m.subagentsConfigPage.Hide()
		return nil
	}

	// If confirm dialog was showing, don't pass the key to Update
	// This prevents keys like 'y', 'n', arrow keys from being added to textinput
	if wasConfirmShowing {
		return nil
	}

	// Let config page handle other keys (typing, navigation, etc.)
	return m.subagentsConfigPage.Update(msg)
}

// handleLLMConfigPageKeyMsg handles keyboard events when LLM config page is visible
func (m *Model) handleLLMConfigPageKeyMsg(msg tea.KeyMsg) tea.Cmd {
	if m.llmConfigPage == nil {
		return nil
	}

	// Check if confirm dialog is showing BEFORE handling the key
	wasConfirmShowing := m.llmConfigPage.IsConfirmShowing()

	// Handle special keys first
	action := m.llmConfigPage.HandleKey(msg.String())

	switch action {
	case "close":
		m.llmConfigPage.Hide()
		// Reload config to apply changes
		if m.agent != nil {
			m.agent.ReloadConfig()
		}
		return nil
	}

	// If confirm dialog was showing, don't pass the key to Update
	if wasConfirmShowing {
		return nil
	}

	// Let config page handle other keys (typing, navigation, etc.)
	return m.llmConfigPage.Update(msg)
}

// handleConfigPageKeyMsg handles keyboard events when config page is visible
func (m *Model) handleConfigPageKeyMsg(msg tea.KeyMsg) tea.Cmd {
	if m.configPage == nil {
		return nil
	}

	// Let config page handle the key
	action := m.configPage.HandleKey(msg.String())

	// Process the action
	return m.handleConfigPageAction(action)
}
