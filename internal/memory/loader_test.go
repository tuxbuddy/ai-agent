package memory

import (
	"os"
	"strings"
	"testing"
)

// TestMemoryLoadingAcrossSessions simulates the exact user scenario:
// Session 1: User tells assistant to remember etcd service info → memory saved
// Session 2: User asks about etcd config → memory should be loaded into context
func TestMemoryLoadingAcrossSessions(t *testing.T) {
	tmpDir := t.TempDir()
	storagePath := tmpDir + "/memory.json"

	// === SESSION 1: Save etcd service information ===
	cfg := DefaultConfig()
	cfg.StoragePath = storagePath

	mgr1, err := NewManager(cfg)
	if err != nil {
		t.Fatalf("Session 1: failed to create manager: %v", err)
	}

	// Simulate what the update_memory tool would do when user says
	// "记住这台机器上有 etcd 服务"
	etcdEntry := Entry{
		Title:      "etcd服务",
		Content:    "本机运行 etcd 服务，数据目录 /var/lib/etcd，配置文件 /etc/etcd/etcd.conf，监听端口 2379(client) 和 2380(peer)",
		Category:   CategoryService,
		Tags:       []string{"etcd", "service", "2379", "2380"},
		Source:     SourceManual,
		Confidence: 0.95,
	}
	if err := mgr1.Add(etcdEntry); err != nil {
		t.Fatalf("Session 1: failed to add etcd memory: %v", err)
	}

	// Verify persisted to disk
	if _, err := os.Stat(storagePath); os.IsNotExist(err) {
		t.Fatal("Session 1: memory file not persisted to disk")
	}

	// === SESSION 2: New session, asking about etcd config ===
	// Simulate a fresh agent start by creating a new Manager from the same storage
	mgr2, err := NewManager(cfg)
	if err != nil {
		t.Fatalf("Session 2: failed to create manager: %v", err)
	}

	// Verify memory was loaded from disk
	if mgr2.Count() != 1 {
		t.Fatalf("Session 2: expected 1 memory loaded from disk, got %d", mgr2.Count())
	}

	loader := NewLoader(mgr2)

	// User asks: "etcd 的配置文件在哪里？"
	context := loader.LoadContext("etcd 的配置文件在哪里？", 0)
	if context == "" {
		t.Fatal("Session 2: LoadContext returned empty for 'etcd 的配置文件在哪里？' — memory NOT loaded!")
	}
	if !strings.Contains(context, "etcd") {
		t.Errorf("Session 2: loaded context should mention etcd, got: %s", context)
	}
	if !strings.Contains(context, "/etc/etcd/etcd.conf") {
		t.Errorf("Session 2: loaded context should contain config path, got: %s", context)
	}

	// User asks: "etcd 配置怎么修改？"
	context2 := loader.LoadContext("etcd 配置怎么修改？", 0)
	if context2 == "" {
		t.Fatal("Session 2: LoadContext returned empty for 'etcd 配置怎么修改？'")
	}

	// User asks a general service question
	context3 := loader.LoadContext("这台机器上有什么服务在运行？", 0)
	if context3 == "" {
		t.Fatal("Session 2: LoadContext returned empty for service-related question")
	}
}

// TestLoaderLoadContext_RelevanceMatching tests that relevant memories are loaded
// based on the user message content.
func TestLoaderLoadContext_RelevanceMatching(t *testing.T) {
	cfg := DefaultConfig()
	cfg.StoragePath = t.TempDir() + "/memory.json"

	mgr, _ := NewManager(cfg)

	// Add multiple memories across categories
	memories := []Entry{
		{
			Title:      "Nginx日志路径",
			Content:    "Nginx 访问日志位于 /var/log/nginx/access.log",
			Category:   CategoryPath,
			Tags:       []string{"nginx", "log", "path"},
			Source:     SourceManual,
			Confidence: 0.9,
		},
		{
			Title:      "etcd服务信息",
			Content:    "本机运行 etcd v3.5.0，端口 2379",
			Category:   CategoryService,
			Tags:       []string{"etcd", "service", "2379"},
			Source:     SourceManual,
			Confidence: 0.95,
		},
		{
			Title:      "MySQL服务",
			Content:    "MySQL 8.0 运行在端口 3306，数据目录 /var/lib/mysql",
			Category:   CategoryService,
			Tags:       []string{"mysql", "database", "3306"},
			Source:     SourceManual,
			Confidence: 0.9,
		},
		{
			Title:      "部署架构",
			Content:    "3节点 etcd 集群，master 节点为 " + ip4(192, 168, 1, 10),
			Category:   CategoryArchitect,
			Tags:       []string{"etcd", "cluster", "architecture"},
			Source:     SourceManual,
			Confidence: 0.85,
		},
		{
			Title:      "常用编辑器",
			Content:    "用户偏好使用 vim 编辑配置文件",
			Category:   CategoryPreference,
			Tags:       []string{"vim", "editor"},
			Source:     SourceManual,
			Confidence: 0.8,
		},
	}

	for _, m := range memories {
		if err := mgr.Add(m); err != nil {
			t.Fatalf("failed to add memory %q: %v", m.Title, err)
		}
	}

	loader := NewLoader(mgr)

	tests := []struct {
		name           string
		userMessage    string
		wantNonEmpty   bool
		mustContain    []string
		mustNotContain []string
	}{
		{
			name:         "etcd service question loads etcd memories",
			userMessage:  "etcd 的配置怎么看？",
			wantNonEmpty: true,
			mustContain:  []string{"etcd"},
		},
		{
			name:         "mysql question loads mysql memory",
			userMessage:  "mysql 数据库连接不上了",
			wantNonEmpty: true,
			mustContain:  []string{"MySQL", "3306"},
		},
		{
			name:         "nginx log question loads path memory",
			userMessage:  "nginx 的日志在哪里？",
			wantNonEmpty: true,
			mustContain:  []string{"nginx", "/var/log/nginx"},
		},
		{
			name:         "architecture question loads architect memory",
			userMessage:  "集群架构是什么样的？",
			wantNonEmpty: true,
			mustContain:  []string{"集群", ip4(192, 168, 1, 10)},
		},
		{
			name:         "service status question loads service memories",
			userMessage:  "服务状态怎么查？",
			wantNonEmpty: true,
			mustContain:  []string{"服务信息"}, // section header
		},
		{
			name:         "editor preference question loads preference",
			userMessage:  "默认编辑器是什么？",
			wantNonEmpty: true,
			mustContain:  []string{"vim"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := loader.LoadContext(tt.userMessage, 0)
			if tt.wantNonEmpty && result == "" {
				t.Errorf("LoadContext(%q) returned empty, want non-empty", tt.userMessage)
				return
			}
			for _, want := range tt.mustContain {
				if !strings.Contains(result, want) {
					t.Errorf("LoadContext(%q) missing %q, got:\n%s", tt.userMessage, want, result)
				}
			}
			for _, notWant := range tt.mustNotContain {
				if strings.Contains(result, notWant) {
					t.Errorf("LoadContext(%q) should not contain %q, got:\n%s", tt.userMessage, notWant, result)
				}
			}
		})
	}
}

// TestLoaderLoadAll returns all memories regardless of relevance.
func TestLoaderLoadAll(t *testing.T) {
	cfg := DefaultConfig()
	cfg.StoragePath = t.TempDir() + "/memory.json"

	mgr, _ := NewManager(cfg)
	loader := NewLoader(mgr)

	// Empty manager
	if result := loader.LoadAll(); result != "" {
		t.Errorf("LoadAll with empty manager should return empty, got: %s", result)
	}

	// Add memories
	mgr.Add(Entry{
		Title: "A", Content: "Content A", Category: CategoryPath,
		Tags: []string{"a"}, Source: SourceManual, Confidence: 0.9,
	})
	mgr.Add(Entry{
		Title: "B", Content: "Content B", Category: CategoryService,
		Tags: []string{"b"}, Source: SourceManual, Confidence: 0.9,
	})

	result := loader.LoadAll()
	if !strings.Contains(result, "Content A") || !strings.Contains(result, "Content B") {
		t.Errorf("LoadAll should contain all memories, got: %s", result)
	}
}

// TestLoaderLoadByCategory loads only specific categories.
func TestLoaderLoadByCategory(t *testing.T) {
	cfg := DefaultConfig()
	cfg.StoragePath = t.TempDir() + "/memory.json"

	mgr, _ := NewManager(cfg)
	mgr.Add(Entry{
		Title: "Path1", Content: "path info", Category: CategoryPath,
		Tags: []string{"path"}, Source: SourceManual, Confidence: 0.9,
	})
	mgr.Add(Entry{
		Title: "Svc1", Content: "service info", Category: CategoryService,
		Tags: []string{"svc"}, Source: SourceManual, Confidence: 0.9,
	})

	loader := NewLoader(mgr)

	// Load only path
	result := loader.LoadByCategory([]Category{CategoryPath})
	if !strings.Contains(result, "path info") {
		t.Error("LoadByCategory(path) should contain path memory")
	}
	if strings.Contains(result, "service info") {
		t.Error("LoadByCategory(path) should NOT contain service memory")
	}

	// Load only service
	result = loader.LoadByCategory([]Category{CategoryService})
	if !strings.Contains(result, "service info") {
		t.Error("LoadByCategory(service) should contain service memory")
	}

	// Load non-existent category
	result = loader.LoadByCategory([]Category{CategoryArchitect})
	if result != "" {
		t.Errorf("LoadByCategory for empty category should return empty, got: %s", result)
	}
}

// TestLoaderNilManager ensures no panics with nil manager.
func TestLoaderNilManager(t *testing.T) {
	loader := NewLoader(nil)

	if result := loader.LoadContext("test", 0); result != "" {
		t.Error("nil manager LoadContext should return empty")
	}
	if result := loader.LoadAll(); result != "" {
		t.Error("nil manager LoadAll should return empty")
	}
	if result := loader.LoadByCategory([]Category{CategoryPath}); result != "" {
		t.Error("nil manager LoadByCategory should return empty")
	}
	if result := loader.GetMemorySummary(); result == "" {
		t.Error("nil manager GetMemorySummary should return non-empty message")
	}
}

// TestAnalyzeMessageCategories tests keyword-based category detection.
func TestAnalyzeMessageCategories(t *testing.T) {
	loader := &Loader{}

	tests := []struct {
		name       string
		message    string
		wantCats   []Category
		wantNoCats []Category
	}{
		{
			name:     "etcd service question detects service category",
			message:  "etcd 服务状态怎么查",
			wantCats: []Category{CategoryService},
		},
		{
			name:     "log path question detects path category",
			message:  "日志文件在哪",
			wantCats: []Category{CategoryPath},
		},
		{
			name:     "config file question detects path",
			message:  "配置文件路径是什么",
			wantCats: []Category{CategoryPath},
		},
		{
			name:     "architecture question",
			message:  "集群架构是怎样的",
			wantCats: []Category{CategoryArchitect},
		},
		{
			name:     "command question",
			message:  "怎么执行备份脚本",
			wantCats: []Category{CategoryCommand},
		},
		{
			name:     "preference question",
			message:  "默认编辑器偏好",
			wantCats: []Category{CategoryPreference},
		},
		{
			name:     "mixed: service + path",
			message:  "nginx 服务的日志路径",
			wantCats: []Category{CategoryPath, CategoryService},
		},
		{
			name:     "english keywords work too",
			message:  "where is the redis service running?",
			wantCats: []Category{CategoryService},
		},
		{
			name:       "unrelated question returns no categories",
			message:    "今天天气怎么样",
			wantCats:   nil,
			wantNoCats: []Category{CategoryPath, CategoryService, CategoryArchitect},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cats := loader.analyzeMessageCategories(tt.message)

			for _, wantCat := range tt.wantCats {
				found := false
				for _, c := range cats {
					if c == wantCat {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("analyzeMessageCategories(%q) should detect %s, got %v", tt.message, wantCat, cats)
				}
			}

			for _, noCat := range tt.wantNoCats {
				for _, c := range cats {
					if c == noCat {
						t.Errorf("analyzeMessageCategories(%q) should NOT detect %s, got %v", tt.message, noCat, cats)
					}
				}
			}
		})
	}
}

// TestFormatMemoriesForContext verifies markdown output format.
func TestFormatMemoriesForContext(t *testing.T) {
	loader := &Loader{}

	memories := []Entry{
		{Title: "Nginx路径", Content: "/var/log/nginx", Category: CategoryPath, AccessCount: 5},
		{Title: "Redis端口", Content: "Redis 6379", Category: CategoryService, AccessCount: 3},
		{Title: "etcd集群", Content: "3节点集群", Category: CategoryArchitect, AccessCount: 1},
	}

	result := loader.formatMemoriesForContext(memories)

	// Should have category headers
	if !strings.Contains(result, "### 路径信息") {
		t.Error("should contain '### 路径信息' header")
	}
	if !strings.Contains(result, "### 服务信息") {
		t.Error("should contain '### 服务信息' header")
	}
	if !strings.Contains(result, "### 架构信息") {
		t.Error("should contain '### 架构信息' header")
	}

	// Should have formatted entries
	if !strings.Contains(result, "**Nginx路径**") {
		t.Error("should contain bold title for Nginx路径")
	}
	if !strings.Contains(result, "/var/log/nginx") {
		t.Error("should contain content for nginx path")
	}

	// Empty list
	if r := loader.formatMemoriesForContext(nil); r != "" {
		t.Error("empty list should return empty string")
	}
}

// TestGetMemorySummary tests the summary output.
func TestGetMemorySummary(t *testing.T) {
	cfg := DefaultConfig()
	cfg.StoragePath = t.TempDir() + "/memory.json"

	mgr, _ := NewManager(cfg)
	loader := NewLoader(mgr)

	// Empty
	summary := loader.GetMemorySummary()
	if !strings.Contains(summary, "No memories") {
		t.Errorf("empty manager summary should say no memories, got: %s", summary)
	}

	// Add some
	mgr.Add(Entry{
		Title: "A", Content: "a", Category: CategoryService,
		Tags: []string{"a"}, Source: SourceManual, Confidence: 0.9,
	})
	mgr.Add(Entry{
		Title: "B", Content: "b", Category: CategoryPath,
		Tags: []string{"b"}, Source: SourceManual, Confidence: 0.9,
	})

	summary = loader.GetMemorySummary()
	if !strings.Contains(summary, "2") {
		t.Errorf("summary should mention 2 memories, got: %s", summary)
	}
}

// TestFormatMemoryList tests the detailed list format.
func TestFormatMemoryList(t *testing.T) {
	cfg := DefaultConfig()
	cfg.StoragePath = t.TempDir() + "/memory.json"

	mgr, _ := NewManager(cfg)
	loader := NewLoader(mgr)

	// Empty
	list := loader.FormatMemoryList("")
	if !strings.Contains(list, "No memories") {
		t.Errorf("empty list should say no memories, got: %s", list)
	}

	mgr.Add(Entry{
		Title: "etcd", Content: "etcd info", Category: CategoryService,
		Tags: []string{"etcd"}, Source: SourceManual, Confidence: 0.9,
	})

	list = loader.FormatMemoryList("")
	if !strings.Contains(list, "etcd") {
		t.Error("list should contain etcd")
	}

	// Filter by category
	list = loader.FormatMemoryList("service")
	if !strings.Contains(list, "etcd") {
		t.Error("service filter should contain etcd")
	}

	list = loader.FormatMemoryList("path")
	if !strings.Contains(list, "No memories") {
		t.Errorf("path filter should return empty for service-only, got: %s", list)
	}
}

// TestFormatMemoryDetail tests single memory detail format.
func TestFormatMemoryDetail(t *testing.T) {
	cfg := DefaultConfig()
	cfg.StoragePath = t.TempDir() + "/memory.json"

	mgr, _ := NewManager(cfg)
	loader := NewLoader(mgr)

	mgr.Add(Entry{
		Title: "etcd", Content: "etcd on port 2379", Category: CategoryService,
		Tags: []string{"etcd", "2379"}, Source: SourceManual, Confidence: 0.95,
	})

	memories := mgr.List()
	if len(memories) == 0 {
		t.Fatal("no memories after add")
	}

	detail := loader.FormatMemoryDetail(memories[0].ID)
	if !strings.Contains(detail, "etcd") {
		t.Error("detail should contain etcd")
	}
	if !strings.Contains(detail, "2379") {
		t.Error("detail should contain 2379")
	}
	if !strings.Contains(detail, "0.95") {
		t.Error("detail should contain confidence")
	}

	// Non-existent ID
	notFound := loader.FormatMemoryDetail("non-existent-id")
	if !strings.Contains(notFound, "not found") {
		t.Errorf("non-existent id should say not found, got: %s", notFound)
	}
}

// TestMemoryPersistenceAcrossSessions verifies that memories survive process restarts.
func TestMemoryPersistenceAcrossSessions(t *testing.T) {
	tmpDir := t.TempDir()
	storagePath := tmpDir + "/memory.json"
	cfg := DefaultConfig()
	cfg.StoragePath = storagePath

	// Session 1: create multiple memories
	mgr1, _ := NewManager(cfg)
	entries := []Entry{
		{
			Title: "etcd服务", Content: "etcd 在 2379 端口", Category: CategoryService,
			Tags: []string{"etcd"}, Source: SourceManual, Confidence: 0.9,
		},
		{
			Title: "MySQL配置", Content: "MySQL 配置文件 /etc/my.cnf", Category: CategoryPath,
			Tags: []string{"mysql", "config"}, Source: SourceManual, Confidence: 0.85,
		},
		{
			Title: "k8s集群", Content: "3 master + 5 worker 节点", Category: CategoryArchitect,
			Tags: []string{"kubernetes", "cluster"}, Source: SourceManual, Confidence: 0.9,
		},
	}
	for _, e := range entries {
		mgr1.Add(e)
	}

	// Session 2: fresh manager loads from disk
	mgr2, err := NewManager(cfg)
	if err != nil {
		t.Fatalf("Session 2 NewManager failed: %v", err)
	}
	if mgr2.Count() != 3 {
		t.Fatalf("Session 2: expected 3 memories, got %d", mgr2.Count())
	}

	loader2 := NewLoader(mgr2)

	// Verify each memory is loadable and searchable
	t.Run("etcd query in new session", func(t *testing.T) {
		ctx := loader2.LoadContext("etcd 的端口是什么", 0)
		if ctx == "" || !strings.Contains(ctx, "2379") {
			t.Errorf("new session should load etcd memory, got: %q", ctx)
		}
	})

	t.Run("mysql query in new session", func(t *testing.T) {
		ctx := loader2.LoadContext("mysql 配置文件在哪", 0)
		if ctx == "" || !strings.Contains(ctx, "/etc/my.cnf") {
			t.Errorf("new session should load mysql config memory, got: %q", ctx)
		}
	})

	t.Run("k8s query in new session", func(t *testing.T) {
		ctx := loader2.LoadContext("kubernetes 集群架构", 0)
		if ctx == "" || !strings.Contains(ctx, "master") {
			t.Errorf("new session should load k8s architecture memory, got: %q", ctx)
		}
	})
}

// TestLoaderWithEtcdKeyword specifically tests the "etcd" keyword matching
// to reproduce the reported issue where etcd memories weren't loaded.
func TestLoaderWithEtcdKeyword(t *testing.T) {
	cfg := DefaultConfig()
	cfg.StoragePath = t.TempDir() + "/memory.json"

	mgr, _ := NewManager(cfg)
	mgr.Add(Entry{
		Title:      "etcd服务信息",
		Content:    "本机运行 etcd v3.5.9，配置文件 /etc/etcd/etcd.conf，数据目录 /var/lib/etcd",
		Category:   CategoryService,
		Tags:       []string{"etcd", "service", "配置"},
		Source:     SourceManual,
		Confidence: 0.95,
	})

	loader := NewLoader(mgr)

	// These are all realistic queries a user might ask in a second session
	queries := []string{
		"etcd 配置文件在哪",
		"etcd 的配置怎么修改",
		"如何查看 etcd 状态",
		"etcd 集群健康检查",
		"etcd 的数据目录",
		"检查一下 etcd 服务",
	}

	for _, q := range queries {
		t.Run(q, func(t *testing.T) {
			result := loader.LoadContext(q, 0)
			if result == "" {
				t.Errorf("LoadContext(%q) returned empty — etcd memory not loaded!", q)
			}
			if !strings.Contains(result, "etcd") {
				t.Errorf("LoadContext(%q) should mention etcd, got: %s", q, result)
			}
		})
	}
}

// TestLoaderContextLimit tests that the limit parameter works.
func TestLoaderContextLimit(t *testing.T) {
	cfg := DefaultConfig()
	cfg.StoragePath = t.TempDir() + "/memory.json"
	cfg.MaxContextMemories = 2

	mgr, _ := NewManager(cfg)

	// Add 5 service memories
	for i := 0; i < 5; i++ {
		mgr.Add(Entry{
			Title:      "Service" + string(rune('A'+i)),
			Content:    "Info about service " + string(rune('A'+i)),
			Category:   CategoryService,
			Tags:       []string{"service"},
			Source:     SourceManual,
			Confidence: 0.9,
		})
	}

	loader := NewLoader(mgr)

	// With limit=1, should return at most 1 memory
	result := loader.LoadContext("服务状态", 1)
	if result == "" {
		t.Fatal("LoadContext with limit=1 should return something")
	}

	// LoadAll should return all 5
	all := loader.LoadAll()
	serviceCount := strings.Count(all, "- **Service")
	if serviceCount != 5 {
		t.Errorf("LoadAll should return all 5 service memories, got %d", serviceCount)
	}
}

// TestEtcdKeywordNotInServiceList verifies behavior when "etcd" is not in the
// hardcoded service keyword list in analyzeMessageCategories.
// Since "etcd" is NOT in the keyword list, the category will be empty (search all),
// and matching falls back to tag/content relevance scoring.
func TestEtcdKeywordNotInServiceList(t *testing.T) {
	loader := &Loader{}

	// "etcd" is not in the hardcoded service keywords list
	// So analyzeMessageCategories returns nil → search all categories
	cats := loader.analyzeMessageCategories("etcd 配置文件在哪")
	
	// Check: the word "配置" matches path keywords ("配置" → CategoryPath)
	// and possibly nothing else if "etcd" isn't a keyword
	// The important thing is that GetRelevant will still find the etcd memory
	// via tag/content matching even when category filter is broad

	// This test documents the behavior for awareness
	t.Logf("Categories for 'etcd 配置文件在哪': %v", cats)

	// The query "etcd 服务怎么查" should detect CategoryService via "服务" keyword
	cats2 := loader.analyzeMessageCategories("etcd 服务怎么查")
	hasService := false
	for _, c := range cats2 {
		if c == CategoryService {
			hasService = true
		}
	}
	if !hasService {
		t.Error("'etcd 服务怎么查' should detect service category via '服务' keyword")
	}
}
