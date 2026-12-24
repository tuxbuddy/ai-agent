package tools

import (
	"context"
	"strings"
	"testing"
	"time"
)

// 计时断言约定（issue #14）：真实子进程的墙钟耗时受 CI runner 负载影响
// 很大（实测 sleep 3 在高负载下能跑到 >4s），因此这里只做两类断言：
//
//  1. 语义性下界 —— sleep/超时不可能早于其固有时长完成（负载只会让
//     它更慢，不会更快），下界断言稳定；
//  2. 宽松上界 —— 仅用于把测试运行时间兜在「远小于自然完成时长」的
//     量级，并留出足够调度抖动余量（精确的行为断言由 err/输出内容承
//     担，与墙钟无关）。
//
// 不要再收紧这些上界；新增用例优先靠错误信息/输出内容断言。

// TestCommandExecTool_Timeout tests command timeout functionality
func TestCommandExecTool_Timeout(t *testing.T) {
	tool := CommandExecTool()
	ctx := context.Background()

	tests := []struct {
		name          string
		params        map[string]interface{}
		expectTimeout bool
		expectError   bool
		minDuration   time.Duration
		maxDuration   time.Duration
	}{
		{
			name: "Command completes within default timeout",
			params: map[string]interface{}{
				"command": "echo hello",
			},
			expectTimeout: false,
			expectError:   false,
			// echo 的成功与否由 err/输出断言决定，不做墙钟断言
			// （CI 高负载下进程拉起本身就可能超过 2s）。
		},
		// Note: we deliberately do NOT test "hits the default timeout" here —
		// the default is 120s (Phase 6), so doing so
		// would make the suite take >2 minutes. Custom-timeout cases below
		// exercise the same code path with a small value.
		{
			name: "Command times out with custom 2s timeout",
			params: map[string]interface{}{
				"command": "sleep 5",
				"timeout": 2,
			},
			expectTimeout: true,
			expectError:   true,
			minDuration:   1 * time.Second,
			// 上界=命令自然完成时长(5s)：超时+杀进程/reap 在正常负载下远
			// 早于它；即便抖到超过 5s，sleep 会自然结束并走 success 路径，
			// 由 expectTimeout/expectError 断言兜住（issue #14）。
			maxDuration: 5 * time.Second,
		},
		{
			name: "Custom timeout allows longer execution",
			params: map[string]interface{}{
				"command": "sleep 3",
				"timeout": 10,
			},
			expectTimeout: false,
			expectError:   false,
			minDuration:   3 * time.Second,
			// 上界放宽到自定义超时(10s)：高负载下 sleep 3 实测可达 ~5s，
			// 原先 4s 的紧上界在 CI 上随机红（issue #14）。语义断言由
			// expectError=false 承担：若 timeout 参数被错误提前生效，
			// 这里会返回 timeout 错误。
			maxDuration: 10 * time.Second,
		},
		{
			name: "Timeout capped at the hard maximum",
			params: map[string]interface{}{
				"command": "echo test",
				"timeout": 100000, // Way above cap; should be clamped silently
			},
			expectTimeout: false,
			expectError:   false,
			// clamp 行为与墙钟无关，交给 err/输出断言。
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start := time.Now()
			result, err := tool.Handler(ctx, tt.params)
			duration := time.Since(start)

			// Check error expectation
			if tt.expectError && err == nil {
				t.Error("Expected error, got nil")
			}
			if !tt.expectError && err != nil {
				t.Errorf("Expected no error, got: %v", err)
			}

			// Check timeout-specific error
			if tt.expectTimeout {
				if err == nil {
					t.Error("Expected timeout error, got nil")
				} else if !strings.Contains(err.Error(), "timeout") {
					t.Errorf("Expected timeout error, got: %v", err)
				}
			}

			// Check duration bounds (see conventions above — 下界语义性、
			// 上界宽松兜底，精确行为不依赖墙钟)
			if tt.minDuration > 0 && duration < tt.minDuration {
				t.Errorf("Command completed too quickly: %v < %v", duration, tt.minDuration)
			}
			if tt.maxDuration > 0 && duration > tt.maxDuration {
				t.Errorf("Command exceeded sanity bound: %v > %v (see issue #14 conventions)", duration, tt.maxDuration)
			}

			// For successful commands, check result (sleep which has no output)
			if !tt.expectError && !strings.Contains(tt.params["command"].(string), "sleep") && result == "" {
				t.Error("Expected non-empty result for successful command")
			}

			t.Logf("Duration: %v, Result: %q, Error: %v", duration, result, err)
		})
	}
}

// TestCommandExecTool_ContextCancellation tests that command respects context cancellation
func TestCommandExecTool_ContextCancellation(t *testing.T) {
	tool := CommandExecTool()

	// Create a context that we'll cancel after 1 second
	ctx, cancel := context.WithCancel(context.Background())

	// Cancel after 1 second
	go func() {
		time.Sleep(1 * time.Second)
		cancel()
	}()

	params := map[string]interface{}{
		"command": "sleep 10",
		"timeout": 30, // Set high timeout, but context will cancel first
	}

	start := time.Now()
	_, err := tool.Handler(ctx, params)
	duration := time.Since(start)

	if err == nil {
		t.Error("Expected error from context cancellation")
	}

	// 下界（语义性）：cancel 定时器在 1s 才触发，返回不可能早于它。
	// 上界（宽松）：远小于 sleep 10 的自然完成时长即可——只要 err != nil
	// 就证明走了取消路径，精确耗时随 CI 负载波动，不设紧上界（issue #14）。
	if duration < 900*time.Millisecond {
		t.Errorf("Returned before the 1s cancel timer: %v", duration)
	}
	if duration > 9*time.Second {
		t.Errorf("Cancellation took close to the command's natural 10s completion: %v", duration)
	}

	t.Logf("Command cancelled after %v", duration)
}

// TestCommandExecTool_ZeroTimeout tests that zero/negative timeout uses default
func TestCommandExecTool_ZeroTimeout(t *testing.T) {
	tool := CommandExecTool()
	ctx := context.Background()

	tests := []struct {
		name    string
		timeout int
	}{
		{"Zero timeout", 0},
		{"Negative timeout", -5},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]interface{}{
				"command": "echo test",
				"timeout": tt.timeout,
			}

			// Should succeed with default timeout
			result, err := tool.Handler(ctx, params)
			if err != nil {
				t.Errorf("Expected success with default timeout, got error: %v", err)
			}
			if result == "" {
				t.Error("Expected non-empty result")
			}
		})
	}
}

// TestCommandExecTool_QuickCommands tests that common quick commands work
func TestCommandExecTool_QuickCommands(t *testing.T) {
	tool := CommandExecTool()
	ctx := context.Background()

	tests := []struct {
		name    string
		command string
	}{
		{"Echo", "echo hello"},
		{"PWD", "pwd"},
		{"Date", "date"},
		{"Which", "which sh"},
		{"Env var", "echo $HOME"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]interface{}{
				"command": tt.command,
			}

			start := time.Now()
			result, err := tool.Handler(ctx, params)
			duration := time.Since(start)

			// 功能断言只看 err 与输出内容；不做墙钟断言——高负载下
			// `which sh` 实测可超过 3.8s（issue #14），原先 2s 上界在
			// CI 上随机红。耗时仅记录便于观察。
			if err != nil {
				t.Errorf("Command failed: %v", err)
			}
			if result == "" {
				t.Error("Expected non-empty result")
			}

			t.Logf("Command: %s, Duration: %v, Result length: %d", tt.command, duration, len(result))
		})
	}
}
