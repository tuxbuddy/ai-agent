package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tuxbuddy/tuxai-agent/internal/tools"
)

// ToolDefinition represents a tool definition for LLM.
type ToolDefinition struct {
	Name        string
	Description string
	Parameters  map[string]interface{}
	Handler     tools.ToolHandler
}

// UpdateMemoryParams defines parameters for update_memory tool.
type UpdateMemoryParams struct {
	Action     string   `json:"action"`     // create, update, delete
	Title      string   `json:"title"`      // Memory title
	Content    string   `json:"content"`    // Memory content
	Category   string   `json:"category"`   // Category
	Tags       []string `json:"tags"`       // Tags
	Importance string   `json:"importance"` // core or normal
	ID         string   `json:"id"`         // Memory ID (for update/delete)
}

// ListMemoriesParams defines parameters for list_memories tool.
type ListMemoriesParams struct {
	Category string `json:"category"` // Optional category filter
}

// CreateMemoryTools creates memory-related tools for the agent.
func CreateMemoryTools(manager *Manager) []*ToolDefinition {
	return []*ToolDefinition{
		createUpdateMemoryTool(manager),
		createListMemoriesTool(manager),
	}
}

// createUpdateMemoryTool creates the update_memory tool.
func createUpdateMemoryTool(manager *Manager) *ToolDefinition {
	return &ToolDefinition{
		Name: "update_memory",
		Description: `Save, update, or delete a memory about this machine. Use this to remember important information for future conversations.

IMPORTANT: Never store sensitive information like passwords, API keys, tokens, or secrets.
Do NOT store information obtainable via commands (OS version, kernel, CPU/memory/disk, current processes, IPs).

importance levels:
- "core": Always loaded into every conversation. Use for persistent work context:
  · Service deployment configs, cluster topology, node relationships
  · Key directory conventions and path standards
  · Service dependency chains
  · User tool/workflow preferences
  · Known gotchas, limitations, caveats
- "normal": Only loaded when relevant to the user's current question.

Categories: path (paths/directories), service (service info), preference (user preferences), architect (architecture info), command (common commands), other`,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"action": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"create", "update", "delete"},
					"description": "Action to perform: create (new memory), update (modify existing), delete (remove)",
				},
				"title": map[string]interface{}{
					"type":        "string",
					"description": "Short title for the memory (required for create/update)",
				},
				"content": map[string]interface{}{
					"type":        "string",
					"description": "Detailed content of the memory (required for create/update)",
				},
				"category": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"path", "service", "preference", "architect", "command", "other"},
					"description": "Category of the memory",
				},
				"tags": map[string]interface{}{
					"type":        "array",
					"items":       map[string]interface{}{"type": "string"},
					"description": "Tags for easier retrieval (e.g., ['nginx', 'log'])",
				},
				"importance": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"core", "normal"},
					"description": "Importance level: core (always loaded) or normal (loaded when relevant). Default: normal",
				},
				"id": map[string]interface{}{
					"type":        "string",
					"description": "Memory ID (required for update/delete)",
				},
			},
			"required": []string{"action"},
		},
		Handler: func(ctx context.Context, params map[string]interface{}) (string, error) {
			return handleUpdateMemory(manager, params)
		},
	}
}

// createListMemoriesTool creates the list_memories tool.
func createListMemoriesTool(manager *Manager) *ToolDefinition {
	return &ToolDefinition{
		Name:        "list_memories",
		Description: "List all stored memories about this machine. Optionally filter by category.",
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"category": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"path", "service", "preference", "architect", "command", "credential", "other", ""},
					"description": "Optional. Filter by category. Leave empty to list all.",
				},
			},
		},
		Handler: func(ctx context.Context, params map[string]interface{}) (string, error) {
			return handleListMemories(manager, params)
		},
	}
}

// handleUpdateMemory handles the update_memory tool call.
func handleUpdateMemory(manager *Manager, params map[string]interface{}) (string, error) {
	var p UpdateMemoryParams
	data, err := json.Marshal(params)
	if err != nil {
		return "", fmt.Errorf("failed to marshal params: %w", err)
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return "", fmt.Errorf("failed to parse params: %w", err)
	}

	switch p.Action {
	case "create":
		if p.Title == "" || p.Content == "" {
			return "", fmt.Errorf("title and content are required for create action")
		}

		entry := Entry{
			Title:      p.Title,
			Content:    p.Content,
			Category:   ParseCategory(p.Category),
			Tags:       p.Tags,
			Source:     SourceManual,
			Importance: ParseImportance(p.Importance),
			Confidence: 1.0,
		}

		if err := manager.Add(entry); err != nil {
			return "", fmt.Errorf("failed to create memory: %w", err)
		}

		return fmt.Sprintf("✅ Memory created: \"%s\"", p.Title), nil

	case "update":
		if p.ID == "" {
			return "", fmt.Errorf("id is required for update action")
		}

		existing, err := manager.Get(p.ID)
		if err != nil {
			return "", fmt.Errorf("memory not found: %s", p.ID)
		}

		// Update fields if provided
		if p.Title != "" {
			existing.Title = p.Title
		}
		if p.Content != "" {
			existing.Content = p.Content
		}
		if p.Category != "" {
			existing.Category = ParseCategory(p.Category)
		}
		if len(p.Tags) > 0 {
			existing.Tags = p.Tags
		}
		if p.Importance != "" {
			existing.Importance = ParseImportance(p.Importance)
		}

		if err := manager.Update(p.ID, *existing); err != nil {
			return "", fmt.Errorf("failed to update memory: %w", err)
		}

		return fmt.Sprintf("✅ Memory updated: \"%s\"", existing.Title), nil

	case "delete":
		if p.ID == "" {
			return "", fmt.Errorf("id is required for delete action")
		}

		// Get title before deletion for confirmation message
		existing, _ := manager.Get(p.ID)
		title := p.ID
		if existing != nil {
			title = existing.Title
		}

		if err := manager.Delete(p.ID); err != nil {
			return "", fmt.Errorf("failed to delete memory: %w", err)
		}

		return fmt.Sprintf("✅ Memory deleted: \"%s\"", title), nil

	default:
		return "", fmt.Errorf("invalid action: %s (must be create, update, or delete)", p.Action)
	}
}

// handleListMemories handles the list_memories tool call.
func handleListMemories(manager *Manager, params map[string]interface{}) (string, error) {
	var p ListMemoriesParams
	data, err := json.Marshal(params)
	if err != nil {
		return "", fmt.Errorf("failed to marshal params: %w", err)
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return "", fmt.Errorf("failed to parse params: %w", err)
	}

	var memories []Entry
	if p.Category != "" && IsValidCategory(p.Category) {
		memories = manager.GetByCategory(Category(p.Category))
	} else {
		memories = manager.List()
	}

	if len(memories) == 0 {
		if p.Category != "" {
			return fmt.Sprintf("No memories found in category '%s'.", p.Category), nil
		}
		return "No memories stored yet.", nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("📝 Stored Memories (%d total)\n\n", len(memories)))

	for i, mem := range memories {
		impTag := "normal"
		if mem.Importance == ImportanceCore {
			impTag = "★core"
		}
		sb.WriteString(fmt.Sprintf("%d. [%s][%s] **%s**\n", i+1, mem.Category, impTag, mem.Title))
		sb.WriteString(fmt.Sprintf("   %s\n", mem.Content))
		sb.WriteString(fmt.Sprintf("   ID: %s\n", mem.ID))
		if len(mem.Tags) > 0 {
			sb.WriteString(fmt.Sprintf("   Tags: %s\n", strings.Join(mem.Tags, ", ")))
		}
		sb.WriteString("\n")
	}

	return sb.String(), nil
}
