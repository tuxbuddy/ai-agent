package config

import (
	"strings"
	"testing"
)

func TestNewAPIKeyMissingError(t *testing.T) {
	err := NewAPIKeyMissingError(ProviderDeepSeek)

	if err.Code != ErrCodeNoAPIKey {
		t.Errorf("Code = %s, want %s", err.Code, ErrCodeNoAPIKey)
	}

	if err.Provider != ProviderDeepSeek {
		t.Errorf("Provider = %s, want deepseek", err.Provider)
	}

	// Check that error message contains provider name
	if !strings.Contains(err.Message, "deepseek") {
		t.Errorf("Message should contain 'deepseek', got: %s", err.Message)
	}

	// Check that suggestion contains config file path
	if !strings.Contains(err.Suggestion, "config.json") {
		t.Errorf("Suggestion should contain 'config.json', got: %s", err.Suggestion)
	}
}

func TestValidateConfig(t *testing.T) {
	tests := []struct {
		name    string
		cfg     *AgentConfig
		wantErr ConfigErrorCode
	}{
		{
			name:    "nil config",
			cfg:     nil,
			wantErr: ErrCodeInvalidConfig,
		},
		{
			name: "no providers configured",
			cfg: &AgentConfig{
				ActiveProvider: "",
				Providers:      map[ProviderType]LLMConfig{},
			},
			wantErr: ErrCodeInvalidConfig,
		},
		{
			name: "multiple providers without active_provider",
			cfg: &AgentConfig{
				ActiveProvider: "",
				Providers: map[ProviderType]LLMConfig{
					ProviderDeepSeek: {APIKey: "key1"},
					ProviderOpenAI:   {APIKey: "key2"},
				},
			},
			wantErr: ErrCodeInvalidConfig,
		},
		{
			name: "provider not configured",
			cfg: &AgentConfig{
				ActiveProvider: ProviderDeepSeek,
				Providers:      map[ProviderType]LLMConfig{},
			},
			wantErr: ErrCodeProviderNotFound,
		},
		{
			name: "missing API key",
			cfg: &AgentConfig{
				ActiveProvider: ProviderDeepSeek,
				Providers: map[ProviderType]LLMConfig{
					ProviderDeepSeek: {
						Provider: ProviderDeepSeek,
						APIKey:   "",
					},
				},
			},
			wantErr: ErrCodeNoAPIKey,
		},
		{
			name: "valid config with active_provider",
			cfg: &AgentConfig{
				ActiveProvider: ProviderDeepSeek,
				Providers: map[ProviderType]LLMConfig{
					ProviderDeepSeek: {
						Provider: ProviderDeepSeek,
						APIKey:   "valid-key",
					},
				},
			},
			wantErr: "",
		},
		{
			name: "valid config without active_provider (single provider)",
			cfg: &AgentConfig{
				ActiveProvider: "", // Not set
				Providers: map[ProviderType]LLMConfig{
					ProviderDeepSeek: {
						Provider: ProviderDeepSeek,
						APIKey:   "valid-key",
					},
				},
			},
			wantErr: "",
		},
		{
			name: "ollama without API key is valid",
			cfg: &AgentConfig{
				ActiveProvider: ProviderOllama,
				Providers: map[ProviderType]LLMConfig{
					ProviderOllama: {
						Provider: ProviderOllama,
						APIKey:   "",
					},
				},
			},
			wantErr: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateConfig(tt.cfg)
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateConfig() error = %v, want nil", err)
				}
			} else {
				if err == nil {
					t.Errorf("ValidateConfig() error = nil, want %s", tt.wantErr)
				} else if err.Code != tt.wantErr {
					t.Errorf("ValidateConfig() error code = %s, want %s", err.Code, tt.wantErr)
				}
			}
		})
	}
}

func TestConfigError_Error(t *testing.T) {
	err := &ConfigError{
		Code:    ErrCodeNoAPIKey,
		Message: "test error message",
	}

	if err.Error() != "test error message" {
		t.Errorf("Error() = %s, want 'test error message'", err.Error())
	}
}

func TestConfigError_GetUserFriendlyMessage(t *testing.T) {
	err := &ConfigError{
		Code:       ErrCodeNoAPIKey,
		Message:    "API Key missing",
		Details:    "The API key is required",
		Suggestion: "Set DEEPSEEK_API_KEY env var",
	}

	msg := err.GetUserFriendlyMessage()

	if !strings.Contains(msg, "API Key missing") {
		t.Errorf("Message should contain error message")
	}
	if !strings.Contains(msg, "The API key is required") {
		t.Errorf("Message should contain details")
	}
	if !strings.Contains(msg, "DEEPSEEK_API_KEY") {
		t.Errorf("Message should contain suggestion")
	}
}

