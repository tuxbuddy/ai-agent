package executor

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tuxbuddy/ai-agent/internal/llm"
	"github.com/tuxbuddy/ai-agent/internal/tools"
	"github.com/tuxbuddy/ai-agent/pkg/logger"
)

// MaxObservationLength is the maximum length of observation content before truncation
const MaxObservationLength = 8000

var log = logger.Default().WithModule("executor")

// SetLogger sets the logger for the executor package.
func SetLogger(l *logger.Logger) {
	log = l.WithModule("executor")
}

// ToolExecutorFunc is a function type for executing tool calls.
// It takes a context, tool call, and step number, and returns the result.
type ToolExecutorFunc func(ctx context.Context, toolCall tools.ToolCall, stepNumber int) (string, error)

// ToolStreamExecutorFunc is a function type for executing tool calls with streaming.
type ToolStreamExecutorFunc func(ctx context.Context, toolCall tools.ToolCall, stepNumber int, callback StreamCallback) (string, error)

// ReActConfig holds configuration for the ReAct executor.
type ReActConfig struct {
	Executor     llm.LLMExecutor
	ToolRegistry *tools.Registry
	MaxSteps     int
	// ToolExecutor is an optional custom tool executor (for confirmation support).
	// If nil, the default registry executor is used.
	ToolExecutor ToolExecutorFunc
	// ToolStreamExecutor is an optional custom streaming tool executor.
	// If nil, the default registry stream executor is used.
	ToolStreamExecutor ToolStreamExecutorFunc
	// SystemPrompt 可选的当前 system 提示访问器：仅 RuntimeReActExecutor
	// 消费（每轮以当前值注入 rtchat 接缝，覆盖内存上下文重建）；传统
	// ReActExecutor 忽略（其 system 提示走 ToolExecutor 内部状态）。
	SystemPrompt func() string
}

// ReActExecutor implements the ReAct (Reasoning + Acting) execution pattern.
// It handles the tool calling loop, receiving tool calls from the LLM and executing them.
type ReActExecutor struct {
	executor           llm.LLMExecutor
	toolRegistry       *tools.Registry
	maxSteps           int
	steps              []Step
	toolExecutor       ToolExecutorFunc
	toolStreamExecutor ToolStreamExecutorFunc
}

// NewReActExecutor creates a new ReAct executor.
func NewReActExecutor(cfg ReActConfig) *ReActExecutor {
	maxSteps := cfg.MaxSteps
	if maxSteps <= 0 {
		maxSteps = DefaultConfig().MaxSteps
	}

	return &ReActExecutor{
		executor:           cfg.Executor,
		toolRegistry:       cfg.ToolRegistry,
		maxSteps:           maxSteps,
		steps:              make([]Step, 0),
		toolExecutor:       cfg.ToolExecutor,
		toolStreamExecutor: cfg.ToolStreamExecutor,
	}
}

// SetToolExecutor sets a custom tool executor for confirmation support.
func (r *ReActExecutor) SetToolExecutor(executor ToolExecutorFunc) {
	r.toolExecutor = executor
}

// SetToolStreamExecutor sets a custom streaming tool executor.
func (r *ReActExecutor) SetToolStreamExecutor(executor ToolStreamExecutorFunc) {
	r.toolStreamExecutor = executor
}

// Execute runs the ReAct loop for a given query.
func (r *ReActExecutor) Execute(ctx context.Context, query string) (string, error) {
	actionExecutor := r.createActionExecutor()
	return r.executeCore(ctx, query, nil, actionExecutor)
}

// ExecuteStream runs the ReAct loop with streaming callbacks.
func (r *ReActExecutor) ExecuteStream(ctx context.Context, query string, callback StreamCallback) (string, error) {
	handler := r.createStreamHandler(callback)
	actionExecutor := r.createStreamActionExecutor(callback)
	return r.executeCore(ctx, query, handler, actionExecutor)
}

// createActionExecutor creates the appropriate action executor.
func (r *ReActExecutor) createActionExecutor() func(ctx context.Context, action tools.ToolCall, stepNum int) (string, error) {
	if r.toolExecutor != nil {
		return r.toolExecutor
	}
	// Default executor without step number
	return func(ctx context.Context, action tools.ToolCall, _ int) (string, error) {
		return r.executeAction(ctx, action)
	}
}

// createStreamActionExecutor creates the appropriate streaming action executor.
func (r *ReActExecutor) createStreamActionExecutor(callback StreamCallback) func(ctx context.Context, action tools.ToolCall, stepNum int) (string, error) {
	if r.toolStreamExecutor != nil {
		return func(ctx context.Context, action tools.ToolCall, stepNum int) (string, error) {
			return r.toolStreamExecutor(ctx, action, stepNum, callback)
		}
	}
	// Default executor
	return func(ctx context.Context, action tools.ToolCall, _ int) (string, error) {
		return r.executeActionStream(ctx, action, callback)
	}
}

// stepHandler defines callbacks for handling ReAct step events.
type stepHandler struct {
	onThought      func(stepNum int, thought string) error
	onThoughtChunk func(stepNum int, chunk string) error // For incremental thought streaming
	onAction       func(stepNum int, action *tools.ToolCall) error
	onObservation  func(stepNum int, observation string, err error) error
	onComplete     func(stepNum int, answer string) error
	onError        func(stepNum int, err error)
}

// createStreamHandler creates a stepHandler from StreamCallback.
func (r *ReActExecutor) createStreamHandler(callback StreamCallback) *stepHandler {
	if callback == nil {
		return nil
	}

	return &stepHandler{
		onThought: func(stepNum int, thought string) error {
			return callback(StreamEvent{
				Type:       StreamEventThought,
				StepNumber: stepNum,
				Content:    thought,
			})
		},
		onThoughtChunk: func(stepNum int, chunk string) error {
			return callback(StreamEvent{
				Type:       StreamEventThoughtChunk,
				StepNumber: stepNum,
				Content:    chunk,
			})
		},
		onAction: func(stepNum int, action *tools.ToolCall) error {
			return callback(StreamEvent{
				Type:       StreamEventAction,
				StepNumber: stepNum,
				Content:    action.Name,
				Action:     action,
			})
		},
		onObservation: func(stepNum int, observation string, err error) error {
			return callback(StreamEvent{
				Type:       StreamEventObservation,
				StepNumber: stepNum,
				Content:    observation,
			})
		},
		onComplete: func(stepNum int, answer string) error {
			return callback(StreamEvent{
				Type:       StreamEventComplete,
				StepNumber: stepNum,
				Content:    answer,
			})
		},
		onError: func(stepNum int, err error) {
			callback(StreamEvent{
				Type:       StreamEventError,
				StepNumber: stepNum,
				Error:      err,
			})
		},
	}
}

// executeCore is the core execution logic shared by Execute and ExecuteStream.
func (r *ReActExecutor) executeCore(
	ctx context.Context,
	query string,
	handler *stepHandler,
	actionExecutor func(ctx context.Context, action tools.ToolCall, stepNum int) (string, error),
) (string, error) {
	r.steps = make([]Step, 0)

	log.Info("========== ReAct Start ==========")
	log.Info("[Query] (%d chars): %s", len(query), query)

	// Send initial query to LLM (use streaming if handler is provided)
	var response *llm.LLMResponse
	var err error
	started := time.Now()

	if handler != nil && handler.onThoughtChunk != nil {
		// Use streaming for initial query
		response, err = r.executor.SendMessageStream(ctx, query, func(chunk string) error {
			return handler.onThoughtChunk(0, chunk)
		})
	} else {
		response, err = r.executor.SendMessage(ctx, query)
	}

	if err != nil {
		log.Error("Initial LLM error: %v", err)
		if handler != nil && handler.onError != nil {
			handler.onError(0, err)
		}
		return "", fmt.Errorf("agent error: %w", err)
	}

	// Main execution loop
	for stepNum := 1; stepNum <= r.maxSteps+1; stepNum++ {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}

		log.Debug("---------- Step %d ----------", stepNum)

		// Check if we've exceeded max steps - ask LLM to summarize
		if stepNum > r.maxSteps {
			log.Info("[step=%d] Exceeded max steps (%d), requesting summary", stepNum, r.maxSteps)

			// If the last response has pending tool calls, we need to send placeholder responses
			// to satisfy the API requirement that all tool_calls must have corresponding tool responses
			if response.HasToolCalls() {
				log.Info("[step=%d] Sending placeholder responses for %d pending tool calls", stepNum, len(response.ToolCalls))
				placeholderResults := make([]llm.ToolResult, 0, len(response.ToolCalls))
				for _, tc := range response.ToolCalls {
					placeholderResults = append(placeholderResults, llm.ToolResult{
						ToolCallID: tc.ID,
						Name:       tc.Name,
						Content:    fmt.Sprintf("[CANCELLED] Tool call was not executed because the maximum step limit (%d) was reached.", r.maxSteps),
						Error:      "max_steps_exceeded",
					})
				}
				// Send placeholder results to satisfy API requirements
				var placeholderErr error
				if handler != nil && handler.onThoughtChunk != nil {
					_, placeholderErr = r.executor.SendToolResultsStream(ctx, placeholderResults, func(chunk string) error {
						// Discard the response text, we just need to satisfy the API
						return nil
					})
				} else {
					_, placeholderErr = r.executor.SendToolResults(ctx, placeholderResults)
				}
				if placeholderErr != nil {
					log.Error("[step=%d] Error sending placeholder tool results: %v", stepNum, placeholderErr)
					// Continue anyway, the summary request might still work
				}
			}

			// Send a message to LLM asking for summary
			summaryRequest := fmt.Sprintf(
				"[SYSTEM NOTICE] You have reached the maximum allowed steps (%d). "+
					"You MUST now provide a summary of what has been accomplished so far and either:\n"+
					"1. Give a final answer based on the information gathered, OR\n"+
					"2. Explain what additional context or information you need from the user to complete the task.\n\n"+
					"Do NOT request any more tool calls. Provide your response directly.",
				r.maxSteps)

			var summaryResponse *llm.LLMResponse
			var summaryErr error

			if handler != nil && handler.onThoughtChunk != nil {
				summaryResponse, summaryErr = r.executor.SendMessageStream(ctx, summaryRequest, func(chunk string) error {
					return handler.onThoughtChunk(stepNum, chunk)
				})
			} else {
				summaryResponse, summaryErr = r.executor.SendMessage(ctx, summaryRequest)
			}

			if summaryErr != nil {
				log.Error("[step=%d] LLM error during summary request: %v", stepNum, summaryErr)
				if handler != nil && handler.onError != nil {
					handler.onError(stepNum, summaryErr)
				}
				return "", fmt.Errorf("agent error during summary: %w", summaryErr)
			}

			// Return whatever the LLM gives us as the final answer
			finalAnswer := summaryResponse.Text
			step := Step{
				Final:       true,
				FinalAnswer: finalAnswer,
			}
			r.steps = append(r.steps, step)

			log.Info("========== ReAct Complete (max steps reached) ==========")
			log.Info("[step=%d] Summary answer (%d chars):\n%s", stepNum, len(finalAnswer), finalAnswer)
			r.logEngineMetrics("max_steps_summary", finalAnswer, stepNum, started)

			if handler != nil && handler.onComplete != nil {
				if err := handler.onComplete(stepNum, finalAnswer); err != nil {
					return "", fmt.Errorf("callback aborted: %w", err)
				}
			}
			return finalAnswer, nil
		}

		// Check if LLM wants to call tools
		if response.HasToolCalls() {
			// Process tool calls
			step, toolResults, err := r.processToolCalls(ctx, stepNum, response.ToolCalls, handler, actionExecutor)
			if err != nil {
				return "", err
			}
			r.steps = append(r.steps, step)

			// Send tool results back to LLM (use streaming if handler is provided)
			if handler != nil && handler.onThoughtChunk != nil {
				response, err = r.executor.SendToolResultsStream(ctx, toolResults, func(chunk string) error {
					return handler.onThoughtChunk(stepNum, chunk)
				})
			} else {
				response, err = r.executor.SendToolResults(ctx, toolResults)
			}

			if err != nil {
				log.Error("[step=%d] LLM error after tool results: %v", stepNum, err)
				if handler != nil && handler.onError != nil {
					handler.onError(stepNum, err)
				}
				return "", fmt.Errorf("agent error at step %d: %w", stepNum, err)
			}

			// Check if this response (after tool results) contains final answer
			// This handles the edge case where maxStep is reached but LLM returns final answer
			if !response.HasToolCalls() {
				finalAnswer := response.Text
				step := Step{
					Final:       true,
					FinalAnswer: finalAnswer,
				}
				r.steps = append(r.steps, step)

				log.Info("========== ReAct Complete ==========")
				log.Info("[step=%d] Final answer (%d chars):\n%s", stepNum, len(finalAnswer), finalAnswer)
				r.logEngineMetrics("final", finalAnswer, stepNum, started)

				if handler != nil && handler.onComplete != nil {
					if err := handler.onComplete(stepNum, finalAnswer); err != nil {
						return "", fmt.Errorf("callback aborted: %w", err)
					}
				}
				return finalAnswer, nil
			}
		} else {
			// No tool calls - this is the final answer
			finalAnswer := response.Text
			step := Step{
				Final:       true,
				FinalAnswer: finalAnswer,
			}
			r.steps = append(r.steps, step)

			log.Info("========== ReAct Complete ==========")
			log.Info("[step=%d] Final answer (%d chars):\n%s", stepNum, len(finalAnswer), finalAnswer)
			r.logEngineMetrics("final", finalAnswer, stepNum, started)

			if handler != nil && handler.onComplete != nil {
				if err := handler.onComplete(stepNum, finalAnswer); err != nil {
					return "", fmt.Errorf("callback aborted: %w", err)
				}
			}
			return finalAnswer, nil
		}
	}

	// This should never be reached due to the stepNum > maxSteps handling above
	err = fmt.Errorf("unexpected: exceeded maximum steps (%d)", r.maxSteps)
	log.Error("Unexpected max steps exceeded: %d", r.maxSteps)
	if handler != nil && handler.onError != nil {
		handler.onError(0, err)
	}
	return "", err
}

// processToolCalls processes tool calls from the LLM response.
func (r *ReActExecutor) processToolCalls(
	ctx context.Context,
	stepNum int,
	toolCalls []llm.ToolCall,
	handler *stepHandler,
	actionExecutor func(ctx context.Context, action tools.ToolCall, stepNum int) (string, error),
) (Step, []llm.ToolResult, error) {
	step := Step{
		Metadata: make(map[string]interface{}),
	}

	var observations []string
	toolResults := make([]llm.ToolResult, 0, len(toolCalls))

	for _, tc := range toolCalls {
		action := &tools.ToolCall{
			ID:         tc.ID,
			Name:       tc.Name,
			Parameters: tc.Parameters,
		}

		log.Info("[step=%d] Action: %s, params=%v", stepNum, action.Name, action.Parameters)

		// Notify action
		if handler != nil && handler.onAction != nil {
			if err := handler.onAction(stepNum, action); err != nil {
				return step, nil, fmt.Errorf("callback aborted: %w", err)
			}
		}

		// Execute the tool
		observation, err := actionExecutor(ctx, *action, stepNum)
		if err != nil {
			log.Error("[step=%d] Action error: %v", stepNum, err)
			observation = fmt.Sprintf("Error executing action: %v", err)
			if handler != nil && handler.onError != nil {
				handler.onError(stepNum, err)
			}
			toolResults = append(toolResults, llm.ToolResult{
				ToolCallID: tc.ID,
				Name:       tc.Name,
				Content:    observation,
				Error:      err.Error(),
			})
		} else {
			log.Debug("[step=%d] Observation (%d chars):\n%s", stepNum, len(observation), observation)

			// Truncate observation if too long before sending to LLM
			truncatedObservation := truncateObservation(observation, action.Name)
			if len(truncatedObservation) != len(observation) {
				log.Info("[step=%d] Observation truncated: %d -> %d chars", stepNum, len(observation), len(truncatedObservation))
			}

			// Notify observation (use original for UI display)
			if handler != nil && handler.onObservation != nil {
				if err := handler.onObservation(stepNum, observation, nil); err != nil {
					return step, nil, fmt.Errorf("callback aborted: %w", err)
				}
			}

			// Send truncated observation to LLM
			toolResults = append(toolResults, llm.ToolResult{
				ToolCallID: tc.ID,
				Name:       tc.Name,
				Content:    truncatedObservation,
			})
		}

		observations = append(observations, fmt.Sprintf("[%s] %s", action.Name, observation))
	}

	// Record the first action in the step (for backward compatibility)
	if len(toolCalls) > 0 {
		step.Action = &tools.ToolCall{
			ID:         toolCalls[0].ID,
			Name:       toolCalls[0].Name,
			Parameters: toolCalls[0].Parameters,
		}
	}
	step.Observation = strings.Join(observations, "\n")

	// Store all tool calls in metadata
	if len(toolCalls) > 1 {
		step.Metadata["all_tool_calls"] = toolCalls
	}

	return step, toolResults, nil
}

// executeAction executes a tool call and returns the observation.
func (r *ReActExecutor) executeAction(ctx context.Context, action tools.ToolCall) (string, error) {
	result := r.toolRegistry.Execute(ctx, action)
	if result.Error != "" {
		return "", fmt.Errorf("tool execution error: %s", result.Error)
	}
	return result.Content, nil
}

// executeActionStream executes an action with streaming support.
func (r *ReActExecutor) executeActionStream(ctx context.Context, action tools.ToolCall, callback StreamCallback) (string, error) {
	toolCallback := wrapStreamCallback(callback)
	result := r.toolRegistry.ExecuteStream(ctx, action, toolCallback)
	if result.Error != "" {
		return "", fmt.Errorf("tool execution error: %s", result.Error)
	}
	return result.Content, nil
}

// wrapStreamCallback converts StreamCallback to tools.ToolStreamCallback.
func wrapStreamCallback(callback StreamCallback) tools.ToolStreamCallback {
	if callback == nil {
		return nil
	}
	return func(event tools.ToolStreamEvent) error {
		return callback(StreamEvent{
			Type:       ParseStreamEventType(event.Type),
			StepNumber: event.StepNumber,
			Content:    event.Content,
			Action:     event.ToolCall,
			Error:      event.Error,
		})
	}
}

// GetSteps returns all the steps taken during execution.
func (r *ReActExecutor) GetSteps() []Step {
	return r.steps
}

// Reset clears the execution history.
func (r *ReActExecutor) Reset() {
	r.steps = make([]Step, 0)
	if r.executor != nil {
		r.executor.ClearHistory()
	}
}

// GetHistory returns the conversation history from the underlying executor.
func (r *ReActExecutor) GetHistory(curated bool) []llm.Content {
	if r.executor != nil {
		return r.executor.GetHistory(curated)
	}
	return nil
}

// ClearHistory clears the conversation history.
func (r *ReActExecutor) ClearHistory() {
	r.Reset()
}

// GetClient returns the underlying LLM client.
func (r *ReActExecutor) GetClient() llm.Client {
	if r.executor != nil {
		return r.executor.GetClient()
	}
	return nil
}

// GetToolRegistry returns the tool registry.
func (r *ReActExecutor) GetToolRegistry() *tools.Registry {
	return r.toolRegistry
}

// logEngineMetrics 输出一行传统引擎的使用量指标（issue #1 验收第 3 项：
// 「旧 Loop 有下线时间表与使用量指标」的 legacy 侧口径；runtime 引擎在
// runtime_react.go 的 executeCore 输出对称的 engine=runtime 行）。
func (r *ReActExecutor) logEngineMetrics(op string, finalAnswer string, steps int, started time.Time) {
	log.Info("[engine=%s] op=%s steps=%d tool_steps=%d final_len=%d elapsed_ms=%d",
		LegacyLoopName, op, steps, countToolSteps(r.steps), len(finalAnswer), time.Since(started).Milliseconds())
}

// countToolSteps 统计带 Action 的步骤数（≈ 工具调用次数）。
func countToolSteps(steps []Step) int {
	n := 0
	for _, s := range steps {
		if s.Action != nil {
			n++
		}
	}
	return n
}

// truncateObservation truncates long observation content with smart head+tail preservation
// and adds a warning message to help LLM understand the output was truncated.
func truncateObservation(content string, _ string) string {
	contentLen := utf8.RuneCountInString(content)
	if contentLen <= MaxObservationLength {
		return content
	}

	// Calculate head and tail lengths
	// Reserve space for the warning message (~200 chars)
	warningReserve := 250
	availableLen := MaxObservationLength - warningReserve
	headLen := availableLen * 2 / 3 // 2/3 for head
	tailLen := availableLen - headLen

	// Convert to runes for proper Unicode handling
	runes := []rune(content)
	head := string(runes[:headLen])
	tail := string(runes[len(runes)-tailLen:])

	truncatedLen := contentLen - headLen - tailLen

	// Build warning message
	warning := fmt.Sprintf(
		"\n\n[WARNING: Output truncated due to length. Original: %d chars, showing first %d and last %d chars, %d chars omitted. "+
			"Consider using more specific queries, filtering output, or processing in smaller chunks.]\n\n",
		contentLen, headLen, tailLen, truncatedLen)

	return head + warning + tail
}
