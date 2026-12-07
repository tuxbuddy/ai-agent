package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/tuxbuddy/tuxai-agent/internal/platform"
	"github.com/tuxbuddy/tuxai-agent/pkg/logger"
)

const (
	storeVersion     = "1.0"
	defaultFileName  = "memory.json"
	filePermission   = 0600
	dirPermission    = 0755
)

// Module logger
var log *logger.Logger

func init() {
	log = logger.Default().WithModule("memory")
}

// SetLogger sets the logger for the memory package.
func SetLogger(l *logger.Logger) {
	log = l.WithModule("memory")
}

// Manager handles memory persistence and operations.
type Manager struct {
	mu          sync.RWMutex
	config      Config
	storagePath string
	store       *Store
	filter      *SensitiveFilter
}

// NewManager creates a new memory manager.
func NewManager(cfg Config) (*Manager, error) {
	m := &Manager{
		config: cfg,
		filter: NewSensitiveFilter(),
	}

	// Determine storage path
	if cfg.StoragePath != "" {
		m.storagePath = cfg.StoragePath
	} else {
		m.storagePath = getDefaultStoragePath()
	}

	// Ensure directory exists
	dir := filepath.Dir(m.storagePath)
	if err := os.MkdirAll(dir, dirPermission); err != nil {
		return nil, fmt.Errorf("failed to create memory directory: %w", err)
	}

	// Load existing store
	if err := m.Load(); err != nil {
		log.Warn("Failed to load memory store, creating new: %v", err)
		m.store = &Store{
			Version:   storeVersion,
			MachineID: getMachineID(),
			Memories:  []Entry{},
			UpdatedAt: time.Now(),
		}
	}

	log.Info("Memory manager initialized with %d memories", len(m.store.Memories))
	return m, nil
}

// getDefaultStoragePath returns the default storage path.
func getDefaultStoragePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join("/tmp", platform.ConfigDirName, defaultFileName)
	}
	return filepath.Join(home, "."+platform.ConfigDirName, defaultFileName)
}

// getMachineID generates a unique machine identifier.
func getMachineID() string {
	// Try to get machine-id from /etc/machine-id (Linux)
	if data, err := os.ReadFile("/etc/machine-id"); err == nil {
		return strings.TrimSpace(string(data))
	}

	// Fallback: generate from hostname + home directory
	hostname, _ := os.Hostname()
	home, _ := os.UserHomeDir()
	hash := sha256.Sum256([]byte(hostname + home))
	return hex.EncodeToString(hash[:8])
}

// Load loads the memory store from disk.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	data, err := os.ReadFile(m.storagePath)
	if err != nil {
		if os.IsNotExist(err) {
			m.store = &Store{
				Version:   storeVersion,
				MachineID: getMachineID(),
				Memories:  []Entry{},
				UpdatedAt: time.Now(),
			}
			return nil
		}
		return err
	}

	var store Store
	if err := json.Unmarshal(data, &store); err != nil {
		return fmt.Errorf("failed to parse memory store: %w", err)
	}

	m.store = &store
	return nil
}

// Save saves the memory store to disk.
func (m *Manager) Save() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.saveLocked()
}

// saveLocked saves without acquiring lock (caller must hold lock).
func (m *Manager) saveLocked() error {
	if m.store == nil {
		return nil
	}

	m.store.UpdatedAt = time.Now()

	data, err := json.MarshalIndent(m.store, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal memory store: %w", err)
	}

	if err := os.WriteFile(m.storagePath, data, filePermission); err != nil {
		return fmt.Errorf("failed to write memory store: %w", err)
	}

	log.Debug("Memory store saved with %d entries", len(m.store.Memories))
	return nil
}

// Add adds a new memory entry.
func (m *Manager) Add(entry Entry) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Check sensitive content
	if m.config.SensitiveFilter {
		if matches := m.filter.Check(entry.Content); len(matches) > 0 {
			if m.config.LogFilterAttempts {
				log.Warn("Blocked sensitive memory: %v in content", matches)
			}
			return fmt.Errorf("memory contains sensitive information: %v", matches)
		}
		if matches := m.filter.Check(entry.Title); len(matches) > 0 {
			if m.config.LogFilterAttempts {
				log.Warn("Blocked sensitive memory: %v in title", matches)
			}
			return fmt.Errorf("memory title contains sensitive information: %v", matches)
		}
	}

	// Generate ID if not provided
	if entry.ID == "" {
		entry.ID = generateID()
	}

	// Set timestamps
	now := time.Now()
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = now
	}
	entry.UpdatedAt = now

	// Set defaults
	if entry.Source == "" {
		entry.Source = SourceManual
	}
	if entry.Confidence == 0 {
		entry.Confidence = 1.0
	}
	if entry.Importance == "" {
		entry.Importance = ImportanceNormal
	}

	// Enforce core memory limit
	if entry.Importance == ImportanceCore {
		coreCount := 0
		for _, mem := range m.store.Memories {
			if mem.Importance == ImportanceCore {
				coreCount++
			}
		}
		if m.config.MaxCoreMemories > 0 && coreCount >= m.config.MaxCoreMemories {
			return fmt.Errorf("core memory limit reached (%d), please demote an existing core memory first", m.config.MaxCoreMemories)
		}
	}

	// Check for duplicates and merge
	for i, existing := range m.store.Memories {
		if m.isDuplicate(&existing, &entry) {
			// Update existing entry
			log.Info("Merging duplicate memory: %s", existing.ID)
			m.store.Memories[i] = m.mergeEntries(&existing, &entry)
			return m.saveLocked()
		}
	}

	// Check max limit
	if m.config.MaxMemories > 0 && len(m.store.Memories) >= m.config.MaxMemories {
		// Remove oldest, least accessed entry
		m.evictOldest()
	}

	m.store.Memories = append(m.store.Memories, entry)
	log.Info("Added new memory: %s - %s", entry.ID, entry.Title)

	return m.saveLocked()
}

// generateID generates a unique memory ID.
func generateID() string {
	return "mem_" + uuid.New().String()[:8]
}

// isDuplicate checks if two entries are duplicates.
func (m *Manager) isDuplicate(a, b *Entry) bool {
	// Same category and similar title
	if a.Category != b.Category {
		return false
	}
	
	// Normalize titles for comparison
	titleA := strings.ToLower(strings.TrimSpace(a.Title))
	titleB := strings.ToLower(strings.TrimSpace(b.Title))
	
	return titleA == titleB
}

// mergeEntries merges two memory entries.
func (m *Manager) mergeEntries(existing, new *Entry) Entry {
	merged := *existing
	merged.Content = new.Content
	merged.UpdatedAt = time.Now()
	merged.Confidence = new.Confidence

	// Preserve higher importance: if either is core, keep core —
	// but only if the existing entry is already core or the core quota allows it.
	if new.Importance == ImportanceCore || existing.Importance == ImportanceCore {
		if existing.Importance == ImportanceCore {
			// Already core, no quota change needed
			merged.Importance = ImportanceCore
		} else {
			// Upgrading to core — check quota first
			coreCount := 0
			for _, mem := range m.store.Memories {
				if mem.Importance == ImportanceCore {
					coreCount++
				}
			}
			if m.config.MaxCoreMemories > 0 && coreCount >= m.config.MaxCoreMemories {
				// Quota exceeded, keep existing importance level
				log.Warn("Cannot upgrade memory %s to core: core quota reached (%d)", existing.ID, m.config.MaxCoreMemories)
				merged.Importance = existing.Importance
			} else {
				merged.Importance = ImportanceCore
			}
		}
	} else if new.Importance != "" {
		merged.Importance = new.Importance
	}
	
	// Merge tags
	tagSet := make(map[string]bool)
	for _, t := range existing.Tags {
		tagSet[t] = true
	}
	for _, t := range new.Tags {
		tagSet[t] = true
	}
	merged.Tags = make([]string, 0, len(tagSet))
	for t := range tagSet {
		merged.Tags = append(merged.Tags, t)
	}
	sort.Strings(merged.Tags)
	
	return merged
}

// evictOldest removes the oldest, least accessed non-core entry.
func (m *Manager) evictOldest() {
	if len(m.store.Memories) == 0 {
		return
	}

	// Score = access_count * recency_factor
	// Lower score = more likely to be evicted
	// Core memories are never evicted
	type scored struct {
		index int
		score float64
	}

	now := time.Now()
	var candidates []scored

	for i, mem := range m.store.Memories {
		// Never evict core memories
		if mem.Importance == ImportanceCore {
			continue
		}

		// Days since last access (capped at 365)
		daysSinceAccess := now.Sub(mem.LastAccess).Hours() / 24
		if daysSinceAccess > 365 {
			daysSinceAccess = 365
		}
		
		// Recency factor: 1.0 for today, approaches 0 for old entries
		recencyFactor := 1.0 - (daysSinceAccess / 365.0)
		
		candidates = append(candidates, scored{
			index: i,
			score: float64(mem.AccessCount+1) * recencyFactor,
		})
	}

	if len(candidates) == 0 {
		// All memories are core, cannot evict
		log.Warn("Cannot evict: all memories are core importance")
		return
	}

	// Sort by score ascending (lowest first)
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].score < candidates[j].score
	})

	// Remove the lowest scored entry
	removeIdx := candidates[0].index
	removed := m.store.Memories[removeIdx]
	m.store.Memories = append(m.store.Memories[:removeIdx], m.store.Memories[removeIdx+1:]...)
	log.Info("Evicted memory due to limit: %s - %s", removed.ID, removed.Title)
}

// Update updates an existing memory entry.
func (m *Manager) Update(id string, entry Entry) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Check sensitive content
	if m.config.SensitiveFilter {
		if matches := m.filter.Check(entry.Content); len(matches) > 0 {
			return fmt.Errorf("memory contains sensitive information: %v", matches)
		}
	}

	for i, mem := range m.store.Memories {
		if mem.ID == id {
			entry.ID = id
			entry.CreatedAt = mem.CreatedAt
			entry.UpdatedAt = time.Now()
			entry.AccessCount = mem.AccessCount
			m.store.Memories[i] = entry
			log.Info("Updated memory: %s", id)
			return m.saveLocked()
		}
	}

	return fmt.Errorf("memory not found: %s", id)
}

// Delete removes a memory entry.
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	for i, mem := range m.store.Memories {
		if mem.ID == id {
			m.store.Memories = append(m.store.Memories[:i], m.store.Memories[i+1:]...)
			log.Info("Deleted memory: %s", id)
			return m.saveLocked()
		}
	}

	return fmt.Errorf("memory not found: %s", id)
}

// Get retrieves a memory entry by ID.
func (m *Manager) Get(id string) (*Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for i := range m.store.Memories {
		if m.store.Memories[i].ID == id {
			// Update access stats
			m.store.Memories[i].AccessCount++
			m.store.Memories[i].LastAccess = time.Now()
			entry := m.store.Memories[i]
			return &entry, nil
		}
	}

	return nil, fmt.Errorf("memory not found: %s", id)
}

// List returns all memory entries.
func (m *Manager) List() []Entry {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]Entry, len(m.store.Memories))
	copy(result, m.store.Memories)
	return result
}

// GetByCategory returns memories of a specific category.
func (m *Manager) GetByCategory(cat Category) []Entry {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var result []Entry
	for _, mem := range m.store.Memories {
		if mem.Category == cat {
			result = append(result, mem)
		}
	}
	return result
}

// GetByImportance returns memories of a specific importance level.
func (m *Manager) GetByImportance(imp Importance) []Entry {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var result []Entry
	for _, mem := range m.store.Memories {
		if mem.Importance == imp {
			result = append(result, mem)
		}
	}
	return result
}

// Search searches memories by query string.
func (m *Manager) Search(query string) []Entry {
	m.mu.RLock()
	defer m.mu.RUnlock()

	query = strings.ToLower(query)
	var result []Entry

	for _, mem := range m.store.Memories {
		// Search in title, content, and tags
		if strings.Contains(strings.ToLower(mem.Title), query) ||
			strings.Contains(strings.ToLower(mem.Content), query) {
			result = append(result, mem)
			continue
		}
		
		for _, tag := range mem.Tags {
			if strings.Contains(strings.ToLower(tag), query) {
				result = append(result, mem)
				break
			}
		}
	}

	return result
}

// GetRelevant returns non-core memories relevant to the given context.
// Core memories are excluded here — they are always loaded separately.
func (m *Manager) GetRelevant(context string, categories []Category, limit int) []Entry {
	m.mu.Lock()
	defer m.mu.Unlock()

	if limit <= 0 {
		limit = m.config.MaxContextMemories
	}

	type scored struct {
		entry Entry
		score float64
	}

	var candidates []scored
	contextLower := strings.ToLower(context)
	contextWords := strings.Fields(contextLower)

	for i := range m.store.Memories {
		mem := &m.store.Memories[i]

		// Skip core memories — they are always loaded separately
		if mem.Importance == ImportanceCore {
			continue
		}

		// Calculate relevance score
		score := 0.0

		// Tag matching — check both directions:
		// 1. Tag appears in the full context string (handles CJK text without spaces)
		// 2. Context word matches tag (handles space-separated languages)
		for _, tag := range mem.Tags {
			tagLower := strings.ToLower(tag)
			if len(tagLower) >= 2 && strings.Contains(contextLower, tagLower) {
				score += 2.0
			} else {
				for _, word := range contextWords {
					if strings.Contains(word, tagLower) || strings.Contains(tagLower, word) {
						score += 2.0
						break
					}
				}
			}
		}

		// Title matching — bidirectional: words in context match title, and
		// title substrings appear in context (for CJK)
		titleLower := strings.ToLower(mem.Title)
		for _, word := range contextWords {
			if len(word) > 2 && strings.Contains(titleLower, word) {
				score += 1.5
			}
		}
		// Reverse: check if title (or significant parts) appears in context
		if len(titleLower) >= 2 && strings.Contains(contextLower, titleLower) {
			score += 1.5
		}

		// Content matching — word-level
		contentLower := strings.ToLower(mem.Content)
		for _, word := range contextWords {
			if len(word) > 2 && strings.Contains(contentLower, word) {
				score += 1.0
			}
		}

		// Category match: memories in requested categories get a base relevance
		// score plus a multiplier, but non-matching categories are NOT excluded —
		// they can still be returned if tag/title/content matching is strong enough.
		if len(categories) > 0 {
			for _, cat := range categories {
				if mem.Category == cat {
					score += 1.0 // base score for category match
					score *= 1.5 // 50% bonus multiplier
					break
				}
			}
		}

		// Boost by confidence and access frequency
		score *= mem.Confidence
		score *= (1.0 + float64(mem.AccessCount)*0.1)

		if score > 0 {
			candidates = append(candidates, scored{entry: *mem, score: score})
		}
	}

	// Sort by score descending
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].score > candidates[j].score
	})

	// Take top N and update access stats
	result := make([]Entry, 0, limit)
	for i := 0; i < len(candidates) && i < limit; i++ {
		result = append(result, candidates[i].entry)
		
		// Update access stats in store
		for j := range m.store.Memories {
			if m.store.Memories[j].ID == candidates[i].entry.ID {
				m.store.Memories[j].AccessCount++
				m.store.Memories[j].LastAccess = time.Now()
				break
			}
		}
	}

	// Persist updated access stats to disk
	if len(result) > 0 {
		if err := m.saveLocked(); err != nil {
			log.Warn("Failed to persist access stats: %v", err)
		}
	}

	return result
}

// Clear removes all memories.
func (m *Manager) Clear() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.store.Memories = []Entry{}
	log.Info("Cleared all memories")
	return m.saveLocked()
}

// Count returns the number of memories.
func (m *Manager) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.store.Memories)
}

// Export exports memories as JSON.
func (m *Manager) Export() ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return json.MarshalIndent(m.store, "", "  ")
}

// Import imports memories from JSON.
func (m *Manager) Import(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var store Store
	if err := json.Unmarshal(data, &store); err != nil {
		return fmt.Errorf("failed to parse import data: %w", err)
	}

	// Validate and filter sensitive content
	var filtered []Entry
	for _, entry := range store.Memories {
		if m.config.SensitiveFilter {
			if matches := m.filter.Check(entry.Content); len(matches) > 0 {
				log.Warn("Skipping imported memory with sensitive content: %s", entry.ID)
				continue
			}
		}
		filtered = append(filtered, entry)
	}

	m.store.Memories = filtered
	m.store.UpdatedAt = time.Now()
	log.Info("Imported %d memories", len(filtered))

	return m.saveLocked()
}

// GetStoragePath returns the storage file path.
func (m *Manager) GetStoragePath() string {
	return m.storagePath
}

// Close saves and closes the memory manager.
func (m *Manager) Close() error {
	return m.Save()
}
