package agent

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/tuxbuddy/tuxai-agent/internal/tools"
)

func TestAsyncConfirmationHandler_NoConfirmationNeeded(t *testing.T) {
	handler := NewAsyncConfirmationHandler(nil)

	// read_file should not need confirmation
	toolCall := &tools.ToolCall{
		Name: "read_file",
		Parameters: map[string]interface{}{
			"file_path": "/tmp/test.txt",
		},
	}

	ctx := context.Background()
	response, err := handler.RequestConfirmation(ctx, toolCall, 1)

	if err != nil {
		t.Errorf("Unexpected error: %v", err)
	}
	if !response.Approved {
		t.Error("read_file should be auto-approved")
	}
}

func TestAsyncConfirmationHandler_ConfirmationNeeded(t *testing.T) {
	var receivedRequest ConfirmationRequest
	var wg sync.WaitGroup
	wg.Add(1)

	callback := func(request ConfirmationRequest) ConfirmationResponse {
		receivedRequest = request
		wg.Done()
		return ConfirmationResponse{} // Not used directly
	}

	handler := NewAsyncConfirmationHandler(callback)
	handler.SetTimeout(100 * time.Millisecond)

	// execute_command with rm should need confirmation
	toolCall := &tools.ToolCall{
		Name: "execute_command",
		Parameters: map[string]interface{}{
			"command": "rm -rf /tmp/test",
		},
	}

	ctx := context.Background()

	// Run in goroutine since it will block
	go func() {
		// Wait for callback to be called
		wg.Wait()
		// Respond with approval
		handler.Respond(receivedRequest.ID, ConfirmationResponse{
			Approved: true,
		})
	}()

	response, err := handler.RequestConfirmation(ctx, toolCall, 1)

	if err != nil {
		t.Errorf("Unexpected error: %v", err)
	}
	if !response.Approved {
		t.Error("Should be approved after user response")
	}
}

func TestAsyncConfirmationHandler_Timeout(t *testing.T) {
	handler := NewAsyncConfirmationHandler(nil)
	handler.SetTimeout(50 * time.Millisecond)

	toolCall := &tools.ToolCall{
		Name: "execute_command",
		Parameters: map[string]interface{}{
			"command": "rm file.txt",
		},
	}

	ctx := context.Background()
	_, err := handler.RequestConfirmation(ctx, toolCall, 1)

	if err == nil {
		t.Error("Should timeout without response")
	}
}

func TestAsyncConfirmationHandler_ContextCancelled(t *testing.T) {
	handler := NewAsyncConfirmationHandler(nil)
	handler.SetTimeout(5 * time.Second)

	toolCall := &tools.ToolCall{
		Name: "execute_command",
		Parameters: map[string]interface{}{
			"command": "rm file.txt",
		},
	}

	ctx, cancel := context.WithCancel(context.Background())

	// Cancel after a short delay
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	_, err := handler.RequestConfirmation(ctx, toolCall, 1)

	if err != context.Canceled {
		t.Errorf("Expected context.Canceled, got: %v", err)
	}
}

func TestAsyncConfirmationHandler_Respond(t *testing.T) {
	handler := NewAsyncConfirmationHandler(nil)

	// Respond to non-existent request should error
	err := handler.Respond("non-existent", ConfirmationResponse{})
	if err == nil {
		t.Error("Should error for non-existent request")
	}
}

func TestAsyncConfirmationHandler_Whitelist(t *testing.T) {
	handler := NewAsyncConfirmationHandler(nil)

	// Add command to whitelist
	handler.AddToWhitelist("execute_command", map[string]interface{}{
		"command": "ls -la",
	})

	if !handler.policy.WhitelistedCommands["ls"] {
		t.Error("ls should be whitelisted")
	}

	// Add path to whitelist
	handler.AddToWhitelist("write_file", map[string]interface{}{
		"file_path": "/tmp/safe.txt",
	})

	if !handler.policy.WhitelistedPaths["/tmp/safe.txt"] {
		t.Error("/tmp/safe.txt should be whitelisted")
	}
}

func TestAsyncConfirmationHandler_PendingCount(t *testing.T) {
	handler := NewAsyncConfirmationHandler(nil)
	handler.SetTimeout(1 * time.Second)

	if handler.GetPendingCount() != 0 {
		t.Error("Initial pending count should be 0")
	}

	// Start a request that will timeout
	toolCall := &tools.ToolCall{
		Name: "execute_command",
		Parameters: map[string]interface{}{
			"command": "rm file.txt",
		},
	}

	ctx := context.Background()
	done := make(chan struct{})

	go func() {
		handler.RequestConfirmation(ctx, toolCall, 1)
		close(done)
	}()

	// Give it time to register
	time.Sleep(50 * time.Millisecond)

	if handler.GetPendingCount() != 1 {
		t.Errorf("Pending count should be 1, got %d", handler.GetPendingCount())
	}

	// Wait for timeout
	<-done

	if handler.GetPendingCount() != 0 {
		t.Errorf("Pending count should be 0 after timeout, got %d", handler.GetPendingCount())
	}
}

func TestSplitCommand(t *testing.T) {
	tests := []struct {
		input    string
		expected []string
	}{
		{"ls -la", []string{"ls", "-la"}},
		{"rm -rf /tmp/test", []string{"rm", "-rf", "/tmp/test"}},
		{`echo "hello world"`, []string{"echo", "hello world"}},
		{`echo 'hello world'`, []string{"echo", "hello world"}},
		{"git commit -m 'test message'", []string{"git", "commit", "-m", "test message"}},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			result := splitCommand(tt.input)
			if len(result) != len(tt.expected) {
				t.Errorf("splitCommand(%q) = %v, want %v", tt.input, result, tt.expected)
				return
			}
			for i, v := range result {
				if v != tt.expected[i] {
					t.Errorf("splitCommand(%q)[%d] = %q, want %q", tt.input, i, v, tt.expected[i])
				}
			}
		})
	}
}

func TestConfirmableToolExecutor_UserCancelled(t *testing.T) {
	registry := tools.NewRegistry()

	var receivedRequest ConfirmationRequest
	var wg sync.WaitGroup
	wg.Add(1)

	callback := func(request ConfirmationRequest) ConfirmationResponse {
		receivedRequest = request
		wg.Done()
		return ConfirmationResponse{}
	}

	handler := NewAsyncConfirmationHandler(callback)
	handler.SetTimeout(100 * time.Millisecond)

	executor := NewConfirmableToolExecutor(registry, handler)

	toolCall := tools.ToolCall{
		Name: "execute_command",
		Parameters: map[string]interface{}{
			"command": "rm file.txt",
		},
	}

	ctx := context.Background()

	// Respond with denial
	go func() {
		wg.Wait()
		handler.Respond(receivedRequest.ID, ConfirmationResponse{
			Approved: false,
		})
	}()

	result, err := executor.Execute(ctx, toolCall, 1)

	if err != nil {
		t.Errorf("Unexpected error: %v", err)
	}
	if result.Error != "user_cancelled" {
		t.Errorf("Expected user_cancelled error, got: %s", result.Error)
	}
}

func TestAsyncConfirmationHandler_SubAgentTool(t *testing.T) {
	handler := NewAsyncConfirmationHandler(nil)

	// Add sub-agent tool
	handler.AddSubAgentTool("code-explorer")

	// Verify it's in the policy
	if !handler.GetPolicy().SubAgentTools["code-explorer"] {
		t.Error("code-explorer should be marked as sub-agent tool")
	}

	// Sub-agent tool should not need confirmation
	toolCall := &tools.ToolCall{
		Name: "code-explorer",
		Parameters: map[string]interface{}{
			"query": "find all test files",
		},
	}

	ctx := context.Background()
	response, err := handler.RequestConfirmation(ctx, toolCall, 1)

	if err != nil {
		t.Errorf("Unexpected error: %v", err)
	}
	if !response.Approved {
		t.Error("Sub-agent tool should be auto-approved")
	}
}

func TestAsyncConfirmationHandler_GetPolicy(t *testing.T) {
	handler := NewAsyncConfirmationHandler(nil)

	policy := handler.GetPolicy()
	if policy == nil {
		t.Fatal("GetPolicy should return non-nil policy")
	}

	// Verify it's the same policy used internally
	handler.AddSubAgentTool("test-agent")
	if !policy.SubAgentTools["test-agent"] {
		t.Error("GetPolicy should return the same policy instance")
	}
}

func TestConfirmableToolExecutor_RejectWithReason(t *testing.T) {
	registry := tools.NewRegistry()

	var receivedRequest ConfirmationRequest
	var wg sync.WaitGroup
	wg.Add(1)

	callback := func(request ConfirmationRequest) ConfirmationResponse {
		receivedRequest = request
		wg.Done()
		return ConfirmationResponse{}
	}

	handler := NewAsyncConfirmationHandler(callback)
	handler.SetTimeout(100 * time.Millisecond)

	executor := NewConfirmableToolExecutor(registry, handler)

	toolCall := tools.ToolCall{
		Name: "execute_command",
		Parameters: map[string]interface{}{
			// Use a command that the 6-step permission pipeline sends to
			// the Ask branch (not read-only, no matching allow/deny rule)
			// so the test actually exercises the callback's reject path.
			"command": "npm install lodash",
		},
	}

	ctx := context.Background()
	rejectReason := "The file is at /data/workspace/security-healthcheck.zip, not /nonexistent"

	// Respond with denial and reason
	go func() {
		wg.Wait()
		handler.Respond(receivedRequest.ID, ConfirmationResponse{
			Approved:     false,
			RejectReason: rejectReason,
		})
	}()

	result, err := executor.Execute(ctx, toolCall, 1)

	if err != nil {
		t.Errorf("Unexpected error: %v", err)
	}
	if result.Error != "user_cancelled" {
		t.Errorf("Expected user_cancelled error, got: %s", result.Error)
	}
	// Verify the rejection reason is included in the message with enhanced format
	if result.Content == "" {
		t.Error("Expected non-empty content with rejection message")
	}
	expectedMarker := "[USER REJECTION WITH FEEDBACK]"
	if !contains(result.Content, expectedMarker) {
		t.Errorf("Expected content to contain %q, got: %s", expectedMarker, result.Content)
	}
	if !contains(result.Content, rejectReason) {
		t.Errorf("Expected content to contain reason %q, got: %s", rejectReason, result.Content)
	}
}

func TestConfirmableToolExecutor_RejectWithoutReason(t *testing.T) {
	registry := tools.NewRegistry()

	var receivedRequest ConfirmationRequest
	var wg sync.WaitGroup
	wg.Add(1)

	callback := func(request ConfirmationRequest) ConfirmationResponse {
		receivedRequest = request
		wg.Done()
		return ConfirmationResponse{}
	}

	handler := NewAsyncConfirmationHandler(callback)
	handler.SetTimeout(100 * time.Millisecond)

	executor := NewConfirmableToolExecutor(registry, handler)

	toolCall := tools.ToolCall{
		Name: "execute_command",
		Parameters: map[string]interface{}{
			"command": "rm -rf /tmp/test",
		},
	}

	ctx := context.Background()

	// Respond with denial but no reason
	go func() {
		wg.Wait()
		handler.Respond(receivedRequest.ID, ConfirmationResponse{
			Approved:     false,
			RejectReason: "", // Empty reason
		})
	}()

	result, err := executor.Execute(ctx, toolCall, 1)

	if err != nil {
		t.Errorf("Unexpected error: %v", err)
	}
	if result.Error != "user_cancelled" {
		t.Errorf("Expected user_cancelled error, got: %s", result.Error)
	}
	// Without reason, should get simple cancellation message
	expectedMsg := "Operation cancelled by user"
	if result.Content != expectedMsg {
		t.Errorf("Expected %q, got: %s", expectedMsg, result.Content)
	}
}

func TestConfirmableToolExecutor_RejectWithChineseReason(t *testing.T) {
	registry := tools.NewRegistry()

	var receivedRequest ConfirmationRequest
	var wg sync.WaitGroup
	wg.Add(1)

	callback := func(request ConfirmationRequest) ConfirmationResponse {
		receivedRequest = request
		wg.Done()
		return ConfirmationResponse{}
	}

	handler := NewAsyncConfirmationHandler(callback)
	handler.SetTimeout(100 * time.Millisecond)

	executor := NewConfirmableToolExecutor(registry, handler)

	toolCall := tools.ToolCall{
		Name: "execute_command",
		Parameters: map[string]interface{}{
			"command": "unzip file.zip",
		},
	}

	ctx := context.Background()
	chineseReason := "文件在 /data/workspace 目录下，请使用正确的路径"

	// Respond with denial and Chinese reason
	go func() {
		wg.Wait()
		handler.Respond(receivedRequest.ID, ConfirmationResponse{
			Approved:     false,
			RejectReason: chineseReason,
		})
	}()

	result, err := executor.Execute(ctx, toolCall, 1)

	if err != nil {
		t.Errorf("Unexpected error: %v", err)
	}
	if result.Error != "user_cancelled" {
		t.Errorf("Expected user_cancelled error, got: %s", result.Error)
	}
	// Verify Chinese reason is preserved correctly
	if !contains(result.Content, chineseReason) {
		t.Errorf("Expected content to contain Chinese reason %q, got: %s", chineseReason, result.Content)
	}
}

// contains checks if str contains substr
func contains(str, substr string) bool {
	return len(str) >= len(substr) && (str == substr || len(substr) == 0 ||
		(len(str) > 0 && len(substr) > 0 && findSubstring(str, substr)))
}

func findSubstring(str, substr string) bool {
	for i := 0; i <= len(str)-len(substr); i++ {
		if str[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
