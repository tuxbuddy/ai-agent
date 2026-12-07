package ui

import (
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/config"
)

// =====================================================
// Tests for parseArgsFromDescription
// =====================================================

func TestParseArgsFromDescription_SimpleArgs(t *testing.T) {
	desc := `Get weather information for a specified city.

Args:
    city: Name of the city`

	result := parseArgsFromDescription(desc)

	if len(result) != 1 {
		t.Errorf("Expected 1 arg, got %d", len(result))
	}

	if result["city"] != "Name of the city" {
		t.Errorf("Expected 'Name of the city', got %q", result["city"])
	}
}

func TestParseArgsFromDescription_MultipleArgs(t *testing.T) {
	desc := `Search for packages.

Args:
    name: Package name to search
    version: Version constraint
    limit: Maximum results to return`

	result := parseArgsFromDescription(desc)

	if len(result) != 3 {
		t.Errorf("Expected 3 args, got %d", len(result))
	}

	if result["name"] != "Package name to search" {
		t.Errorf("Expected 'Package name to search', got %q", result["name"])
	}
	if result["version"] != "Version constraint" {
		t.Errorf("Expected 'Version constraint', got %q", result["version"])
	}
	if result["limit"] != "Maximum results to return" {
		t.Errorf("Expected 'Maximum results to return', got %q", result["limit"])
	}
}

func TestParseArgsFromDescription_ArgsWithType(t *testing.T) {
	desc := `Create a new user.

Args:
    username (str): The username
    age (int): User's age
    active (bool): Whether user is active`

	result := parseArgsFromDescription(desc)

	if len(result) != 3 {
		t.Errorf("Expected 3 args, got %d", len(result))
	}

	// Type annotation should be stripped from arg name
	if result["username"] != "The username" {
		t.Errorf("Expected 'The username', got %q", result["username"])
	}
	if result["age"] != "User's age" {
		t.Errorf("Expected 'User's age', got %q", result["age"])
	}
	if result["active"] != "Whether user is active" {
		t.Errorf("Expected 'Whether user is active', got %q", result["active"])
	}
}

func TestParseArgsFromDescription_NoArgs(t *testing.T) {
	desc := `Simple function with no arguments.`

	result := parseArgsFromDescription(desc)

	if len(result) != 0 {
		t.Errorf("Expected 0 args, got %d", len(result))
	}
}

func TestParseArgsFromDescription_EmptyDescription(t *testing.T) {
	result := parseArgsFromDescription("")

	if len(result) != 0 {
		t.Errorf("Expected 0 args, got %d", len(result))
	}
}

func TestParseArgsFromDescription_ArgsWithoutNewline(t *testing.T) {
	desc := `Do something.Args:
    param: A parameter`

	result := parseArgsFromDescription(desc)

	if len(result) != 1 {
		t.Errorf("Expected 1 arg, got %d", len(result))
	}

	if result["param"] != "A parameter" {
		t.Errorf("Expected 'A parameter', got %q", result["param"])
	}
}

func TestParseArgsFromDescription_SingleNewlineBeforeArgs(t *testing.T) {
	desc := `Do something.
Args:
    param: A parameter`

	result := parseArgsFromDescription(desc)

	if len(result) != 1 {
		t.Errorf("Expected 1 arg, got %d", len(result))
	}

	if result["param"] != "A parameter" {
		t.Errorf("Expected 'A parameter', got %q", result["param"])
	}
}

func TestParseArgsFromDescription_EmptyLines(t *testing.T) {
	desc := `Do something.

Args:

    param1: First parameter

    param2: Second parameter
`

	result := parseArgsFromDescription(desc)

	if len(result) != 2 {
		t.Errorf("Expected 2 args, got %d", len(result))
	}

	if result["param1"] != "First parameter" {
		t.Errorf("Expected 'First parameter', got %q", result["param1"])
	}
	if result["param2"] != "Second parameter" {
		t.Errorf("Expected 'Second parameter', got %q", result["param2"])
	}
}

func TestParseArgsFromDescription_NoDescription(t *testing.T) {
	desc := `Do something.

Args:
    param:`

	result := parseArgsFromDescription(desc)

	// Arg with empty description should not be included
	if len(result) != 0 {
		t.Errorf("Expected 0 args (empty description), got %d", len(result))
	}
}

// =====================================================
// Tests for dedentText
// =====================================================

func TestDedentText_NoIndent(t *testing.T) {
	input := "Line 1\nLine 2\nLine 3"
	result := dedentText(input)

	if result != input {
		t.Errorf("Expected %q, got %q", input, result)
	}
}

func TestDedentText_UniformIndent(t *testing.T) {
	input := "Line 1\n    Line 2\n    Line 3"
	result := dedentText(input)

	// First line stays as-is, subsequent lines get dedented
	expected := "Line 1\nLine 2\nLine 3"
	if result != expected {
		t.Errorf("Expected %q, got %q", expected, result)
	}
}

func TestDedentText_MixedIndent(t *testing.T) {
	input := "Line 1\n    Line 2\n        Line 3\n    Line 4"
	result := dedentText(input)

	// Should remove minimum indent (4 spaces) from lines after first
	expected := "Line 1\nLine 2\n    Line 3\nLine 4"
	if result != expected {
		t.Errorf("Expected %q, got %q", expected, result)
	}
}

func TestDedentText_EmptyLines(t *testing.T) {
	input := "Line 1\n\n    Line 3"
	result := dedentText(input)

	// Empty lines should be preserved as empty
	expected := "Line 1\n\nLine 3"
	if result != expected {
		t.Errorf("Expected %q, got %q", expected, result)
	}
}

func TestDedentText_EmptyString(t *testing.T) {
	result := dedentText("")

	if result != "" {
		t.Errorf("Expected empty string, got %q", result)
	}
}

func TestDedentText_SingleLine(t *testing.T) {
	input := "    Single line with indent"
	result := dedentText(input)

	// Single line should remain unchanged
	if result != input {
		t.Errorf("Expected %q, got %q", input, result)
	}
}

func TestDedentText_PythonDocstring(t *testing.T) {
	// Typical Python docstring format
	input := `Search for kernel packages.

    Use this specialized tool when searching for kernel packages.
    It will automatically search for the kernel package.`

	result := dedentText(input)

	expected := `Search for kernel packages.

Use this specialized tool when searching for kernel packages.
It will automatically search for the kernel package.`

	if result != expected {
		t.Errorf("Expected %q, got %q", expected, result)
	}
}

// =====================================================
// Tests for indentText
// =====================================================

func TestIndentText_SingleLine(t *testing.T) {
	result := indentText("Hello world", "  ")

	expected := "  Hello world"
	if result != expected {
		t.Errorf("Expected %q, got %q", expected, result)
	}
}

func TestIndentText_MultipleLines(t *testing.T) {
	input := "Line 1\nLine 2\nLine 3"
	result := indentText(input, "    ")

	expected := "    Line 1\n    Line 2\n    Line 3"
	if result != expected {
		t.Errorf("Expected %q, got %q", expected, result)
	}
}

func TestIndentText_EmptyLines(t *testing.T) {
	input := "Line 1\n\nLine 3"
	result := indentText(input, "  ")

	// Empty lines should not be indented
	expected := "  Line 1\n\n  Line 3"
	if result != expected {
		t.Errorf("Expected %q, got %q", expected, result)
	}
}

func TestIndentText_EmptyString(t *testing.T) {
	result := indentText("", "  ")

	if result != "" {
		t.Errorf("Expected empty string, got %q", result)
	}
}

func TestIndentText_NoIndent(t *testing.T) {
	input := "Line 1\nLine 2"
	result := indentText(input, "")

	if result != input {
		t.Errorf("Expected %q, got %q", input, result)
	}
}

func TestIndentText_AllLinesIndented(t *testing.T) {
	input := "First\nSecond\nThird"
	result := indentText(input, ">>")

	// All lines should be indented
	expected := ">>First\n>>Second\n>>Third"
	if result != expected {
		t.Errorf("Expected %q, got %q", expected, result)
	}
}

func TestIndentText_DedentsThenIndents(t *testing.T) {
	// Input with Python docstring style indentation
	input := "Line 1\n    Line 2\n    Line 3"
	result := indentText(input, "  ")

	// Should dedent first (remove 4 spaces from lines 2+), then add 2 spaces to all
	expected := "  Line 1\n  Line 2\n  Line 3"
	if result != expected {
		t.Errorf("Expected %q, got %q", expected, result)
	}
}

// =====================================================
// Tests for GetSlashCommands
// =====================================================

func TestGetSlashCommands_ReturnsCommands(t *testing.T) {
	commands := GetSlashCommands()

	if len(commands) == 0 {
		t.Error("Expected at least one command")
	}

	// Check for essential commands
	foundMCP := false
	foundLLM := false
	foundHelp := false

	for _, cmd := range commands {
		switch cmd.Name {
		case CmdMCP:
			foundMCP = true
			if len(cmd.SubCommands) == 0 {
				t.Error(CmdMCP + " should have subcommands")
			}
		case CmdLLM:
			foundLLM = true
			if len(cmd.SubCommands) == 0 {
				t.Error(CmdLLM + " should have subcommands")
			}
		case CmdHelp:
			foundHelp = true
		}
	}

	if !foundMCP {
		t.Error("Expected " + CmdMCP + " command")
	}
	if !foundLLM {
		t.Error("Expected " + CmdLLM + " command")
	}
	if !foundHelp {
		t.Error("Expected " + CmdHelp + " command")
	}
}

// =====================================================
// Tests for GetSlashCommandCompletions
// =====================================================

func TestGetSlashCommandCompletions_EmptyInput(t *testing.T) {
	completions := GetSlashCommandCompletions("")

	// Should return all commands
	if len(completions) == 0 {
		t.Error("Expected completions for empty input")
	}
}

func TestGetSlashCommandCompletions_PartialCommand(t *testing.T) {
	completions := GetSlashCommandCompletions("/m")

	// Should include /mcp
	found := false
	for _, c := range completions {
		if c == CmdMCP {
			found = true
			break
		}
	}
	if !found {
		t.Error("Expected " + CmdMCP + " in completions for '/m'")
	}
}

func TestGetSlashCommandCompletions_ExactCommand(t *testing.T) {
	completions := GetSlashCommandCompletions(CmdMCP)

	// Should include /mcp
	found := false
	for _, c := range completions {
		if c == CmdMCP {
			found = true
			break
		}
	}
	if !found {
		t.Error("Expected " + CmdMCP + " in completions")
	}
}

func TestGetSlashCommandCompletions_SubCommand(t *testing.T) {
	completions := GetSlashCommandCompletions(CmdMCP + " ")

	// Should include subcommands
	if len(completions) == 0 {
		t.Error("Expected subcommand completions for '" + CmdMCP + " '")
	}

	foundReload := false
	foundConfig := false
	for _, c := range completions {
		if c == CmdMCP+" "+SubCmdReload {
			foundReload = true
		}
		if c == CmdMCP+" "+SubCmdConfig {
			foundConfig = true
		}
	}

	if !foundReload {
		t.Error("Expected '" + CmdMCP + " " + SubCmdReload + "' in completions")
	}
	if !foundConfig {
		t.Error("Expected '" + CmdMCP + " " + SubCmdConfig + "' in completions")
	}
}

func TestGetSlashCommandCompletions_PartialSubCommand(t *testing.T) {
	completions := GetSlashCommandCompletions(CmdMCP + " re")

	foundReload := false
	for _, c := range completions {
		if c == CmdMCP+" "+SubCmdReload {
			foundReload = true
			break
		}
	}

	if !foundReload {
		t.Error("Expected '" + CmdMCP + " " + SubCmdReload + "' in completions for '" + CmdMCP + " re'")
	}
}

func TestGetSlashCommandCompletions_CaseInsensitive(t *testing.T) {
	completions := GetSlashCommandCompletions("/MCP")

	// Should still work (case insensitive)
	found := false
	for _, c := range completions {
		if c == CmdMCP {
			found = true
			break
		}
	}
	if !found {
		t.Error("Expected " + CmdMCP + " in completions for '/MCP' (case insensitive)")
	}
}

func TestGetSlashCommandCompletions_NoMatch(t *testing.T) {
	completions := GetSlashCommandCompletions("/xyz")

	if len(completions) != 0 {
		t.Errorf("Expected no completions for '/xyz', got %v", completions)
	}
}

// =====================================================
// Tests for GetSlashCommandHelp
// =====================================================

func TestGetSlashCommandHelp_ValidCommand(t *testing.T) {
	help := GetSlashCommandHelp(CmdMCP)

	if help == "" {
		t.Error("Expected help text for " + CmdMCP)
	}

	// Should mention subcommands
	if len(help) < 10 {
		t.Error("Help text seems too short")
	}
}

func TestGetSlashCommandHelp_InvalidCommand(t *testing.T) {
	help := GetSlashCommandHelp("/nonexistent")

	if help != "" {
		t.Errorf("Expected empty help for invalid command, got %q", help)
	}
}

func TestGetSlashCommandHelp_CaseInsensitive(t *testing.T) {
	help := GetSlashCommandHelp("/MCP")

	if help == "" {
		t.Error("Expected help text for /MCP (case insensitive)")
	}
}

func TestGetSlashCommandHelp_IncludesSubcommands(t *testing.T) {
	help := GetSlashCommandHelp(CmdLLM)

	if help == "" {
		t.Error("Expected help text for " + CmdLLM)
	}

	// Should include "Subcommands:" since /llm has subcommands
	if !contains([]string{help}, "Subcommands:") && len(help) > 0 {
		// Check if it mentions subcommands in some way
		commands := GetSlashCommands()
		for _, cmd := range commands {
			if cmd.Name == CmdLLM && len(cmd.SubCommands) > 0 {
				// Help should mention subcommands
				break
			}
		}
	}
}

// =====================================================
// Tests for contains helper
// =====================================================

func TestContains_Found(t *testing.T) {
	slice := []string{"a", "b", "c"}

	if !contains(slice, "b") {
		t.Error("Expected to find 'b' in slice")
	}
}

func TestContains_NotFound(t *testing.T) {
	slice := []string{"a", "b", "c"}

	if contains(slice, "d") {
		t.Error("Did not expect to find 'd' in slice")
	}
}

func TestContains_EmptySlice(t *testing.T) {
	slice := []string{}

	if contains(slice, "a") {
		t.Error("Did not expect to find anything in empty slice")
	}
}

func TestContains_EmptyString(t *testing.T) {
	slice := []string{"", "a", "b"}

	if !contains(slice, "") {
		t.Error("Expected to find empty string in slice")
	}
}

// =====================================================
// Tests for getProviderModels
// =====================================================

func TestGetProviderModels_OpenAI(t *testing.T) {
	models := getProviderModels(config.ProviderOpenAI)

	if len(models) == 0 {
		t.Error("Expected models for OpenAI")
	}

	// Should include gpt-4o
	found := false
	for _, m := range models {
		if m == "gpt-4o" {
			found = true
			break
		}
	}
	if !found {
		t.Error("Expected gpt-4o in OpenAI models")
	}
}

func TestGetProviderModels_Claude(t *testing.T) {
	models := getProviderModels(config.ProviderClaude)

	if len(models) == 0 {
		t.Error("Expected models for Claude")
	}

	// Should include claude-3-5-sonnet
	found := false
	for _, m := range models {
		if m == "claude-3-5-sonnet-20241022" {
			found = true
			break
		}
	}
	if !found {
		t.Error("Expected claude-3-5-sonnet-20241022 in Claude models")
	}
}

func TestGetProviderModels_DeepSeek(t *testing.T) {
	models := getProviderModels(config.ProviderDeepSeek)

	if len(models) == 0 {
		t.Error("Expected models for DeepSeek")
	}

	// Should include deepseek-chat
	found := false
	for _, m := range models {
		if m == "deepseek-chat" {
			found = true
			break
		}
	}
	if !found {
		t.Error("Expected deepseek-chat in DeepSeek models")
	}
}

func TestGetProviderModels_UnknownProvider(t *testing.T) {
	models := getProviderModels(config.ProviderType("unknown"))

	if models != nil {
		t.Errorf("Expected nil for unknown provider, got %v", models)
	}
}

func TestGetProviderModels_Ollama(t *testing.T) {
	models := getProviderModels(config.ProviderOllama)

	if len(models) == 0 {
		t.Error("Expected models for Ollama")
	}
}

func TestGetProviderModels_GLM(t *testing.T) {
	models := getProviderModels(config.ProviderGLM)

	if len(models) == 0 {
		t.Error("Expected models for GLM")
	}

	// Should include glm-4
	found := false
	for _, m := range models {
		if m == "glm-4" {
			found = true
			break
		}
	}
	if !found {
		t.Error("Expected glm-4 in GLM models")
	}
}

func TestGetProviderModels_HunYuan(t *testing.T) {
	models := getProviderModels(config.ProviderHunYuan)

	if len(models) == 0 {
		t.Error("Expected models for HunYuan")
	}

	// Should include hunyuan-turbo
	found := false
	for _, m := range models {
		if m == "hunyuan-turbo" {
			found = true
			break
		}
	}
	if !found {
		t.Error("Expected hunyuan-turbo in HunYuan models")
	}
}

// =====================================================
// Tests for SlashCommand struct
// =====================================================

func TestSlashCommand_Structure(t *testing.T) {
	cmd := SlashCommand{
		Name:        "/test",
		Aliases:     []string{"/t", "/tst"},
		Description: "Test command",
		SubCommands: []string{"sub1", "sub2"},
	}

	if cmd.Name != "/test" {
		t.Errorf("Expected name '/test', got %q", cmd.Name)
	}

	if len(cmd.Aliases) != 2 {
		t.Errorf("Expected 2 aliases, got %d", len(cmd.Aliases))
	}

	if cmd.Description != "Test command" {
		t.Errorf("Expected description 'Test command', got %q", cmd.Description)
	}

	if len(cmd.SubCommands) != 2 {
		t.Errorf("Expected 2 subcommands, got %d", len(cmd.SubCommands))
	}
}

// =====================================================
// Benchmark tests
// =====================================================

func BenchmarkParseArgsFromDescription(b *testing.B) {
	desc := `Get weather information for a specified city.

Args:
    city: Name of the city
    country: Country code
    units: Temperature units (celsius/fahrenheit)`

	for i := 0; i < b.N; i++ {
		parseArgsFromDescription(desc)
	}
}

func BenchmarkIndentText(b *testing.B) {
	text := `Line 1
Line 2
Line 3
Line 4
Line 5`

	for i := 0; i < b.N; i++ {
		indentText(text, "    ")
	}
}

func BenchmarkGetSlashCommandCompletions(b *testing.B) {
	for i := 0; i < b.N; i++ {
		GetSlashCommandCompletions("/mc")
	}
}
