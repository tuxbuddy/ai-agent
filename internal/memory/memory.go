// Package memory provides persistent memory storage for machine-related information.
//
// pending-kernel-parity（issue #1）：goagent-kernel / goagent-runtime
// 目前不提供会话记忆层（条目存储/检索/提取/过滤/记忆工具）。本层为
// 本地差异化能力，kernel 出现对等机制前保持自研；收敛进展见
// docs/kernel-runtime-convergence.md 的映射表。
package memory

import (
	"time"
)

// Category represents the type of memory entry.
type Category string

const (
	CategoryPath       Category = "path"       // Path-related (logs, configs, working directories)
	CategoryService    Category = "service"    // Service information
	CategoryPreference Category = "preference" // User preferences
	CategoryArchitect  Category = "architect"  // Architecture information
	CategoryCommand    Category = "command"    // Common commands
	CategoryCredential Category = "credential" // Credential location (not content!)
	CategoryOther      Category = "other"      // Other
)

// Importance indicates how critical a memory is for context loading.
type Importance string

const (
	ImportanceCore   Importance = "core"   // Always loaded into system prompt
	ImportanceNormal Importance = "normal" // Loaded only when relevant (keyword match)
)

// Source indicates how the memory was created.
type Source string

const (
	SourceAuto   Source = "auto"   // Automatically extracted from conversation
	SourceManual Source = "manual" // Manually created by user or tool
)

// Entry represents a single memory item.
type Entry struct {
	ID          string     `json:"id"`           // Unique identifier (UUID)
	Title       string     `json:"title"`        // Short title
	Content     string     `json:"content"`      // Memory content
	Category    Category   `json:"category"`     // Category
	Tags        []string   `json:"tags"`         // Tags for retrieval
	Source      Source     `json:"source"`       // Source (auto/manual)
	Importance  Importance `json:"importance"`   // core: always loaded; normal: on-demand
	Confidence  float64    `json:"confidence"`   // Confidence score (0-1)
	CreatedAt   time.Time  `json:"created_at"`   // Creation time
	UpdatedAt   time.Time  `json:"updated_at"`   // Last update time
	AccessCount int        `json:"access_count"` // Access count
	LastAccess  time.Time  `json:"last_access"`  // Last access time
}

// Store represents the memory storage structure.
type Store struct {
	Version   string    `json:"version"`    // Storage version
	MachineID string    `json:"machine_id"` // Machine identifier
	Memories  []Entry   `json:"memories"`   // Memory entries
	UpdatedAt time.Time `json:"updated_at"` // Last update time
}

// Config holds memory configuration options.
type Config struct {
	Enabled             bool   `json:"enabled"`              // Enable memory feature
	StoragePath         string `json:"storage_path"`         // Custom storage path
	AutoExtract         bool   `json:"auto_extract"`         // Auto extract from conversation
	RequireConfirmation bool   `json:"require_confirmation"` // Require user confirmation
	MaxMemories         int    `json:"max_memories"`         // Maximum number of memories
	MaxCoreMemories     int    `json:"max_core_memories"`    // Maximum number of core memories
	MaxContextMemories  int    `json:"max_context_memories"` // Max normal memories to load in context
	SensitiveFilter     bool   `json:"sensitive_filter"`     // Enable sensitive info filtering
	LogFilterAttempts   bool   `json:"log_filter_attempts"`  // Log filtered sensitive attempts
}

// DefaultConfig returns the default memory configuration.
func DefaultConfig() Config {
	return Config{
		Enabled:             true,
		StoragePath:         "", // Use default
		AutoExtract:         true,
		RequireConfirmation: false,
		MaxMemories:         100,
		MaxCoreMemories:     15,
		MaxContextMemories:  10,
		SensitiveFilter:     true,
		LogFilterAttempts:   true,
	}
}

// ValidCategories returns all valid category values.
func ValidCategories() []Category {
	return []Category{
		CategoryPath,
		CategoryService,
		CategoryPreference,
		CategoryArchitect,
		CategoryCommand,
		CategoryCredential,
		CategoryOther,
	}
}

// IsValidCategory checks if a category string is valid.
func IsValidCategory(cat string) bool {
	for _, c := range ValidCategories() {
		if string(c) == cat {
			return true
		}
	}
	return false
}

// ParseCategory parses a string to Category, returns CategoryOther if invalid.
func ParseCategory(s string) Category {
	if IsValidCategory(s) {
		return Category(s)
	}
	return CategoryOther
}

// IsValidImportance checks if an importance string is valid.
func IsValidImportance(imp string) bool {
	return imp == string(ImportanceCore) || imp == string(ImportanceNormal)
}

// ParseImportance parses a string to Importance, returns ImportanceNormal if invalid.
func ParseImportance(s string) Importance {
	if IsValidImportance(s) {
		return Importance(s)
	}
	return ImportanceNormal
}
