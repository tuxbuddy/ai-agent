package prompt

import (
	"strings"
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/memory"
)

// TestWriteMemorySection_WithMemoryLoader tests that memory is injected into system prompt.
func TestWriteMemorySection_WithMemoryLoader(t *testing.T) {
	cfg := memory.DefaultConfig()
	cfg.StoragePath = t.TempDir() + "/memory.json"

	mgr, err := memory.NewManager(cfg)
	if err != nil {
		t.Fatalf("failed to create memory manager: %v", err)
	}

	// Add etcd service memory (simulating session 1)
	mgr.Add(memory.Entry{
		Title:      "etcd服务",
		Content:    "本机运行 etcd v3.5.9，端口 2379，配置文件 /etc/etcd/etcd.conf",
		Category:   memory.CategoryService,
		Tags:       []string{"etcd", "service", "2379"},
		Source:     memory.SourceManual,
		Confidence: 0.95,
	})

	loader := memory.NewLoader(mgr)

	builder := NewBuilder(nil, nil, nil)
	builder.SetMemoryLoader(loader)

	// Test: write memory section with etcd-related user message
	var sb strings.Builder
	builder.writeMemorySection(&sb, "etcd 的配置文件在哪？")

	result := sb.String()
	if result == "" {
		t.Fatal("writeMemorySection returned empty for etcd query — memory NOT injected!")
	}

	if !strings.Contains(result, "## Machine Memory") {
		t.Error("should contain '## Machine Memory' header")
	}
	if !strings.Contains(result, "etcd") {
		t.Error("should contain etcd memory content")
	}
	if !strings.Contains(result, "/etc/etcd/etcd.conf") {
		t.Error("should contain etcd config path")
	}
	if !strings.Contains(result, "Memory Guidelines") {
		t.Error("should contain Memory Guidelines section to guide LLM")
	}
	if !strings.Contains(result, "update_memory") {
		t.Error("should reference update_memory tool in guidelines")
	}
}

// TestWriteMemorySection_WithoutMemoryLoader ensures no crash when loader is nil.
func TestWriteMemorySection_WithoutMemoryLoader(t *testing.T) {
	builder := NewBuilder(nil, nil, nil)

	var sb strings.Builder
	builder.writeMemorySection(&sb, "some message")

	if sb.String() != "" {
		t.Error("should return empty when no memory loader")
	}
}

// TestWriteMemorySection_EmptyStore_StillShowsGuidelines verifies that even with no stored memories,
// the Memory Guidelines section is still written so the LLM knows how to use update_memory.
func TestWriteMemorySection_EmptyStore_StillShowsGuidelines(t *testing.T) {
	cfg := memory.DefaultConfig()
	cfg.StoragePath = t.TempDir() + "/memory.json"

	mgr, _ := memory.NewManager(cfg)
	// No memories added — store is empty

	loader := memory.NewLoader(mgr)
	builder := NewBuilder(nil, nil, nil)
	builder.SetMemoryLoader(loader)

	var sb strings.Builder
	builder.writeMemorySection(&sb, "hello")

	result := sb.String()
	if !strings.Contains(result, "## Machine Memory") {
		t.Error("should contain Machine Memory header even with empty store")
	}
	if !strings.Contains(result, "Memory Guidelines") {
		t.Error("should contain Memory Guidelines even with empty store")
	}
	if !strings.Contains(result, "update_memory") {
		t.Error("should reference update_memory tool")
	}
	if !strings.Contains(result, "Proactively save memories") {
		t.Error("should instruct LLM to proactively save memories")
	}
}

// TestWriteMemorySection_EmptyMessage loads all memories.
func TestWriteMemorySection_EmptyMessage(t *testing.T) {
	cfg := memory.DefaultConfig()
	cfg.StoragePath = t.TempDir() + "/memory.json"

	mgr, _ := memory.NewManager(cfg)
	mgr.Add(memory.Entry{
		Title: "Redis端口", Content: "Redis 6379", Category: memory.CategoryService,
		Tags: []string{"redis"}, Source: memory.SourceManual, Confidence: 0.9,
	})

	loader := memory.NewLoader(mgr)
	builder := NewBuilder(nil, nil, nil)
	builder.SetMemoryLoader(loader)

	var sb strings.Builder
	builder.writeMemorySection(&sb, "")

	result := sb.String()
	if result == "" {
		t.Fatal("empty message should load ALL memories via LoadAll")
	}
	if !strings.Contains(result, "Redis") {
		t.Error("should contain Redis memory when loading all")
	}
}

// TestBuildWithContext_IncludesMemory verifies the full prompt includes memory.
func TestBuildWithContext_IncludesMemory(t *testing.T) {
	cfg := memory.DefaultConfig()
	cfg.StoragePath = t.TempDir() + "/memory.json"

	mgr, _ := memory.NewManager(cfg)
	mgr.Add(memory.Entry{
		Title: "etcd服务", Content: "etcd on port 2379", Category: memory.CategoryService,
		Tags: []string{"etcd"}, Source: memory.SourceManual, Confidence: 0.9,
	})

	loader := memory.NewLoader(mgr)
	builder := NewBuilder(nil, nil, nil)
	builder.SetMemoryLoader(loader)

	// BuildWithContext should include memory in the full prompt
	prompt, err := builder.BuildWithContext("etcd 怎么配置")
	if err != nil {
		t.Fatalf("BuildWithContext failed: %v", err)
	}

	if !strings.Contains(prompt, "Machine Memory") {
		t.Error("full prompt should contain Machine Memory section")
	}
	if !strings.Contains(prompt, "etcd") {
		t.Error("full prompt should contain etcd memory")
	}
}

// TestBuildWithContext_NoMemory verifies prompt works without memory.
func TestBuildWithContext_NoMemory(t *testing.T) {
	builder := NewBuilder(nil, nil, nil)

	prompt, err := builder.BuildWithContext("hello")
	if err != nil {
		t.Fatalf("BuildWithContext failed: %v", err)
	}

	if strings.Contains(prompt, "Machine Memory") {
		t.Error("prompt without loader should NOT contain Machine Memory section")
	}
	// Should still have core sections
	if !strings.Contains(prompt, "Smart Operations Assistant") {
		t.Error("prompt should still have role description")
	}
}

// TestSimulateSessionScenario simulates the complete 2-session scenario:
// Session 1: memory saved → Session 2: prompt builder loads memory for new query
func TestSimulateSessionScenario(t *testing.T) {
	tmpDir := t.TempDir()
	storagePath := tmpDir + "/memory.json"

	// === SESSION 1 ===
	cfg1 := memory.DefaultConfig()
	cfg1.StoragePath = storagePath

	mgr1, _ := memory.NewManager(cfg1)
	mgr1.Add(memory.Entry{
		Title:      "etcd服务信息",
		Content:    "本机运行 etcd v3.5.9，数据目录 /var/lib/etcd，配置 /etc/etcd/etcd.conf",
		Category:   memory.CategoryService,
		Tags:       []string{"etcd", "service", "config"},
		Source:     memory.SourceManual,
		Confidence: 0.95,
	})
	// Session 1 ends — memory is on disk

	// === SESSION 2 ===
	cfg2 := memory.DefaultConfig()
	cfg2.StoragePath = storagePath

	// New manager loads from disk (simulates fresh agent start)
	mgr2, err := memory.NewManager(cfg2)
	if err != nil {
		t.Fatalf("Session 2: failed to create manager: %v", err)
	}

	loader2 := memory.NewLoader(mgr2)
	builder2 := NewBuilder(nil, nil, nil)
	builder2.SetMemoryLoader(loader2)

	// User asks about etcd config in session 2
	prompt, err := builder2.BuildWithContext("etcd 的配置文件怎么改")
	if err != nil {
		t.Fatalf("Session 2: BuildWithContext failed: %v", err)
	}

	// CRITICAL: The prompt should now contain the etcd memory from session 1
	if !strings.Contains(prompt, "Machine Memory") {
		t.Fatal("Session 2 prompt MISSING Machine Memory section — this is the reported bug!")
	}
	if !strings.Contains(prompt, "etcd") {
		t.Fatal("Session 2 prompt MISSING etcd memory — memory not loaded across sessions!")
	}
	if !strings.Contains(prompt, "/etc/etcd/etcd.conf") {
		t.Error("Session 2 prompt should include etcd config path from memory")
	}

	t.Log("SUCCESS: Memory from session 1 correctly loaded into session 2 system prompt")
}
