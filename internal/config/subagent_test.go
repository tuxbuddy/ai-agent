package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSubAgentConfig(t *testing.T) {
	t.Run("SubAgentConfig JSON marshaling with builtin_tools", func(t *testing.T) {
		cfg := SubAgentConfig{
			Name:         "test_agent",
			DisplayName:  "Test Agent",
			Description:  "A test agent for unit testing",
			SystemPrompt: "You are a test agent.",
			BuiltinTools: []string{"read_file", "write_file"},
			MaxSteps:     5,
			Model:        "gpt-4",
		}

		data, err := json.Marshal(cfg)
		if err != nil {
			t.Fatalf("Failed to marshal SubAgentConfig: %v", err)
		}

		var decoded SubAgentConfig
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Fatalf("Failed to unmarshal SubAgentConfig: %v", err)
		}

		if decoded.Name != cfg.Name {
			t.Errorf("Name mismatch: got %s, want %s", decoded.Name, cfg.Name)
		}
		if decoded.DisplayName != cfg.DisplayName {
			t.Errorf("DisplayName mismatch: got %s, want %s", decoded.DisplayName, cfg.DisplayName)
		}
		if decoded.Description != cfg.Description {
			t.Errorf("Description mismatch: got %s, want %s", decoded.Description, cfg.Description)
		}
		if decoded.SystemPrompt != cfg.SystemPrompt {
			t.Errorf("SystemPrompt mismatch: got %s, want %s", decoded.SystemPrompt, cfg.SystemPrompt)
		}
		if len(decoded.BuiltinTools) != len(cfg.BuiltinTools) {
			t.Errorf("BuiltinTools length mismatch: got %d, want %d", len(decoded.BuiltinTools), len(cfg.BuiltinTools))
		}
		if decoded.MaxSteps != cfg.MaxSteps {
			t.Errorf("MaxSteps mismatch: got %d, want %d", decoded.MaxSteps, cfg.MaxSteps)
		}
		if decoded.Model != cfg.Model {
			t.Errorf("Model mismatch: got %s, want %s", decoded.Model, cfg.Model)
		}
	})

	t.Run("SubAgentConfig with MCP servers (standard mcpServers object format)", func(t *testing.T) {
		jsonData := `{
			"name": "sse_agent",
			"display_name": "SSE Agent",
			"description": "An agent with SSE MCP server",
			"system_prompt": "You are an SSE agent.",
			"builtin_tools": ["read_file"],
			"mcpServers": {
				"mcp_release_pre": {
					"url": "http://api.example.com/mcp/sse",
					"headers": {
						"Authorization": "Bearer token123",
						"x-request-from": "router"
					},
					"type": "sse"
				}
			},
			"max_steps": 5
		}`

		var decoded SubAgentConfig
		if err := json.Unmarshal([]byte(jsonData), &decoded); err != nil {
			t.Fatalf("Failed to unmarshal SubAgentConfig: %v", err)
		}

		if decoded.Name != "sse_agent" {
			t.Errorf("Name mismatch: got %s, want sse_agent", decoded.Name)
		}

		if len(decoded.MCPServers) != 1 {
			t.Fatalf("Expected 1 MCP server, got %d", len(decoded.MCPServers))
		}

		server := decoded.MCPServers[0]
		if server.Name != "mcp_release_pre" {
			t.Errorf("MCP server name mismatch: got %s, want mcp_release_pre", server.Name)
		}
		if server.URL != "http://api.example.com/mcp/sse" {
			t.Errorf("MCP server URL mismatch: got %s", server.URL)
		}
		if server.Type != "sse" {
			t.Errorf("MCP server type mismatch: got %s, want sse", server.Type)
		}
		if server.Headers["Authorization"] != "Bearer token123" {
			t.Errorf("MCP server header mismatch: got %s", server.Headers["Authorization"])
		}
	})

	t.Run("SubAgentConfig omitempty fields", func(t *testing.T) {
		cfg := SubAgentConfig{
			Name:         "minimal_agent",
			DisplayName:  "Minimal Agent",
			Description:  "A minimal agent",
			SystemPrompt: "You are minimal.",
			// BuiltinTools, MCPServers, MaxSteps, and Model are omitted
		}

		data, err := json.Marshal(cfg)
		if err != nil {
			t.Fatalf("Failed to marshal: %v", err)
		}

		// Check that optional fields are not in JSON (omitempty)
		var raw map[string]interface{}
		if err := json.Unmarshal(data, &raw); err != nil {
			t.Fatalf("Failed to unmarshal to map: %v", err)
		}

		if _, exists := raw["max_steps"]; exists {
			t.Error("max_steps should be omitted when zero")
		}
		if _, exists := raw["model"]; exists {
			t.Error("model should be omitted when empty")
		}
		if _, exists := raw["builtin_tools"]; exists {
			t.Error("builtin_tools should be omitted when empty")
		}
	})
}

func TestGetBuiltinSubAgents(t *testing.T) {
	// Use hardcoded defaults for this test (GetBuiltinSubAgents will fallback to defaults if file not found)
	agents := getDefaultSubAgents()

	if len(agents) != 1 {
		t.Errorf("Expected 1 built-in agent, got %d", len(agents))
	}

	// Check code_explorer_agent
	var codeExplorerAgent *SubAgentConfig

	for i := range agents {
		if agents[i].Name == "code_explorer_agent" {
			codeExplorerAgent = &agents[i]
		}
	}

	if codeExplorerAgent == nil {
		t.Error("code_explorer_agent not found in built-in agents")
	} else {
		if codeExplorerAgent.DisplayName == "" {
			t.Error("code_explorer_agent should have a display name")
		}
		if codeExplorerAgent.Description == "" {
			t.Error("code_explorer_agent should have a description")
		}
		if codeExplorerAgent.SystemPrompt == "" {
			t.Error("code_explorer_agent should have a system prompt")
		}
		if len(codeExplorerAgent.BuiltinTools) == 0 {
			t.Error("code_explorer_agent should have at least one builtin tool")
		}
	}
}

func TestLoadBuiltinSubAgents(t *testing.T) {
	t.Run("loads from config file", func(t *testing.T) {
		tmpDir := t.TempDir()
		configPath := filepath.Join(tmpDir, "subagents.json")

		// Create a custom config file
		customAgents := []SubAgentConfig{
			{
				Name:         "custom_agent",
				DisplayName:  "Custom Agent",
				Description:  "A custom agent",
				SystemPrompt: "You are custom.",
				BuiltinTools: []string{"read_file"},
				MaxSteps:     3,
			},
		}

		data, err := json.MarshalIndent(customAgents, "", "  ")
		if err != nil {
			t.Fatalf("Failed to marshal: %v", err)
		}

		if err := os.WriteFile(configPath, data, 0644); err != nil {
			t.Fatalf("Failed to write config: %v", err)
		}

		agents, err := LoadBuiltinSubAgents(configPath)
		if err != nil {
			t.Fatalf("Failed to load: %v", err)
		}

		if len(agents) != 1 {
			t.Errorf("Expected 1 agent, got %d", len(agents))
		}

		if agents[0].Name != "custom_agent" {
			t.Errorf("Expected 'custom_agent', got '%s'", agents[0].Name)
		}
	})

	t.Run("returns defaults when file not exists", func(t *testing.T) {
		tmpDir := t.TempDir()
		configPath := filepath.Join(tmpDir, "nonexistent_subagents.json")

		agents, err := LoadBuiltinSubAgents(configPath)
		if err != nil {
			t.Fatalf("Failed to load: %v", err)
		}

		// Should return default agents
		if len(agents) != 1 {
			t.Errorf("Expected 1 default agent, got %d", len(agents))
		}

		// File should NOT be created (no auto-creation)
		if _, err := os.Stat(configPath); !os.IsNotExist(err) {
			t.Error("Config file should NOT have been created")
		}
	})

	t.Run("returns error for invalid JSON", func(t *testing.T) {
		tmpDir := t.TempDir()
		configPath := filepath.Join(tmpDir, "invalid.json")

		if err := os.WriteFile(configPath, []byte("invalid json"), 0644); err != nil {
			t.Fatalf("Failed to write: %v", err)
		}

		_, err := LoadBuiltinSubAgents(configPath)
		if err == nil {
			t.Error("Expected error for invalid JSON")
		}
	})
}

func TestGetAllSubAgents(t *testing.T) {
	// Create a temp subagents config file for testing
	tmpDir := t.TempDir()
	subagentsPath := filepath.Join(tmpDir, "subagents.json")

	// Write default agents to temp file
	defaultAgents := getDefaultSubAgents()
	data, _ := json.MarshalIndent(defaultAgents, "", "  ")
	os.WriteFile(subagentsPath, data, 0644)

	t.Run("returns agents from subagents.json", func(t *testing.T) {
		// Override GetDefaultSubAgentsConfigPath for testing
		// Since we can't easily override the function, we test LoadBuiltinSubAgents directly
		agents, err := LoadBuiltinSubAgents(subagentsPath)
		if err != nil {
			t.Fatalf("Failed to load: %v", err)
		}

		if len(agents) != 1 {
			t.Errorf("Expected 1 agent, got %d", len(agents))
		}
	})

	t.Run("custom agents in subagents.json", func(t *testing.T) {
		customAgents := []SubAgentConfig{
			{
				Name:         "github_agent",
				DisplayName:  "GitHub Agent",
				Description:  "A GitHub operations agent",
				SystemPrompt: "You handle GitHub operations.",
				BuiltinTools: []string{"read_file"},
				MCPServers: []MCPServerConfig{
					{
						Name:    "github",
						Command: "npx",
						Args:    []string{"-y", "@modelcontextprotocol/server-github"},
					},
				},
				MaxSteps: 5,
			},
		}

		customData, _ := json.MarshalIndent(customAgents, "", "  ")
		customPath := filepath.Join(tmpDir, "custom_subagents.json")
		os.WriteFile(customPath, customData, 0644)

		agents, err := LoadBuiltinSubAgents(customPath)
		if err != nil {
			t.Fatalf("Failed to load: %v", err)
		}

		if len(agents) != 1 {
			t.Errorf("Expected 1 agent, got %d", len(agents))
		}

		if agents[0].Name != "github_agent" {
			t.Errorf("Expected github_agent, got %s", agents[0].Name)
		}

		if len(agents[0].MCPServers) != 1 {
			t.Errorf("Expected 1 MCP server, got %d", len(agents[0].MCPServers))
		}
	})
}

func TestLoadConfigWithSubAgents(t *testing.T) {
	// Create a temporary config file
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	configData := `{
		"active_provider": "openai",
		"providers": {
			"openai": {
				"api_key": "test-key",
				"model": "gpt-4"
			}
		},
		"mcpServers": {
			"filesystem": {
				"command": "npx",
				"args": ["-y", "@modelcontextprotocol/server-filesystem", "/tmp"]
			}
		},
		"max_react_steps": 15
	}`

	if err := os.WriteFile(configPath, []byte(configData), 0644); err != nil {
		t.Fatalf("Failed to write test config: %v", err)
	}

	cfg, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}

	if cfg.MaxReActSteps != 15 {
		t.Errorf("Expected MaxReActSteps=15, got %d", cfg.MaxReActSteps)
	}

	if len(cfg.MCPServers) != 1 {
		t.Errorf("Expected 1 MCP server, got %d", len(cfg.MCPServers))
	}

	if cfg.MCPServers[0].Name != "filesystem" {
		t.Errorf("Expected MCP server name 'filesystem', got '%s'", cfg.MCPServers[0].Name)
	}
}

func TestSaveConfigWithMCPServers(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	cfg := DefaultConfig()
	cfg.MCPServers = []MCPServerConfig{
		{
			Name:    "test_mcp",
			Command: "echo",
			Args:    []string{"hello"},
		},
	}

	if err := cfg.SaveConfig(configPath); err != nil {
		t.Fatalf("Failed to save config: %v", err)
	}

	// Load it back
	loaded, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("Failed to load saved config: %v", err)
	}

	if len(loaded.MCPServers) != 1 {
		t.Errorf("Expected 1 MCP server after load, got %d", len(loaded.MCPServers))
	}

	if loaded.MCPServers[0].Name != "test_mcp" {
		t.Errorf("Expected name 'test_mcp', got '%s'", loaded.MCPServers[0].Name)
	}
}

func TestAgentConfigMCPServersFormat(t *testing.T) {
	t.Run("load real config file", func(t *testing.T) {
		// Test loading the actual config file to ensure it works
		cfg, err := LoadConfig("/etc/ai_agent/config.yaml")
		if err != nil {
			t.Logf("Skipping real config test: %v", err)
			return
		}

		t.Logf("Active Provider: %s", cfg.ActiveProvider)
		t.Logf("MCP Servers count: %d", len(cfg.MCPServers))
		for _, s := range cfg.MCPServers {
			t.Logf("  Server: %s, Type: %s, URL: %s", s.Name, s.Type, s.URL)
		}

		// The real config has mcpServers in standard object format
		if len(cfg.MCPServers) > 0 {
			found := false
			for _, s := range cfg.MCPServers {
				if s.Name == "mcp_release_pre" {
					found = true
					if s.Type != "sse" {
						t.Errorf("Expected type 'sse', got '%s'", s.Type)
					}
					if s.URL == "" {
						t.Error("URL should not be empty")
					}
				}
			}
			if !found {
				t.Log("mcp_release_pre server not found (may be disabled or config changed)")
			}
		}
	})

	t.Run("mcpServers standard object format", func(t *testing.T) {
		jsonData := `{
			"active_provider": "openai",
			"providers": {
				"openai": {
					"api_key": "test-key",
					"model": "gpt-4"
				}
			},
			"mcpServers": {
				"github": {
					"command": "npx",
					"args": ["-y", "@modelcontextprotocol/server-github"],
					"env": {"GITHUB_TOKEN": "xxx"},
					"type": "stdio"
				},
				"sse_server": {
					"url": "http://localhost:8080/sse",
					"headers": {"Authorization": "Bearer token"},
					"type": "sse"
				}
			}
		}`

		var cfg AgentConfig
		if err := json.Unmarshal([]byte(jsonData), &cfg); err != nil {
			t.Fatalf("Failed to unmarshal: %v", err)
		}

		if len(cfg.MCPServers) != 2 {
			t.Fatalf("Expected 2 MCP servers, got %d", len(cfg.MCPServers))
		}

		// Find servers by name
		serverMap := make(map[string]MCPServerConfig)
		for _, s := range cfg.MCPServers {
			serverMap[s.Name] = s
		}

		github, ok := serverMap["github"]
		if !ok {
			t.Fatal("github server not found")
		}
		if github.Command != "npx" {
			t.Errorf("github command mismatch: got %s, want npx", github.Command)
		}
		if github.Type != "stdio" {
			t.Errorf("github type mismatch: got %s, want stdio", github.Type)
		}

		sse, ok := serverMap["sse_server"]
		if !ok {
			t.Fatal("sse_server not found")
		}
		if sse.URL != "http://localhost:8080/sse" {
			t.Errorf("sse_server URL mismatch: got %s", sse.URL)
		}
		if sse.Type != "sse" {
			t.Errorf("sse_server type mismatch: got %s, want sse", sse.Type)
		}
	})

	t.Run("disabled servers are filtered out", func(t *testing.T) {
		jsonData := `{
			"active_provider": "openai",
			"providers": {
				"openai": {
					"api_key": "test-key",
					"model": "gpt-4"
				}
			},
			"mcpServers": {
				"enabled_server": {
					"url": "http://localhost:8080/sse",
					"type": "sse"
				},
				"disabled_server": {
					"url": "http://localhost:8081/sse",
					"type": "sse",
					"disabled": true
				}
			}
		}`

		var cfg AgentConfig
		if err := json.Unmarshal([]byte(jsonData), &cfg); err != nil {
			t.Fatalf("Failed to unmarshal: %v", err)
		}

		// Disabled entries are now PRESERVED in the in-memory slice
		// (the runtime loader skips them). Filtering at unmarshal
		// time made the representation lossy and silently dropped
		// disabled servers on every save round-trip. See
		// AgentConfig.UnmarshalJSON for rationale.
		if len(cfg.MCPServers) != 2 {
			t.Fatalf("Expected 2 MCP servers (disabled preserved), got %d", len(cfg.MCPServers))
		}

		var enabled, disabled *MCPServerConfig
		for i := range cfg.MCPServers {
			switch cfg.MCPServers[i].Name {
			case "enabled_server":
				enabled = &cfg.MCPServers[i]
			case "disabled_server":
				disabled = &cfg.MCPServers[i]
			}
		}
		if enabled == nil {
			t.Fatal("enabled_server missing from MCPServers slice")
		}
		if enabled.Disabled {
			t.Errorf("enabled_server should have Disabled=false")
		}
		if disabled == nil {
			t.Fatal("disabled_server missing from MCPServers slice (it should be PRESERVED with Disabled=true, not filtered)")
		}
		if !disabled.Disabled {
			t.Errorf("disabled_server should have Disabled=true")
		}
	})
}
