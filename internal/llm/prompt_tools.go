package llm

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// PromptToolsConfig configures prompt-based tool calling behavior
type PromptToolsConfig struct {
	// ToolCallFormat specifies the format for tool calls in output
	// Supported: "json", "xml"
	ToolCallFormat string
	// StrictParsing requires exact format match
	StrictParsing bool
}

// DefaultPromptToolsConfig returns default configuration
func DefaultPromptToolsConfig() *PromptToolsConfig {
	return &PromptToolsConfig{
		ToolCallFormat: "json",
		StrictParsing:  false,
	}
}

// ToolsToPrompt converts tools to a prompt description
func ToolsToPrompt(tools []Tool, config *PromptToolsConfig) string {
	if len(tools) == 0 {
		return ""
	}

	// config is reserved for future format customization
	_ = config

	var sb strings.Builder

	sb.WriteString("\n\n## Available Tools\n\n")
	sb.WriteString("You have access to the following tools. To use a tool, respond with a JSON object in the following format:\n\n")
	sb.WriteString("```json\n")
	sb.WriteString("{\n")
	sb.WriteString("  \"tool_calls\": [\n")
	sb.WriteString("    {\n")
	sb.WriteString("      \"name\": \"tool_name\",\n")
	sb.WriteString("      \"arguments\": {\n")
	sb.WriteString("        \"param1\": \"value1\",\n")
	sb.WriteString("        \"param2\": \"value2\"\n")
	sb.WriteString("      }\n")
	sb.WriteString("    }\n")
	sb.WriteString("  ]\n")
	sb.WriteString("}\n")
	sb.WriteString("```\n\n")
	sb.WriteString("You can call multiple tools at once by adding more objects to the tool_calls array.\n")
	sb.WriteString("If you don't need to use any tools, respond normally without the JSON format.\n\n")
	sb.WriteString("### Tool Definitions\n\n")

	for _, tool := range tools {
		for _, funcDecl := range tool.FunctionDeclarations {
			sb.WriteString(fmt.Sprintf("#### %s\n\n", funcDecl.Name))
			sb.WriteString(fmt.Sprintf("**Description:** %s\n\n", funcDecl.Description))

			if len(funcDecl.Parameters) > 0 {
				sb.WriteString("**Parameters:**\n\n")
				sb.WriteString("```json\n")
				paramsJSON, _ := json.MarshalIndent(funcDecl.Parameters, "", "  ")
				sb.WriteString(string(paramsJSON))
				sb.WriteString("\n```\n\n")
			}
		}
	}

	return sb.String()
}

// PromptToolCall represents a parsed tool call from prompt-based output
type PromptToolCall struct {
	Name      string                 `json:"name"`
	Arguments map[string]interface{} `json:"arguments"`
}

// PromptToolCallResponse represents the expected JSON structure in model output
type PromptToolCallResponse struct {
	ToolCalls []PromptToolCall `json:"tool_calls"`
}

// ParsePromptToolCalls extracts tool calls from model output text
func ParsePromptToolCalls(text string, config *PromptToolsConfig) ([]FunctionCall, string, error) {
	if config == nil {
		config = DefaultPromptToolsConfig()
	}

	// Try to find JSON block with tool_calls
	jsonPattern := regexp.MustCompile("(?s)```(?:json)?\\s*\\n?(\\{[^`]*\"tool_calls\"[^`]*\\})\\s*\\n?```")
	matches := jsonPattern.FindStringSubmatch(text)

	var jsonStr string
	if len(matches) > 1 {
		jsonStr = matches[1]
	} else {
		// Try to find raw JSON without code blocks
		rawPattern := regexp.MustCompile("(?s)(\\{[^{}]*\"tool_calls\"\\s*:\\s*\\[[^\\]]*\\][^{}]*\\})")
		rawMatches := rawPattern.FindStringSubmatch(text)
		if len(rawMatches) > 1 {
			jsonStr = rawMatches[1]
		}
	}

	if jsonStr == "" {
		// No tool calls found, return original text
		return nil, text, nil
	}

	// Parse the JSON
	var response PromptToolCallResponse
	if err := json.Unmarshal([]byte(jsonStr), &response); err != nil {
		if config.StrictParsing {
			return nil, text, fmt.Errorf("failed to parse tool calls: %w", err)
		}
		// Non-strict mode: return original text if parsing fails
		return nil, text, nil
	}

	if len(response.ToolCalls) == 0 {
		return nil, text, nil
	}

	// Convert to FunctionCall format
	functionCalls := make([]FunctionCall, len(response.ToolCalls))
	for i, tc := range response.ToolCalls {
		functionCalls[i] = FunctionCall{
			Name: tc.Name,
			Args: tc.Arguments,
			ID:   fmt.Sprintf("prompt_call_%d", i),
		}
	}

	// Remove the JSON block from the text to get remaining content
	remainingText := text
	if len(matches) > 0 {
		remainingText = strings.Replace(text, matches[0], "", 1)
	} else {
		// Remove raw JSON
		rawPattern := regexp.MustCompile("(?s)(\\{[^{}]*\"tool_calls\"\\s*:\\s*\\[[^\\]]*\\][^{}]*\\})")
		remainingText = rawPattern.ReplaceAllString(text, "")
	}
	remainingText = strings.TrimSpace(remainingText)

	return functionCalls, remainingText, nil
}

// BuildToolResultMessage builds a message containing tool results for prompt-based mode
func BuildToolResultMessage(results []FunctionResponse) string {
	var sb strings.Builder
	sb.WriteString("## Tool Results\n\n")

	for _, result := range results {
		sb.WriteString(fmt.Sprintf("### %s\n\n", result.Name))
		resultJSON, _ := json.MarshalIndent(result.Response, "", "  ")
		sb.WriteString("```json\n")
		sb.WriteString(string(resultJSON))
		sb.WriteString("\n```\n\n")
	}

	return sb.String()
}
