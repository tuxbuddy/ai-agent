package llm

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/config"

	"github.com/tuxbuddy/tuxai-agent/internal/platform"
)

// Default base URLs for known providers
var defaultBaseURLs = map[config.ProviderType]string{
	config.ProviderOpenAI:   "https://api.openai.com/v1",
	config.ProviderGLM:      "https://open.bigmodel.cn/api/paas/v4",
	config.ProviderDeepSeek: "https://api.deepseek.com/v1",
	config.ProviderOllama:   "http://localhost:11434/v1",
}

// Default models for known providers
var defaultModels = map[config.ProviderType]string{
	config.ProviderOpenAI:   "gpt-4-turbo",
	config.ProviderGLM:      "glm-4.6",
	config.ProviderDeepSeek: "deepseek-chat",
	config.ProviderOllama:   "llama3.2",
}

// NewClientFromConfig creates an LLM client based on provider configuration.
func NewClientFromConfig(provider config.ProviderType, cfg *config.LLMConfig, systemPrompt string) (Client, error) {
	if cfg == nil {
		return nil, fmt.Errorf("LLM config cannot be nil")
	}

	// Resolve base URL
	baseURL := cfg.BaseURL
	if baseURL == "" {
		if defaultURL, ok := defaultBaseURLs[provider]; ok {
			baseURL = defaultURL
		} else {
			return nil, fmt.Errorf("base_url is required for provider: %s", provider)
		}
	}

	// Resolve model
	model := cfg.Model
	if model == "" {
		if defaultModel, ok := defaultModels[provider]; ok {
			model = defaultModel
		} else {
			return nil, fmt.Errorf("model is required for provider: %s", provider)
		}
	}

	// Validate API key
	skipAPIKeyValidation := cfg.SkipAPIKeyValidation || provider == config.ProviderOllama
	if cfg.APIKey == "" && !skipAPIKeyValidation {
		return nil, config.NewAPIKeyMissingError(provider)
	}

	// Determine if native tool_call is supported
	useNativeToolCall := resolveToolCallSupport(provider, cfg.SupportToolCall)

	// Build base config
	baseConfig := &GenerateContentConfig{
		Temperature:       cfg.Temperature,
		MaxTokens:         cfg.MaxTokens,
		SystemInstruction: systemPrompt,
	}

	// Create OpenAI-compatible client with appropriate settings
	return NewOpenAIClient(&OpenAIConfig{
		APIKey:  cfg.APIKey,
		BaseURL: baseURL,
		Model:   model,
		Config:  baseConfig,
		CompatMode: CompatibilityMode{
			SkipAPIKeyValidation:   skipAPIKeyValidation,
			DisableStreamOptions:   provider != config.ProviderOpenAI, // Only OpenAI supports stream_options
			UsePromptBasedTools:    !useNativeToolCall,
			PromptToolsConfig:      DefaultPromptToolsConfig(),
			EnableReasoningContent: cfg.EnableReasoningContent,
		},
		RequestTimeout: resolveRequestTimeout(cfg.RequestTimeoutSec),
	})
}

// resolveRequestTimeout determines the per-request upper deadline for LLM
// calls (IK2CN6). Precedence: TUXAI_LLM_REQUEST_TIMEOUT_SEC env > config
// request_timeout > DefaultRequestTimeout. A value <= 0 anywhere falls back
// to the next level. Negative/invalid env values are ignored.
func resolveRequestTimeout(cfgSec int) time.Duration {
	if sec := envTimeoutSec(platform.EnvVar("LLM_REQUEST_TIMEOUT_SEC")); sec > 0 {
		return time.Duration(sec) * time.Second
	}
	if cfgSec > 0 {
		return time.Duration(cfgSec) * time.Second
	}
	return DefaultRequestTimeout
}

func envTimeoutSec(name string) int {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return 0
	}
	sec, err := strconv.Atoi(v)
	if err != nil || sec <= 0 {
		return 0
	}
	return sec
}

// resolveToolCallSupport determines whether to use native tool_call or prompt-based tools.
func resolveToolCallSupport(provider config.ProviderType, userSetting *bool) bool {
	// User explicit setting takes precedence
	if userSetting != nil {
		return *userSetting
	}

	return provider == config.ProviderOpenAI || provider == config.ProviderGLM
}

// NewClientFromAgentConfig creates an LLM client from AgentConfig using the active provider.
func NewClientFromAgentConfig(agentCfg *config.AgentConfig, systemPrompt string) (Client, error) {
	if agentCfg == nil {
		return nil, &config.ConfigError{
			Code:    config.ErrCodeInvalidConfig,
			Message: "agent config cannot be nil",
		}
	}

	// Validate configuration first
	if err := config.ValidateConfig(agentCfg); err != nil {
		return nil, err
	}

	llmCfg, err := agentCfg.GetActiveConfig()
	if err != nil {
		return nil, config.NewProviderNotConfiguredError(agentCfg.GetActiveProvider())
	}

	return NewClientFromConfig(agentCfg.GetActiveProvider(), &llmCfg, systemPrompt)
}
