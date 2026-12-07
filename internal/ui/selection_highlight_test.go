package ui

import (
	"strings"
	"testing"
)

func TestIsANSIResetSequence(t *testing.T) {
	tests := []struct {
		name     string
		seq      string
		expected bool
	}{
		{
			name:     "Standard reset [0m",
			seq:      "\x1b[0m",
			expected: true,
		},
		{
			name:     "Short reset [m",
			seq:      "\x1b[m",
			expected: true,
		},
		{
			name:     "Double zero [00m",
			seq:      "\x1b[00m",
			expected: true,
		},
		{
			name:     "Multiple zeros with semicolon [0;0m",
			seq:      "\x1b[0;0m",
			expected: true,
		},
		{
			name:     "Color code [32m - not a reset",
			seq:      "\x1b[32m",
			expected: false,
		},
		{
			name:     "Bold color [01;34m - not a reset",
			seq:      "\x1b[01;34m",
			expected: false,
		},
		{
			name:     "Cursor move [H - not a reset",
			seq:      "\x1b[H",
			expected: false,
		},
		{
			name:     "Empty string",
			seq:      "",
			expected: false,
		},
		{
			name:     "Just ESC",
			seq:      "\x1b",
			expected: false,
		},
		{
			name:     "OSC sequence - not a reset",
			seq:      "\x1b]0;title\x07",
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isANSIResetSequence(tt.seq)
			if result != tt.expected {
				t.Errorf("isANSIResetSequence(%q) = %v, expected %v", tt.seq, result, tt.expected)
			}
		})
	}
}

func TestHighlightLineWithANSIColors(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		startCol int
		endCol   int
		check    func(result string) bool
		desc     string
	}{
		{
			name:     "Simple text without ANSI",
			line:     "hello world",
			startCol: 0,
			endCol:   5,
			check: func(result string) bool {
				// Should contain inverse on and off
				return strings.Contains(result, "\x1b[7m") && strings.Contains(result, "\x1b[27m")
			},
			desc: "Should add inverse video codes",
		},
		{
			name:     "Colored text - highlight across reset",
			line:     "\x1b[32mgreen\x1b[0m normal",
			startCol: 0,
			endCol:   12,
			check: func(result string) bool {
				// After \x1b[0m, there should be \x1b[7m to re-enable inverse
				// The result should have inverse restored after reset
				idx0m := strings.Index(result, "\x1b[0m")
				idx7m := strings.Index(result[idx0m:], "\x1b[7m")
				return idx0m >= 0 && idx7m >= 0
			},
			desc: "Should re-enable inverse after reset sequence",
		},
		{
			name:     "ls --color output simulation",
			line:     "  \x1b[0m\x1b[01;34mbin\x1b[0m    \x1b[01;34mcmd\x1b[0m",
			startCol: 2,  // Start after leading spaces
			endCol:   12, // Cover bin and cmd
			check: func(result string) bool {
				// Count occurrences of \x1b[7m - should have multiple (one at start, plus after each \x1b[0m)
				count := strings.Count(result, "\x1b[7m")
				// Should have at least 2: initial + after first \x1b[0m
				return count >= 2
			},
			desc: "Should re-enable inverse multiple times for ls --color output",
		},
		{
			name:     "Selection outside of line",
			line:     "short",
			startCol: 10,
			endCol:   20,
			check: func(result string) bool {
				// Should not have any inverse codes since selection is outside
				return !strings.Contains(result, "\x1b[7m")
			},
			desc: "Should not add inverse when selection is outside line",
		},
		{
			name:     "Partial selection",
			line:     "\x1b[32mgreen\x1b[0m\x1b[31mred\x1b[0m",
			startCol: 0,
			endCol:   3, // Just "gre"
			check: func(result string) bool {
				// Should start inverse and end it before the 'e' in green is done
				// but since we're selecting first 3 chars, inverse should be off after 'n'
				hasOn := strings.Contains(result, "\x1b[7m")
				hasOff := strings.Contains(result, "\x1b[27m")
				return hasOn && hasOff
			},
			desc: "Should handle partial selection within colored text",
		},
		{
			name:     "Empty selection",
			line:     "test",
			startCol: 5,
			endCol:   5,
			check: func(result string) bool {
				// No change expected
				return result == "test"
			},
			desc: "Empty selection should return unchanged line",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := highlightLine(tt.line, tt.startCol, tt.endCol)
			if !tt.check(result) {
				t.Errorf("highlightLine test failed: %s\nInput: %q\nRange: [%d, %d)\nResult: %q",
					tt.desc, tt.line, tt.startCol, tt.endCol, result)
			}
		})
	}
}

// TestHighlightLinePreservesContent verifies that highlighting doesn't remove or corrupt text
func TestHighlightLinePreservesContent(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		startCol int
		endCol   int
	}{
		{
			name:     "Plain text",
			line:     "hello world",
			startCol: 0,
			endCol:   11,
		},
		{
			name:     "Colored text",
			line:     "\x1b[32mgreen\x1b[0m \x1b[31mred\x1b[0m",
			startCol: 0,
			endCol:   10,
		},
		{
			name:     "ls output style",
			line:     "  \x1b[0m\x1b[01;34mbin\x1b[0m  \x1b[01;34mbuild\x1b[0m  \x1b[01;34mcmd\x1b[0m",
			startCol: 0,
			endCol:   20,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := highlightLine(tt.line, tt.startCol, tt.endCol)
			
			// Strip all ANSI codes from both input and result
			originalStripped := stripANSI(tt.line)
			resultStripped := stripANSI(result)
			
			if originalStripped != resultStripped {
				t.Errorf("highlightLine corrupted content\nOriginal (stripped): %q\nResult (stripped): %q",
					originalStripped, resultStripped)
			}
		})
	}
}

// TestAutoCopyMsgID verifies that autoCopyMsg ID matching works correctly
func TestAutoCopyMsgID(t *testing.T) {
	tests := []struct {
		name          string
		currentID     int
		msgID         int
		hasSelection  bool
		selecting     bool
		shouldExecute bool
	}{
		{
			name:          "Matching ID with valid selection",
			currentID:     5,
			msgID:         5,
			hasSelection:  true,
			selecting:     false,
			shouldExecute: true,
		},
		{
			name:          "Mismatched ID - stale message",
			currentID:     6,
			msgID:         5,
			hasSelection:  true,
			selecting:     false,
			shouldExecute: false,
		},
		{
			name:          "No selection",
			currentID:     5,
			msgID:         5,
			hasSelection:  false,
			selecting:     false,
			shouldExecute: false,
		},
		{
			name:          "Still selecting",
			currentID:     5,
			msgID:         5,
			hasSelection:  true,
			selecting:     true,
			shouldExecute: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := SelectionState{
				AutoCopyID:   tt.currentID,
				HasSelection: tt.hasSelection,
				Selecting:    tt.selecting,
			}
			msg := autoCopyMsg{copyID: tt.msgID}
			
			// Simulate the condition check in handleAutoCopy
			shouldExecute := msg.copyID == state.AutoCopyID && state.HasSelection && !state.Selecting
			
			if shouldExecute != tt.shouldExecute {
				t.Errorf("Auto-copy execution mismatch: got %v, expected %v", shouldExecute, tt.shouldExecute)
			}
		})
	}
}

// TestHighlightLineWithCarriageReturn verifies that carriage return is handled correctly
func TestHighlightLineWithCarriageReturn(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		startCol int
		endCol   int
		desc     string
	}{
		{
			name:     "Simple CR - select after CR",
			line:     "hello\rworld",
			startCol: 0,
			endCol:   1,
			desc:     "After \\r, column resets; selecting col 0 should select 'w'",
		},
		{
			name:     "CR with overwrite",
			line:     "12345\rabc",
			startCol: 0,
			endCol:   3,
			desc:     "After \\r, 'abc' overwrites '123', selecting 0-3 should select 'abc'",
		},
		{
			name:     "Multiple CR",
			line:     "first\rsecond\rthird",
			startCol: 0,
			endCol:   5,
			desc:     "After multiple \\r, final content is 'third', selecting 0-5 should select 'third'",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := highlightLine(tt.line, tt.startCol, tt.endCol)
			// Check that inverse video is applied
			if !strings.Contains(result, "\x1b[7m") {
				t.Errorf("highlightLine test failed: %s\nNo inverse video found in result: %q", tt.desc, result)
			}
			t.Logf("Input: %q, Result: %q", tt.line, result)
		})
	}
}

// TestDisplayWidthWithCarriageReturn verifies displayWidth handles CR correctly
func TestDisplayWidthWithCarriageReturn(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected int
	}{
		{
			name:     "Simple CR",
			input:    "hello\rworld",
			expected: 5, // "world" is 5 chars
		},
		{
			name:     "CR at end",
			input:    "hello\r",
			expected: 0, // Empty after CR
		},
		{
			name:     "Multiple CR",
			input:    "first\rsecond\rthird",
			expected: 5, // "third" is 5 chars
		},
		{
			name:     "No CR",
			input:    "hello",
			expected: 5,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := displayWidth(tt.input)
			if result != tt.expected {
				t.Errorf("displayWidth(%q) = %d, expected %d", tt.input, result, tt.expected)
			}
		})
	}
}

// TestSliceDisplayWithCarriageReturn verifies sliceDisplay handles CR correctly
func TestSliceDisplayWithCarriageReturn(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		startCol int
		endCol   int
		expected string
	}{
		{
			name:     "Simple CR - slice after CR",
			input:    "hello\rworld",
			startCol: 0,
			endCol:   5,
			expected: "world",
		},
		{
			name:     "CR overwrites - slice partial",
			input:    "12345\rabc",
			startCol: 0,
			endCol:   2,
			expected: "ab",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := sliceDisplay(tt.input, tt.startCol, tt.endCol)
			if result != tt.expected {
				t.Errorf("sliceDisplay(%q, %d, %d) = %q, expected %q",
					tt.input, tt.startCol, tt.endCol, result, tt.expected)
			}
		})
	}
}

// TestTabWidth verifies tab width calculation at different column positions
func TestTabWidth(t *testing.T) {
	tests := []struct {
		col      int
		expected int
	}{
		{0, 8},  // Tab at column 0 goes to column 8
		{1, 7},  // Tab at column 1 goes to column 8
		{7, 1},  // Tab at column 7 goes to column 8
		{8, 8},  // Tab at column 8 goes to column 16
		{9, 7},  // Tab at column 9 goes to column 16
		{15, 1}, // Tab at column 15 goes to column 16
		{16, 8}, // Tab at column 16 goes to column 24
	}

	for _, tt := range tests {
		result := tabWidth(tt.col)
		if result != tt.expected {
			t.Errorf("tabWidth(%d) = %d, expected %d", tt.col, result, tt.expected)
		}
	}
}

// TestDisplayWidthWithTab verifies displayWidth handles tabs correctly
func TestDisplayWidthWithTab(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected int
	}{
		{
			name:     "Single tab at start",
			input:    "\tHello",
			expected: 13, // Tab(8) + "Hello"(5) = 13
		},
		{
			name:     "Tab after one char",
			input:    "x\ty",
			expected: 9, // "x"(1) + Tab(7) + "y"(1) = 9
		},
		{
			name:     "Multiple tabs",
			input:    "\t\tx",
			expected: 17, // Tab(8) + Tab(8) + "x"(1) = 17
		},
		{
			name:     "Tab after 7 chars",
			input:    "1234567\tx",
			expected: 9, // "1234567"(7) + Tab(1) + "x"(1) = 9
		},
		{
			name:     "Git status style indentation",
			input:    "\tmodified:   file.go",
			expected: 27, // Tab(8) + "modified:   file.go"(19) = 27
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := displayWidth(tt.input)
			if result != tt.expected {
				t.Errorf("displayWidth(%q) = %d, expected %d", tt.input, result, tt.expected)
			}
		})
	}
}

// TestHighlightLineWithTab verifies highlightLine handles tabs correctly
func TestHighlightLineWithTab(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		startCol int
		endCol   int
	}{
		{
			name:     "Select within tab expansion",
			input:    "\tHello",
			startCol: 0,
			endCol:   8, // Select the entire tab
		},
		{
			name:     "Select after tab",
			input:    "\tHello",
			startCol: 8,
			endCol:   13, // Select "Hello"
		},
		{
			name:     "Select crossing tab boundary",
			input:    "\tHello",
			startCol: 4,
			endCol:   10, // Partial tab + "He"
		},
		{
			name:     "Git status style with color",
			input:    "\t\x1b[31mmodified:   file.go\x1b[m",
			startCol: 8,
			endCol:   20, // Select part of the filename
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := highlightLine(tt.input, tt.startCol, tt.endCol)
			// Just verify it doesn't panic and returns something
			if len(result) == 0 {
				t.Errorf("highlightLine(%q, %d, %d) returned empty string",
					tt.input, tt.startCol, tt.endCol)
			}
			t.Logf("Input: %q, Result: %q", tt.input, result)
		})
	}
}

// TestHighlightLineSelectionStartsInTab tests that tabs are NEVER expanded to spaces
// for display purposes. Tab is treated as atomic: either fully highlighted or not at all.
func TestHighlightLineSelectionStartsInTab(t *testing.T) {
	// Simulates git status output: "  \tmodified:   file.go"
	// - Two spaces: col 0-1 (width 2)
	// - Tab at col 2, width = 8 - 2%8 = 6, so tab occupies col 2-7
	// - "m" starts at col 8
	input := "  \tmodified:   file.go"
	
	tests := []struct {
		name           string
		startCol       int
		endCol         int
		tabHighlighted bool // whether the tab should be highlighted
	}{
		{
			name:           "Selection starts at col 6 (inside tab) - tab NOT highlighted",
			startCol:       6,
			endCol:         17,
			tabHighlighted: false, // Selection starts after tab's start position
		},
		{
			name:           "Selection starts at col 8 (after tab) - tab NOT highlighted",
			startCol:       8,
			endCol:         17,
			tabHighlighted: false,
		},
		{
			name:           "Selection from col 0 to col 6 (covers tab start) - tab highlighted",
			startCol:       0,
			endCol:         6,
			tabHighlighted: true, // Selection covers tabStart (col 2)
		},
		{
			name:           "Selection from col 0 to col 8 (full line start) - tab highlighted",
			startCol:       0,
			endCol:         8,
			tabHighlighted: true,
		},
		{
			name:           "Selection from col 2 (exactly at tab) - tab highlighted",
			startCol:       2,
			endCol:         17,
			tabHighlighted: true, // startCol == tabStart
		},
	}
	
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := highlightLine(input, tt.startCol, tt.endCol)
			// Tab should ALWAYS be preserved (never expanded)
			hasTab := strings.Contains(stripANSI(result), "\t")
			if !hasTab {
				t.Errorf("Tab should never be expanded to spaces! Result: %q", result)
			}
			
			// Check if tab is highlighted (has inverse video before it)
			// The pattern is: spaces + (inverse on) + tab OR spaces + tab (no inverse)
			tabIsHighlighted := strings.Contains(result, "\x1b[7m\t") || 
				strings.Contains(result, "\x1b[7m  \t") // inverse before spaces+tab
			
			// More robust check: find where tab is and check if inverse is active there
			parts := strings.Split(result, "\t")
			if len(parts) >= 1 {
				beforeTab := parts[0]
				// Count inverse on/off to determine state
				onCount := strings.Count(beforeTab, "\x1b[7m")
				offCount := strings.Count(beforeTab, "\x1b[27m")
				tabIsHighlighted = onCount > offCount
			}
			
			if tt.tabHighlighted && !tabIsHighlighted {
				t.Errorf("Expected tab to be highlighted, but it wasn't. Result: %q", result)
			}
			if !tt.tabHighlighted && tabIsHighlighted {
				t.Errorf("Expected tab to NOT be highlighted, but it was. Result: %q", result)
			}
			t.Logf("Input: %q [%d,%d) -> Result: %q, tabHighlighted=%v", input, tt.startCol, tt.endCol, result, tabIsHighlighted)
		})
	}
}

// TestSliceDisplayWithTab verifies sliceDisplay handles tabs correctly
func TestSliceDisplayWithTab(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		startCol int
		endCol   int
		expected string
	}{
		{
			name:     "Slice from tab start - gets partial spaces",
			input:    "\tHello",
			startCol: 0,
			endCol:   4,
			expected: "    ", // First 4 spaces of expanded tab (selection starts at tab start)
		},
		{
			name:     "Slice after tab",
			input:    "\tHello",
			startCol: 8,
			endCol:   13,
			expected: "Hello",
		},
		{
			name:     "Slice starting in middle of tab - tab skipped",
			input:    "\tHello",
			startCol: 6,
			endCol:   10,
			expected: "He", // Tab is skipped because selection starts in middle, only "He" copied
		},
		{
			name:     "Tab after text - full selection",
			input:    "x\ty",
			startCol: 0,
			endCol:   9,
			expected: "x       y", // "x" + 7 spaces from tab + "y" (selection starts at 0, covers tab start)
		},
		{
			name:     "Git status style - selection starts in tab",
			input:    "  \tmodified:",
			startCol: 6, // In middle of tab (tab is at col 2, width 6)
			endCol:   17,
			expected: "modified:", // Tab skipped, only content after tab
		},
		{
			name:     "Git status style - selection from line start",
			input:    "  \tmodified:",
			startCol: 0,
			endCol:   17,
			expected: "        modified:", // 2 spaces + 6 spaces from tab + "modified:"
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := sliceDisplay(tt.input, tt.startCol, tt.endCol)
			if result != tt.expected {
				t.Errorf("sliceDisplay(%q, %d, %d) = %q, expected %q",
					tt.input, tt.startCol, tt.endCol, result, tt.expected)
			}
		})
	}
}
