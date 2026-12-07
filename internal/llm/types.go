package llm

import (
	"context"
	"fmt"
	"time"
)

// Content represents a message content in the conversation
type Content struct {
	Role  string // "user", "model", "tool"
	Parts []Part
}

// Part represents a part of the content (text, function call, etc.)
type Part struct {
	Text             string                 `json:"text,omitempty"`
	FunctionCall     *FunctionCall          `json:"functionCall,omitempty"`
	FunctionResponse *FunctionResponse      `json:"functionResponse,omitempty"`
	InlineData       *InlineData            `json:"inlineData,omitempty"`
	Thought          string                 `json:"thought,omitempty"`
	ThoughtSignature string                 `json:"thoughtSignature,omitempty"`
	Extra            map[string]interface{} `json:"-"` // For provider-specific fields
}

// FunctionCall represents a function/tool call from the model
type FunctionCall struct {
	Name string                 `json:"name"`
	Args map[string]interface{} `json:"args"`
	ID   string                 `json:"id,omitempty"`
}

// FunctionResponse represents the response to a function call
type FunctionResponse struct {
	Name     string                 `json:"name"`
	Response map[string]interface{} `json:"response"`
	ID       string                 `json:"id,omitempty"`
}

// InlineData represents inline data (like images)
type InlineData struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"` // base64 encoded
}

// Tool represents a function declaration
type Tool struct {
	FunctionDeclarations []FunctionDeclaration `json:"functionDeclarations"`
}

// FunctionDeclaration represents a function that can be called
type FunctionDeclaration struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	Parameters  map[string]interface{} `json:"parameters"`
}

// GenerateContentConfig holds configuration for content generation
type GenerateContentConfig struct {
	Temperature      float64
	TopP             float64
	TopK             int
	MaxTokens        int
	StopSequences    []string
	Tools            []Tool
	SystemInstruction string
	AbortSignal      context.Context
}

// GenerateContentResponse represents the response from the LLM
type GenerateContentResponse struct {
	Candidates    []Candidate
	UsageMetadata *UsageMetadata
	ModelVersion  string
}

// Candidate represents a response candidate
type Candidate struct {
	Content      Content
	FinishReason FinishReason
	Index        int
	SafetyRatings []SafetyRating
}

// FinishReason indicates why the model stopped generating
type FinishReason string

const (
	FinishReasonStop               FinishReason = "STOP"
	FinishReasonMaxTokens          FinishReason = "MAX_TOKENS"
	FinishReasonSafety             FinishReason = "SAFETY"
	FinishReasonRecitation         FinishReason = "RECITATION"
	FinishReasonMalformedFunctionCall FinishReason = "MALFORMED_FUNCTION_CALL"
	FinishReasonOther              FinishReason = "OTHER"
)

// SafetyRating represents a safety rating
type SafetyRating struct {
	Category    string
	Probability string
}

// UsageMetadata contains token usage information
type UsageMetadata struct {
	PromptTokenCount     int
	CandidatesTokenCount int
	TotalTokenCount      int
}

// StreamEvent represents an event in the streaming response
type StreamEvent struct {
	Type  StreamEventType
	Chunk *GenerateContentResponse
	Error error
}

// StreamEventType indicates the type of stream event
type StreamEventType string

const (
	StreamEventChunk StreamEventType = "chunk"
	StreamEventRetry StreamEventType = "retry"
	StreamEventError StreamEventType = "error"
	StreamEventDone  StreamEventType = "done"
)

// RetryOptions configures retry behavior
type RetryOptions struct {
	MaxAttempts      int
	InitialDelayMs   int
	MaxDelayMs       int
	ShouldRetry      func(error) bool
	OnPersistent429  func(authType string, err error) error
	AuthType         string
	RetryFetchErrors bool
	Signal           context.Context
}

// DefaultRetryOptions returns default retry configuration
func DefaultRetryOptions() *RetryOptions {
	return &RetryOptions{
		MaxAttempts:    3,
		InitialDelayMs: 5000,
		MaxDelayMs:     30000,
		ShouldRetry:    DefaultShouldRetry,
	}
}

// DefaultShouldRetry is the default retry predicate
func DefaultShouldRetry(err error) bool {
	if err == nil {
		return false
	}
	// Check for retryable errors (429, 5xx)
	if apiErr, ok := err.(*APIError); ok {
		return apiErr.StatusCode == 429 || (apiErr.StatusCode >= 500 && apiErr.StatusCode < 600)
	}
	return false
}

// APIError represents an API error with detailed debugging information
type APIError struct {
	StatusCode int
	Message    string
	Details    map[string]interface{}
	// Additional debug info
	URL      string // Request URL (with sensitive parts masked)
	Method   string // HTTP method
	Provider string // Provider name (e.g., "GLM", "OpenAI", "DeepSeek")
}

func (e *APIError) Error() string {
	if e.URL != "" {
		return fmt.Sprintf("[%s] %s %s - %s", e.Provider, e.Method, e.URL, e.Message)
	}
	return e.Message
}

// InvalidStreamError indicates a stream completed with invalid content
type InvalidStreamError struct {
	Message string
	Type    InvalidStreamType
}

func (e *InvalidStreamError) Error() string {
	return e.Message
}

// InvalidStreamType categorizes invalid stream errors
type InvalidStreamType string

const (
	InvalidStreamNoFinishReason       InvalidStreamType = "NO_FINISH_REASON"
	InvalidStreamNoResponseText       InvalidStreamType = "NO_RESPONSE_TEXT"
	InvalidStreamMalformedFunctionCall InvalidStreamType = "MALFORMED_FUNCTION_CALL"
)

// SendMessageParams holds parameters for sending a message
type SendMessageParams struct {
	Message       []Part
	Config        *GenerateContentConfig
	Model         string
	StreamHandler func(StreamEvent) error
}

// TokenLimits defines token limits for different models
var TokenLimits = map[string]int{
	"gpt-4":                     8192,
	"gpt-4-32k":                 32768,
	"gpt-4-turbo":               128000,
	"gpt-3.5-turbo":             4096,
	"gpt-3.5-turbo-16k":         16384,
	"claude-3-opus":             200000,
	"claude-3-sonnet":           200000,
	"claude-3-haiku":            200000,
	"claude-3-5-sonnet":         200000,
	"gemini-1.5-pro":            2097152,
	"gemini-1.5-flash":          1048576,
	"gemini-2.0-flash":          1048576,
	"glm-4.6":                   131072, // GLM-4.6 supports 128K output
	"glm-4.5":                   131072,
	"glm-4.5-air":               131072,
	"glm-4.5-x":                 131072,
	"glm-4.5-airx":              131072,
	"glm-4.5-flash":             131072,
	"glm-4-plus":                131072,
	"glm-4-air-250414":          131072,
	"glm-4-airx":                131072,
	"glm-4-flashx":              131072,
	"glm-4-flashx-250414":       131072,
	"default":                   8192,
}

// GetTokenLimit returns the token limit for a model
func GetTokenLimit(model string) int {
	if limit, ok := TokenLimits[model]; ok {
		return limit
	}
	return TokenLimits["default"]
}

// RetryMetrics tracks retry statistics
type RetryMetrics struct {
	TotalAttempts    int
	SuccessfulRetries int
	FailedRetries    int
	LastRetryTime    time.Time
	LastError        error
}

// ClientMetrics tracks client usage metrics
type ClientMetrics struct {
	TotalRequests      int
	SuccessfulRequests int
	FailedRequests     int
	TotalTokensUsed    int
	Retries            RetryMetrics
}
