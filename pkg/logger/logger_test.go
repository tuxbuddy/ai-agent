package logger

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNewLogger(t *testing.T) {
	tmpFile, err := os.CreateTemp("", "logger_test_*.log")
	if err != nil {
		t.Fatalf("Failed to create temp file: %v", err)
	}
	defer os.Remove(tmpFile.Name())
	tmpFile.Close()

	l, err := New(tmpFile.Name(), LevelDebug, "")
	if err != nil {
		t.Fatalf("Failed to create logger: %v", err)
	}
	if l == nil {
		t.Fatal("Logger should not be nil")
	}
	if l.GetLevel() != LevelDebug {
		t.Errorf("Expected default level DEBUG, got %v", l.GetLevel())
	}
}

func TestLoggerWithWriter(t *testing.T) {
	var buf bytes.Buffer
	l := NewWithWriter(&buf, LevelDebug, "test")

	l.Debug("debug message")
	l.Info("info message")
	l.Warn("warn message")
	l.Error("error message")

	output := buf.String()

	if !strings.Contains(output, "[DEBUG]") {
		t.Error("Expected DEBUG level in output")
	}
	if !strings.Contains(output, "[INFO ]") {
		t.Error("Expected INFO level in output")
	}
	if !strings.Contains(output, "[WARN ]") {
		t.Error("Expected WARN level in output")
	}
	if !strings.Contains(output, "[ERROR]") {
		t.Error("Expected ERROR level in output")
	}
	if !strings.Contains(output, "[test]") {
		t.Error("Expected module name in output")
	}
	if !strings.Contains(output, "debug message") {
		t.Error("Expected debug message in output")
	}
}

func TestLoggerLevelFiltering(t *testing.T) {
	var buf bytes.Buffer
	l := NewWithWriter(&buf, LevelWarn, "")

	l.Debug("debug message")
	l.Info("info message")
	l.Warn("warn message")
	l.Error("error message")

	output := buf.String()

	if strings.Contains(output, "debug message") {
		t.Error("Debug message should be filtered out")
	}
	if strings.Contains(output, "info message") {
		t.Error("Info message should be filtered out")
	}
	if !strings.Contains(output, "warn message") {
		t.Error("Expected warn message in output")
	}
	if !strings.Contains(output, "error message") {
		t.Error("Expected error message in output")
	}
}

func TestLoggerWithModule(t *testing.T) {
	var buf bytes.Buffer
	parentLogger := NewWithWriter(&buf, LevelDebug, "parent")
	childLogger := parentLogger.WithModule("child")

	parentLogger.Info("parent message")
	childLogger.Info("child message")

	output := buf.String()

	if !strings.Contains(output, "[parent]") {
		t.Error("Expected parent module in output")
	}
	if !strings.Contains(output, "[child]") {
		t.Error("Expected child module in output")
	}
}

func TestLoggerFormatting(t *testing.T) {
	var buf bytes.Buffer
	l := NewWithWriter(&buf, LevelDebug, "")

	l.Debug("value is %d", 42)
	l.Info("name is %s", "test")

	output := buf.String()

	if !strings.Contains(output, "value is 42") {
		t.Error("Expected formatted debug message")
	}
	if !strings.Contains(output, "name is test") {
		t.Error("Expected formatted info message")
	}
}

func TestLevelString(t *testing.T) {
	tests := []struct {
		level    Level
		expected string
	}{
		{LevelDebug, "DEBUG"},
		{LevelInfo, "INFO"},
		{LevelWarn, "WARN"},
		{LevelError, "ERROR"},
	}

	for _, tt := range tests {
		result := tt.level.String()
		if result != tt.expected {
			t.Errorf("Level(%d).String() = %q, expected %q", tt.level, result, tt.expected)
		}
	}
}

func TestInitDefaultFileLogger(t *testing.T) {
	// Save original default logger
	originalDefault := Default()
	defer SetDefault(originalDefault)

	tmpFile, err := os.CreateTemp("", "default_logger_test_*.log")
	if err != nil {
		t.Fatalf("Failed to create temp file: %v", err)
	}
	defer os.Remove(tmpFile.Name())
	tmpFile.Close()

	// Initialize default file logger
	err = InitDefaultFileLogger(tmpFile.Name(), LevelInfo)
	if err != nil {
		t.Fatalf("InitDefaultFileLogger failed: %v", err)
	}

	// Write log using default logger
	Default().Info("test message from default logger")

	// Verify log was written to file
	content, err := os.ReadFile(tmpFile.Name())
	if err != nil {
		t.Fatalf("Failed to read log file: %v", err)
	}

	if !strings.Contains(string(content), "test message from default logger") {
		t.Error("Expected log message in file")
	}
	if !strings.Contains(string(content), "[INFO ]") {
		t.Error("Expected INFO level in file")
	}
}

func TestDefaultLoggerInitiallyDiscardsOutput(t *testing.T) {
	// The default logger should initially use io.Discard
	// This test verifies that before InitDefaultFileLogger is called,
	// logs are discarded (not written to stderr which would pollute UI)

	// We can't easily test that output goes to io.Discard,
	// but we can verify that calling Default() doesn't panic
	// and that the logger is usable
	l := Default()
	if l == nil {
		t.Fatal("Default logger should not be nil")
	}

	// Should not panic when logging
	l.Info("this should be discarded")
}

func TestInitDefaultFileLoggerRotation(t *testing.T) {
	t.Setenv("AI_LOG_ROTATE_MAX_MB", "1")
	t.Setenv("AI_LOG_ROTATE_MAX_AGE", "1")
	t.Setenv("AI_LOG_ROTATE_MAX_BACKUPS", "2")
	t.Setenv("LOG_LEVEL", "info")

	dir := t.TempDir()
	logPath := filepath.Join(dir, "rotate.log")

	l, err := New(logPath, LevelInfo, "rotate-test")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// RotatingSink（lumberjack）的轮转/压缩在后台协程落地；defer 里先 Close
	// 再给足落地时间，否则 t.TempDir() 自动清理会撞上"目录非空"竞态。
	defer func() {
		_ = l.Close()
		time.Sleep(200 * time.Millisecond)
	}()

	// 写 >1MB 触发轮转。
	line := strings.Repeat("x", 1024) + "\n"
	for i := 0; i < 1100; i++ { // ~1.1MB
		l.Info("%s", line)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	rotated := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "rotate") {
			rotated++
		}
	}
	if rotated < 2 {
		t.Errorf("expected rotated files (current + backup), got %d entries: %v", rotated, entries)
	}
}
