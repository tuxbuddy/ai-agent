package ui

import (
	"testing"
)

func TestInputValidator_IsCommandComplete(t *testing.T) {
	validator := NewInputValidator()

	tests := []struct {
		name     string
		input    string
		complete bool
	}{
		// Simple complete commands
		{
			name:     "simple command",
			input:    "ls -la",
			complete: true,
		},
		{
			name:     "empty input",
			input:    "",
			complete: true,
		},

		// Unclosed quotes
		{
			name:     "unclosed single quote",
			input:    "echo 'hello",
			complete: false,
		},
		{
			name:     "unclosed double quote",
			input:    `echo "hello`,
			complete: false,
		},
		{
			name:     "closed single quotes",
			input:    "echo 'hello world'",
			complete: true,
		},
		{
			name:     "closed double quotes",
			input:    `echo "hello world"`,
			complete: true,
		},
		{
			name:     "mixed quotes - unclosed single",
			input:    `echo "test" 'hello`,
			complete: false,
		},
		{
			name:     "mixed quotes - unclosed double",
			input:    `echo 'test' "hello`,
			complete: false,
		},
		{
			name:     "nested quotes",
			input:    `echo "it's working"`,
			complete: true,
		},

		// Escaped quotes
		{
			name:     "escaped quote inside quote",
			input:    `echo "hello \"world\""`,
			complete: true,
		},
		{
			name:     "escaped single quote",
			input:    `echo 'can'\''t'`,
			complete: true,
		},

		// Brackets and parentheses
		{
			name:     "unclosed parenthesis",
			input:    "func(",
			complete: false,
		},
		{
			name:     "closed parenthesis",
			input:    "func(arg)",
			complete: true,
		},
		{
			name:     "unclosed bracket",
			input:    "array[0",
			complete: false,
		},
		{
			name:     "closed bracket",
			input:    "array[0]",
			complete: true,
		},
		{
			name:     "unclosed brace",
			input:    "object{",
			complete: false,
		},
		{
			name:     "closed brace",
			input:    "object{key:value}",
			complete: true,
		},
		{
			name:     "nested brackets",
			input:    "array[func(obj{a:1})]",
			complete: true,
		},
		{
			name:     "brackets in quotes",
			input:    `echo "test[0]"`,
			complete: true,
		},

		// Line continuation
		{
			name:     "backslash continuation",
			input:    "echo hello\\",
			complete: false,
		},
		{
			name:     "backslash with trailing space",
			input:    "echo hello\\  ",
			complete: false,
		},
		{
			name:     "no continuation",
			input:    "echo hello",
			complete: true,
		},

		// Real-world examples
		{
			name:     "curl with unclosed quote",
			input:    `curl -X POST -d '{"key": "value"`,
			complete: false,
		},
		{
			name:     "curl with closed quote",
			input:    `curl -X POST -d '{"key": "value"}'`,
			complete: true,
		},
		{
			name:     "multiline JSON",
			input:    `echo '{"name": "test"`,
			complete: false,
		},
		{
			name:     "awk with unclosed quote",
			input:    `awk '{print $1`,
			complete: false,
		},
		{
			name:     "awk with closed quote",
			input:    `awk '{print $1}'`,
			complete: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := validator.IsCommandComplete(tt.input)
			if result != tt.complete {
				t.Errorf("IsCommandComplete(%q) = %v, want %v", tt.input, result, tt.complete)
			}
		})
	}
}

func TestInputValidator_areQuotesClosed(t *testing.T) {
	validator := NewInputValidator()

	tests := []struct {
		name   string
		input  string
		closed bool
	}{
		{"no quotes", "hello world", true},
		{"single quotes closed", "'hello'", true},
		{"double quotes closed", `"hello"`, true},
		{"single quotes unclosed", "'hello", false},
		{"double quotes unclosed", `"hello`, false},
		{"escaped quote in double", `"hello \"world\""`, true},
		{"nested single in double", `"it's fine"`, true},
		{"nested double in single", `'say "hi"'`, true},
		{"multiple pairs", `'one' "two" 'three'`, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := validator.areQuotesClosed(tt.input)
			if result != tt.closed {
				t.Errorf("areQuotesClosed(%q) = %v, want %v", tt.input, result, tt.closed)
			}
		})
	}
}

func TestInputValidator_areBracketsClosed(t *testing.T) {
	validator := NewInputValidator()

	tests := []struct {
		name   string
		input  string
		closed bool
	}{
		{"no brackets", "hello world", true},
		{"parentheses closed", "func(arg)", true},
		{"parentheses unclosed", "func(arg", false},
		{"square brackets closed", "array[0]", true},
		{"square brackets unclosed", "array[0", false},
		{"curly braces closed", "{key:value}", true},
		{"curly braces unclosed", "{key:value", false},
		{"nested closed", "func(array[obj{a:1}])", true},
		{"nested unclosed", "func(array[obj{a:1}", false},
		{"brackets in quotes", `echo "(test)"`, true},
		{"mismatched", "func[arg)", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := validator.areBracketsClosed(tt.input)
			if result != tt.closed {
				t.Errorf("areBracketsClosed(%q) = %v, want %v", tt.input, result, tt.closed)
			}
		})
	}
}

func TestInputValidator_hasLineContinuation(t *testing.T) {
	validator := NewInputValidator()

	tests := []struct {
		name         string
		input        string
		continuation bool
	}{
		{"no continuation", "echo hello", false},
		{"with continuation", "echo hello\\", true},
		{"continuation with space", "echo hello\\  ", true},
		{"empty input", "", false},
		{"only backslash", "\\", true},
		{"backslash in middle", "echo\\hello", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := validator.hasLineContinuation(tt.input)
			if result != tt.continuation {
				t.Errorf("hasLineContinuation(%q) = %v, want %v", tt.input, result, tt.continuation)
			}
		})
	}
}
