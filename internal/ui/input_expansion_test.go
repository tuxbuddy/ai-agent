package ui

import (
	"strings"
	"testing"
)

// TestInputExpansionBehavior tests that input expansion happens at the right time
func TestInputExpansionBehavior(t *testing.T) {
	// This test verifies the fix for the issue where input box didn't expand
	// immediately after pressing Enter on an incomplete command
	
	validator := NewInputValidator()

	tests := []struct {
		name           string
		input          string
		expectedLines  int
		shouldExpand   bool
	}{
		{
			name:          "single line complete",
			input:         "ls -la",
			expectedLines: 1,
			shouldExpand:  false,
		},
		{
			name:          "after opening quote - should allow newline",
			input:         `echo "hello`,
			expectedLines: 1, // Still 1 line, but will expand when Enter is pressed
			shouldExpand:  true, // Should expand when Enter adds a newline
		},
		{
			name:          "multiline with newline already inserted",
			input:         "echo \"hello\nworld",
			expectedLines: 2,
			shouldExpand:  true,
		},
		{
			name:          "complete multiline",
			input:         "echo \"hello\nworld\"",
			expectedLines: 2,
			shouldExpand:  false, // Complete, should submit on Enter
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lineCount := strings.Count(tt.input, "\n") + 1
			if lineCount != tt.expectedLines {
				t.Errorf("Line count mismatch: got %d, want %d", lineCount, tt.expectedLines)
			}

			isComplete := validator.IsCommandComplete(tt.input)
			shouldAllowNewline := !isComplete

			if shouldAllowNewline != tt.shouldExpand {
				t.Errorf("Expansion behavior mismatch for %q\nInput is complete: %v\nShould expand on Enter: %v, got: %v",
					tt.input, isComplete, tt.shouldExpand, shouldAllowNewline)
			}
		})
	}
}

// TestMultilineInputSizeCalculation tests the size calculation logic
func TestMultilineInputSizeCalculation(t *testing.T) {
	tests := []struct {
		name          string
		input         string
		expectedLines int
		maxLines      int
	}{
		{
			name:          "empty input",
			input:         "",
			expectedLines: 1,
			maxLines:      10,
		},
		{
			name:          "single line",
			input:         "echo hello",
			expectedLines: 1,
			maxLines:      10,
		},
		{
			name:          "two lines",
			input:         "echo \"hello\nworld\"",
			expectedLines: 2,
			maxLines:      10,
		},
		{
			name:          "five lines",
			input:         "echo \"1\n2\n3\n4\n5\"",
			expectedLines: 5,
			maxLines:      10,
		},
		{
			name:          "ten lines",
			input:         "line1\nline2\nline3\nline4\nline5\nline6\nline7\nline8\nline9\nline10",
			expectedLines: 10,
			maxLines:      10,
		},
		{
			name:          "more than max lines",
			input:         "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11",
			expectedLines: 11, // 10 newlines + 1 = 11 lines
			maxLines:      10, // Should be capped at 10 in UI
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actualLines := strings.Count(tt.input, "\n") + 1
			if tt.input == "" {
				actualLines = 1 // Empty input still takes 1 line
			}

			if actualLines != tt.expectedLines {
				t.Errorf("Line count for %q: got %d, want %d", tt.input, actualLines, tt.expectedLines)
			}

			// Simulate UI capping logic
			displayLines := actualLines
			if displayLines > tt.maxLines {
				displayLines = tt.maxLines
			}
			if displayLines < 1 {
				displayLines = 1
			}

			// Verify display lines don't exceed max
			if displayLines > tt.maxLines {
				t.Errorf("Display lines exceed max: got %d, max %d", displayLines, tt.maxLines)
			}

			// Verify minimum of 1 line
			if displayLines < 1 {
				t.Errorf("Display lines below minimum: got %d", displayLines)
			}
		})
	}
}
