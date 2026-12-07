package config

import (
	"fmt"
	"strings"

	"github.com/tuxbuddy/tuxai-agent/internal/platform"
)

// ConfigError represents a configuration error with user-friendly guidance
type ConfigError struct {
	Code       ConfigErrorCode
	Message    string
	Provider   ProviderType
	Details    string
	Suggestion string
}

// ConfigErrorCode defines the type of configuration error
type ConfigErrorCode string

const (
	ErrCodeNoAPIKey         ConfigErrorCode = "NO_API_KEY"
	ErrCodeInvalidProvider  ConfigErrorCode = "INVALID_PROVIDER"
	ErrCodeInvalidConfig    ConfigErrorCode = "INVALID_CONFIG"
	ErrCodeProviderNotFound ConfigErrorCode = "PROVIDER_NOT_FOUND"
	ErrCodeConnectionFailed ConfigErrorCode = "CONNECTION_FAILED"
)

func (e *ConfigError) Error() string {
	return e.Message
}

// GetUserFriendlyMessage returns a detailed, user-friendly error message
func (e *ConfigError) GetUserFriendlyMessage() string {
	var sb strings.Builder

	sb.WriteString(fmt.Sprintf("Configuration Error: %s\n", e.Message))

	if e.Details != "" {
		sb.WriteString(fmt.Sprintf("\nDetails: %s\n", e.Details))
	}

	if e.Suggestion != "" {
		sb.WriteString(fmt.Sprintf("\nSolution:\n%s\n", e.Suggestion))
	}

	return sb.String()
}

// NewAPIKeyMissingError creates an error for missing API key
func NewAPIKeyMissingError(provider ProviderType) *ConfigError {
	providerName := string(provider)

	var suggestion strings.Builder
	suggestion.WriteString(fmt.Sprintf("Please configure API Key for %s:\n\n", providerName))

	// Config file method
	suggestion.WriteString("Edit config file:\n")
	suggestion.WriteString(fmt.Sprintf("  Config path: /etc/%s/config.json\n", platform.ConfigDirName))
	suggestion.WriteString("  Example:\n")
	suggestion.WriteString(fmt.Sprintf(`  {
    "active_provider": "%s",
    "providers": {
      "%s": {
        "api_key": "your-api-key",
        "base_url": "https://api.example.com/v1",
        "model": "model-name"
      }
    }
  }
`, provider, provider))

	return &ConfigError{
		Code:       ErrCodeNoAPIKey,
		Message:    fmt.Sprintf("%s API Key not configured", providerName),
		Provider:   provider,
		Details:    fmt.Sprintf("Provider '%s' requires a valid API Key to work", providerName),
		Suggestion: suggestion.String(),
	}
}

// NewProviderNotConfiguredError creates an error when provider config is missing
func NewProviderNotConfiguredError(provider ProviderType) *ConfigError {
	providerName := string(provider)

	var suggestion strings.Builder
	suggestion.WriteString(fmt.Sprintf("Please add %s configuration to config file:\n\n", providerName))
	suggestion.WriteString(fmt.Sprintf("Config path: /etc/%s/config.json\n\n", platform.ConfigDirName))

	suggestion.WriteString(fmt.Sprintf(`Example:
{
  "active_provider": "%s",
  "providers": {
    "%s": {
      "api_key": "your-api-key",
      "base_url": "https://api.example.com/v1",
      "model": "model-name",
      "max_tokens": 4096,
      "temperature": 0.7
    }
  }
}
`, provider, provider))

	return &ConfigError{
		Code:       ErrCodeProviderNotFound,
		Message:    fmt.Sprintf("Provider '%s' not configured", providerName),
		Provider:   provider,
		Suggestion: suggestion.String(),
	}
}

// ValidateConfig validates the configuration and returns user-friendly errors
func ValidateConfig(cfg *AgentConfig) *ConfigError {
	if cfg == nil {
		return &ConfigError{
			Code:    ErrCodeInvalidConfig,
			Message: "Configuration is empty",
			Suggestion: fmt.Sprintf(`Please create config file: /etc/%s/config.json

Minimal example (using DeepSeek):
{
  "providers": {
    "deepseek": {
      "api_key": "your-deepseek-api-key"
    }
  }
}
`, platform.ConfigDirName),
		}
	}

	// Determine active provider
	activeProvider := cfg.ActiveProvider

	// If no active provider specified, auto-select if only one provider exists
	if activeProvider == "" {
		if len(cfg.Providers) == 0 {
			return &ConfigError{
				Code:       ErrCodeInvalidConfig,
				Message:    "No provider configured",
				Suggestion: "Please add at least one provider configuration to the config file",
			}
		}
		if len(cfg.Providers) == 1 {
			for provider := range cfg.Providers {
				activeProvider = provider
				break
			}
		} else {
			return &ConfigError{
				Code:       ErrCodeInvalidConfig,
				Message:    "Multiple providers configured but active_provider not specified",
				Suggestion: "Please set \"active_provider\" field in config file, or keep only one provider",
			}
		}
	}

	// Check if provider config exists
	providerConfig, ok := cfg.Providers[activeProvider]
	if !ok {
		return NewProviderNotConfiguredError(activeProvider)
	}

	// Check API key (except for Ollama which doesn't need one)
	if activeProvider != ProviderOllama && providerConfig.APIKey == "" {
		return NewAPIKeyMissingError(activeProvider)
	}

	return nil
}

