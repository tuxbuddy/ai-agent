package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// GlobToolParams defines parameters for glob search
type GlobToolParams struct {
	Pattern            string `json:"pattern"`
	DirPath            string `json:"dir_path,omitempty"`
	CaseSensitive      bool   `json:"case_sensitive,omitempty"`
	RespectGitIgnore   bool   `json:"respect_git_ignore,omitempty"`
	RespectGeminiIgnore bool  `json:"respect_gemini_ignore,omitempty"`
}

// FileEntry represents a file with metadata
type FileEntry struct {
	Path    string
	ModTime time.Time
}

// GlobTool creates a tool for finding files matching glob patterns
func GlobTool() *Tool {
	return &Tool{
		Name:        "find_files",
		Description: "Efficiently finds files matching specific glob patterns (e.g., 'src/**/*.ts', '**/*.md'), returning paths sorted by modification time (newest first). Ideal for quickly locating files based on their name or path structure, especially in large codebases.",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"pattern": map[string]interface{}{
					"type":        "string",
					"description": "The glob pattern to match against (e.g., '**/*.py', 'docs/*.md'). Supports ** for recursive directory matching.",
				},
				"dir_path": map[string]interface{}{
					"type":        "string",
					"description": "Optional: The directory to search within. If omitted, searches the current directory.",
				},
				"case_sensitive": map[string]interface{}{
					"type":        "boolean",
					"description": "Optional: Whether the search should be case-sensitive. Defaults to false.",
				},
				"respect_git_ignore": map[string]interface{}{
					"type":        "boolean",
					"description": "Optional: Whether to respect .gitignore patterns when finding files. Defaults to true.",
				},
			},
			"required": []string{"pattern"},
		},
		Handler: globHandler,
	}
}

func globHandler(ctx context.Context, params map[string]interface{}) (string, error) {
	// Parse parameters
	var p GlobToolParams
	data, err := json.Marshal(params)
	if err != nil {
		return "", fmt.Errorf("failed to marshal params: %w", err)
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return "", fmt.Errorf("failed to parse params: %w", err)
	}

	// Set defaults
	if p.DirPath == "" {
		p.DirPath = "."
	}
	if params["respect_git_ignore"] == nil {
		p.RespectGitIgnore = true
	}

	// Validate directory
	dirInfo, err := os.Stat(p.DirPath)
	if err != nil {
		return "", fmt.Errorf("search path does not exist: %s", p.DirPath)
	}
	if !dirInfo.IsDir() {
		return "", fmt.Errorf("search path is not a directory: %s", p.DirPath)
	}

	// Load ignore patterns
	var ignorePatterns []string
	if p.RespectGitIgnore {
		ignorePatterns = loadGitIgnorePatterns(p.DirPath)
	}

	// Find matching files
	entries, err := findFilesWithGlob(p.DirPath, p.Pattern, p.CaseSensitive, ignorePatterns)
	if err != nil {
		return "", fmt.Errorf("error during glob search: %w", err)
	}

	// Sort by modification time (newest first)
	sortFilesByModTime(entries)

	if len(entries) == 0 {
		return fmt.Sprintf("No files found matching pattern \"%s\" within %s", p.Pattern, p.DirPath), nil
	}

	// Format results
	var result strings.Builder
	result.WriteString(fmt.Sprintf("Found %d file(s) matching \"%s\" within %s, sorted by modification time (newest first):\n",
		len(entries), p.Pattern, p.DirPath))

	for _, entry := range entries {
		result.WriteString(entry.Path)
		result.WriteString("\n")
	}

	return result.String(), nil
}

// findFilesWithGlob finds files matching a glob pattern
func findFilesWithGlob(rootDir, pattern string, caseSensitive bool, ignorePatterns []string) ([]FileEntry, error) {
	var entries []FileEntry
	
	// Handle ** for recursive matching
	hasDoubleGlob := strings.Contains(pattern, "**")
	
	if hasDoubleGlob {
		// Walk directory tree for ** patterns
		err := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // Skip inaccessible paths
			}

			if d.IsDir() {
				// Check if directory should be ignored
				if shouldIgnore(path, rootDir, ignorePatterns) {
					return filepath.SkipDir
				}
				return nil
			}

			// Get relative path
			relPath, err := filepath.Rel(rootDir, path)
			if err != nil {
				return nil
			}

			// Match against pattern
			matched, err := matchPattern(relPath, pattern, caseSensitive)
			if err != nil {
				return nil
			}

			if matched && !shouldIgnore(path, rootDir, ignorePatterns) {
				info, err := d.Info()
				if err == nil {
					entries = append(entries, FileEntry{
						Path:    path,
						ModTime: info.ModTime(),
					})
				}
			}

			return nil
		})
		if err != nil {
			return nil, err
		}
	} else {
		// Use filepath.Glob for simple patterns
		fullPattern := filepath.Join(rootDir, pattern)
		matches, err := filepath.Glob(fullPattern)
		if err != nil {
			return nil, err
		}

		for _, match := range matches {
			info, err := os.Stat(match)
			if err != nil {
				continue
			}
			if !info.IsDir() && !shouldIgnore(match, rootDir, ignorePatterns) {
				entries = append(entries, FileEntry{
					Path:    match,
					ModTime: info.ModTime(),
				})
			}
		}
	}

	return entries, nil
}

// matchPattern matches a path against a glob pattern
func matchPattern(path, pattern string, caseSensitive bool) (bool, error) {
	if !caseSensitive {
		path = strings.ToLower(path)
		pattern = strings.ToLower(pattern)
	}

	// Convert ** to a special marker
	pattern = strings.ReplaceAll(pattern, "**", "<<<DOUBLEGLOB>>>")
	
	// Split pattern by /
	patternParts := strings.Split(pattern, string(filepath.Separator))
	pathParts := strings.Split(path, string(filepath.Separator))

	return matchPatternParts(pathParts, patternParts)
}

// matchPatternParts recursively matches pattern parts
func matchPatternParts(pathParts, patternParts []string) (bool, error) {
	if len(patternParts) == 0 {
		return len(pathParts) == 0, nil
	}

	if patternParts[0] == "<<<DOUBLEGLOB>>>" {
		// ** matches zero or more directories
		for i := 0; i <= len(pathParts); i++ {
			matched, err := matchPatternParts(pathParts[i:], patternParts[1:])
			if err != nil {
				return false, err
			}
			if matched {
				return true, nil
			}
		}
		return false, nil
	}

	if len(pathParts) == 0 {
		return false, nil
	}

	// Match current part
	matched, err := filepath.Match(patternParts[0], pathParts[0])
	if err != nil {
		return false, err
	}

	if !matched {
		return false, nil
	}

	return matchPatternParts(pathParts[1:], patternParts[1:])
}

// sortFilesByModTime sorts files by modification time (newest first)
func sortFilesByModTime(entries []FileEntry) {
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].ModTime.After(entries[j].ModTime)
	})
}

// loadGitIgnorePatterns loads patterns from .gitignore
func loadGitIgnorePatterns(rootDir string) []string {
	var patterns []string
	
	// Common directories to ignore
	defaultIgnores := []string{
		".git",
		"node_modules",
		"vendor",
		"dist",
		"build",
		".idea",
		".vscode",
		"__pycache__",
		"*.pyc",
		".DS_Store",
	}
	patterns = append(patterns, defaultIgnores...)

	// Try to load .gitignore
	gitignorePath := filepath.Join(rootDir, ".gitignore")
	if data, err := os.ReadFile(gitignorePath); err == nil {
		lines := strings.Split(string(data), "\n")
		for _, line := range lines {
			line = strings.TrimSpace(line)
			if line != "" && !strings.HasPrefix(line, "#") {
				patterns = append(patterns, line)
			}
		}
	}

	return patterns
}

// shouldIgnore checks if a path should be ignored
func shouldIgnore(path, rootDir string, patterns []string) bool {
	relPath, err := filepath.Rel(rootDir, path)
	if err != nil {
		return false
	}

	for _, pattern := range patterns {
		// Remove leading/trailing slashes
		pattern = strings.Trim(pattern, "/")
		
		// Simple pattern matching
		if strings.Contains(relPath, pattern) {
			return true
		}
		
		// Check if it matches as a glob
		matched, err := filepath.Match(pattern, filepath.Base(relPath))
		if err == nil && matched {
			return true
		}
	}

	return false
}
