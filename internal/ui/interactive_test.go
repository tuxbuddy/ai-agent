package ui

import "testing"

// NOTE: TestInteractiveCommandDetector and TestDetectFromCommand were removed
// because IsInteractive() and DetectFromCommand() methods no longer exist.
// The current design uses ScanOutput() to detect interactive mode from PTY output,
// not from command prediction.

func TestScanOutput(t *testing.T) {
	tests := []struct {
		name     string
		data     []byte
		expected bool
	}{
		{
			name:     "alternate screen xterm",
			data:     []byte("\x1b[?1049h"),
			expected: true,
		},
		{
			name:     "alternate screen older",
			data:     []byte("\x1b[?47h"),
			expected: true,
		},
		{
			name:     "alternate screen variant",
			data:     []byte("\x1b[?1047h"),
			expected: true,
		},
		{
			name:     "normal output",
			data:     []byte("Hello, World!\n"),
			expected: false,
		},
		{
			name:     "color codes only",
			data:     []byte("\x1b[32mGreen text\x1b[0m"),
			expected: false,
		},
		{
			name:     "mixed with alternate screen",
			data:     []byte("\x1b[2J\x1b[H\x1b[?1049hWelcome to vim"),
			expected: true,
		},
	}
	
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			detector := NewInteractiveCommandDetector()
			detector.ResetScan()
			result := detector.ScanOutput(tt.data)
			if result != tt.expected {
				t.Errorf("ScanOutput(%q) = %v, want %v", tt.data, result, tt.expected)
			}
		})
	}
}

func TestScanOutputDECCKM(t *testing.T) {
	// Test DECCKM + clear screen detection (used by top, htop)
	tests := []struct {
		name     string
		data     []byte
		expected bool
	}{
		{
			name:     "DECCKM + clear screen (top pattern)",
			data:     []byte("\x1b[?1h\x1b=\x1b[?25l\x1b[H\x1b[2Jtop - 15:53:53"),
			expected: true,
		},
		{
			name:     "DECCKM + hide cursor (without clear screen)",
			data:     []byte("\x1b[?1h\x1b=\x1b[?25lsome TUI output"),
			expected: true, // DECCKM + hide cursor indicates TUI mode
		},
		{
			name:     "DECCKM alone (no clear screen or hide cursor)",
			data:     []byte("\x1b[?1h\x1b=some output"),
			expected: false,
		},
		{
			name:     "clear screen alone (no DECCKM)",
			data:     []byte("\x1b[H\x1b[2Jsome output"),
			expected: false,
		},
		{
			name:     "hide cursor alone (no DECCKM)",
			data:     []byte("\x1b[?25lsome output"),
			expected: false,
		},
		{
			name:     "DECCKM + clear screen too far apart",
			data:     append([]byte("\x1b[?1h"), append(make([]byte, 600), []byte("\x1b[H\x1b[2J")...)...),
			expected: false, // Only check within first 512 bytes
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			detector := NewInteractiveCommandDetector()
			detector.ResetScan()
			result := detector.ScanOutput(tt.data)
			if result != tt.expected {
				t.Errorf("ScanOutput() = %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestScanOutputDECCKMAfter512Bytes(t *testing.T) {
	// DECCKM + clear screen should NOT trigger if it appears after 512 bytes
	detector := NewInteractiveCommandDetector()
	detector.ResetScan()

	// First, send 600 bytes of normal output
	normalData := make([]byte, 600)
	for i := range normalData {
		normalData[i] = 'a'
	}
	result := detector.ScanOutput(normalData)
	if result {
		t.Error("Should not detect full-screen from normal data")
	}

	// Now send DECCKM + clear screen - should NOT trigger because we're past 512 bytes
	result = detector.ScanOutput([]byte("\x1b[?1h\x1b[H\x1b[2J"))
	if result {
		t.Error("DECCKM + clear screen should NOT trigger after 512 bytes")
	}
}

func TestScanOutputLimit(t *testing.T) {
	detector := NewInteractiveCommandDetector()
	detector.ResetScan()
	
	// Send data exceeding scan limit without alternate screen
	largeData := make([]byte, 5000)
	for i := range largeData {
		largeData[i] = 'a'
	}
	
	result := detector.ScanOutput(largeData)
	if result {
		t.Error("ScanOutput should return false for normal data")
	}
	
	if !detector.IsScanComplete() {
		t.Error("Scan should be complete after exceeding limit")
	}
	
	// Further scans should not change result
	result = detector.ScanOutput([]byte("\x1b[?1049h"))
	if result {
		t.Error("ScanOutput should not detect after scan complete")
	}
}

func TestFullScreenSession(t *testing.T) {
	testBlock := NewCommandBlock(1, "$ ", "vim test.go")
	session := NewFullScreenSession("vim test.go", testBlock)
	
	if !session.IsActive {
		t.Error("Session should be active")
	}
	
	if session.Command != "vim test.go" {
		t.Errorf("Command = %q, want %q", session.Command, "vim test.go")
	}
	
	if session.Duration() < 0 {
		t.Error("Duration should be non-negative")
	}
	
	session.End(0)
	
	if session.IsActive {
		t.Error("Session should not be active after End")
	}
	
	if session.ExitCode != 0 {
		t.Errorf("ExitCode = %d, want 0", session.ExitCode)
	}
}
