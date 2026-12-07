package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	MaxFilesPerBatch   = 100
	MaxFileSizeBytes   = 1024 * 1024 // 1MB
	DefaultSeparator   = "--- %s ---"
	DefaultTerminator  = "\n--- End of content ---"
)

// ReadManyFilesParams defines parameters for batch file reading
type ReadManyFilesParams struct {
	Include              []string `json:"include"`
	Exclude              []string `json:"exclude,omitempty"`
	Recursive            bool     `json:"recursive,omitempty"`
	UseDefaultExcludes   bool     `json:"use_default_excludes,omitempty"`
	RespectGitIgnore     bool     `json:"respect_git_ignore,omitempty"`
}

// ReadManyFilesTool creates a tool for reading multiple files at once
func ReadManyFilesTool() *Tool {
	return &Tool{
		Name:        "read_many_files",
		Description: "Reads content from multiple files specified by glob patterns. Concatenates text file content into a single string. Useful for getting an overview of a codebase, reviewing multiple files simultaneously, or gathering context from configuration files. Uses '--- {filePath} ---' separator between files.",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"include": map[string]interface{}{
					"type": "array",
					"items": map[string]interface{}{
						"type": "string",
					},
					"description": "An array of glob patterns or paths. Examples: [\"src/**/*.ts\"], [\"README.md\", \"docs/*.md\"]",
					"minItems":    1,
				},
				"exclude": map[string]interface{}{
					"type": "array",
					"items": map[string]interface{}{
						"type": "string",
					},
					"description": "Optional. Glob patterns for files/directories to exclude. Example: [\"**/*.log\", \"temp/\"]",
				},
				"recursive": map[string]interface{}{
					"type":        "boolean",
					"description": "Optional. Whether to search recursively (primarily controlled by `**` in glob patterns). Defaults to true.",
					"default":     true,
				},
				"use_default_excludes": map[string]interface{}{
					"type":        "boolean",
					"description": "Optional. Whether to apply default exclusion patterns (e.g., node_modules, .git, binary files). Defaults to true.",
					"default":     true,
				},
				"respect_git_ignore": map[string]interface{}{
					"type":        "boolean",
					"description": "Optional. Whether to respect .gitignore patterns. Defaults to true.",
					"default":     true,
				},
			},
			"required": []string{"include"},
		},
		Handler: readManyFilesHandler,
	}
}

func readManyFilesHandler(ctx context.Context, params map[string]interface{}) (string, error) {
	// Parse parameters
	var p ReadManyFilesParams
	data, err := json.Marshal(params)
	if err != nil {
		return "", fmt.Errorf("failed to marshal params: %w", err)
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return "", fmt.Errorf("failed to parse params: %w", err)
	}

	// Set defaults
	if params["use_default_excludes"] == nil {
		p.UseDefaultExcludes = true
	}
	if params["respect_git_ignore"] == nil {
		p.RespectGitIgnore = true
	}
	if params["recursive"] == nil {
		p.Recursive = true
	}

	// Get default excludes
	var excludePatterns []string
	if p.UseDefaultExcludes {
		excludePatterns = getDefaultExcludes()
	}
	excludePatterns = append(excludePatterns, p.Exclude...)

	// Load gitignore patterns
	var gitignorePatterns []string
	if p.RespectGitIgnore {
		gitignorePatterns = loadGitIgnorePatterns(".")
	}

	// Find matching files
	var allFiles []string
	for _, pattern := range p.Include {
		files, err := findFilesForPattern(pattern, p.Recursive)
		if err != nil {
			continue // Skip patterns that don't match
		}
		allFiles = append(allFiles, files...)
	}

	// Remove duplicates
	allFiles = uniqueStrings(allFiles)

	// Filter files
	var filesToRead []string
	var skipped []string

	for _, file := range allFiles {
		// Check excludes
		if matchesAnyPattern(file, excludePatterns) {
			skipped = append(skipped, file)
			continue
		}

		// Check gitignore
		if p.RespectGitIgnore && matchesAnyPattern(file, gitignorePatterns) {
			skipped = append(skipped, file)
			continue
		}

		// Check file size
		info, err := os.Stat(file)
		if err != nil {
			skipped = append(skipped, file)
			continue
		}

		if info.Size() > MaxFileSizeBytes {
			skipped = append(skipped, file)
			continue
		}

		filesToRead = append(filesToRead, file)
	}

	// Limit number of files
	if len(filesToRead) > MaxFilesPerBatch {
		skipped = append(skipped, filesToRead[MaxFilesPerBatch:]...)
		filesToRead = filesToRead[:MaxFilesPerBatch]
	}

	// Read files
	var result strings.Builder
	var successCount int

	for _, file := range filesToRead {
		content, err := os.ReadFile(file)
		if err != nil {
			skipped = append(skipped, file)
			continue
		}

		// Check if content is text
		if !isTextFile(content) {
			skipped = append(skipped, file)
			continue
		}

		separator := fmt.Sprintf(DefaultSeparator, file)
		result.WriteString(separator)
		result.WriteString("\n\n")
		result.WriteString(string(content))
		result.WriteString("\n\n")

		successCount++
	}

	if successCount > 0 {
		result.WriteString(DefaultTerminator)
	}

	// Build summary
	var summary strings.Builder
	summary.WriteString(fmt.Sprintf("Successfully read and concatenated content from %d file(s).\n", successCount))
	
	if successCount > 0 && successCount <= 10 {
		summary.WriteString("\nProcessed Files:\n")
		for _, file := range filesToRead[:successCount] {
			summary.WriteString(fmt.Sprintf("- %s\n", file))
		}
	}

	if len(skipped) > 0 {
		summary.WriteString(fmt.Sprintf("\nSkipped %d file(s) (excluded, too large, or binary)\n", len(skipped)))
	}

	if successCount == 0 {
		return "No files were read based on the criteria.", nil
	}

	summary.WriteString("\n")
	summary.WriteString(result.String())

	return summary.String(), nil
}

// findFilesForPattern finds files matching a pattern
func findFilesForPattern(pattern string, recursive bool) ([]string, error) {
	var files []string

	if recursive || strings.Contains(pattern, "**") {
		// Walk directory tree
		baseDir := "."
		if !strings.HasPrefix(pattern, "**") {
			parts := strings.Split(pattern, "**")
			if len(parts) > 0 && parts[0] != "" {
				baseDir = strings.TrimSuffix(parts[0], "/")
			}
		}

		err := filepath.WalkDir(baseDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}

			if d.IsDir() {
				return nil
			}

			matched, err := matchGlobPattern(path, pattern)
			if err != nil {
				return nil
			}

			if matched {
				files = append(files, path)
			}

			return nil
		})

		if err != nil {
			return nil, err
		}
	} else {
		// Use simple glob
		matches, err := filepath.Glob(pattern)
		if err != nil {
			return nil, err
		}

		for _, match := range matches {
			info, err := os.Stat(match)
			if err != nil {
				continue
			}
			if !info.IsDir() {
				files = append(files, match)
			}
		}
	}

	return files, nil
}

// matchGlobPattern matches a path against a glob pattern with ** support
func matchGlobPattern(path, pattern string) (bool, error) {
	// Simple implementation - can be improved
	if strings.Contains(pattern, "**") {
		parts := strings.Split(pattern, "**")
		if len(parts) == 2 {
			prefix := strings.TrimSuffix(parts[0], "/")
			suffix := strings.TrimPrefix(parts[1], "/")

			if prefix != "" && !strings.HasPrefix(path, prefix) {
				return false, nil
			}

			if suffix != "" {
				matched, err := filepath.Match(suffix, filepath.Base(path))
				if err != nil {
					return false, err
				}
				return matched, nil
			}

			return true, nil
		}
	}

	return filepath.Match(pattern, filepath.Base(path))
}

// getDefaultExcludes returns default exclusion patterns
func getDefaultExcludes() []string {
	return []string{
		"node_modules/**",
		".git/**",
		"vendor/**",
		"dist/**",
		"build/**",
		"*.log",
		"*.tmp",
		"*.swp",
		"*.exe",
		"*.dll",
		"*.so",
		"*.dylib",
		"*.jpg",
		"*.jpeg",
		"*.png",
		"*.gif",
		"*.pdf",
		"*.zip",
		"*.tar.gz",
	}
}

// matchesAnyPattern checks if a path matches any pattern
func matchesAnyPattern(path string, patterns []string) bool {
	for _, pattern := range patterns {
		// Remove leading/trailing slashes
		pattern = strings.Trim(pattern, "/")

		// Check if path contains pattern
		if strings.Contains(path, pattern) {
			return true
		}

		// Try glob match
		matched, err := filepath.Match(pattern, filepath.Base(path))
		if err == nil && matched {
			return true
		}
	}

	return false
}

// isTextFile checks if content is likely text
func isTextFile(content []byte) bool {
	if len(content) == 0 {
		return true
	}

	// Check for null bytes (binary indicator)
	for _, b := range content[:min(len(content), 8192)] {
		if b == 0 {
			return false
		}
	}

	return true
}

// uniqueStrings removes duplicates from a string slice
func uniqueStrings(slice []string) []string {
	seen := make(map[string]bool)
	result := []string{}

	for _, item := range slice {
		if !seen[item] {
			seen[item] = true
			result = append(result, item)
		}
	}

	return result
}

// min returns the minimum of two integers
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
