package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// SmartEditToolParams defines parameters for smart edit
type SmartEditToolParams struct {
	FilePath             string `json:"file_path"`
	OldString            string `json:"old_string"`
	NewString            string `json:"new_string"`
	Instruction          string `json:"instruction"`
	ExpectedReplacements int    `json:"expected_replacements,omitempty"`
}

// EditResult represents the result of an edit operation
type EditResult struct {
	Success     bool
	Message     string
	Occurrences int
	Strategy    string // "exact", "flexible", "regex"
}

// SmartEditTool creates a tool for intelligent file editing
func SmartEditTool() *Tool {
	return &Tool{
		Name:        "smart_edit",
		Description: "Replaces text within a file using multiple matching strategies. By default, replaces a single occurrence, but can replace multiple occurrences when `expected_replacements` is specified. This tool uses flexible matching to handle whitespace and indentation variations.",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"file_path": map[string]interface{}{
					"type":        "string",
					"description": "The path to the file to modify.",
				},
				"instruction": map[string]interface{}{
					"type":        "string",
					"description": "A clear, semantic instruction explaining WHY the change is needed, WHERE it should happen, and WHAT the desired outcome is.",
				},
				"old_string": map[string]interface{}{
					"type":        "string",
					"description": "The exact literal text to replace. Include at least 3 lines of context BEFORE and AFTER the target text for unique identification.",
				},
				"new_string": map[string]interface{}{
					"type":        "string",
					"description": "The exact literal text to replace `old_string` with. Ensure the resulting code is correct and idiomatic.",
				},
				"expected_replacements": map[string]interface{}{
					"type":        "integer",
					"description": "Number of replacements expected. Defaults to 1 if not specified. Use when you want to replace multiple occurrences.",
					"minimum":     1,
				},
			},
			"required": []string{"file_path", "instruction", "old_string", "new_string"},
		},
		Handler: smartEditHandler,
	}
}

func smartEditHandler(ctx context.Context, params map[string]interface{}) (string, error) {
	// Parse parameters
	var p SmartEditToolParams
	data, err := json.Marshal(params)
	if err != nil {
		return "", fmt.Errorf("failed to marshal params: %w", err)
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return "", fmt.Errorf("failed to parse params: %w", err)
	}

	// Set defaults
	if p.ExpectedReplacements == 0 {
		p.ExpectedReplacements = 1
	}

	// SPEC-B2: every smart_edit invocation mutates FilePath — either
	// creating a new file (OldString == "") or overwriting the existing
	// one. Both paths must go through CheckWritePath before any fs op.
	pgCfg := effectivePathGuard(ctx)
	resolved, err := CheckWritePath(p.FilePath, pgCfg)
	if err != nil {
		return "", fmt.Errorf("smart_edit rejected: %w", err)
	}
	p.FilePath = resolved

	// Read current file content
	currentContent, err := os.ReadFile(p.FilePath)
	if err != nil {
		// Check if this is a new file creation
		if os.IsNotExist(err) && p.OldString == "" {
			// Create new file
			return createNewFile(ctx, p)
		}
		return "", fmt.Errorf("failed to read file: %w", err)
	}

	// Perform edit with multiple strategies
	result := performSmartEdit(string(currentContent), p)

	if !result.Success {
		return "", fmt.Errorf("%s", result.Message)
	}

	return result.Message, nil
}

// performSmartEdit performs the edit using multiple strategies
func performSmartEdit(currentContent string, params SmartEditToolParams) EditResult {
	// Normalize line endings
	currentContent = strings.ReplaceAll(currentContent, "\r\n", "\n")
	oldString := strings.ReplaceAll(params.OldString, "\r\n", "\n")
	newString := strings.ReplaceAll(params.NewString, "\r\n", "\n")

	// Strategy 1: Exact match
	if result := tryExactMatch(currentContent, oldString, newString, params); result.Success {
		result.Strategy = "exact"
		if result.Occurrences == params.ExpectedReplacements {
			if err := writeFile(params.FilePath, result.Message); err != nil {
				return EditResult{Success: false, Message: err.Error()}
			}
			return EditResult{
				Success:     true,
				Message:     fmt.Sprintf("Successfully modified file: %s (%d replacements using exact match)", params.FilePath, result.Occurrences),
				Occurrences: result.Occurrences,
				Strategy:    "exact",
			}
		}
	}

	// Strategy 2: Flexible match (ignore leading/trailing whitespace per line)
	if result := tryFlexibleMatch(currentContent, oldString, newString, params); result.Success {
		result.Strategy = "flexible"
		if result.Occurrences == params.ExpectedReplacements {
			if err := writeFile(params.FilePath, result.Message); err != nil {
				return EditResult{Success: false, Message: err.Error()}
			}
			return EditResult{
				Success:     true,
				Message:     fmt.Sprintf("Successfully modified file: %s (%d replacements using flexible match)", params.FilePath, result.Occurrences),
				Occurrences: result.Occurrences,
				Strategy:    "flexible",
			}
		}
	}

	// Strategy 3: Regex-based match
	if result := tryRegexMatch(currentContent, oldString, newString, params); result.Success {
		result.Strategy = "regex"
		if result.Occurrences == params.ExpectedReplacements {
			if err := writeFile(params.FilePath, result.Message); err != nil {
				return EditResult{Success: false, Message: err.Error()}
			}
			return EditResult{
				Success:     true,
				Message:     fmt.Sprintf("Successfully modified file: %s (%d replacements using regex match)", params.FilePath, result.Occurrences),
				Occurrences: result.Occurrences,
				Strategy:    "regex",
			}
		}
	}

	return EditResult{
		Success: false,
		Message: fmt.Sprintf("Failed to edit: 0 occurrences found for old_string in %s. No edits made. Use read_file to verify current content.", params.FilePath),
	}
}

// tryExactMatch attempts exact string replacement
func tryExactMatch(content, oldStr, newStr string, params SmartEditToolParams) EditResult {
	occurrences := strings.Count(content, oldStr)
	if occurrences == 0 {
		return EditResult{Success: false, Occurrences: 0}
	}

	newContent := strings.ReplaceAll(content, oldStr, newStr)
	return EditResult{
		Success:     true,
		Message:     newContent,
		Occurrences: occurrences,
	}
}

// tryFlexibleMatch attempts flexible matching (ignoring indentation differences)
func tryFlexibleMatch(content, oldStr, newStr string, params SmartEditToolParams) EditResult {
	sourceLines := strings.Split(content, "\n")
	searchLines := strings.Split(oldStr, "\n")
	replaceLines := strings.Split(newStr, "\n")

	// Strip whitespace from search lines for comparison
	searchLinesStripped := make([]string, len(searchLines))
	for i, line := range searchLines {
		searchLinesStripped[i] = strings.TrimSpace(line)
	}

	occurrences := 0
	i := 0
	for i <= len(sourceLines)-len(searchLines) {
		// Check if window matches
		window := sourceLines[i : i+len(searchLines)]
		windowStripped := make([]string, len(window))
		for j, line := range window {
			windowStripped[j] = strings.TrimSpace(line)
		}

		isMatch := true
		for j := range windowStripped {
			if windowStripped[j] != searchLinesStripped[j] {
				isMatch = false
				break
			}
		}

		if isMatch {
			occurrences++
			// Get indentation from first line of match
			firstLine := window[0]
			indentation := ""
			if len(firstLine) > 0 {
				indentation = firstLine[:len(firstLine)-len(strings.TrimLeft(firstLine, " \t"))]
			}

			// Apply indentation to replacement
			indentedReplace := make([]string, len(replaceLines))
			for j, line := range replaceLines {
				indentedReplace[j] = indentation + line
			}

			// Replace in source
			sourceLines = append(sourceLines[:i], append(indentedReplace, sourceLines[i+len(searchLines):]...)...)
			i += len(replaceLines)
		} else {
			i++
		}
	}

	if occurrences == 0 {
		return EditResult{Success: false, Occurrences: 0}
	}

	return EditResult{
		Success:     true,
		Message:     strings.Join(sourceLines, "\n"),
		Occurrences: occurrences,
	}
}

// tryRegexMatch attempts regex-based matching
func tryRegexMatch(content, oldStr, newStr string, params SmartEditToolParams) EditResult {
	// Build a flexible regex from the search string
	delimiters := []string{"(", ")", ":", "[", "]", "{", "}", ">", "<", "="}

	processedString := oldStr
	for _, delim := range delimiters {
		processedString = strings.ReplaceAll(processedString, delim, " "+delim+" ")
	}

	// Split by whitespace and remove empty strings
	tokens := strings.Fields(processedString)
	if len(tokens) == 0 {
		return EditResult{Success: false, Occurrences: 0}
	}

	// Escape tokens for regex
	escapedTokens := make([]string, len(tokens))
	for i, token := range tokens {
		escapedTokens[i] = regexp.QuoteMeta(token)
	}

	// Join with flexible whitespace
	pattern := `^(\s*)` + strings.Join(escapedTokens, `\s*`)

	re, err := regexp.Compile(pattern)
	if err != nil {
		return EditResult{Success: false, Occurrences: 0}
	}

	matches := re.FindStringSubmatch(content)
	if len(matches) < 2 {
		return EditResult{Success: false, Occurrences: 0}
	}

	indentation := matches[1]
	newLines := strings.Split(newStr, "\n")
	indentedReplace := make([]string, len(newLines))
	for i, line := range newLines {
		indentedReplace[i] = indentation + line
	}

	newContent := re.ReplaceAllString(content, strings.Join(indentedReplace, "\n"))

	return EditResult{
		Success:     true,
		Message:     newContent,
		Occurrences: 1, // Regex only replaces first occurrence
	}
}

// createNewFile creates a new file with the given content.
//
// SPEC-B2: caller must have already run CheckWritePath on params.FilePath.
// SPEC-B4: file creation uses O_CREATE|O_EXCL|O_NOFOLLOW so an attacker
// who plants a symlink at the target between the guard check and this
// call cannot redirect the write. ctx is accepted for symmetry with
// other handlers and to allow future audit-log plumbing.
func createNewFile(ctx context.Context, params SmartEditToolParams) (string, error) {
	_ = ctx

	// Create directory if it doesn't exist. We intentionally do NOT
	// MkdirAll through user-supplied relative components here — the
	// caller has already resolved + validated params.FilePath.
	dir := filepath.Dir(params.FilePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("failed to create directory: %w", err)
	}

	f, err := os.OpenFile(
		params.FilePath,
		os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW,
		0o644,
	)
	if err != nil {
		return "", fmt.Errorf("failed to create file: %w", err)
	}
	if _, werr := f.Write([]byte(params.NewString)); werr != nil {
		_ = f.Close()
		return "", fmt.Errorf("failed to create file: %w", werr)
	}
	if cerr := f.Close(); cerr != nil {
		return "", fmt.Errorf("failed to create file: %w", cerr)
	}

	return fmt.Sprintf("Created new file: %s with provided content", params.FilePath), nil
}

// writeFile overwrites filePath with content.
//
// SPEC-B4: uses O_NOFOLLOW so a symlink at the final component causes
// the open to fail (ELOOP) rather than silently redirecting the write
// to an attacker-chosen target. Caller must have already validated
// filePath with CheckWritePath.
func writeFile(filePath, content string) error {
	// Create directory if it doesn't exist
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("failed to create directory: %w", err)
	}

	// Explicit symlink refusal before open — gives a clearer error
	// than the raw ELOOP that O_NOFOLLOW returns and prevents TOCTOU
	// in the common case (not a replacement for O_NOFOLLOW itself).
	if fi, err := os.Lstat(filePath); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refuse to overwrite symlink: %s", filePath)
		}
	}

	f, err := os.OpenFile(
		filePath,
		os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW,
		0o644,
	)
	if err != nil {
		return fmt.Errorf("failed to write file: %w", err)
	}
	if _, werr := f.Write([]byte(content)); werr != nil {
		_ = f.Close()
		return fmt.Errorf("failed to write file: %w", werr)
	}
	if cerr := f.Close(); cerr != nil {
		return fmt.Errorf("failed to write file: %w", cerr)
	}

	return nil
}
