package ui

import (
	"context"
	"github.com/tuxbuddy/tuxai-agent/internal/agent"
	"github.com/tuxbuddy/tuxai-agent/internal/tools"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// AgentResponseMsg is a message containing agent response
type AgentResponseMsg struct {
	Response string
	Error    error
	Process  *AgentProcess // The detailed process steps
}

// AgentProgressMsg is sent during agent processing to update the UI
type AgentProgressMsg struct {
	Step      ProcessStep
	Process   *AgentProcess // Current process state for incremental updates
	IsPartial bool          // True if this is a partial update, false if final
}

// AgentStreamStartedMsg indicates that the agent streaming has started
type AgentStreamStartedMsg struct{}

// defaultAgentMessageTimeout limits how long a non-streaming SendAgentMessage call
// may block. Without it, a slow or hung LLM backend would leave the TUI stuck
// until the user kills the process. Mirrors the streaming path which already
// accepts a caller-supplied (and cancellable) ctx.
const defaultAgentMessageTimeout = 5 * time.Minute

// SendAgentMessage sends a message to the agent asynchronously.
//
// The non-streaming path previously used context.Background() with no
// deadline, which let a misbehaving LLM backend hang the agent forever.
// We now derive a cancellable context with a sane default timeout; callers
// that need finer control should prefer SendAgentMessageStreamWithContext
// and pass their own context.
func SendAgentMessage(agent interface{}, message string) tea.Cmd {
	return func() tea.Msg {
		smartOps, ok := agent.(interface {
			SendMessage(ctx context.Context, message string) (string, error)
		})
		if !ok {
			return AgentResponseMsg{
				Error: tea.Quit().(error),
			}
		}

		ctx, cancel := context.WithTimeout(context.Background(), defaultAgentMessageTimeout)
		defer cancel()
		response, err := smartOps.SendMessage(ctx, message)

		// Try to extract process steps after execution using adapter
		process := ExtractAgentProcess(agent, response)

		return AgentResponseMsg{
			Response: response,
			Error:    err,
			Process:  process,
		}
	}
}

// SendAgentMessageStreamWithContext sends a message to the agent with streaming updates and context support
func SendAgentMessageStreamWithContext(agentInstance interface{}, message string, progressChan chan<- tea.Msg, ctx context.Context) tea.Cmd {
	return func() tea.Msg {
		// Check if agent supports streaming
		streamingAgent, ok := agentInstance.(interface {
			SendMessageStream(ctx context.Context, message string, callback agent.StreamCallback) (string, error)
		})
		if !ok {
			// Fallback to non-streaming
			return SendAgentMessage(agentInstance, message)()
		}

		process := NewAgentProcess()

		// Run the agent call in a separate goroutine
		go func() {
			// Create callback that sends progress updates
			callback := func(event agent.StreamEvent) error {
				// Check if context is cancelled
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
				}

				var step ProcessStep
				step.StepNumber = event.StepNumber
				step.Timestamp = time.Now()

			switch event.Type {
			case agent.StreamEventThought:
				step.Type = ProcessStepThought
				step.Content = event.Content
				process.AddThoughtWithStep(event.StepNumber, event.Content)

			case agent.StreamEventThoughtChunk:
				// Incremental thought content - append to current thinking
				step.Type = ProcessStepThoughtChunk
				step.Content = event.Content
				process.AppendThoughtChunkWithStep(event.StepNumber, event.Content)

				case agent.StreamEventAction:
					step.Type = ProcessStepAction
					step.Content = event.Content
					params := make(map[string]interface{})
					if event.Action != nil {
						params = event.Action.Parameters
					}
					process.AddActionWithStep(event.StepNumber, event.Content, params)

				case agent.StreamEventObservation:
					step.Type = ProcessStepObservation
					step.Content = event.Content
					process.AddObservationWithStep(event.StepNumber, event.Content)

			case agent.StreamEventError:
				step.Type = ProcessStepError
				if event.Error != nil {
					step.Content = event.Error.Error()
				} else {
					step.Content = event.Content
				}
				process.AddErrorWithStep(event.StepNumber, step.Content)

			case agent.StreamEventComplete:
				// Final answer received - convert the last thinking chunk to final answer type
				// This prevents duplicate rendering of thinking content and final answer
				step.Type = ProcessStepFinalAnswer
				step.Content = event.Content
				process.ConvertLastThinkingToFinalAnswer(event.StepNumber, event.Content)

				// Send progress update for the final answer
				if progressChan != nil {
					processCopy := &AgentProcess{
						Steps:       make([]ProcessStep, len(process.Steps)),
						FinalAnswer: event.Content,
						IsComplete:  false, // Not yet fully complete, just got the final answer
						Collapsed:   false,
					}
					copy(processCopy.Steps, process.Steps)

					select {
					case <-ctx.Done():
						return ctx.Err()
					case progressChan <- AgentProgressMsg{
						Step:      step,
						Process:   processCopy,
						IsPartial: true,
					}:
					default:
						// Channel full, skip this update
					}
				}
				return nil
			}

				// Send progress update through channel (non-blocking with select)
				if progressChan != nil {
					// Create a copy of process for the message
					processCopy := &AgentProcess{
						Steps:      make([]ProcessStep, len(process.Steps)),
						IsComplete: false,
						Collapsed:  false,
					}
					copy(processCopy.Steps, process.Steps)

					select {
					case <-ctx.Done():
						return ctx.Err()
					case progressChan <- AgentProgressMsg{
						Step:      step,
						Process:   processCopy,
						IsPartial: true,
					}:
					default:
						// Channel full, skip this update
					}
				}

				return nil
			}

			// Execute with streaming using the provided context
			response, err := streamingAgent.SendMessageStream(ctx, message, callback)

			// Check if cancelled
			if ctx.Err() != nil {
				return
			}

			// Mark process as complete
			if err == nil {
				process.Complete(response)
			}

			// Send final result through the same channel with timeout
			// Use timeout to avoid blocking forever if UI stopped listening
			if progressChan != nil {
				select {
				case <-ctx.Done():
					return
				case progressChan <- AgentResponseMsg{
					Response: response,
					Error:    err,
					Process:  process,
				}:
				case <-time.After(5 * time.Second):
					// Timeout - UI probably stopped listening
				}
			}
		}()

		// Return a message indicating streaming has started
		return AgentStreamStartedMsg{}
	}
}

// StartAgentStreamListener creates a command that listens for progress updates
// and forwards them to the bubbletea program
func StartAgentStreamListener(progressChan <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-progressChan
		if !ok {
			return nil
		}
		return msg
	}
}

// SendMockAgentMessage sends a mock agent message for UI testing
// This simulates the agent's thinking process without calling the actual LLM
func SendMockAgentMessage(message string, block *Block) tea.Cmd {
	return func() tea.Msg {
		// Determine which scenario to use based on the message
		scenario := detectMockScenario(message)

		// Simulate processing time and send progress updates
		process := block.AgentProcess
		if process == nil {
			process = NewAgentProcess()
		}

		// Simulate the agent's process with delays
		switch scenario {
		case "disk_analysis":
			time.Sleep(200 * time.Millisecond)
			process.AddThought("User wants to analyze disk space usage, I need to check partition usage first")

			time.Sleep(300 * time.Millisecond)
			process.AddAction("execute_command", map[string]interface{}{
				"command": "df -h",
				"timeout": "10s",
			})

			time.Sleep(300 * time.Millisecond)
			process.AddObservation("Filesystem /dev/sda1 usage 85%, /dev/sda2 usage 45%")

			time.Sleep(200 * time.Millisecond)
			process.AddThought("Found /dev/sda1 has high disk usage, need to analyze which directories take most space")

			time.Sleep(300 * time.Millisecond)
			process.AddAction("execute_command", map[string]interface{}{
				"command": "du -sh /var/* | sort -rh | head -5",
				"timeout": "30s",
			})

			time.Sleep(400 * time.Millisecond)
			process.AddObservation("Largest usage: /var/log (12G), /var/cache (5.2G), /var/lib (3.8G)")

			time.Sleep(200 * time.Millisecond)
			process.Complete("Disk analysis complete:\n• /dev/sda1 usage 85%, cleanup recommended\n• /var/log takes 12GB, check log files\n• /var/cache takes 5.2GB, safe to clean\n• Suggest running 'sudo apt clean' or cleaning old log files")

		case "cpu_diagnostic":
			time.Sleep(200 * time.Millisecond)
			process.AddThought("User reports high CPU usage, I need to find processes consuming CPU")

			time.Sleep(300 * time.Millisecond)
			process.AddAction("execute_command", map[string]interface{}{
				"command": "top -bn1 | head -20",
				"timeout": "10s",
			})

			time.Sleep(400 * time.Millisecond)
			process.AddObservation("Found node (PID 1234) using 45% CPU, mysql (PID 5678) using 28% CPU")

			time.Sleep(200 * time.Millisecond)
			process.AddThought("Need to check detailed info and uptime of these processes")

			time.Sleep(300 * time.Millisecond)
			process.AddAction("execute_command", map[string]interface{}{
				"command": "ps -p 1234,5678 -o pid,cmd,etime,%cpu,%mem",
				"timeout": "10s",
			})

			time.Sleep(300 * time.Millisecond)
			process.AddObservation("node process running for 2 days 3 hours, possible memory leak; mysql executing slow query")

			time.Sleep(200 * time.Millisecond)
			process.Complete("CPU diagnostic results:\n• node (PID 1234) using 45% CPU, running too long, restart recommended\n• mysql (PID 5678) using 28% CPU, executing slow query\n• Suggest checking node app for memory leaks\n• Run 'EXPLAIN' to optimize mysql queries")

		case "find_large_files":
			time.Sleep(200 * time.Millisecond)
			process.AddThought("User wants to find large files, I will search for files larger than 100MB")

			time.Sleep(400 * time.Millisecond)
			process.AddAction("execute_command", map[string]interface{}{
				"command": "find / -type f -size +100M -exec ls -lh {} \\; 2>/dev/null | head -10",
				"timeout": "60s",
			})

			time.Sleep(500 * time.Millisecond)
			process.AddObservation("Found large files:\n/var/log/syslog.1 (850MB)\n/home/user/downloads/ubuntu.iso (2.5GB)\n/var/lib/docker/overlay2/... (1.2GB)")

			time.Sleep(200 * time.Millisecond)
			process.AddThought("Found several large files that can be cleaned, let me confirm their types")

			time.Sleep(300 * time.Millisecond)
			process.AddAction("file_info", map[string]interface{}{
				"paths": []string{"/var/log/syslog.1", "/home/user/downloads/opencloudos.iso"},
			})

			time.Sleep(200 * time.Millisecond)
			process.AddObservation("syslog.1 is a compressed log file, opencloudos.iso is an installation image")

			time.Sleep(200 * time.Millisecond)
			process.Complete("Large file search complete:\n• /var/log/syslog.1 (850MB) - old log file, safe to delete\n• /home/user/downloads/opencloudos.iso (2.5GB) - installation image, can delete after confirmation\n• /var/lib/docker/overlay2 (1.2GB) - Docker image layers\n• Total space that can be freed: ~4.5GB")

		case "log_analysis":
			time.Sleep(200 * time.Millisecond)
			process.AddThought("User needs to analyze error logs, I will check system logs for errors first")

			time.Sleep(300 * time.Millisecond)
			process.AddAction("execute_command", map[string]interface{}{
				"command": "grep -i error /var/log/syslog | tail -20",
				"timeout": "15s",
			})

			time.Sleep(400 * time.Millisecond)
			process.AddObservation("Found 15 errors:\n- 8 'disk I/O error'\n- 5 'network timeout'\n- 2 'OOM killer'")

			time.Sleep(200 * time.Millisecond)
			process.AddThought("Many disk I/O errors, need to check disk health status")

			time.Sleep(300 * time.Millisecond)
			process.AddAction("execute_command", map[string]interface{}{
				"command": "smartctl -H /dev/sda",
				"timeout": "10s",
			})

			time.Sleep(300 * time.Millisecond)
			process.AddObservation("SMART health status: PASSED, but 3 reallocated sectors found")

			time.Sleep(200 * time.Millisecond)
			process.AddThought("Also found OOM errors, need to check memory usage")

			time.Sleep(300 * time.Millisecond)
			process.AddAction("execute_command", map[string]interface{}{
				"command": "dmesg | grep -i 'killed process'",
				"timeout": "10s",
			})

			time.Sleep(300 * time.Millisecond)
			process.AddObservation("Found process 'java' (PID 9876) killed by OOM killer")

			time.Sleep(200 * time.Millisecond)
			process.Complete("Log analysis results:\n• Disk I/O errors (8 times): disk has minor issues, monitoring recommended\n• Network timeout (5 times): possibly unstable network\n• OOM errors (2 times): Java process memory leak, add memory or optimize JVM parameters\n• Suggestions: 1) Monitor disk SMART 2) Increase swap space 3) Adjust Java heap size")

		case "memory_monitor":
			time.Sleep(200 * time.Millisecond)
			process.AddThought("User wants to monitor memory usage, I will check current memory status first")

			time.Sleep(300 * time.Millisecond)
			process.AddAction("execute_command", map[string]interface{}{
				"command": "free -h",
				"timeout": "5s",
			})

			time.Sleep(300 * time.Millisecond)
			process.AddObservation("Total memory: 16GB, Used: 12GB (75%), Available: 4GB, Swap: 8GB (2GB used)")

			time.Sleep(200 * time.Millisecond)
			process.AddThought("Memory usage is high, need to check processes using most memory")

			time.Sleep(300 * time.Millisecond)
			process.AddAction("execute_command", map[string]interface{}{
				"command": "ps aux --sort=-%mem | head -10",
				"timeout": "10s",
			})

			time.Sleep(400 * time.Millisecond)
			process.AddObservation("Top 5 processes:\n1. chrome (3.2GB)\n2. mysql (2.8GB)\n3. node (1.5GB)\n4. java (1.2GB)\n5. docker (0.9GB)")

			time.Sleep(200 * time.Millisecond)
			process.Complete("Memory monitoring results:\n• Total memory: 16GB, Usage: 75%\n• Swap usage: 2GB/8GB (25%)\n• Top memory consumers:\n  - Chrome: 3.2GB (close unnecessary tabs)\n  - MySQL: 2.8GB (can optimize config)\n  - Node.js: 1.5GB (check for memory leaks)\n• Suggestion: Current memory pressure is moderate, consider adding memory or optimizing apps")

		case "cleanup_temp":
			time.Sleep(200 * time.Millisecond)
			process.AddThought("User wants to clean temp files, I will scan temp directory usage first")

			time.Sleep(300 * time.Millisecond)
			process.AddAction("execute_command", map[string]interface{}{
				"command": "du -sh /tmp /var/tmp ~/.cache",
				"timeout": "20s",
			})

			time.Sleep(400 * time.Millisecond)
			process.AddObservation("/tmp: 1.2GB, /var/tmp: 350MB, ~/.cache: 2.8GB")

			time.Sleep(200 * time.Millisecond)
			process.AddThought("Found 4.35GB temp files, I need to check which can be safely cleaned")

			time.Sleep(300 * time.Millisecond)
			process.AddAction("list_temp_files", map[string]interface{}{
				"paths":      []string{"/tmp", "/var/tmp", "~/.cache"},
				"older_than": "7days",
			})

			time.Sleep(400 * time.Millisecond)
			process.AddObservation("Files older than 7 days: /tmp has 800MB, /var/tmp has 200MB, ~/.cache has 1.5GB")

			time.Sleep(200 * time.Millisecond)
			process.AddThought("Can also clean package manager cache")

			time.Sleep(300 * time.Millisecond)
			process.AddAction("execute_command", map[string]interface{}{
				"command": "du -sh /var/cache/apt/archives",
				"timeout": "10s",
			})

			time.Sleep(300 * time.Millisecond)
			process.AddObservation("APT cache: 1.8GB")

			time.Sleep(200 * time.Millisecond)
			process.Complete("Temp file cleanup plan:\n• /tmp old files: 800MB (7+ days old)\n• /var/tmp old files: 200MB (7+ days old)\n• ~/.cache old files: 1.5GB (7+ days old)\n• APT cache: 1.8GB\n• Total space to free: ~4.3GB\n\nSuggested cleanup commands:\n  sudo find /tmp -mtime +7 -delete\n  sudo apt clean\n  rm -rf ~/.cache/*")

		case "file_read":
			time.Sleep(200 * time.Millisecond)
			process.AddThought("User wants to read file content, I need to confirm if the file exists first")

			time.Sleep(300 * time.Millisecond)
			process.AddAction("list_directory", map[string]interface{}{
				"path": "/data/workspace",
			})

			time.Sleep(200 * time.Millisecond)
			process.AddObservation("Found files: cmd/main.go, internal/ui/model.go, internal/agent/smart_ops.go")

			time.Sleep(200 * time.Millisecond)
			process.AddThought("File exists, now reading internal/ui/model.go content")

			time.Sleep(300 * time.Millisecond)
			process.AddAction("read_file", map[string]interface{}{
				"path": "internal/ui/model.go",
			})

			time.Sleep(200 * time.Millisecond)
			process.AddObservation("File content read, 200 lines of code, contains Model struct definition and related methods")

			time.Sleep(300 * time.Millisecond)
			process.Complete("File internal/ui/model.go defines the main Model struct of the application, containing viewport, input area, block list, PTY and agent core components.")

		case "command_exec":
			time.Sleep(200 * time.Millisecond)
			process.AddThought("User wants to execute command to check current status")

			time.Sleep(300 * time.Millisecond)
			process.AddAction("execute_command", map[string]interface{}{
				"command": message,
				"timeout": "30s",
			})

			time.Sleep(400 * time.Millisecond)
			process.AddObservation("Command executed successfully, result returned")

			time.Sleep(200 * time.Millisecond)
			process.Complete("Command execution complete!")

		case "error":
			time.Sleep(200 * time.Millisecond)
			process.AddThought("User wants to read a file, let me check the path first")

			time.Sleep(300 * time.Millisecond)
			process.AddAction("read_file", map[string]interface{}{
				"path": "/nonexistent/file.txt",
			})

			time.Sleep(200 * time.Millisecond)
			process.AddError("File not found: /nonexistent/file.txt")

			time.Sleep(200 * time.Millisecond)
			process.AddThought("File does not exist, I need to inform the user")

			time.Sleep(200 * time.Millisecond)
			process.Complete("Sorry, the file was not found. Please check if the file path is correct.")

		default:
			time.Sleep(200 * time.Millisecond)
			process.AddThought("Analyzing user request: " + message)

			time.Sleep(300 * time.Millisecond)
			process.AddAction("execute_command", map[string]interface{}{
				"command": "echo 'Processing...'",
			})

			time.Sleep(200 * time.Millisecond)
			process.AddObservation("Processing complete")

			time.Sleep(200 * time.Millisecond)
			process.Complete("Your request has been completed!")
		}

		return AgentResponseMsg{
			Response: process.FinalAnswer,
			Error:    nil,
			Process:  process,
		}
	}
}

// detectMockScenario detects which mock scenario to use based on the message
func detectMockScenario(message string) string {
	lower := strings.ToLower(message)

	// Disk space analysis
	if strings.Contains(lower, "disk") ||
		strings.Contains(lower, "space") {
		return "disk_analysis"
	}

	// CPU performance
	if strings.Contains(lower, "cpu") ||
		strings.Contains(lower, "high cpu") || strings.Contains(lower, "slow") {
		return "cpu_diagnostic"
	}

	// Large files
	if strings.Contains(lower, "large") ||
		strings.Contains(lower, "find") && strings.Contains(lower, "file") {
		return "find_large_files"
	}

	// Log analysis
	if strings.Contains(lower, "log") ||
		strings.Contains(lower, "error") && strings.Contains(lower, "analyze") {
		return "log_analysis"
	}

	// Memory monitoring
	if strings.Contains(lower, "memory") ||
		strings.Contains(lower, "ram") {
		return "memory_monitor"
	}

	// Cleanup
	if strings.Contains(lower, "clean") ||
		strings.Contains(lower, "temp") {
		return "cleanup_temp"
	}

	// File read (legacy)
	if strings.Contains(lower, "read") || strings.Contains(lower, "file") {
		return "file_read"
	}

	// Error handling (legacy)
	if strings.Contains(lower, "error") ||
		strings.Contains(lower, "nonexistent") {
		return "error"
	}

	// Command execution (legacy)
	if strings.Contains(lower, "git") || strings.Contains(lower, "ls") ||
		strings.Contains(lower, "pwd") || strings.Contains(lower, "exec") {
		return "command_exec"
	}

	return "default"
}

// ConvertReActStepsToProcess converts agent.ReActStep to UI AgentProcess
// This adapter bridges the agent and UI packages
func ConvertReActStepsToProcess(steps []agent.ReActStep, finalAnswer string) *AgentProcess {
	process := NewAgentProcess()
	
	for _, step := range steps {
		// Add thought
		if step.Thought != "" {
			process.AddThought(step.Thought)
		}
		
		// Add action
		if step.Action != nil {
			params := make(map[string]interface{})
			if step.Action.Parameters != nil {
				params = step.Action.Parameters
			}
			process.AddAction(step.Action.Name, params)
		}
		
		// Add observation
		if step.Observation != "" {
			process.AddObservation(step.Observation)
		}
	}
	
	// Mark as complete with final answer
	if finalAnswer != "" {
		process.Complete(finalAnswer)
	}
	
	return process
}

// AgentWithReActSteps defines interface for agents that can provide ReAct steps
type AgentWithReActSteps interface {
	GetReActSteps() []agent.ReActStep
}

// ExtractAgentProcess tries to extract process from agent after execution
func ExtractAgentProcess(agentInstance interface{}, response string) *AgentProcess {
	// Try to extract steps if agent supports it
	if agentWithSteps, ok := agentInstance.(AgentWithReActSteps); ok {
		steps := agentWithSteps.GetReActSteps()
		if len(steps) > 0 {
			return ConvertReActStepsToProcess(steps, response)
		}
	}
	
	// No steps available
	return nil
}

// Ensure tools package is imported for type compatibility
var _ = (*tools.ToolCall)(nil)

