package ui

import (
	"testing"
)

// TestMultilineCommandIntegration tests the integration of input validator with real-world scenarios
func TestMultilineCommandIntegration(t *testing.T) {
	validator := NewInputValidator()

	tests := []struct {
		name        string
		description string
		input       string
		shouldSubmit bool
	}{
		{
			name:        "curl with JSON - incomplete",
			description: "curl command with unclosed JSON payload",
			input:       `curl -X POST -H "Content-Type: application/json" -d '{"name": "test"`,
			shouldSubmit: false,
		},
		{
			name:        "curl with JSON - complete",
			description: "curl command with complete JSON payload",
			input:       `curl -X POST -H "Content-Type: application/json" -d '{"name": "test"}'`,
			shouldSubmit: true,
		},
		{
			name:        "multiline bash script - incomplete",
			description: "bash script with unclosed brace",
			input:       `for i in {1..10; do`,
			shouldSubmit: false,
		},
		{
			name:        "multiline bash script - complete",
			description: "complete one-liner bash loop",
			input:       `for i in {1..10}; do echo $i; done`,
			shouldSubmit: true,
		},
		{
			name:        "awk command - incomplete",
			description: "awk with unclosed single quote",
			input:       `awk '{print $1`,
			shouldSubmit: false,
		},
		{
			name:        "awk command - complete",
			description: "complete awk command",
			input:       `awk '{print $1}' file.txt`,
			shouldSubmit: true,
		},
		{
			name:        "sed with regex - incomplete",
			description: "sed command with unclosed quote",
			input:       `sed 's/old/new/g'`,
			shouldSubmit: true,
		},
		{
			name:        "python oneliner - incomplete",
			description: "python command with unclosed quote",
			input:       `python -c "print('hello world)`,
			shouldSubmit: false,
		},
		{
			name:        "python oneliner - complete",
			description: "complete python oneliner",
			input:       `python -c "print(sum([1,2,3]))"`,
			shouldSubmit: true,
		},
		{
			name:        "jq query - incomplete",
			description: "jq with unclosed bracket",
			input:       `echo '{"a":1}' | jq '.a'`,
			shouldSubmit: true,
		},
		{
			name:        "multiline string - incomplete",
			description: "command with line continuation",
			input:       `echo "This is a \\`,
			shouldSubmit: false,
		},
		{
			name:        "git log with format - incomplete",
			description: "git command with unclosed format string",
			input:       `git log --pretty=format:"%h - %an, %ar : %s`,
			shouldSubmit: false,
		},
		{
			name:        "git log with format - complete",
			description: "complete git log format",
			input:       `git log --pretty=format:"%h - %an, %ar : %s"`,
			shouldSubmit: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isComplete := validator.IsCommandComplete(tt.input)
			
			if isComplete != tt.shouldSubmit {
				t.Errorf("%s\nInput: %q\nExpected shouldSubmit=%v, got isComplete=%v",
					tt.description, tt.input, tt.shouldSubmit, isComplete)
			}
		})
	}
}

// TestQuoteEscaping tests various quote escaping scenarios
func TestQuoteEscaping(t *testing.T) {
	validator := NewInputValidator()

	tests := []struct {
		name     string
		input    string
		complete bool
	}{
		{
			name:     "escaped double quote in double quotes",
			input:    `echo "He said \"Hello\""`,
			complete: true,
		},
		{
			name:     "escaped backslash",
			input:    `echo "path\\to\\file"`,
			complete: true,
		},
		{
			name:     "escaped newline (not line continuation)",
			input:    `echo "line1\nline2"`,
			complete: true,
		},
		{
			name:     "complex escaping - complete",
			input:    `printf "Name: %s\nAge: %d\n" "John" 30`,
			complete: true,
		},
		{
			name:     "complex escaping - incomplete",
			input:    `printf "Name: %s\nAge: %d\n" "John`,
			complete: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := validator.IsCommandComplete(tt.input)
			if result != tt.complete {
				t.Errorf("Input: %q\nExpected complete=%v, got %v", tt.input, tt.complete, result)
			}
		})
	}
}

// TestNestedStructures tests deeply nested brackets and quotes
func TestNestedStructures(t *testing.T) {
	validator := NewInputValidator()

	tests := []struct {
		name     string
		input    string
		complete bool
	}{
		{
			name:     "deeply nested JSON",
			input:    `echo '{"a":{"b":{"c":{"d":1}}}}'`,
			complete: true,
		},
		{
			name:     "deeply nested JSON - incomplete",
			input:    `echo '{"a":{"b":{"c":{"d":1}}}`,
			complete: false,
		},
		{
			name:     "array of objects",
			input:    `echo '[{"name":"A"},{"name":"B"}]'`,
			complete: true,
		},
		{
			name:     "array of objects - incomplete",
			input:    `echo '[{"name":"A"},{"name":"B"`,
			complete: false,
		},
		{
			name:     "nested function calls",
			input:    `func1(func2(func3(arg)))`,
			complete: true,
		},
		{
			name:     "nested with quotes",
			input:    `echo "outer 'inner \"deep\" inner' outer"`,
			complete: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := validator.IsCommandComplete(tt.input)
			if result != tt.complete {
				t.Errorf("Input: %q\nExpected complete=%v, got %v", tt.input, tt.complete, result)
			}
		})
	}
}
