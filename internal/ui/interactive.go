package ui

import (
	"bytes"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/ansi"
)

// InteractiveMode represents different interaction modes
type InteractiveMode int

const (
	InteractiveModeNone       InteractiveMode = iota
	InteractiveModeCommand                    // Running a command, waiting for completion
	InteractiveModeREPL                       // In a REPL/interactive session
	InteractiveModeFullScreen                 // Full-screen TUI (vim, top, htop, etc.)
)

// InteractiveCommandDetector detects if a command is interactive
type InteractiveCommandDetector struct {
	// ANSI sequence detection state
	scanBuffer    bytes.Buffer
	scanLimit     int  // Max bytes to scan for detection
	scannedBytes  int  // Bytes scanned so far
	detectedMode  InteractiveMode
	scanComplete  bool
}

// NewInteractiveCommandDetector creates a new detector
func NewInteractiveCommandDetector() *InteractiveCommandDetector {
	return &InteractiveCommandDetector{
		scanLimit:    4096, // Scan first 4KB of output
		detectedMode: InteractiveModeNone,
		scanComplete: false,
	}
}

// ResetScan resets the ANSI sequence scanner for a new command
func (d *InteractiveCommandDetector) ResetScan() {
	d.scanBuffer.Reset()
	d.scannedBytes = 0
	d.detectedMode = InteractiveModeNone
	d.scanComplete = false
}

// ScanOutput scans PTY output for ANSI sequences indicating full-screen mode
// Returns true if full-screen mode is detected
func (d *InteractiveCommandDetector) ScanOutput(data []byte) bool {
	if d.scanComplete {
		return d.detectedMode == InteractiveModeFullScreen
	}

	// Check if we've exceeded scan limit
	if d.scannedBytes >= d.scanLimit {
		d.scanComplete = true
		return false
	}

	// Determine how much to scan
	remaining := d.scanLimit - d.scannedBytes
	toScan := data
	if len(data) > remaining {
		toScan = data[:remaining]
	}
	d.scannedBytes += len(toScan)

	// Scan for alternate screen sequences
	// ESC[?1049h - Enable alternate screen buffer (xterm)
	// ESC[?1049l - Disable alternate screen buffer
	// ESC[?47h   - Enable alternate screen buffer (older)
	// ESC[?1047h - Enable alternate screen buffer (variant)
	if d.detectAlternateScreen(toScan) {
		d.detectedMode = InteractiveModeFullScreen
		d.scanComplete = true
		return true
	}

	// Check if scan limit reached
	if d.scannedBytes >= d.scanLimit {
		d.scanComplete = true
	}

	return false
}

// detectAlternateScreen checks for alternate screen buffer sequences
// and other full-screen mode indicators
func (d *InteractiveCommandDetector) detectAlternateScreen(data []byte) bool {
	// Append to buffer for partial sequence handling
	d.scanBuffer.Write(data)
	buf := d.scanBuffer.Bytes()

	// Alternate screen enable sequences (standard) - most reliable
	sequences := [][]byte{
		ansi.ByteSequences.AltScreenEnable,        // xterm alternate screen (most common)
		ansi.ByteSequences.AltScreenEnableOld,     // older alternate screen
		ansi.ByteSequences.AltScreenEnableVariant, // variant
	}

	for _, seq := range sequences {
		if bytes.Contains(buf, seq) {
			return true
		}
	}

	// DECCKM + clear screen detection for programs like `top` that don't use alternate screen
	// Programs like `top` send: DECCKMEnable + other sequences + ClearScreenAndHome
	// We check for both sequences appearing in the first 512 bytes of output
	// The sequences don't need to be adjacent - `top` has other sequences between them
	if len(buf) <= 512 {
		hasDECCKM := bytes.Contains(buf, ansi.ByteSequences.DECCKMEnable)
		hasClearScreen := bytes.Contains(buf, ansi.ByteSequences.ClearScreenAndHome) ||
			bytes.Contains(buf, ansi.ByteSequences.ClearScreenAlt)
		hasHideCursor := bytes.Contains(buf, ansi.ByteSequences.CursorHide)
		
		// Full-screen TUI typically has DECCKM + clear screen, or DECCKM + hide cursor
		if hasDECCKM && (hasClearScreen || hasHideCursor) {
			return true
		}
	}

	return false
}

// GetDetectedMode returns the detected mode after scanning
func (d *InteractiveCommandDetector) GetDetectedMode() InteractiveMode {
	return d.detectedMode
}

// IsScanComplete returns true if scanning is complete
func (d *InteractiveCommandDetector) IsScanComplete() bool {
	return d.scanComplete
}

// FullScreenSession holds state for a full-screen interactive session
type FullScreenSession struct {
	Command        string
	StartTime      time.Time
	IsActive       bool
	ExitCode       int
	ProgramStarted bool   // true after receiving alternate screen enable sequence
	ProgramExiting bool   // true after detecting exit sequence (like DECCKMDisable)
	Block          *Block // Reference to the block for this session
}

// NewFullScreenSession creates a new full-screen session
func NewFullScreenSession(command string, block *Block) *FullScreenSession {
	return &FullScreenSession{
		Command:        command,
		StartTime:      time.Now(),
		IsActive:       true,
		ExitCode:       -1,
		ProgramStarted: false, // Will be set to true when we detect alternate screen
		ProgramExiting: false, // Will be set to true when we detect exit sequence
		Block:          block,
	}
}

// Duration returns how long the session has been active
func (s *FullScreenSession) Duration() time.Duration {
	return time.Since(s.StartTime)
}

// End marks the session as ended
func (s *FullScreenSession) End(exitCode int) {
	s.IsActive = false
	s.ExitCode = exitCode
}
