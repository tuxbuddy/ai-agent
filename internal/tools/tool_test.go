package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGlobTool(t *testing.T) {
	// Create test directory structure
	tmpDir := t.TempDir()

	files := []string{
		"test1.go",
		"test2.go",
		"subdir/test3.go",
		"test.txt",
	}

	for _, file := range files {
		fullPath := filepath.Join(tmpDir, file)
		dir := filepath.Dir(fullPath)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatalf("Failed to create directory: %v", err)
		}
		if err := os.WriteFile(fullPath, []byte("test content"), 0644); err != nil {
			t.Fatalf("Failed to create file: %v", err)
		}
	}

	// Test glob search
	tool := GlobTool()
	ctx := context.Background()

	result, err := tool.Handler(ctx, map[string]interface{}{
		"pattern":  "*.go",
		"dir_path": tmpDir,
	})

	if err != nil {
		t.Fatalf("Glob failed: %v", err)
	}

	if !strings.Contains(result, "test1.go") || !strings.Contains(result, "test2.go") {
		t.Errorf("Expected to find .go files in result, got: %s", result)
	}
}

func TestSmartEditTool(t *testing.T) {
	// Create test file
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.go")

	originalContent := `package main

func add(a, b int) int {
	return a + b
}
`

	if err := os.WriteFile(testFile, []byte(originalContent), 0644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	// Test smart edit - exact match
	tool := SmartEditTool()
	ctx := context.Background()

	result, err := tool.Handler(ctx, map[string]interface{}{
		"file_path":   testFile,
		"instruction": "Add subtract function",
		"old_string": `package main

func add(a, b int) int {
	return a + b
}`,
		"new_string": `package main

func add(a, b int) int {
	return a + b
}

func subtract(a, b int) int {
	return a - b
}`,
		"expected_replacements": 1,
	})

	if err != nil {
		t.Fatalf("Smart edit failed: %v", err)
	}

	if !strings.Contains(result, "Successfully modified") {
		t.Errorf("Expected success message, got: %s", result)
	}

	// Verify the file was modified
	newContent, err := os.ReadFile(testFile)
	if err != nil {
		t.Fatalf("Failed to read modified file: %v", err)
	}

	if !strings.Contains(string(newContent), "subtract") {
		t.Errorf("Expected file to contain 'subtract', got: %s", string(newContent))
	}
}

func TestReadManyFilesTool(t *testing.T) {
	// Create test directory with multiple files
	tmpDir := t.TempDir()

	files := map[string]string{
		"file1.txt": "Content of file 1",
		"file2.txt": "Content of file 2",
		"file3.md":  "# Markdown file",
	}

	for name, content := range files {
		fullPath := filepath.Join(tmpDir, name)
		if err := os.WriteFile(fullPath, []byte(content), 0644); err != nil {
			t.Fatalf("Failed to create file: %v", err)
		}
	}

	// Test read many files with absolute paths
	tool := ReadManyFilesTool()
	ctx := context.Background()

	result, err := tool.Handler(ctx, map[string]interface{}{
		"include": []interface{}{
			filepath.Join(tmpDir, "file1.txt"),
			filepath.Join(tmpDir, "file2.txt"),
			filepath.Join(tmpDir, "file3.md"),
		},
		"respect_git_ignore":   false,
		"use_default_excludes": false,
		"recursive":            false,
	})

	if err != nil {
		t.Fatalf("Read many files failed: %v", err)
	}

	t.Logf("Result: %s", result)

	if !strings.Contains(result, "file1.txt") {
		t.Errorf("Expected to find file1.txt in result")
	}

	if !strings.Contains(result, "Content of file 1") {
		t.Errorf("Expected to find file content in result")
	}
}

func TestToolRegistry(t *testing.T) {
	registry := NewRegistry()

	// Register enhanced tools
	registry.Register(RipGrepTool())
	registry.Register(GlobTool())
	registry.Register(SmartEditTool())
	registry.Register(ReadManyFilesTool())

	// Test tool retrieval
	tools := []string{"search_text", "find_files", "smart_edit", "read_many_files"}

	for _, name := range tools {
		tool, ok := registry.Get(name)
		if !ok {
			t.Errorf("Expected to find tool: %s", name)
		}
		if tool.Name != name {
			t.Errorf("Tool name mismatch: expected %s, got %s", name, tool.Name)
		}
	}

	// Test list all tools
	allTools := registry.List()
	if len(allTools) != 4 {
		t.Errorf("Expected 4 tools, got %d", len(allTools))
	}
}

func TestBuiltinTools(t *testing.T) {
	registry := NewRegistry()
	RegisterBuiltinTools(registry)

	// Test that builtin tools are registered
	builtinTools := []string{"read_file", "write_file", "execute_command"}

	for _, name := range builtinTools {
		tool, ok := registry.Get(name)
		if !ok {
			t.Errorf("Expected to find builtin tool: %s", name)
		}
		if tool.Name != name {
			t.Errorf("Tool name mismatch: expected %s, got %s", name, tool.Name)
		}
	}
}
