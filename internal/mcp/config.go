package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	ekitconfig "github.com/oekit/core/config"
	"github.com/tuxbuddy/ai-agent/internal/platform"
	"gopkg.in/yaml.v3"
)

// ServerConfig represents configuration for an MCP server
type ServerConfig struct {
	Name     string            `json:"name" yaml:"name"`
	Type     TransportType     `json:"type" yaml:"type"` // "stdio", "sse", or "http"
	Command  string            `json:"command,omitempty" yaml:"command,omitempty"`
	Args     []string          `json:"args,omitempty" yaml:"args,omitempty"`
	Env      map[string]string `json:"env,omitempty" yaml:"env,omitempty"`
	URL      string            `json:"url,omitempty" yaml:"url,omitempty"`
	Headers  map[string]string `json:"headers,omitempty" yaml:"headers,omitempty"`
	Disabled bool              `json:"disabled,omitempty" yaml:"disabled,omitempty"`
}

// MCPConfig represents the complete MCP configuration
type MCPConfig struct {
	Servers []ServerConfig `json:"servers" yaml:"servers"`
}

// DefaultConfigPath returns the default path for the MCP configuration file.
// New installs use ~/.<ConfigDirName>/mcp.yaml; legacy ~/.<ConfigDirName>/mcp.json
// is still picked up when mcp.yaml does not exist.
func DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("failed to get home directory: %w", err)
	}

	dir := filepath.Join(home, "."+platform.ConfigDirName)
	yamlPath := filepath.Join(dir, "mcp.yaml")
	if _, statErr := os.Stat(yamlPath); statErr == nil {
		return yamlPath, nil
	}
	jsonPath := filepath.Join(dir, "mcp.json")
	if _, statErr := os.Stat(jsonPath); statErr == nil {
		return jsonPath, nil
	}
	return yamlPath, nil
}

// LoadConfig loads the MCP configuration from a YAML file (JSON is a YAML
// subset, so legacy mcp.json files remain readable). Missing files return an
// empty config.
func LoadConfig(path string) (*MCPConfig, error) {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return &MCPConfig{Servers: []ServerConfig{}}, nil
		}
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var config MCPConfig
	if err := ekitconfig.LoadFile(path, &config); err != nil {
		return nil, fmt.Errorf("failed to parse config file: %w", err)
	}
	if config.Servers == nil {
		config.Servers = []ServerConfig{}
	}

	return &config, nil
}

// SaveConfig saves the MCP configuration to a file, choosing the serialization
// format by extension: .json writes JSON, .yaml/.yml (and anything else) writes
// YAML (issue #16 — 此前无论扩展名都写 YAML，mcp.json 会得到扩展名与内容不一致
// 的文件；Load 按 YAML 解析本就兼容 JSON 子集，两种格式均可回读；legacy
// mcp.json 用户重新保存后仍是合法 JSON).
func (c *MCPConfig) SaveConfig(path string) error {
	// Create directory if it doesn't exist
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	var data []byte
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		b, err := json.MarshalIndent(c, "", "  ")
		if err != nil {
			return fmt.Errorf("failed to marshal config: %w", err)
		}
		data = append(b, '\n')
	default:
		b, err := yaml.Marshal(c)
		if err != nil {
			return fmt.Errorf("failed to marshal config: %w", err)
		}
		data = b
	}

	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}

	return nil
}

// CreateTransport creates a transport based on the server configuration
func CreateTransport(config ServerConfig) (Transport, error) {
	switch config.Type {
	case TransportStdio:
		return NewStdioTransport(StdioTransportConfig{
			ServerName: config.Name,
			Command:    config.Command,
			Args:       config.Args,
			Env:        config.Env,
		}), nil

	case TransportSSE:
		if config.URL == "" {
			return nil, fmt.Errorf("URL is required for SSE transport")
		}
		return NewSSETransport(SSETransportConfig{
			ServerName: config.Name,
			URL:        config.URL,
			Headers:    config.Headers,
		}), nil

	case TransportHTTP:
		if config.URL == "" {
			return nil, fmt.Errorf("URL is required for HTTP transport")
		}
		return NewHTTPTransport(HTTPTransportConfig{
			ServerName: config.Name,
			URL:        config.URL,
			Headers:    config.Headers,
		}), nil

	default:
		return nil, fmt.Errorf("unsupported transport type: %s", config.Type)
	}
}

// CreateClient creates an MCP client based on the server configuration
func CreateClient(config ServerConfig) (*Client, error) {
	transport, err := CreateTransport(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create transport: %w", err)
	}

	return NewClient(transport), nil
}
