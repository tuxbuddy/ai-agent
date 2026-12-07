package shell

import (
	"bytes"
	"strings"
	"testing"
)

// --- Terminal Renderer Tests ---

func TestColorConstants(t *testing.T) {
	// Verify all color constants are non-empty ANSI escape sequences
	colors := []struct {
		name  string
		value string
	}{
		{"reset", colorReset},
		{"bold", colorBold},
		{"dim", colorDim},
		{"italic", colorItalic},
		{"red", colorRed},
		{"green", colorGreen},
		{"yellow", colorYellow},
		{"blue", colorBlue},
		{"magenta", colorMagenta},
		{"cyan", colorCyan},
		{"gray", colorGray},
		{"white", colorWhite},
	}

	for _, c := range colors {
		if !strings.HasPrefix(c.value, "\033[") {
			t.Errorf("color %s should start with ESC[, got %q", c.name, c.value)
		}
	}
}

func TestBoxDrawingConstants(t *testing.T) {
	constants := map[string]string{
		"topLeft":     boxTopLeft,
		"topRight":    boxTopRight,
		"bottomLeft":  boxBottomLeft,
		"bottomRight": boxBottomRight,
		"horizontal":  boxHorizontal,
		"vertical":    boxVertical,
		"teeRight":    boxTeeRight,
		"teeLeft":     boxTeeLeft,
		"cross":       boxCross,
	}

	for name, val := range constants {
		if val == "" {
			t.Errorf("box drawing constant %s should not be empty", name)
		}
	}
}

func TestSpinnerFrames(t *testing.T) {
	if len(spinnerFrames) == 0 {
		t.Error("spinner frames should not be empty")
	}
	if len(spinnerFrames) != 10 {
		t.Errorf("expected 10 spinner frames, got %d", len(spinnerFrames))
	}
}

func TestNewSpinner(t *testing.T) {
	var buf bytes.Buffer
	sp := NewSpinner(&buf, "Loading...")

	if sp == nil {
		t.Fatal("expected non-nil spinner")
	}
	if sp.label != "Loading..." {
		t.Errorf("expected label 'Loading...', got '%s'", sp.label)
	}
	if sp.running {
		t.Error("spinner should not be running initially")
	}
}

func TestSpinner_StartStop(t *testing.T) {
	var buf bytes.Buffer
	sp := NewSpinner(&buf, "Test")

	sp.Start()
	if !sp.running {
		t.Error("spinner should be running after Start")
	}

	sp.Stop(true, "Done")
	if sp.running {
		t.Error("spinner should not be running after Stop")
	}
}

func TestSpinner_DoubleStart(t *testing.T) {
	var buf bytes.Buffer
	sp := NewSpinner(&buf, "Test")

	sp.Start()
	sp.Start() // Should not panic
	sp.Stop(true, "Done")
}

func TestSpinner_StopWithoutStart(t *testing.T) {
	var buf bytes.Buffer
	sp := NewSpinner(&buf, "Test")

	// Should not panic
	sp.Stop(true, "Done")
}

func TestSpinner_FailureIcon(t *testing.T) {
	var buf bytes.Buffer
	sp := NewSpinner(&buf, "Test")

	sp.Start()
	sp.Stop(false, "Failed")

	output := buf.String()
	if !strings.Contains(output, "[x]") {
		t.Error("failure stop should contain [x]")
	}
}

func TestRenderSeparatorLine(t *testing.T) {
	var buf bytes.Buffer
	RenderSeparatorLine(&buf, 20)

	output := buf.String()
	if !strings.Contains(output, boxHorizontal) {
		t.Error("separator line should contain horizontal box character")
	}
}

func TestRenderSeparatorLine_ZeroWidth(t *testing.T) {
	var buf bytes.Buffer
	RenderSeparatorLine(&buf, 0) // Should use default width 40

	output := buf.String()
	if output == "" {
		t.Error("separator should produce output even with 0 width")
	}
}

func TestRenderBoxedText(t *testing.T) {
	var buf bytes.Buffer
	RenderBoxedText(&buf, "Title", "Hello World", 40)

	output := buf.String()
	if !strings.Contains(output, "Title") {
		t.Error("boxed text should contain title")
	}
	if !strings.Contains(output, "Hello World") {
		t.Error("boxed text should contain content")
	}
	if !strings.Contains(output, boxTopLeft) {
		t.Error("boxed text should contain top-left corner")
	}
	if !strings.Contains(output, boxBottomLeft) {
		t.Error("boxed text should contain bottom-left corner")
	}
}

func TestRenderBoxedText_NoTitle(t *testing.T) {
	var buf bytes.Buffer
	RenderBoxedText(&buf, "", "Content", 40)

	output := buf.String()
	if !strings.Contains(output, "Content") {
		t.Error("boxed text should contain content")
	}
}

func TestRenderBoxedText_MultiLine(t *testing.T) {
	var buf bytes.Buffer
	RenderBoxedText(&buf, "Title", "Line 1\nLine 2\nLine 3", 40)

	output := buf.String()
	if !strings.Contains(output, "Line 1") {
		t.Error("should contain Line 1")
	}
	if !strings.Contains(output, "Line 2") {
		t.Error("should contain Line 2")
	}
	if !strings.Contains(output, "Line 3") {
		t.Error("should contain Line 3")
	}
}

func TestRenderBoxedText_SmallWidth(t *testing.T) {
	var buf bytes.Buffer
	// Should not panic with small width
	RenderBoxedText(&buf, "T", "C", 2)
}

func TestRenderRiskBanner(t *testing.T) {
	tests := []struct {
		level string
		icon  string
	}{
		{"LOW", "[!]"},
		{"MEDIUM", "[!]"},
		{"HIGH", "[!]"},
		{"CRITICAL", "[!]"},
		{"UNKNOWN", "[i]"},
	}

	for _, tt := range tests {
		var buf bytes.Buffer
		RenderRiskBanner(&buf, tt.level, "Test description")

		output := buf.String()
		if !strings.Contains(output, tt.level) {
			t.Errorf("risk banner for %s should contain level name", tt.level)
		}
		if !strings.Contains(output, "Test description") {
			t.Errorf("risk banner for %s should contain description", tt.level)
		}
	}
}

func TestRenderConfirmationPrompt(t *testing.T) {
	var buf bytes.Buffer
	RenderConfirmationPrompt(&buf)

	output := buf.String()
	if !strings.Contains(output, "Execute") {
		t.Error("confirmation prompt should contain 'Execute'")
	}
	if !strings.Contains(output, "Reject") {
		t.Error("confirmation prompt should contain 'Reject'")
	}
	if !strings.Contains(output, "Edit") {
		t.Error("confirmation prompt should contain 'Edit'")
	}
}
