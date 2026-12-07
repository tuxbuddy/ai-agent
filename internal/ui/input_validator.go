package ui

// InputValidator provides validation for incomplete shell commands
type InputValidator struct{}

// NewInputValidator creates a new input validator
func NewInputValidator() *InputValidator {
	return &InputValidator{}
}

// IsCommandComplete checks if a command is complete and ready to be submitted
// Returns true if the command is complete, false if it needs more input
func (v *InputValidator) IsCommandComplete(input string) bool {
	// Check for unclosed quotes
	if !v.areQuotesClosed(input) {
		return false
	}

	// Check for unclosed brackets/parentheses
	if !v.areBracketsClosed(input) {
		return false
	}

	// Check for line continuation with backslash
	if v.hasLineContinuation(input) {
		return false
	}

	return true
}

// areQuotesClosed checks if all quotes are properly closed
func (v *InputValidator) areQuotesClosed(input string) bool {
	var (
		inSingleQuote = false
		inDoubleQuote = false
		escaped       = false
	)

	for _, ch := range input {
		if escaped {
			escaped = false
			continue
		}

		switch ch {
		case '\\':
			escaped = true
		case '\'':
			if !inDoubleQuote {
				inSingleQuote = !inSingleQuote
			}
		case '"':
			if !inSingleQuote {
				inDoubleQuote = !inDoubleQuote
			}
		}
	}

	return !inSingleQuote && !inDoubleQuote
}

// areBracketsClosed checks if all brackets/parentheses are properly closed
func (v *InputValidator) areBracketsClosed(input string) bool {
	var (
		stack         []rune
		inSingleQuote = false
		inDoubleQuote = false
		escaped       = false
	)

	for _, ch := range input {
		if escaped {
			escaped = false
			continue
		}

		switch ch {
		case '\\':
			escaped = true
		case '\'':
			if !inDoubleQuote {
				inSingleQuote = !inSingleQuote
			}
		case '"':
			if !inSingleQuote {
				inDoubleQuote = !inDoubleQuote
			}
		case '(', '[', '{':
			if !inSingleQuote && !inDoubleQuote {
				stack = append(stack, ch)
			}
		case ')':
			if !inSingleQuote && !inDoubleQuote {
				if len(stack) == 0 || stack[len(stack)-1] != '(' {
					return false
				}
				stack = stack[:len(stack)-1]
			}
		case ']':
			if !inSingleQuote && !inDoubleQuote {
				if len(stack) == 0 || stack[len(stack)-1] != '[' {
					return false
				}
				stack = stack[:len(stack)-1]
			}
		case '}':
			if !inSingleQuote && !inDoubleQuote {
				if len(stack) == 0 || stack[len(stack)-1] != '{' {
					return false
				}
				stack = stack[:len(stack)-1]
			}
		}
	}

	return len(stack) == 0
}

// hasLineContinuation checks if the input ends with a backslash (line continuation)
func (v *InputValidator) hasLineContinuation(input string) bool {
	if len(input) == 0 {
		return false
	}

	// Trim trailing whitespace except newlines
	trimmed := input
	for len(trimmed) > 0 {
		last := trimmed[len(trimmed)-1]
		if last == ' ' || last == '\t' {
			trimmed = trimmed[:len(trimmed)-1]
		} else {
			break
		}
	}

	if len(trimmed) == 0 {
		return false
	}

	// Check if ends with backslash
	return trimmed[len(trimmed)-1] == '\\'
}
