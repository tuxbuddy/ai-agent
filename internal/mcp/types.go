package mcp

import "encoding/json"

// JSONRPCVersion is the version of JSON-RPC protocol used
const JSONRPCVersion = "2.0"

// JSONRPCRequest represents a JSON-RPC 2.0 request
type JSONRPCRequest struct {
	JSONRPC string          `json:"jsonrpc" yaml:"jsonrpc"`
	ID      interface{}     `json:"id,omitempty" yaml:"id,omitempty"` // Can be string, number, or null
	Method  string          `json:"method" yaml:"method"`
	Params  json.RawMessage `json:"params,omitempty" yaml:"params,omitempty"`
}

// JSONRPCResponse represents a JSON-RPC 2.0 response
type JSONRPCResponse struct {
	JSONRPC string          `json:"jsonrpc" yaml:"jsonrpc"`
	ID      interface{}     `json:"id,omitempty" yaml:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty" yaml:"result,omitempty"`
	Error   *JSONRPCError   `json:"error,omitempty" yaml:"error,omitempty"`
}

// JSONRPCError represents a JSON-RPC 2.0 error
type JSONRPCError struct {
	Code    int             `json:"code" yaml:"code"`
	Message string          `json:"message" yaml:"message"`
	Data    json.RawMessage `json:"data,omitempty" yaml:"data,omitempty"`
}

// JSONRPCNotification represents a JSON-RPC 2.0 notification (no ID)
type JSONRPCNotification struct {
	JSONRPC string          `json:"jsonrpc" yaml:"jsonrpc"`
	Method  string          `json:"method" yaml:"method"`
	Params  json.RawMessage `json:"params,omitempty" yaml:"params,omitempty"`
}

// MCP Protocol Methods
const (
	// Client -> Server methods
	MethodInitialize      = "initialize"
	MethodInitialized     = "notifications/initialized"
	MethodListTools       = "tools/list"
	MethodCallTool        = "tools/call"
	MethodListResources   = "resources/list"
	MethodReadResource    = "resources/read"
	MethodListPrompts     = "prompts/list"
	MethodGetPrompt       = "prompts/get"
	MethodSetLevel        = "logging/setLevel"
	MethodListRoots       = "roots/list"
	MethodPing            = "ping"
	MethodCompleteRequest = "completion/complete"

	// Server -> Client notifications
	NotificationProgress            = "notifications/progress"
	NotificationResourceUpdated     = "notifications/resources/updated"
	NotificationResourceListChanged = "notifications/resources/list_changed"
	NotificationToolListChanged     = "notifications/tools/list_changed"
	NotificationPromptListChanged   = "notifications/prompts/list_changed"
	NotificationMessage             = "notifications/message"
	NotificationRootsListChanged    = "notifications/roots/list_changed"
)

// InitializeParams represents the parameters for the initialize request
type InitializeParams struct {
	ProtocolVersion string             `json:"protocolVersion" yaml:"protocolVersion"`
	Capabilities    ClientCapabilities `json:"capabilities" yaml:"capabilities"`
	ClientInfo      ImplementationInfo `json:"clientInfo" yaml:"clientInfo"`
}

// InitializeResult represents the result of the initialize request
type InitializeResult struct {
	ProtocolVersion string             `json:"protocolVersion" yaml:"protocolVersion"`
	Capabilities    ServerCapabilities `json:"capabilities" yaml:"capabilities"`
	ServerInfo      ImplementationInfo `json:"serverInfo" yaml:"serverInfo"`
	Instructions    string             `json:"instructions,omitempty" yaml:"instructions,omitempty"`
}

// ClientCapabilities describes what the client supports
type ClientCapabilities struct {
	Experimental map[string]interface{} `json:"experimental,omitempty" yaml:"experimental,omitempty"`
	Sampling     map[string]interface{} `json:"sampling,omitempty" yaml:"sampling,omitempty"`
	Roots        *RootsCapability       `json:"roots,omitempty" yaml:"roots,omitempty"`
}

// ServerCapabilities describes what the server supports
type ServerCapabilities struct {
	Experimental map[string]interface{} `json:"experimental,omitempty" yaml:"experimental,omitempty"`
	Logging      map[string]interface{} `json:"logging,omitempty" yaml:"logging,omitempty"`
	Prompts      *PromptsCapability     `json:"prompts,omitempty" yaml:"prompts,omitempty"`
	Resources    *ResourcesCapability   `json:"resources,omitempty" yaml:"resources,omitempty"`
	Tools        *ToolsCapability       `json:"tools,omitempty" yaml:"tools,omitempty"`
}

// RootsCapability indicates roots support
type RootsCapability struct {
	ListChanged bool `json:"listChanged,omitempty" yaml:"listChanged,omitempty"`
}

// PromptsCapability indicates prompts support
type PromptsCapability struct {
	ListChanged bool `json:"listChanged,omitempty" yaml:"listChanged,omitempty"`
}

// ResourcesCapability indicates resources support
type ResourcesCapability struct {
	Subscribe   bool `json:"subscribe,omitempty" yaml:"subscribe,omitempty"`
	ListChanged bool `json:"listChanged,omitempty" yaml:"listChanged,omitempty"`
}

// ToolsCapability indicates tools support
type ToolsCapability struct {
	ListChanged bool `json:"listChanged,omitempty" yaml:"listChanged,omitempty"`
}

// ImplementationInfo provides information about the client or server implementation
type ImplementationInfo struct {
	Name    string `json:"name" yaml:"name"`
	Version string `json:"version" yaml:"version"`
}

// Tool represents an MCP tool
type Tool struct {
	Name        string          `json:"name" yaml:"name"`
	Description string          `json:"description,omitempty" yaml:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema" yaml:"inputSchema"`
}

// ListToolsResult represents the result of listing tools
type ListToolsResult struct {
	Tools      []Tool  `json:"tools" yaml:"tools"`
	NextCursor *string `json:"nextCursor,omitempty" yaml:"nextCursor,omitempty"`
}

// CallToolParams represents parameters for calling a tool
type CallToolParams struct {
	Name      string                 `json:"name" yaml:"name"`
	Arguments map[string]interface{} `json:"arguments,omitempty" yaml:"arguments,omitempty"`
}

// CallToolResult represents the result of calling a tool
type CallToolResult struct {
	Content []Content `json:"content" yaml:"content"`
	IsError bool      `json:"isError,omitempty" yaml:"isError,omitempty"`
}

// Content represents content in various formats
type Content struct {
	Type     string          `json:"type" yaml:"type"` // "text", "image", "resource"
	Text     string          `json:"text,omitempty" yaml:"text,omitempty"`
	Data     string          `json:"data,omitempty" yaml:"data,omitempty"` // base64 encoded
	MimeType string          `json:"mimeType,omitempty" yaml:"mimeType,omitempty"`
	URI      string          `json:"uri,omitempty" yaml:"uri,omitempty"`
	Metadata json.RawMessage `json:"metadata,omitempty" yaml:"metadata,omitempty"`
}

// Resource represents an MCP resource
type Resource struct {
	URI         string          `json:"uri" yaml:"uri"`
	Name        string          `json:"name" yaml:"name"`
	Description string          `json:"description,omitempty" yaml:"description,omitempty"`
	MimeType    string          `json:"mimeType,omitempty" yaml:"mimeType,omitempty"`
	Metadata    json.RawMessage `json:"metadata,omitempty" yaml:"metadata,omitempty"`
}

// ListResourcesResult represents the result of listing resources
type ListResourcesResult struct {
	Resources  []Resource `json:"resources" yaml:"resources"`
	NextCursor *string    `json:"nextCursor,omitempty" yaml:"nextCursor,omitempty"`
}

// ReadResourceParams represents parameters for reading a resource
type ReadResourceParams struct {
	URI string `json:"uri" yaml:"uri"`
}

// ReadResourceResult represents the result of reading a resource
type ReadResourceResult struct {
	Contents []ResourceContents `json:"contents" yaml:"contents"`
}

// ResourceContents represents the contents of a resource
type ResourceContents struct {
	URI      string `json:"uri" yaml:"uri"`
	MimeType string `json:"mimeType,omitempty" yaml:"mimeType,omitempty"`
	Text     string `json:"text,omitempty" yaml:"text,omitempty"`
	Blob     string `json:"blob,omitempty" yaml:"blob,omitempty"` // base64 encoded
}

// Prompt represents an MCP prompt template
type Prompt struct {
	Name        string           `json:"name" yaml:"name"`
	Description string           `json:"description,omitempty" yaml:"description,omitempty"`
	Arguments   []PromptArgument `json:"arguments,omitempty" yaml:"arguments,omitempty"`
}

// PromptArgument represents an argument to a prompt
type PromptArgument struct {
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	Required    bool   `json:"required,omitempty" yaml:"required,omitempty"`
}

// ListPromptsResult represents the result of listing prompts
type ListPromptsResult struct {
	Prompts    []Prompt `json:"prompts" yaml:"prompts"`
	NextCursor *string  `json:"nextCursor,omitempty" yaml:"nextCursor,omitempty"`
}

// GetPromptParams represents parameters for getting a prompt
type GetPromptParams struct {
	Name      string            `json:"name" yaml:"name"`
	Arguments map[string]string `json:"arguments,omitempty" yaml:"arguments,omitempty"`
}

// GetPromptResult represents the result of getting a prompt
type GetPromptResult struct {
	Description string          `json:"description,omitempty" yaml:"description,omitempty"`
	Messages    []PromptMessage `json:"messages" yaml:"messages"`
}

// PromptMessage represents a message in a prompt
type PromptMessage struct {
	Role    string  `json:"role" yaml:"role"`
	Content Content `json:"content" yaml:"content"`
}

// LoggingLevel represents a logging level
type LoggingLevel string

const (
	LogLevelDebug     LoggingLevel = "debug"
	LogLevelInfo      LoggingLevel = "info"
	LogLevelNotice    LoggingLevel = "notice"
	LogLevelWarning   LoggingLevel = "warning"
	LogLevelError     LoggingLevel = "error"
	LogLevelCritical  LoggingLevel = "critical"
	LogLevelAlert     LoggingLevel = "alert"
	LogLevelEmergency LoggingLevel = "emergency"
)

// SetLevelParams represents parameters for setting the logging level
type SetLevelParams struct {
	Level LoggingLevel `json:"level" yaml:"level"`
}

// ProgressToken identifies a progress operation
type ProgressToken interface{}

// ProgressNotification represents a progress notification
type ProgressNotification struct {
	ProgressToken ProgressToken `json:"progressToken" yaml:"progressToken"`
	Progress      float64       `json:"progress" yaml:"progress"`
	Total         float64       `json:"total,omitempty" yaml:"total,omitempty"`
}

// PingResult represents the result of a ping
type PingResult struct{}
