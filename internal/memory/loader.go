package memory

import (
	"fmt"
	"sort"
	"strings"
)

// Loader handles loading relevant memories into context.
type Loader struct {
	manager *Manager
}

// NewLoader creates a new memory loader.
func NewLoader(manager *Manager) *Loader {
	return &Loader{manager: manager}
}

// LoadContext loads relevant memories for a given user message.
// Core memories are ALWAYS loaded. Normal memories are loaded based on relevance.
// Returns formatted memory context for injection into system prompt.
func (l *Loader) LoadContext(userMessage string, limit int) string {
	if l.manager == nil || l.manager.Count() == 0 {
		return ""
	}

	if limit <= 0 {
		limit = l.manager.config.MaxContextMemories
	}

	// 1. Always load ALL core memories
	coreMemories := l.manager.GetByImportance(ImportanceCore)

	// 2. Load relevant normal memories based on user message
	categories := l.analyzeMessageCategories(userMessage)
	normalMemories := l.manager.GetRelevant(userMessage, categories, limit)

	// Combine: core first, then relevant normal
	var allMemories []Entry
	allMemories = append(allMemories, coreMemories...)
	allMemories = append(allMemories, normalMemories...)

	if len(allMemories) == 0 {
		return ""
	}

	// Format with core/normal distinction
	return l.formatMemoriesWithImportance(coreMemories, normalMemories)
}

// LoadAll loads all memories formatted for context.
func (l *Loader) LoadAll() string {
	if l.manager == nil {
		return ""
	}

	memories := l.manager.List()
	if len(memories) == 0 {
		return ""
	}

	return l.formatMemoriesForContext(memories)
}

// LoadByCategory loads memories of specific categories.
func (l *Loader) LoadByCategory(categories []Category) string {
	if l.manager == nil {
		return ""
	}

	var memories []Entry
	for _, cat := range categories {
		memories = append(memories, l.manager.GetByCategory(cat)...)
	}

	if len(memories) == 0 {
		return ""
	}

	return l.formatMemoriesForContext(memories)
}

// analyzeMessageCategories analyzes a user message to determine relevant categories.
func (l *Loader) analyzeMessageCategories(message string) []Category {
	messageLower := strings.ToLower(message)
	var categories []Category

	// Path-related keywords
	pathKeywords := []string{
		"日志", "log", "配置", "config", "目录", "directory", "路径", "path",
		"文件", "file", "位置", "location", "在哪", "where",
	}
	for _, kw := range pathKeywords {
		if strings.Contains(messageLower, kw) {
			categories = append(categories, CategoryPath)
			break
		}
	}

	// Service-related keywords
	serviceKeywords := []string{
		"服务", "service", "端口", "port", "进程", "process", "状态", "status",
		"运行", "running", "启动", "start", "停止", "stop", "重启", "restart",
		"nginx", "mysql", "redis", "docker", "kubernetes", "k8s", "tomcat",
		"apache", "postgresql", "mongodb", "elasticsearch", "kafka", "rabbitmq",
	}
	for _, kw := range serviceKeywords {
		if strings.Contains(messageLower, kw) {
			categories = append(categories, CategoryService)
			break
		}
	}

	// Architecture-related keywords
	architectKeywords := []string{
		"架构", "architecture", "集群", "cluster", "节点", "node", "拓扑", "topology",
		"负载", "load", "均衡", "balance", "主从", "master", "slave", "副本", "replica",
		"机器", "machine", "角色", "role",
	}
	for _, kw := range architectKeywords {
		if strings.Contains(messageLower, kw) {
			categories = append(categories, CategoryArchitect)
			break
		}
	}

	// Command-related keywords
	commandKeywords := []string{
		"命令", "command", "脚本", "script", "怎么", "how", "执行", "execute",
		"运行", "run", "操作", "operation",
	}
	for _, kw := range commandKeywords {
		if strings.Contains(messageLower, kw) {
			categories = append(categories, CategoryCommand)
			break
		}
	}

	// Preference-related keywords
	preferenceKeywords := []string{
		"偏好", "preference", "习惯", "habit", "常用", "common", "默认", "default",
		"编辑器", "editor", "工具", "tool",
	}
	for _, kw := range preferenceKeywords {
		if strings.Contains(messageLower, kw) {
			categories = append(categories, CategoryPreference)
			break
		}
	}

	// If no specific category matched, return nil to search all
	return categories
}

// formatMemoriesForContext formats memories into a readable context string.
func (l *Loader) formatMemoriesForContext(memories []Entry) string {
	if len(memories) == 0 {
		return ""
	}

	// Group by category
	grouped := make(map[Category][]Entry)
	for _, mem := range memories {
		grouped[mem.Category] = append(grouped[mem.Category], mem)
	}

	var sb strings.Builder

	// Category display order and names
	categoryOrder := []Category{
		CategoryPath,
		CategoryService,
		CategoryArchitect,
		CategoryCommand,
		CategoryPreference,
		CategoryCredential,
		CategoryOther,
	}

	categoryNames := map[Category]string{
		CategoryPath:       "路径信息",
		CategoryService:    "服务信息",
		CategoryArchitect:  "架构信息",
		CategoryCommand:    "常用命令",
		CategoryPreference: "用户偏好",
		CategoryCredential: "凭证位置",
		CategoryOther:      "其他信息",
	}

	for _, cat := range categoryOrder {
		entries, ok := grouped[cat]
		if !ok || len(entries) == 0 {
			continue
		}

		// Sort entries by access count (most accessed first)
		sort.Slice(entries, func(i, j int) bool {
			return entries[i].AccessCount > entries[j].AccessCount
		})

		sb.WriteString(fmt.Sprintf("### %s\n", categoryNames[cat]))
		for _, entry := range entries {
			sb.WriteString(fmt.Sprintf("- **%s**: %s\n", entry.Title, entry.Content))
		}
		sb.WriteString("\n")
	}

	return sb.String()
}

// formatMemoriesWithImportance formats core and normal memories separately.
func (l *Loader) formatMemoriesWithImportance(coreMemories, normalMemories []Entry) string {
	var sb strings.Builder

	if len(coreMemories) > 0 {
		sb.WriteString("### Core Context (always relevant)\n")
		for _, entry := range coreMemories {
			sb.WriteString(fmt.Sprintf("- **%s**: %s\n", entry.Title, entry.Content))
		}
		sb.WriteString("\n")
	}

	if len(normalMemories) > 0 {
		sb.WriteString("### Related Memories\n")
		// Group normal memories by category
		grouped := make(map[Category][]Entry)
		for _, mem := range normalMemories {
			grouped[mem.Category] = append(grouped[mem.Category], mem)
		}

		categoryNames := map[Category]string{
			CategoryPath:       "路径信息",
			CategoryService:    "服务信息",
			CategoryArchitect:  "架构信息",
			CategoryCommand:    "常用命令",
			CategoryPreference: "用户偏好",
			CategoryCredential: "凭证位置",
			CategoryOther:      "其他信息",
		}

		categoryOrder := []Category{
			CategoryPath, CategoryService, CategoryArchitect,
			CategoryCommand, CategoryPreference, CategoryCredential, CategoryOther,
		}

		for _, cat := range categoryOrder {
			entries, ok := grouped[cat]
			if !ok || len(entries) == 0 {
				continue
			}
			sb.WriteString(fmt.Sprintf("#### %s\n", categoryNames[cat]))
			for _, entry := range entries {
				sb.WriteString(fmt.Sprintf("- **%s**: %s\n", entry.Title, entry.Content))
			}
		}
		sb.WriteString("\n")
	}

	return sb.String()
}

// GetMemorySummary returns a brief summary of stored memories.
func (l *Loader) GetMemorySummary() string {
	if l.manager == nil {
		return "No memory manager configured."
	}

	memories := l.manager.List()
	if len(memories) == 0 {
		return "No memories stored."
	}

	// Count by category
	counts := make(map[Category]int)
	coreCount := 0
	for _, mem := range memories {
		counts[mem.Category]++
		if mem.Importance == ImportanceCore {
			coreCount++
		}
	}

	var parts []string
	categoryNames := map[Category]string{
		CategoryPath:       "路径",
		CategoryService:    "服务",
		CategoryArchitect:  "架构",
		CategoryCommand:    "命令",
		CategoryPreference: "偏好",
		CategoryCredential: "凭证",
		CategoryOther:      "其他",
	}

	for cat, count := range counts {
		if name, ok := categoryNames[cat]; ok {
			parts = append(parts, fmt.Sprintf("%s:%d", name, count))
		}
	}

	return fmt.Sprintf("已存储 %d 条记忆 (核心:%d, %s)", len(memories), coreCount, strings.Join(parts, ", "))
}

// FormatMemoryList formats all memories as a list for display.
func (l *Loader) FormatMemoryList(categoryFilter string) string {
	if l.manager == nil {
		return "No memory manager configured."
	}

	var memories []Entry
	if categoryFilter != "" && IsValidCategory(categoryFilter) {
		memories = l.manager.GetByCategory(Category(categoryFilter))
	} else {
		memories = l.manager.List()
	}

	if len(memories) == 0 {
		if categoryFilter != "" {
			return fmt.Sprintf("No memories in category '%s'.", categoryFilter)
		}
		return "No memories stored."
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
		sb.WriteString(fmt.Sprintf("   ID: %s | Tags: %s | Accessed: %d times\n\n",
			mem.ID, strings.Join(mem.Tags, ", "), mem.AccessCount))
	}

	return sb.String()
}

// FormatMemoryDetail formats a single memory with full details.
func (l *Loader) FormatMemoryDetail(id string) string {
	if l.manager == nil {
		return "No memory manager configured."
	}

	entry, err := l.manager.Get(id)
	if err != nil {
		return fmt.Sprintf("Memory not found: %s", id)
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("📝 Memory: %s\n\n", entry.Title))
	sb.WriteString(fmt.Sprintf("ID: %s\n", entry.ID))
	sb.WriteString(fmt.Sprintf("Category: %s\n", entry.Category))
	sb.WriteString(fmt.Sprintf("Importance: %s\n", entry.Importance))
	sb.WriteString(fmt.Sprintf("Content: %s\n", entry.Content))
	sb.WriteString(fmt.Sprintf("Tags: %s\n", strings.Join(entry.Tags, ", ")))
	sb.WriteString(fmt.Sprintf("Source: %s\n", entry.Source))
	sb.WriteString(fmt.Sprintf("Confidence: %.2f\n", entry.Confidence))
	sb.WriteString(fmt.Sprintf("Created: %s\n", entry.CreatedAt.Format("2006-01-02 15:04:05")))
	sb.WriteString(fmt.Sprintf("Updated: %s\n", entry.UpdatedAt.Format("2006-01-02 15:04:05")))
	sb.WriteString(fmt.Sprintf("Access Count: %d\n", entry.AccessCount))
	if !entry.LastAccess.IsZero() {
		sb.WriteString(fmt.Sprintf("Last Access: %s\n", entry.LastAccess.Format("2006-01-02 15:04:05")))
	}

	return sb.String()
}
