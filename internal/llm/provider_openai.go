package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/oekit/concurrency/async"

	appconfig "github.com/tuxbuddy/ai-agent/internal/config"
	"github.com/tuxbuddy/ai-agent/internal/httpbody"
)

// DefaultRequestTimeout is the upper bound applied to a single LLM
// Generate/Stream call when the caller has not provided its own context
// deadline.
//
// Security note (IK2CN6): the LLM HTTP client intentionally uses
// GuardedHTTPClient(0) (i.e. http.Client.Timeout == 0) so that long-running
// streaming responses are not prematurely cut off at the transport layer.
// That alone means a caller passing a bare context.Background() can hang
// forever if the provider stalls. To keep the streaming-friendly client
// while still guaranteeing an upper deadline, the client wraps any
// deadline-less context with this timeout at the Generate/Stream boundary.
const DefaultRequestTimeout = 5 * time.Minute

// OpenAIClient implements the Client interface for OpenAI and OpenAI-compatible APIs.
// This client supports:
//   - OpenAI official API
//   - Azure OpenAI
//   - vLLM, LiteLLM, LocalAI
//   - Ollama (via /v1 endpoint)
//   - Groq, Together AI, Fireworks
//   - Moonshot, DeepSeek, and other OpenAI-compatible providers
type OpenAIClient struct {
	*BaseClient
	apiKey        string
	baseURL       string
	model         string
	httpClient    *http.Client
	customHeaders map[string]string
	// requestTimeout is the upper bound applied to a single Generate/Stream
	// call when the caller-supplied context has no deadline. See
	// DefaultRequestTimeout. Zero falls back to DefaultRequestTimeout.
	requestTimeout time.Duration
	// Compatibility options for different providers
	compatMode CompatibilityMode
}

// CompatibilityMode defines compatibility settings for different OpenAI-compatible providers
type CompatibilityMode struct {
	// SkipAPIKeyValidation allows empty API key (for local servers like Ollama)
	SkipAPIKeyValidation bool
	// UseAzureAuth uses Azure-style authentication header
	UseAzureAuth bool
	// AzureAPIVersion specifies the Azure API version
	AzureAPIVersion string
	// DisableStreamOptions disables stream_options for providers that don't support it
	DisableStreamOptions bool
	// CustomAuthHeader uses a custom header name for authentication
	CustomAuthHeader string
	// AddOrganization adds organization header for OpenAI
	Organization string
	// UsePromptBasedTools enables prompt-based tool calling for providers that don't support native tools
	// When enabled, tools are converted to prompt descriptions and tool calls are parsed from model output
	UsePromptBasedTools bool
	// PromptToolsConfig configures prompt-based tool calling behavior
	PromptToolsConfig *PromptToolsConfig
	// EnableReasoningContent enables reasoning_content field in messages (for DeepSeek R1, etc.)
	// When enabled, the Thought field in Part will be sent as reasoning_content in assistant messages
	EnableReasoningContent bool
}

// OpenAIConfig holds OpenAI-specific configuration
type OpenAIConfig struct {
	APIKey  string
	BaseURL string
	Model   string
	Config  *GenerateContentConfig
	// CustomHeaders allows setting additional HTTP headers
	CustomHeaders map[string]string
	// CompatMode configures compatibility with different providers
	CompatMode CompatibilityMode
	// RequestTimeout, when > 0, overrides DefaultRequestTimeout as the upper
	// bound for a single Generate/Stream call whose context has no deadline.
	// Zero/negative falls back to DefaultRequestTimeout.
	RequestTimeout time.Duration
}

// Common OpenAI-compatible provider base URLs
const (
	OpenAIBaseURL = "https://api.openai.com/v1"
)

// NewOpenAIClient creates a new OpenAI client
func NewOpenAIClient(config *OpenAIConfig) (*OpenAIClient, error) {
	// Validate API key unless explicitly skipped
	if config.APIKey == "" && !config.CompatMode.SkipAPIKeyValidation {
		return nil, fmt.Errorf("API key is required")
	}

	baseURL := config.BaseURL
	if baseURL == "" {
		baseURL = OpenAIBaseURL
	}
	// Ensure baseURL doesn't end with /
	baseURL = strings.TrimSuffix(baseURL, "/")

	model := config.Model
	if model == "" {
		model = "gpt-4-turbo"
	}

	baseClient := NewBaseClient(config.Config)

	requestTimeout := config.RequestTimeout
	if requestTimeout <= 0 {
		requestTimeout = DefaultRequestTimeout
	}

	return &OpenAIClient{
		BaseClient:     baseClient,
		apiKey:         config.APIKey,
		baseURL:        baseURL,
		model:          model,
		httpClient:     appconfig.GuardedHTTPClient(0), // SPEC-B1: SSRF guard on LLM egress; timeout=0 keeps streaming working (IK2CN6).
		customHeaders:  config.CustomHeaders,
		requestTimeout: requestTimeout,
		compatMode:     config.CompatMode,
	}, nil
}

// withRequestDeadline returns a context derived from ctx that is guaranteed
// to carry a deadline. If ctx already has a deadline it is returned as-is
// (the caller's tighter deadline wins); otherwise a deadline of c.requestTimeout
// is applied. The returned cancel function must be invoked by the caller (via
// defer) when a new context was created.
//
// This enforces the IK2CN6 invariant: even if a business path passes a bare
// context.Background(), the LLM call cannot hang indefinitely, while the
// streaming-friendly http.Client (Timeout==0) is preserved.
func (c *OpenAIClient) withRequestDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	timeout := c.requestTimeout
	if timeout <= 0 {
		timeout = DefaultRequestTimeout
	}
	return context.WithTimeout(ctx, timeout)
}

// SendMessage sends a message and returns the response
func (c *OpenAIClient) SendMessage(ctx context.Context, params *SendMessageParams) (*GenerateContentResponse, error) {
	// IK2CN6: guarantee an upper deadline even if the caller passed a bare
	// context.Background(); the streaming-friendly http.Client (Timeout==0)
	// is preserved, but no LLM call can hang forever.
	ctx, cancel := c.withRequestDeadline(ctx)
	defer cancel()

	// Add user message to history
	userContent := Content{
		Role:  "user",
		Parts: params.Message,
	}
	c.AddHistory(userContent)

	// Build request
	reqBody := c.buildRequest(params)

	// Execute with retry
	retryOpts := DefaultRetryOptions()
	retryOpts.Signal = ctx

	response, err := RetryWithBackoff(ctx, func() (*GenerateContentResponse, error) {
		return c.makeAPICall(ctx, reqBody)
	}, retryOpts)

	if err != nil {
		c.updateMetrics(false, 0)
		return nil, err
	}

	// Add assistant response to history
	if len(response.Candidates) > 0 {
		c.AddHistory(response.Candidates[0].Content)
	}

	// Update metrics
	if response.UsageMetadata != nil {
		c.updateMetrics(true, response.UsageMetadata.TotalTokenCount)
		c.mu.Lock()
		c.lastPromptTokenCount = response.UsageMetadata.PromptTokenCount
		c.mu.Unlock()
	}

	return response, nil
}

// SendMessageStream sends a message and streams the response
func (c *OpenAIClient) SendMessageStream(ctx context.Context, params *SendMessageParams) (<-chan StreamEvent, error) {
	// IK2CN6: guarantee an upper deadline for the streaming call as well.
	// The derived ctx is captured by the goroutine below; cancel is deferred
	// inside the goroutine so the deadline stays alive for the whole stream.
	ctx, cancel := c.withRequestDeadline(ctx)

	eventChan := make(chan StreamEvent, 10)

	// Add user message to history
	userContent := Content{
		Role:  "user",
		Parts: params.Message,
	}
	c.AddHistory(userContent)

	async.GoSafe(func() {
		defer close(eventChan)
		defer cancel() // IK2CN6: release the request deadline when streaming completes.

		// Build request with streaming enabled
		reqBody := c.buildRequest(params)
		reqBody["stream"] = true

		// Add stream_options for usage tracking if supported
		if !c.compatMode.DisableStreamOptions {
			reqBody["stream_options"] = map[string]interface{}{
				"include_usage": true,
			}
		}

		// Execute with retry for invalid content
		contentRetryOpts := DefaultContentRetryOptions()

		finalResponse, err := RetryOnInvalidContent(ctx, func(attempt int) (*GenerateContentResponse, error) {
			if attempt > 0 {
				// Send retry event
				eventChan <- StreamEvent{Type: StreamEventRetry}
				// Increase temperature for retry
				reqBody["temperature"] = 1.0
			}

			return c.makeStreamingAPICall(ctx, reqBody, eventChan)
		}, func(resp *GenerateContentResponse) error {
			// Validate response
			if resp == nil {
				return &InvalidStreamError{
					Message: "nil response",
					Type:    InvalidStreamNoResponseText,
				}
			}
			if len(resp.Candidates) == 0 {
				return &InvalidStreamError{
					Message: "no candidates in response",
					Type:    InvalidStreamNoResponseText,
				}
			}
			if resp.Candidates[0].FinishReason == "" {
				return &InvalidStreamError{
					Message: "no finish reason",
					Type:    InvalidStreamNoFinishReason,
				}
			}
			return nil
		}, contentRetryOpts)

		if err != nil {
			eventChan <- StreamEvent{Type: StreamEventError, Error: err}
			return
		}

		// Add final response to history
		if finalResponse != nil && len(finalResponse.Candidates) > 0 {
			c.AddHistory(finalResponse.Candidates[0].Content)
		}
	})

	return eventChan, nil
}

// buildRequest builds the OpenAI API request body
func (c *OpenAIClient) buildRequest(params *SendMessageParams) map[string]interface{} {
	// Get config for tools
	cfg := params.Config
	if cfg == nil {
		cfg = c.config
	}

	// Build messages with potential prompt-based tools injection
	messages := c.buildMessages(cfg)

	model := params.Model
	if model == "" {
		model = c.model
	}

	reqBody := map[string]interface{}{
		"model":    model,
		"messages": messages,
	}

	// Add config parameters
	if cfg != nil {
		if cfg.Temperature > 0 {
			reqBody["temperature"] = cfg.Temperature
		}
		if cfg.MaxTokens > 0 {
			reqBody["max_tokens"] = cfg.MaxTokens
		}
		if cfg.TopP > 0 {
			reqBody["top_p"] = cfg.TopP
		}
		if len(cfg.StopSequences) > 0 {
			reqBody["stop"] = cfg.StopSequences
		}
		// Only add native tools if not using prompt-based tools
		if len(cfg.Tools) > 0 && !c.compatMode.UsePromptBasedTools {
			reqBody["tools"] = c.convertToolsToOpenAI(cfg.Tools)
			reqBody["tool_choice"] = "auto"
		}
	}

	return reqBody
}

// buildMessages builds the messages array for OpenAI API
func (c *OpenAIClient) buildMessages(cfg *GenerateContentConfig) []map[string]interface{} {
	messages := make([]map[string]interface{}, 0)

	// Build system instruction with potential prompt-based tools
	systemContent := ""
	if c.config != nil && c.config.SystemInstruction != "" {
		systemContent = c.config.SystemInstruction
	}

	// Inject tools into system prompt if using prompt-based tools
	if c.compatMode.UsePromptBasedTools && cfg != nil && len(cfg.Tools) > 0 {
		toolsPrompt := ToolsToPrompt(cfg.Tools, c.compatMode.PromptToolsConfig)
		systemContent += toolsPrompt
	}

	if systemContent != "" {
		messages = append(messages, map[string]interface{}{
			"role":    "system",
			"content": systemContent,
		})
	}

	// Add conversation history
	history := c.GetHistory(true)
	for i, content := range history {
		msgs := c.convertContentToOpenAIMessages(content)
		log.Debug("[OpenAI] buildMessages: history[%d] role=%s -> %d messages", i, content.Role, len(msgs))
		for j, msg := range msgs {
			logJSONPayload(fmt.Sprintf("[OpenAI] buildMessages: history[%d] msg[%d]", i, j), msg)
		}
		messages = append(messages, msgs...)
	}

	return messages
}

// convertContentToOpenAIMessages converts a Content to one or more OpenAI message format
// This handles the case where a single Content contains multiple FunctionResponses,
// which need to be sent as separate "tool" role messages in OpenAI API
func (c *OpenAIClient) convertContentToOpenAIMessages(content Content) []map[string]interface{} {
	// Check if this content has multiple function responses (tool results)
	// OpenAI API requires each tool result to be a separate message
	var functionResponses []*FunctionResponse
	for _, part := range content.Parts {
		if part.FunctionResponse != nil {
			functionResponses = append(functionResponses, part.FunctionResponse)
		}
	}

	// If we have multiple function responses and not using prompt-based tools,
	// return each as a separate message
	if len(functionResponses) > 1 && !c.compatMode.UsePromptBasedTools {
		messages := make([]map[string]interface{}, 0, len(functionResponses))
		for _, fr := range functionResponses {
			messages = append(messages, map[string]interface{}{
				"role":         "tool",
				"tool_call_id": fr.ID,
				"content":      c.marshalJSON(fr.Response),
			})
		}
		return messages
	}

	// Otherwise, use the standard single message conversion
	msg := c.convertContentToOpenAIMessage(content)
	if msg != nil {
		return []map[string]interface{}{msg}
	}
	return nil
}

// convertContentToOpenAIMessage converts a Content to OpenAI message format
func (c *OpenAIClient) convertContentToOpenAIMessage(content Content) map[string]interface{} {
	msg := map[string]interface{}{
		"role": content.Role,
	}

	if content.Role == "model" {
		msg["role"] = "assistant"
	}

	// Build content from parts
	var textContent strings.Builder
	var reasoningContent strings.Builder
	var toolCalls []map[string]interface{}
	var imageContents []map[string]interface{}
	var functionResponses []FunctionResponse

	for _, part := range content.Parts {
		if part.Text != "" {
			textContent.WriteString(part.Text)
		}
		if part.Thought != "" {
			reasoningContent.WriteString(part.Thought)
		}
		if part.FunctionCall != nil {
			// In prompt-based mode, don't add tool_calls to the message
			if !c.compatMode.UsePromptBasedTools {
				toolCall := map[string]interface{}{
					"id":   part.FunctionCall.ID,
					"type": "function",
					"function": map[string]interface{}{
						"name":      part.FunctionCall.Name,
						"arguments": c.marshalJSON(part.FunctionCall.Args),
					},
				}
				toolCalls = append(toolCalls, toolCall)
			}
		}
		if part.FunctionResponse != nil {
			if c.compatMode.UsePromptBasedTools {
				// Collect function responses for prompt-based mode
				functionResponses = append(functionResponses, *part.FunctionResponse)
			} else {
				// OpenAI expects tool responses in a separate message with role "tool"
				msg["role"] = "tool"
				msg["tool_call_id"] = part.FunctionResponse.ID
				msg["content"] = c.marshalJSON(part.FunctionResponse.Response)
				return msg
			}
		}
		if part.InlineData != nil {
			// Vision support for GPT-4V and compatible models
			imageContents = append(imageContents, map[string]interface{}{
				"type": "image_url",
				"image_url": map[string]interface{}{
					"url": fmt.Sprintf("data:%s;base64,%s", part.InlineData.MimeType, part.InlineData.Data),
				},
			})
		}
	}

	// In prompt-based mode, format function responses as user message
	if c.compatMode.UsePromptBasedTools && len(functionResponses) > 0 {
		msg["role"] = "user"
		msg["content"] = BuildToolResultMessage(functionResponses)
		return msg
	}

	// Handle multimodal content (text + images)
	if len(imageContents) > 0 {
		contentParts := make([]map[string]interface{}, 0)
		if textContent.Len() > 0 {
			contentParts = append(contentParts, map[string]interface{}{
				"type": "text",
				"text": textContent.String(),
			})
		}
		contentParts = append(contentParts, imageContents...)
		msg["content"] = contentParts
	} else if textContent.Len() > 0 {
		msg["content"] = textContent.String()
	}

	if len(toolCalls) > 0 {
		msg["tool_calls"] = toolCalls
		// DeepSeek and some other providers require content field to be set for assistant messages
		// even when there are tool_calls. Set to empty string if not already set.
		if _, hasContent := msg["content"]; !hasContent {
			msg["content"] = ""
		}
	}

	// Add reasoning_content for DeepSeek R1 and similar models
	// This is required when replaying assistant messages with thinking content
	if c.compatMode.EnableReasoningContent && reasoningContent.Len() > 0 && msg["role"] == "assistant" {
		msg["reasoning_content"] = reasoningContent.String()
	}

	return msg
}

// convertToolsToOpenAI converts tools to OpenAI format
func (c *OpenAIClient) convertToolsToOpenAI(tools []Tool) []map[string]interface{} {
	openAITools := make([]map[string]interface{}, 0)

	for _, tool := range tools {
		for _, funcDecl := range tool.FunctionDeclarations {
			openAITools = append(openAITools, map[string]interface{}{
				"type": "function",
				"function": map[string]interface{}{
					"name":        funcDecl.Name,
					"description": funcDecl.Description,
					"parameters":  funcDecl.Parameters,
				},
			})
		}
	}

	return openAITools
}

// makeAPICall makes the actual HTTP request to OpenAI
func (c *OpenAIClient) makeAPICall(ctx context.Context, reqBody map[string]interface{}) (*GenerateContentResponse, error) {
	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	endpoint := c.baseURL + "/chat/completions"
	if c.compatMode.UseAzureAuth && c.compatMode.AzureAPIVersion != "" {
		endpoint = fmt.Sprintf("%s?api-version=%s", endpoint, c.compatMode.AzureAPIVersion)
	}

	// SPEC-B1 Layer 1: SSRF pre-flight on the resolved endpoint
	// before any socket activity. Catches bad schemes / literal
	// private/metadata IPs that the dialer-layer guard would also
	// reject, but earlier and with a clearer error message.
	if err := appconfig.CheckOutboundURL(endpoint); err != nil {
		log.Error("[OpenAI] SSRF guard rejected endpoint %s: %v", endpoint, err)
		return nil, fmt.Errorf("LLM endpoint blocked by SSRF guard: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	c.setRequestHeaders(req)

	log.Debug("[OpenAI] Request URL: %s", endpoint)
	log.Debug("[OpenAI] Request model: %s", reqBody["model"])
	logPayload("[OpenAI] Request body", jsonData)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		log.Error("[OpenAI] HTTP request failed: %v", err)
		return nil, fmt.Errorf("failed to send request to %s: %w", endpoint, err)
	}
	defer resp.Body.Close()

	log.Debug("[OpenAI] Response status: %d", resp.StatusCode)
	log.Debug("[OpenAI] Response content-type: %s", resp.Header.Get("Content-Type"))

	if resp.StatusCode != http.StatusOK {
		body, readErr := httpbody.ReadResponse(resp, httpbody.MaxErrorBytes)
		if readErr != nil {
			log.Error("[OpenAI] API error: status=%d: %v", resp.StatusCode, readErr)
			return nil, &APIError{
				StatusCode: resp.StatusCode,
				Message:    fmt.Sprintf("status %d: %v", resp.StatusCode, readErr),
				URL:        endpoint,
				Method:     "POST",
				Provider:   "OpenAI",
			}
		}
		summary := payloadSummary(body)
		log.Error("[OpenAI] API error: status=%d, body=%s", resp.StatusCode, summary)
		return nil, &APIError{
			StatusCode: resp.StatusCode,
			Message:    fmt.Sprintf("status %d: response body %s", resp.StatusCode, summary),
			URL:        endpoint,
			Method:     "POST",
			Provider:   "OpenAI",
		}
	}

	body, err := httpbody.ReadResponse(resp, httpbody.MaxResponseBytes)
	if err != nil {
		log.Error("[OpenAI] Failed to read response body: %v", err)
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	logPayload("[OpenAI] Response body", body)

	return c.parseResponse(body)
}

// setRequestHeaders sets the appropriate headers based on configuration
func (c *OpenAIClient) setRequestHeaders(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")

	// Set authentication header
	if c.compatMode.UseAzureAuth {
		req.Header.Set("api-key", c.apiKey)
	} else if c.compatMode.CustomAuthHeader != "" {
		req.Header.Set(c.compatMode.CustomAuthHeader, c.apiKey)
	} else if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}

	// Set organization header if specified
	if c.compatMode.Organization != "" {
		req.Header.Set("OpenAI-Organization", c.compatMode.Organization)
	}

	// Set custom headers
	for key, value := range c.customHeaders {
		req.Header.Set(key, value)
	}
}

// makeStreamingAPICall makes a streaming HTTP request to OpenAI
func (c *OpenAIClient) makeStreamingAPICall(ctx context.Context, reqBody map[string]interface{}, eventChan chan<- StreamEvent) (*GenerateContentResponse, error) {
	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	endpoint := c.baseURL + "/chat/completions"
	if c.compatMode.UseAzureAuth && c.compatMode.AzureAPIVersion != "" {
		endpoint = fmt.Sprintf("%s?api-version=%s", endpoint, c.compatMode.AzureAPIVersion)
	}

	// SPEC-B1 Layer 1: SSRF pre-flight (see makeAPICall for rationale).
	if err := appconfig.CheckOutboundURL(endpoint); err != nil {
		log.Error("[OpenAI] SSRF guard rejected stream endpoint %s: %v", endpoint, err)
		return nil, fmt.Errorf("LLM stream endpoint blocked by SSRF guard: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	c.setRequestHeaders(req)
	req.Header.Set("Accept", "text/event-stream")

	log.Debug("[OpenAI] Stream request URL: %s", endpoint)
	log.Debug("[OpenAI] Stream request model: %s", reqBody["model"])
	logPayload("[OpenAI] Stream request body", jsonData)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		log.Error("[OpenAI] Stream HTTP request failed: %v", err)
		return nil, fmt.Errorf("failed to send request to %s: %w", endpoint, err)
	}
	defer resp.Body.Close()

	log.Debug("[OpenAI] Stream response status: %d", resp.StatusCode)
	log.Debug("[OpenAI] Stream response content-type: %s", resp.Header.Get("Content-Type"))

	if resp.StatusCode != http.StatusOK {
		body, readErr := httpbody.ReadResponse(resp, httpbody.MaxErrorBytes)
		if readErr != nil {
			log.Error("[OpenAI] Stream API error: status=%d: %v", resp.StatusCode, readErr)
			return nil, &APIError{
				StatusCode: resp.StatusCode,
				Message:    fmt.Sprintf("status %d: %v", resp.StatusCode, readErr),
				URL:        endpoint,
				Method:     "POST",
				Provider:   "OpenAI",
			}
		}
		summary := payloadSummary(body)
		log.Error("[OpenAI] Stream API error: status=%d, body=%s", resp.StatusCode, summary)
		return nil, &APIError{
			StatusCode: resp.StatusCode,
			Message:    fmt.Sprintf("status %d: response body %s", resp.StatusCode, summary),
			URL:        endpoint,
			Method:     "POST",
			Provider:   "OpenAI",
		}
	}

	return c.processStreamResponse(resp.Body, eventChan)
}

// parseResponse parses the OpenAI API response
func (c *OpenAIClient) parseResponse(body []byte) (*GenerateContentResponse, error) {
	log.Debug("[OpenAI] Parsing response body, length=%d", len(body))

	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		log.Error("[OpenAI] Failed to unmarshal response JSON: %v", err)
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	// Log the parsed structure for debugging
	log.Debug("[OpenAI] Parsed response keys: %v", getMapKeys(result))

	response := &GenerateContentResponse{
		Candidates: make([]Candidate, 0),
	}

	// Parse usage metadata
	if usage, ok := result["usage"].(map[string]interface{}); ok {
		log.Debug("[OpenAI] Found usage metadata: %v", usage)
		response.UsageMetadata = &UsageMetadata{}
		if promptTokens, ok := usage["prompt_tokens"].(float64); ok {
			response.UsageMetadata.PromptTokenCount = int(promptTokens)
		}
		if completionTokens, ok := usage["completion_tokens"].(float64); ok {
			response.UsageMetadata.CandidatesTokenCount = int(completionTokens)
		}
		if totalTokens, ok := usage["total_tokens"].(float64); ok {
			response.UsageMetadata.TotalTokenCount = int(totalTokens)
		}
	} else {
		log.Debug("[OpenAI] No usage metadata found in response")
	}

	// Parse model version
	if model, ok := result["model"].(string); ok {
		response.ModelVersion = model
		log.Debug("[OpenAI] Model version: %s", model)
	}

	// Parse choices
	if choices, ok := result["choices"].([]interface{}); ok && len(choices) > 0 {
		log.Debug("[OpenAI] Found %d choices in response", len(choices))
		for i, choice := range choices {
			choiceMap, ok := choice.(map[string]interface{})
			if !ok {
				log.Warn("[OpenAI] Choice %d is unexpected type %T, skipping", i, choice)
				continue
			}
			log.Debug("[OpenAI] Choice %d keys: %v", i, getMapKeys(choiceMap))
			if message, ok := choiceMap["message"].(map[string]interface{}); ok {
				log.Debug("[OpenAI] Choice %d message keys: %v", i, getMapKeys(message))
				candidate := c.parseCandidate(message, choiceMap)

				// If using prompt-based tools, try to parse tool calls from text
				if c.compatMode.UsePromptBasedTools {
					candidate = c.parsePromptBasedToolCalls(candidate)
				}

				response.Candidates = append(response.Candidates, candidate)
			} else {
				log.Warn("[OpenAI] Choice %d has no message field", i)
			}
		}
	} else {
		logJSONPayload("[OpenAI] No choices found in response, raw choices value", result["choices"])
	}

	log.Debug("[OpenAI] Parsed response: candidates=%d", len(response.Candidates))
	return response, nil
}

// getMapKeys returns the keys of a map for debugging
func getMapKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// parseCandidate parses a candidate from OpenAI response
func (c *OpenAIClient) parseCandidate(message map[string]interface{}, choiceMap map[string]interface{}) Candidate {
	candidate := Candidate{
		Content: Content{
			Role:  "model",
			Parts: make([]Part, 0),
		},
	}

	// Parse content
	if content, ok := message["content"].(string); ok && content != "" {
		candidate.Content.Parts = append(candidate.Content.Parts, Part{
			Text: CleanResponseText(content),
		})
	}

	// Parse reasoning_content (DeepSeek R1, etc.)
	if reasoningContent, ok := message["reasoning_content"].(string); ok && reasoningContent != "" {
		candidate.Content.Parts = append(candidate.Content.Parts, Part{
			Thought: reasoningContent,
		})
	}

	// Parse tool calls
	if toolCalls, ok := message["tool_calls"].([]interface{}); ok {
		log.Debug("[OpenAI] Parsing %d tool calls from message", len(toolCalls))
		for i, tc := range toolCalls {
			toolCallMap, ok := tc.(map[string]interface{})
			if !ok {
				log.Warn("[OpenAI] tool_calls[%d] is not a map: %T", i, tc)
				continue
			}
			logJSONPayload(fmt.Sprintf("[OpenAI] tool_calls[%d] raw", i), toolCallMap)

			if function, ok := toolCallMap["function"].(map[string]interface{}); ok {
				logJSONPayload(fmt.Sprintf("[OpenAI] tool_calls[%d].function raw", i), function)

				var args map[string]interface{}
				if argsStr, ok := function["arguments"].(string); ok {
					if err := json.Unmarshal([]byte(argsStr), &args); err != nil {
						log.Warn("[OpenAI] Failed to parse tool_calls[%d].function.arguments: %v", i, err)
					}
				} else if argsMap, ok := function["arguments"].(map[string]interface{}); ok {
					// Some providers return arguments as object directly instead of string
					args = argsMap
					log.Debug("[OpenAI] tool_calls[%d].function.arguments is already a map", i)
				}

				// Safely extract function name
				var funcName string
				if name, ok := function["name"].(string); ok {
					funcName = name
				} else {
					log.Warn("[OpenAI] tool_calls[%d].function.name is not a string: %T", i, function["name"])
					continue
				}

				funcCall := &FunctionCall{
					Name: funcName,
					Args: args,
				}
				if id, ok := toolCallMap["id"].(string); ok {
					funcCall.ID = id
				}

				log.Debug("[OpenAI] Parsed tool call: name=%s, id=%s, args=%s", funcCall.Name, funcCall.ID, jsonPayloadSummary(funcCall.Args))
				candidate.Content.Parts = append(candidate.Content.Parts, Part{
					FunctionCall: funcCall,
				})
			} else {
				log.Warn("[OpenAI] tool_calls[%d].function is not a map: %T", i, toolCallMap["function"])
			}
		}
	}

	// Parse finish reason
	if finishReason, ok := choiceMap["finish_reason"].(string); ok {
		candidate.FinishReason = c.convertFinishReason(finishReason)
	}

	// Parse index
	if index, ok := choiceMap["index"].(float64); ok {
		candidate.Index = int(index)
	}

	return candidate
}

// parsePromptBasedToolCalls extracts tool calls from text content when using prompt-based tools
func (c *OpenAIClient) parsePromptBasedToolCalls(candidate Candidate) Candidate {
	// Find text content
	var textContent string
	var textPartIndex int = -1
	for i, part := range candidate.Content.Parts {
		if part.Text != "" {
			textContent = part.Text
			textPartIndex = i
			break
		}
	}

	if textContent == "" {
		return candidate
	}

	// Try to parse tool calls from text
	toolCalls, remainingText, err := ParsePromptToolCalls(textContent, c.compatMode.PromptToolsConfig)
	if err != nil || len(toolCalls) == 0 {
		return candidate
	}

	// Update the candidate with parsed tool calls
	newParts := make([]Part, 0)

	// Add remaining text if any
	if remainingText != "" {
		newParts = append(newParts, Part{Text: remainingText})
	} else if textPartIndex >= 0 {
		// Remove the text part if it was entirely tool calls
		for i, part := range candidate.Content.Parts {
			if i != textPartIndex {
				newParts = append(newParts, part)
			}
		}
	}

	// Add tool calls as function calls
	for _, tc := range toolCalls {
		newParts = append(newParts, Part{
			FunctionCall: &FunctionCall{
				Name: tc.Name,
				Args: tc.Args,
				ID:   tc.ID,
			},
		})
	}

	candidate.Content.Parts = newParts
	return candidate
}

// maxStreamLineBytes is the upper bound for a single SSE line in the
// OpenAI streaming response.
//
// bufio.Scanner's default MaxScanTokenSize is 64KB, which is too small
// for real-world LLM traffic: a single tool_call delta can exceed 64KB
// (large JSON tool args, base64-encoded images, very long code blocks),
// at which point scanner.Err() returns bufio.ErrTooLong and the stream
// is silently truncated mid-response (IK18N2).
//
// 10MB was chosen as a deliberately generous upper bound: it is large
// enough to accommodate any realistic single-chunk SSE payload (the
// underlying HTTP layer will already enforce its own transport limits),
// while still providing a backstop against memory exhaustion if a
// misbehaving provider ever emits an unbounded single line.
const maxStreamLineBytes = 10 * 1024 * 1024 // 10MB

// processStreamResponse processes the streaming response using SSE
func (c *OpenAIClient) processStreamResponse(body io.Reader, eventChan chan<- StreamEvent) (*GenerateContentResponse, error) {
	log.Debug("[OpenAI] Starting stream response processing")
	scanner := bufio.NewScanner(body)
	// Expand the per-line buffer beyond the 64KB default so that large
	// single-line SSE payloads (e.g. big tool-call args) don't trip
	// bufio.ErrTooLong (IK18N2). Initial buffer is 1MB; max growth is
	// maxStreamLineBytes.
	scanner.Buffer(make([]byte, 0, 1024*1024), maxStreamLineBytes)

	finalResponse := &GenerateContentResponse{
		Candidates: []Candidate{{
			Content: Content{
				Role:  "model",
				Parts: []Part{},
			},
		}},
	}

	var textBuilder strings.Builder
	var reasoningBuilder strings.Builder
	// Track tool calls by index for incremental parsing
	toolCallsMap := make(map[int]*FunctionCall)
	toolCallArgsMap := make(map[int]*strings.Builder)

	chunkCount := 0
	for scanner.Scan() {
		line := scanner.Text()

		// Skip empty lines
		if line == "" {
			continue
		}

		// Log raw line for debugging (first few chunks only to avoid spam)
		if chunkCount < 5 {
			logTextPayload("[OpenAI] Stream raw line", line)
		}

		// Parse SSE data lines
		// Support both "data: " (standard OpenAI) and "data:" (some proxies) formats
		var data string
		if strings.HasPrefix(line, "data: ") {
			data = strings.TrimPrefix(line, "data: ")
		} else if strings.HasPrefix(line, "data:") {
			data = strings.TrimPrefix(line, "data:")
		} else {
			logTextPayload("[OpenAI] Skipping non-data line", line)
			continue
		}

		// Check for stream end
		if data == "[DONE]" {
			log.Debug("[OpenAI] Stream received [DONE] signal")
			eventChan <- StreamEvent{Type: StreamEventDone}
			break
		}

		var chunk map[string]interface{}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			log.Warn("[OpenAI] Failed to parse stream chunk: %v, data=%s", err, payloadSummary([]byte(data)))
			continue
		}

		chunkCount++
		if chunkCount <= 3 {
			log.Debug("[OpenAI] Stream chunk %d keys: %v", chunkCount, getMapKeys(chunk))
		}

		// Parse choices
		if choices, ok := chunk["choices"].([]interface{}); ok && len(choices) > 0 {
			choice, ok := choices[0].(map[string]interface{})
			if !ok {
				log.Warn("[OpenAI] Stream chunk choice is unexpected type %T, skipping", choices[0])
				continue
			}

			// Parse delta
			if delta, ok := choice["delta"].(map[string]interface{}); ok {
				if chunkCount <= 3 {
					log.Debug("[OpenAI] Stream chunk %d delta keys: %v", chunkCount, getMapKeys(delta))
				}

				// Parse text content
				if content, ok := delta["content"].(string); ok && content != "" {
					textBuilder.WriteString(content)

					// Send chunk event
					eventChan <- StreamEvent{
						Type: StreamEventChunk,
						Chunk: &GenerateContentResponse{
							Candidates: []Candidate{{
								Content: Content{
									Role: "model",
									Parts: []Part{{
										Text: content,
									}},
								},
							}},
						},
					}
				}

				// Parse reasoning_content (DeepSeek R1, etc.)
				if reasoningContent, ok := delta["reasoning_content"].(string); ok && reasoningContent != "" {
					reasoningBuilder.WriteString(reasoningContent)

					// Send reasoning chunk event
					eventChan <- StreamEvent{
						Type: StreamEventChunk,
						Chunk: &GenerateContentResponse{
							Candidates: []Candidate{{
								Content: Content{
									Role: "model",
									Parts: []Part{{
										Thought: reasoningContent,
									}},
								},
							}},
						},
					}
				}

				// Parse tool calls (incremental)
				if toolCalls, ok := delta["tool_calls"].([]interface{}); ok {
					log.Debug("[OpenAI] Stream chunk has %d tool calls in delta", len(toolCalls))
					for i, tc := range toolCalls {
						toolCallMap, ok := tc.(map[string]interface{})
						if !ok {
							log.Warn("[OpenAI] Stream tool_calls[%d] is not a map: %T", i, tc)
							continue
						}
						logJSONPayload(fmt.Sprintf("[OpenAI] Stream tool_calls[%d] raw map", i), toolCallMap)

						// Get index (required for incremental parsing)
						var index int
						if idx, ok := toolCallMap["index"].(float64); ok {
							index = int(idx)
						} else {
							log.Warn("[OpenAI] Stream tool_calls[%d].index is not a number: %T", i, toolCallMap["index"])
							index = i // fallback to loop index
						}

						// Initialize tool call if new
						if _, exists := toolCallsMap[index]; !exists {
							toolCallsMap[index] = &FunctionCall{}
							toolCallArgsMap[index] = &strings.Builder{}
							log.Debug("[OpenAI] Stream initialized new tool call at index %d", index)
						}

						// Update ID
						if id, ok := toolCallMap["id"].(string); ok && id != "" {
							toolCallsMap[index].ID = id
							log.Debug("[OpenAI] Stream tool call[%d] got id: '%s'", index, id)
						}

						// Update function info
						if function, ok := toolCallMap["function"].(map[string]interface{}); ok {
							logJSONPayload(fmt.Sprintf("[OpenAI] Stream tool_calls[%d].function raw", index), function)
							if name, ok := function["name"].(string); ok && name != "" {
								toolCallsMap[index].Name = name
								log.Debug("[OpenAI] Stream tool call[%d] got name: '%s'", index, name)
							}
							if args, ok := function["arguments"].(string); ok {
								toolCallArgsMap[index].WriteString(args)
							}
						} else if toolCallMap["function"] != nil {
							log.Warn("[OpenAI] Stream tool_calls[%d].function is not a map: %T", index, toolCallMap["function"])
						}
					}
				}
			}

			// Parse finish reason
			if finishReason, ok := choice["finish_reason"].(string); ok && finishReason != "" {
				log.Debug("[OpenAI] Stream finish reason: %s", finishReason)
				finalResponse.Candidates[0].FinishReason = c.convertFinishReason(finishReason)
			}
		} else {
			// Log when no choices found in chunk
			if chunkCount <= 5 {
				log.Debug("[OpenAI] Stream chunk %d has no choices", chunkCount)
			}
		}

		// Parse usage (if stream_options was enabled)
		if usage, ok := chunk["usage"].(map[string]interface{}); ok {
			log.Debug("[OpenAI] Stream usage: %v", usage)
			if finalResponse.UsageMetadata == nil {
				finalResponse.UsageMetadata = &UsageMetadata{}
			}
			if promptTokens, ok := usage["prompt_tokens"].(float64); ok {
				finalResponse.UsageMetadata.PromptTokenCount = int(promptTokens)
			}
			if completionTokens, ok := usage["completion_tokens"].(float64); ok {
				finalResponse.UsageMetadata.CandidatesTokenCount = int(completionTokens)
			}
			if totalTokens, ok := usage["total_tokens"].(float64); ok {
				finalResponse.UsageMetadata.TotalTokenCount = int(totalTokens)
			}
		}
	}

	log.Debug("[OpenAI] Stream processing complete: chunks=%d, textLen=%d, reasoningLen=%d, toolCalls=%d",
		chunkCount, textBuilder.Len(), reasoningBuilder.Len(), len(toolCallsMap))

	// Build final response parts
	if textBuilder.Len() > 0 {
		finalResponse.Candidates[0].Content.Parts = append(
			finalResponse.Candidates[0].Content.Parts,
			Part{Text: CleanResponseText(textBuilder.String())},
		)
	}

	// Add reasoning content if present
	if reasoningBuilder.Len() > 0 {
		finalResponse.Candidates[0].Content.Parts = append(
			finalResponse.Candidates[0].Content.Parts,
			Part{Thought: reasoningBuilder.String()},
		)
	}

	// Add completed tool calls
	for i := 0; i < len(toolCallsMap); i++ {
		if tc, exists := toolCallsMap[i]; exists {
			// Parse accumulated arguments
			if argsBuilder, ok := toolCallArgsMap[i]; ok {
				argsStr := argsBuilder.String()
				if argsStr != "" {
					var args map[string]interface{}
					if err := json.Unmarshal([]byte(argsStr), &args); err != nil {
						log.Warn("[OpenAI] Stream failed to parse tool_calls[%d].function.arguments: %v, data=%s", i, err, payloadSummary([]byte(argsStr)))
					}
					tc.Args = args
				}
			}

			log.Debug("[OpenAI] Stream completed tool call: name=%s, id=%s", tc.Name, tc.ID)

			finalResponse.Candidates[0].Content.Parts = append(
				finalResponse.Candidates[0].Content.Parts,
				Part{FunctionCall: tc},
			)

			// Send tool call event
			eventChan <- StreamEvent{
				Type: StreamEventChunk,
				Chunk: &GenerateContentResponse{
					Candidates: []Candidate{{
						Content: Content{
							Role: "model",
							Parts: []Part{{
								FunctionCall: tc,
							}},
						},
					}},
				},
			}
		}
	}

	// If using prompt-based tools and no native tool calls were found, try to parse from text
	if c.compatMode.UsePromptBasedTools && len(toolCallsMap) == 0 && len(finalResponse.Candidates) > 0 {
		log.Debug("[OpenAI] Attempting to parse prompt-based tool calls from text")
		finalResponse.Candidates[0] = c.parsePromptBasedToolCalls(finalResponse.Candidates[0])

		// Send tool call events for parsed prompt-based tool calls
		for _, part := range finalResponse.Candidates[0].Content.Parts {
			if part.FunctionCall != nil {
				log.Debug("[OpenAI] Parsed prompt-based tool call: %s", part.FunctionCall.Name)
				eventChan <- StreamEvent{
					Type: StreamEventChunk,
					Chunk: &GenerateContentResponse{
						Candidates: []Candidate{{
							Content: Content{
								Role: "model",
								Parts: []Part{{
									FunctionCall: part.FunctionCall,
								}},
							},
						}},
					},
				}
			}
		}
	}

	// Log final response summary
	log.Debug("[OpenAI] Final stream response: candidates=%d, finishReason=%s, parts=%d",
		len(finalResponse.Candidates),
		finalResponse.Candidates[0].FinishReason,
		len(finalResponse.Candidates[0].Content.Parts))

	if err := scanner.Err(); err != nil {
		// Surface a clearer error when a single SSE line exceeds even
		// our expanded buffer (IK18N2). The wrapped message tells the
		// operator the exact upper bound so they can decide whether to
		// raise maxStreamLineBytes or investigate the provider.
		if errors.Is(err, bufio.ErrTooLong) {
			return nil, fmt.Errorf("stream line exceeded max buffer size %d bytes: %w",
				maxStreamLineBytes, err)
		}
		return nil, fmt.Errorf("error reading stream: %w", err)
	}

	return finalResponse, nil
}

// convertFinishReason converts OpenAI finish reason to our format
func (c *OpenAIClient) convertFinishReason(reason string) FinishReason {
	switch reason {
	case "stop":
		return FinishReasonStop
	case "length":
		return FinishReasonMaxTokens
	case "content_filter":
		return FinishReasonSafety
	case "tool_calls":
		return FinishReasonStop
	default:
		return FinishReasonOther
	}
}

// marshalJSON safely marshals to JSON string
func (c *OpenAIClient) marshalJSON(v interface{}) string {
	data, _ := json.Marshal(v)
	return string(data)
}

// CleanResponseText removes provider-specific artifacts from response text.
// Some providers (e.g., Hunyuan) add special tags like </answer> to their responses.
func CleanResponseText(text string) string {
	// Remove trailing </answer> tag (with optional leading newline)
	// This is commonly seen in Hunyuan models
	text = strings.TrimSuffix(text, "\n</answer>")
	text = strings.TrimSuffix(text, "</answer>")
	return text
}

// GetModel returns the current model name
func (c *OpenAIClient) GetModel() string {
	return c.model
}

// GetBaseURL returns the current base URL
func (c *OpenAIClient) GetBaseURL() string {
	return c.baseURL
}
