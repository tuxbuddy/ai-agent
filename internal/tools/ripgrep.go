package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

const (
	DefaultMaxMatches = 20000
)

// RipGrepMatch represents a single match from ripgrep
type RipGrepMatch struct {
	FilePath   string `json:"file_path"`
	LineNumber int    `json:"line_number"`
	Line       string `json:"line"`
}

// RipGrepToolParams defines parameters for ripgrep search
type RipGrepToolParams struct {
	Pattern       string `json:"pattern"`
	DirPath       string `json:"dir_path,omitempty"`
	Include       string `json:"include,omitempty"`
	CaseSensitive bool   `json:"case_sensitive,omitempty"`
	FixedStrings  bool   `json:"fixed_strings,omitempty"`
	Context       int    `json:"context,omitempty"`
	After         int    `json:"after,omitempty"`
	Before        int    `json:"before,omitempty"`
	NoIgnore      bool   `json:"no_ignore,omitempty"`
}

// RipGrepTool creates a tool for code search using ripgrep
func RipGrepTool() *Tool {
	return &Tool{
		Name:        "search_text",
		Description: "FAST, optimized text search powered by ripgrep. Searches for patterns in file contents with regex support. PREFERRED over standard grep for better performance and automatic output limiting (max 20k matches).",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"pattern": map[string]interface{}{
					"type":        "string",
					"description": "The pattern to search for. By default, treated as a Rust-flavored regular expression. Use '\\b' for precise symbol matching (e.g., '\\bMatchMe\\b').",
				},
				"dir_path": map[string]interface{}{
					"type":        "string",
					"description": "Directory or file to search. Directories are searched recursively. Relative paths are resolved against current working directory. Defaults to current directory ('.') if omitted.",
				},
				"include": map[string]interface{}{
					"type":        "string",
					"description": "Glob pattern to filter files (e.g., '*.ts', 'src/**'). Recommended for large repositories to reduce noise.",
				},
				"case_sensitive": map[string]interface{}{
					"type":        "boolean",
					"description": "If true, search is case-sensitive. Defaults to false (ignore case) if omitted.",
				},
				"fixed_strings": map[string]interface{}{
					"type":        "boolean",
					"description": "If true, treats the pattern as a literal string instead of a regular expression. Defaults to false.",
				},
				"context": map[string]interface{}{
					"type":        "integer",
					"description": "Show this many lines of context around each match (equivalent to grep -C). Defaults to 0 if omitted.",
				},
				"after": map[string]interface{}{
					"type":        "integer",
					"description": "Show this many lines after each match (equivalent to grep -A). Defaults to 0 if omitted.",
				},
				"before": map[string]interface{}{
					"type":        "integer",
					"description": "Show this many lines before each match (equivalent to grep -B). Defaults to 0 if omitted.",
				},
				"no_ignore": map[string]interface{}{
					"type":        "boolean",
					"description": "If true, searches all files including those usually ignored (like in .gitignore, build/, dist/). Defaults to false.",
				},
			},
			"required": []string{"pattern"},
		},
		Handler: ripgrepHandler,
	}
}

func ripgrepHandler(ctx context.Context, params map[string]interface{}) (string, error) {
	// Parse parameters
	var p RipGrepToolParams
	data, err := json.Marshal(params)
	if err != nil {
		return "", fmt.Errorf("failed to marshal params: %w", err)
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return "", fmt.Errorf("failed to parse params: %w", err)
	}

	// Default directory to current directory
	searchDir := p.DirPath
	if searchDir == "" {
		searchDir = "."
	}

	// Build ripgrep command
	args := []string{"--json"}

	if !p.CaseSensitive {
		args = append(args, "--ignore-case")
	}

	if p.FixedStrings {
		args = append(args, "--fixed-strings", p.Pattern)
	} else {
		args = append(args, "--regexp", p.Pattern)
	}

	if p.Context > 0 {
		args = append(args, "--context", fmt.Sprintf("%d", p.Context))
	}
	if p.After > 0 {
		args = append(args, "--after-context", fmt.Sprintf("%d", p.After))
	}
	if p.Before > 0 {
		args = append(args, "--before-context", fmt.Sprintf("%d", p.Before))
	}

	if p.NoIgnore {
		args = append(args, "--no-ignore")
	}

	if p.Include != "" {
		args = append(args, "--glob", p.Include)
	}

	// Add common exclusions
	if !p.NoIgnore {
		excludes := []string{
			"!node_modules/**",
			"!.git/**",
			"!vendor/**",
			"!dist/**",
			"!build/**",
			"!*.log",
			"!*.tmp",
		}
		for _, exclude := range excludes {
			args = append(args, "--glob", exclude)
		}
	}

	args = append(args, "--threads", "4")
	args = append(args, searchDir)

	// Check if ripgrep is available
	rgPath, err := exec.LookPath("rg")
	if err != nil {
		return "", fmt.Errorf("ripgrep (rg) not found in PATH. Please install ripgrep: https://github.com/BurntSushi/ripgrep#installation")
	}

	// Execute ripgrep
	cmd := exec.CommandContext(ctx, rgPath, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err = cmd.Run()
	// Exit code 1 means no matches found, which is not an error
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return fmt.Sprintf("No matches found for pattern \"%s\" in %s", p.Pattern, searchDir), nil
		}
		return "", fmt.Errorf("ripgrep failed: %w\nStderr: %s", err, stderr.String())
	}

	// Parse ripgrep JSON output
	matches, err := parseRipgrepJSON(stdout.Bytes())
	if err != nil {
		return "", fmt.Errorf("failed to parse ripgrep output: %w", err)
	}

	// Limit matches
	if len(matches) > DefaultMaxMatches {
		matches = matches[:DefaultMaxMatches]
	}

	// Format results
	return formatRipgrepResults(matches, p.Pattern, searchDir, len(matches) >= DefaultMaxMatches), nil
}

// parseRipgrepJSON parses ripgrep JSON output
func parseRipgrepJSON(output []byte) ([]RipGrepMatch, error) {
	var matches []RipGrepMatch
	lines := bytes.Split(output, []byte("\n"))

	for _, line := range lines {
		if len(line) == 0 {
			continue
		}

		var entry struct {
			Type string `json:"type"`
			Data struct {
				Path struct {
					Text string `json:"text"`
				} `json:"path"`
				Lines struct {
					Text string `json:"text"`
				} `json:"lines"`
				LineNumber int `json:"line_number"`
			} `json:"data"`
		}

		if err := json.Unmarshal(line, &entry); err != nil {
			continue
		}

		if entry.Type == "match" {
			matches = append(matches, RipGrepMatch{
				FilePath:   entry.Data.Path.Text,
				LineNumber: entry.Data.LineNumber,
				Line:       strings.TrimRight(entry.Data.Lines.Text, "\n\r"),
			})
		}
	}

	return matches, nil
}

// formatRipgrepResults formats the search results
func formatRipgrepResults(matches []RipGrepMatch, pattern, searchDir string, wasTruncated bool) string {
	if len(matches) == 0 {
		return fmt.Sprintf("No matches found for pattern \"%s\" in %s", pattern, searchDir)
	}

	var result strings.Builder
	matchTerm := "match"
	if len(matches) != 1 {
		matchTerm = "matches"
	}

	result.WriteString(fmt.Sprintf("Found %d %s for pattern \"%s\" in %s", len(matches), matchTerm, pattern, searchDir))
	if wasTruncated {
		result.WriteString(fmt.Sprintf(" (results limited to %d matches for performance)", DefaultMaxMatches))
	}
	result.WriteString(":\n---\n")

	// Group by file
	fileMatches := make(map[string][]RipGrepMatch)
	for _, match := range matches {
		fileMatches[match.FilePath] = append(fileMatches[match.FilePath], match)
	}

	for filePath, fileMatchList := range fileMatches {
		result.WriteString(fmt.Sprintf("File: %s\n", filePath))
		for _, match := range fileMatchList {
			result.WriteString(fmt.Sprintf("L%d: %s\n", match.LineNumber, match.Line))
		}
		result.WriteString("---\n")
	}

	return result.String()
}
