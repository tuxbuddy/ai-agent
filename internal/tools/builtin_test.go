package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuiltinToolsRegistration(t *testing.T) {
	registry := NewRegistry()
	RegisterBuiltinTools(registry)

	expectedTools := []string{
		"read_file",
		"write_file",
		"execute_command",
	}

	for _, toolName := range expectedTools {
		tool, ok := registry.Get(toolName)
		if !ok {
			t.Errorf("Expected tool %s not registered", toolName)
		} else {
			if tool.Name != toolName {
				t.Errorf("Tool name mismatch: expected %s, got %s", toolName, tool.Name)
			}
			if tool.Handler == nil {
				t.Errorf("Tool %s has no handler", toolName)
			}
		}
	}

	allTools := registry.List()
	if len(allTools) != len(expectedTools) {
		t.Errorf("Expected %d tools, got %d", len(expectedTools), len(allTools))
	}
}

func TestFileReadTool(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.txt")
	testContent := "Hello, World!"

	if err := os.WriteFile(testFile, []byte(testContent), 0644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	tool := FileReadTool()
	params := map[string]interface{}{
		"file_path": testFile,
	}

	result, err := tool.Handler(context.Background(), params)
	if err != nil {
		t.Fatalf("FileReadTool failed: %v", err)
	}

	if result != testContent {
		t.Errorf("Expected content %s, got %s", testContent, result)
	}
}

func TestFileReadTool_NonExistent(t *testing.T) {
	tool := FileReadTool()
	params := map[string]interface{}{
		"file_path": "/non/existent/file.txt",
	}

	_, err := tool.Handler(context.Background(), params)
	if err == nil {
		t.Error("Expected error for non-existent file")
	}
}

func TestFileWriteTool(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "output.txt")
	testContent := "Test output"

	tool := FileWriteTool()
	params := map[string]interface{}{
		"file_path": testFile,
		"content":   testContent,
	}

	result, err := tool.Handler(context.Background(), params)
	if err != nil {
		t.Fatalf("FileWriteTool failed: %v", err)
	}

	if !strings.Contains(result, "Successfully wrote") {
		t.Errorf("Expected success message, got: %s", result)
	}

	// Verify file was written
	content, err := os.ReadFile(testFile)
	if err != nil {
		t.Fatalf("Failed to read written file: %v", err)
	}

	if string(content) != testContent {
		t.Errorf("Expected file content %s, got %s", testContent, string(content))
	}
}

func TestCommandExecTool(t *testing.T) {
	tool := CommandExecTool()

	t.Run("SimpleCommand", func(t *testing.T) {
		params := map[string]interface{}{
			"command": "echo hello",
		}

		result, err := tool.Handler(context.Background(), params)
		if err != nil {
			t.Fatalf("CommandExecTool failed: %v", err)
		}

		if !strings.Contains(result, "hello") {
			t.Errorf("Expected output to contain 'hello', got: %s", result)
		}
	})

	t.Run("WithWorkDir", func(t *testing.T) {
		tmpDir := t.TempDir()
		params := map[string]interface{}{
			"command":  "pwd",
			"work_dir": tmpDir,
		}

		result, err := tool.Handler(context.Background(), params)
		if err != nil {
			t.Fatalf("CommandExecTool failed: %v", err)
		}

		result = strings.TrimSpace(result)
		// darwin 下 t.TempDir() 给出 /var/folders/...，进程实际工作目录是
		// 解析后的 /private/var/folders/...；两侧都归一后比较。
		want := tmpDir
		if resolved, err := filepath.EvalSymlinks(tmpDir); err == nil {
			want = resolved
		}
		got := result
		if resolved, err := filepath.EvalSymlinks(result); err == nil {
			got = resolved
		}
		if got != want {
			t.Errorf("Expected working directory %s, got: %s", tmpDir, result)
		}
	})

	t.Run("CommandWithSpaces", func(t *testing.T) {
		params := map[string]interface{}{
			"command": "echo hello world",
		}

		result, err := tool.Handler(context.Background(), params)
		if err != nil {
			t.Fatalf("CommandExecTool failed: %v", err)
		}

		result = strings.TrimSpace(result)
		if result != "hello world" {
			t.Errorf("Expected 'hello world', got: %s", result)
		}
	})

	t.Run("GitVersion", func(t *testing.T) {
		params := map[string]interface{}{
			"command": "git --version",
		}

		result, err := tool.Handler(context.Background(), params)
		if err != nil {
			t.Fatalf("CommandExecTool failed: %v", err)
		}

		if !strings.Contains(strings.ToLower(result), "git version") {
			t.Errorf("Expected git version output, got: %s", result)
		}
	})

	t.Run("PipeCommand", func(t *testing.T) {
		params := map[string]interface{}{
			"command": "echo 'line1\nline2\nline3' | head -2",
		}

		result, err := tool.Handler(context.Background(), params)
		if err != nil {
			t.Fatalf("CommandExecTool failed: %v", err)
		}

		if !strings.Contains(result, "line1") {
			t.Errorf("Expected output to contain 'line1', got: %s", result)
		}
	})

	t.Run("EmptyCommand", func(t *testing.T) {
		params := map[string]interface{}{
			"command": "",
		}

		_, err := tool.Handler(context.Background(), params)
		if err == nil {
			t.Error("Expected error for empty command")
		}
	})
}
