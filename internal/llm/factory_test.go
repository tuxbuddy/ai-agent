package llm

import (
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/config"
)

func TestNewClientFromConfig(t *testing.T) {
	tests := []struct {
		name           string
		provider       config.ProviderType
		cfg            *config.LLMConfig
		wantErr        bool
		wantToolCall   bool // expected UsePromptBasedTools = !wantToolCall
	}{
		{
			name:     "nil config",
			provider: config.ProviderOpenAI,
			cfg:      nil,
			wantErr:  true,
		},
		{
			name:     "openai without api key",
			provider: config.ProviderOpenAI,
			cfg: &config.LLMConfig{
				Provider: config.ProviderOpenAI,
			},
			wantErr: true,
		},
		{
			name:     "openai with api key - default native tool_call",
			provider: config.ProviderOpenAI,
			cfg: &config.LLMConfig{
				Provider: config.ProviderOpenAI,
				APIKey:   "test-key",
			},
			wantErr:      false,
			wantToolCall: true,
		},
		{
			name:     "glm with api key - default native tool_call",
			provider: config.ProviderGLM,
			cfg: &config.LLMConfig{
				Provider: config.ProviderGLM,
				APIKey:   "test-key",
			},
			wantErr:      false,
			wantToolCall: true,
		},
		{
			name:     "deepseek with api key - default prompt-based",
			provider: config.ProviderDeepSeek,
			cfg: &config.LLMConfig{
				Provider: config.ProviderDeepSeek,
				APIKey:   "test-key",
			},
			wantErr:      false,
			wantToolCall: false,
		},
		{
			name:     "ollama without api key - allowed",
			provider: config.ProviderOllama,
			cfg: &config.LLMConfig{
				Provider: config.ProviderOllama,
			},
			wantErr:      false,
			wantToolCall: false,
		},
		{
			name:     "custom without base_url",
			provider: config.ProviderCustom,
			cfg: &config.LLMConfig{
				Provider: config.ProviderCustom,
				APIKey:   "test-key",
			},
			wantErr: true,
		},
		{
			name:     "custom with base_url and model",
			provider: config.ProviderCustom,
			cfg: &config.LLMConfig{
				Provider: config.ProviderCustom,
				APIKey:   "test-key",
				BaseURL:  "http://localhost:8080/v1",
				Model:    "custom-model",
			},
			wantErr:      false,
			wantToolCall: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, err := NewClientFromConfig(tt.provider, tt.cfg, "test system prompt")
			if (err != nil) != tt.wantErr {
				t.Errorf("NewClientFromConfig() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if err != nil {
				return
			}
			if client == nil {
				t.Error("NewClientFromConfig() returned nil client")
				return
			}

			// Check if it's an OpenAIClient and verify tool_call setting
			openaiClient, ok := client.(*OpenAIClient)
			if !ok {
				t.Error("NewClientFromConfig() did not return OpenAIClient")
				return
			}

			gotToolCall := !openaiClient.compatMode.UsePromptBasedTools
			if gotToolCall != tt.wantToolCall {
				t.Errorf("NewClientFromConfig() tool_call = %v, want %v", gotToolCall, tt.wantToolCall)
			}
		})
	}
}

func TestNewClientFromConfig_SupportToolCallOverride(t *testing.T) {
	boolTrue := true
	boolFalse := false

	tests := []struct {
		name            string
		provider        config.ProviderType
		supportToolCall *bool
		wantToolCall    bool
	}{
		{
			name:            "openai default (native)",
			provider:        config.ProviderOpenAI,
			supportToolCall: nil,
			wantToolCall:    true,
		},
		{
			name:            "openai force prompt-based",
			provider:        config.ProviderOpenAI,
			supportToolCall: &boolFalse,
			wantToolCall:    false,
		},
		{
			name:            "glm default (native)",
			provider:        config.ProviderGLM,
			supportToolCall: nil,
			wantToolCall:    true,
		},
		{
			name:            "deepseek default (prompt-based)",
			provider:        config.ProviderDeepSeek,
			supportToolCall: nil,
			wantToolCall:    false,
		},
		{
			name:            "deepseek force native",
			provider:        config.ProviderDeepSeek,
			supportToolCall: &boolTrue,
			wantToolCall:    true,
		},
		{
			name:            "ollama default (prompt-based)",
			provider:        config.ProviderOllama,
			supportToolCall: nil,
			wantToolCall:    false,
		},
		{
			name:            "ollama force native",
			provider:        config.ProviderOllama,
			supportToolCall: &boolTrue,
			wantToolCall:    true,
		},
		{
			name:            "custom default (prompt-based)",
			provider:        config.ProviderCustom,
			supportToolCall: nil,
			wantToolCall:    false,
		},
		{
			name:            "custom with native tool_call",
			provider:        config.ProviderCustom,
			supportToolCall: &boolTrue,
			wantToolCall:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.LLMConfig{
				Provider:        tt.provider,
				APIKey:          "test-key",
				BaseURL:         "http://localhost:8080/v1",
				Model:           "test-model",
				SupportToolCall: tt.supportToolCall,
			}

			client, err := NewClientFromConfig(tt.provider, cfg, "test system prompt")
			if err != nil {
				t.Fatalf("NewClientFromConfig() error = %v", err)
			}

			openaiClient := client.(*OpenAIClient)
			gotToolCall := !openaiClient.compatMode.UsePromptBasedTools
			if gotToolCall != tt.wantToolCall {
				t.Errorf("tool_call = %v, want %v", gotToolCall, tt.wantToolCall)
			}
		})
	}
}

func TestNewClientFromConfig_BaseURLAndModel(t *testing.T) {
	tests := []struct {
		name        string
		provider    config.ProviderType
		baseURL     string
		model       string
		wantBaseURL string
		wantModel   string
	}{
		{
			name:        "openai with defaults",
			provider:    config.ProviderOpenAI,
			baseURL:     "",
			model:       "",
			wantBaseURL: "https://api.openai.com/v1",
			wantModel:   "gpt-4-turbo",
		},
		{
			name:        "openai with custom values",
			provider:    config.ProviderOpenAI,
			baseURL:     "https://custom.api.com/v1",
			model:       "gpt-4o",
			wantBaseURL: "https://custom.api.com/v1",
			wantModel:   "gpt-4o",
		},
		{
			name:        "glm with defaults",
			provider:    config.ProviderGLM,
			baseURL:     "",
			model:       "",
			wantBaseURL: "https://open.bigmodel.cn/api/paas/v4",
			wantModel:   "glm-4-plus",
		},
		{
			name:        "deepseek with defaults",
			provider:    config.ProviderDeepSeek,
			baseURL:     "",
			model:       "",
			wantBaseURL: "https://api.deepseek.com/v1",
			wantModel:   "deepseek-chat",
		},
		{
			name:        "ollama with defaults",
			provider:    config.ProviderOllama,
			baseURL:     "",
			model:       "",
			wantBaseURL: "http://localhost:11434/v1",
			wantModel:   "llama3.2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.LLMConfig{
				Provider: tt.provider,
				APIKey:   "test-key",
				BaseURL:  tt.baseURL,
				Model:    tt.model,
			}

			client, err := NewClientFromConfig(tt.provider, cfg, "test")
			if err != nil {
				t.Fatalf("NewClientFromConfig() error = %v", err)
			}

			openaiClient := client.(*OpenAIClient)
			if openaiClient.baseURL != tt.wantBaseURL {
				t.Errorf("baseURL = %v, want %v", openaiClient.baseURL, tt.wantBaseURL)
			}
			if openaiClient.model != tt.wantModel {
				t.Errorf("model = %v, want %v", openaiClient.model, tt.wantModel)
			}
		})
	}
}

func TestNewClientFromConfig_SkipAPIKeyValidation(t *testing.T) {
	tests := []struct {
		name                 string
		provider             config.ProviderType
		apiKey               string
		skipAPIKeyValidation bool
		wantErr              bool
	}{
		{
			name:                 "openai requires api key",
			provider:             config.ProviderOpenAI,
			apiKey:               "",
			skipAPIKeyValidation: false,
			wantErr:              true,
		},
		{
			name:                 "openai with skip validation",
			provider:             config.ProviderOpenAI,
			apiKey:               "",
			skipAPIKeyValidation: true,
			wantErr:              false,
		},
		{
			name:                 "ollama auto skips validation",
			provider:             config.ProviderOllama,
			apiKey:               "",
			skipAPIKeyValidation: false,
			wantErr:              false,
		},
		{
			name:                 "custom with skip validation",
			provider:             config.ProviderCustom,
			apiKey:               "",
			skipAPIKeyValidation: true,
			wantErr:              false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.LLMConfig{
				Provider:             tt.provider,
				APIKey:               tt.apiKey,
				BaseURL:              "http://localhost:8080/v1",
				Model:                "test-model",
				SkipAPIKeyValidation: tt.skipAPIKeyValidation,
			}

			_, err := NewClientFromConfig(tt.provider, cfg, "test")
			if (err != nil) != tt.wantErr {
				t.Errorf("NewClientFromConfig() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestNewClientFromConfig_EnableReasoningContent(t *testing.T) {
	tests := []struct {
		name                   string
		enableReasoningContent bool
		wantEnabled            bool
	}{
		{
			name:                   "reasoning content disabled by default",
			enableReasoningContent: false,
			wantEnabled:            false,
		},
		{
			name:                   "reasoning content enabled",
			enableReasoningContent: true,
			wantEnabled:            true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.LLMConfig{
				Provider:               config.ProviderDeepSeek,
				APIKey:                 "test-key",
				EnableReasoningContent: tt.enableReasoningContent,
			}

			client, err := NewClientFromConfig(config.ProviderDeepSeek, cfg, "test")
			if err != nil {
				t.Fatalf("NewClientFromConfig() error = %v", err)
			}

			openaiClient := client.(*OpenAIClient)
			if openaiClient.compatMode.EnableReasoningContent != tt.wantEnabled {
				t.Errorf("EnableReasoningContent = %v, want %v",
					openaiClient.compatMode.EnableReasoningContent, tt.wantEnabled)
			}
		})
	}
}
