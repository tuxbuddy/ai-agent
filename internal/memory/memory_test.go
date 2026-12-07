package memory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// ============================================================================
// Helper: create a temp Manager for testing
// ============================================================================

func newTestManager(t *testing.T) (*Manager, string) {
	t.Helper()
	tmpDir, err := os.MkdirTemp("", "memory_test_*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}

	cfg := DefaultConfig()
	cfg.StoragePath = filepath.Join(tmpDir, "memory.json")

	manager, err := NewManager(cfg)
	if err != nil {
		os.RemoveAll(tmpDir)
		t.Fatalf("Failed to create manager: %v", err)
	}

	return manager, tmpDir
}

// ============================================================================
// 1. Sensitive Filter Tests (正面 + 反面)
// ============================================================================

func TestSensitiveFilter_Check(t *testing.T) {
	filter := NewSensitiveFilter()

	tests := []struct {
		name     string
		content  string
		wantHit  bool
		wantRule string
	}{
		// ---- 反面用例：应该被拦截的敏感信息 ----

		// Password patterns
		{
			name:     "password assignment",
			content:  "password=secret123",
			wantHit:  true,
			wantRule: "password_assignment",
		},
		{
			name:     "passwd in config",
			content:  "db_passwd: mypassword",
			wantHit:  true,
			wantRule: "password_assignment",
		},
		{
			name:     "password in URL param",
			content:  "http://example.com?password=abc123",
			wantHit:  true,
			wantRule: "password_param",
		},
		{
			name:     "pwd assignment",
			content:  "pwd=abcdef123456",
			wantHit:  true,
			wantRule: "password_assignment",
		},

		// API Key patterns
		{
			name:     "api key",
			content:  "api_key=sk_live_abcdefghij1234567890",
			wantHit:  true,
			wantRule: "api_key",
		},
		{
			name:     "secret key",
			content:  "secret_key=abcdefghijklmnop1234",
			wantHit:  true,
			wantRule: "secret_key",
		},
		{
			name:     "access key assignment",
			content:  "access_key=ABCDEF1234567890ABCD",
			wantHit:  true,
			wantRule: "access_key",
		},
		{
			name:     "AWS access key",
			content:  "AKIAIOSFODNN7EXAMPLE",
			wantHit:  true,
			wantRule: "aws_access_key",
		},
		{
			name:     "AWS secret access key",
			content:  "aws_secret_access_key=wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
			wantHit:  true,
			wantRule: "aws_secret_key",
		},
		{
			name:     "GCP API key",
			content:  "AIzaSyA1234567890abcdefghij_klmnopqrstuv",
			wantHit:  true,
			wantRule: "gcp_api_key",
		},

		// Token patterns
		{
			name:     "JWT token",
			content:  "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIiwibmFtZSI6IkpvaG4gRG9lIiwiaWF0IjoxNTE2MjM5MDIyfQ.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c",
			wantHit:  true,
			wantRule: "jwt_token",
		},
		{
			name:     "GitHub token (ghp)",
			content:  "ghp_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx",
			wantHit:  true,
			wantRule: "github_token",
		},
		{
			name:     "GitHub PAT classic",
			content:  "github_pat_1234567890abcdefghijkl",
			wantHit:  true,
			wantRule: "github_classic_token",
		},
		{
			name:     "bearer token in header",
			content:  "Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9abc",
			wantHit:  true,
			wantRule: "bearer_token",
		},
		{
			name:     "auth_token assignment",
			content:  "auth_token=abcdefghijklmnopqrstuvwxyz",
			wantHit:  true,
			wantRule: "auth_token",
		},

		// Database connections
		{
			name:     "MySQL connection",
			content:  "mysql://user:password@localhost:3306/db",
			wantHit:  true,
			wantRule: "mysql_connection",
		},
		{
			name:     "PostgreSQL connection",
			content:  "postgresql://admin:s3cret@db.example.com:5432/mydb",
			wantHit:  true,
			wantRule: "postgres_connection",
		},
		{
			name:     "MongoDB connection",
			content:  "mongodb://root:hunter2@mongo.internal:27017/admin",
			wantHit:  true,
			wantRule: "mongodb_connection",
		},
		{
			name:     "MongoDB SRV connection",
			content:  "mongodb+srv://admin:password@cluster0.example.com/test",
			wantHit:  true,
			wantRule: "mongodb_connection",
		},
		{
			name:     "Redis connection",
			content:  "redis://:myRedisP@ss@redis.example.com:6379/0",
			wantHit:  true,
			wantRule: "redis_connection",
		},

		// Private key
		{
			name:    "RSA private key header",
			content: "-----BEGIN RSA PRIVATE KEY-----",
			wantHit: true,
		},
		{
			name:    "EC private key header",
			content: "-----BEGIN EC PRIVATE KEY-----",
			wantHit: true,
		},
		{
			name:    "OPENSSH private key header",
			content: "-----BEGIN OPENSSH PRIVATE KEY-----",
			wantHit: true,
		},

		// Cloud provider
		{
			name:    "Azure connection string",
			content: "DefaultEndpointsProtocol=https;AccountName=myaccount;AccountKey=mykey123",
			wantHit: true,
		},

		// Generic credentials
		{
			name:     "credential assignment",
			content:  "credential=AbCdEfGh1234",
			wantHit:  true,
			wantRule: "credential_assignment",
		},
		{
			name:     "secret assignment",
			content:  "secret=mySuperSecret123",
			wantHit:  true,
			wantRule: "credential_assignment",
		},

		// JDBC password
		{
			name:     "JDBC with password",
			content:  "jdbc:mysql://localhost:3306/db?user=root&password=secret",
			wantHit:  true,
			wantRule: "password_param",
		},

		// ---- 正面用例：安全内容，不应该被拦截 ----
		{
			name:    "safe path",
			content: "/var/log/nginx/access.log",
			wantHit: false,
		},
		{
			name:    "safe service info",
			content: "MySQL 8.0 running on port 3306",
			wantHit: false,
		},
		{
			name:    "safe config without password",
			content: "database_host=localhost",
			wantHit: false,
		},
		{
			name:    "safe architecture info",
			content: "This machine is the primary node in a 3-node cluster",
			wantHit: false,
		},
		{
			name:    "safe command",
			content: "systemctl restart nginx",
			wantHit: false,
		},
		{
			name:    "safe directory listing",
			content: "Data directory is at /data/mysql/3306",
			wantHit: false,
		},
		{
			name:    "safe version info",
			content: "Redis version 6.2.7 on port 6379",
			wantHit: false,
		},
		{
			name:    "safe preference",
			content: "User prefers vim as editor",
			wantHit: false,
		},
		{
			name:    "safe hostname",
			content: "Hostname is web-server-01.example.com",
			wantHit: false,
		},
		{
			name:    "safe docker info",
			content: "Docker 24.0.5 with compose v2 installed",
			wantHit: false,
		},
		{
			name:    "safe cluster description",
			content: "Master node at " + ip4(10, 0, 0, 1) + ", slave nodes at " + ip4(10, 0, 0, 2) + " and " + ip4(10, 0, 0, 3),
			wantHit: false,
		},
		{
			name:    "safe cron job",
			content: "Backup runs at 2am via /etc/cron.d/daily-backup",
			wantHit: false,
		},
		{
			name:    "short harmless value",
			content: "password policy requires 12 characters minimum",
			wantHit: false,
		},
		{
			name:    "credential location only (no value)",
			content: "Credentials are stored in /etc/myapp/credentials.yaml",
			wantHit: false,
		},
		{
			name:    "safe config path",
			content: "Nginx config is at /etc/nginx/nginx.conf with 4 server blocks",
			wantHit: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			matches := filter.Check(tt.content)
			gotHit := len(matches) > 0

			if gotHit != tt.wantHit {
				t.Errorf("Check(%q) = %v, want %v (matches: %v)", tt.content, gotHit, tt.wantHit, matches)
			}

			if tt.wantHit && tt.wantRule != "" {
				found := false
				for _, m := range matches {
					if m == tt.wantRule {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("Expected rule %s in matches %v", tt.wantRule, matches)
				}
			}
		})
	}
}

func TestSensitiveFilter_CheckWithDetails(t *testing.T) {
	filter := NewSensitiveFilter()

	matches := filter.CheckWithDetails("password=secret123 and api_key=sk_live_1234567890123456")
	if len(matches) < 2 {
		t.Errorf("Expected at least 2 detailed matches, got %d", len(matches))
	}

	// Verify match structure
	for _, m := range matches {
		if m.RuleName == "" {
			t.Error("SensitiveMatch.RuleName should not be empty")
		}
		if m.Description == "" {
			t.Error("SensitiveMatch.Description should not be empty")
		}
		if m.Length <= 0 {
			t.Error("SensitiveMatch.Length should be positive")
		}
	}
}

func TestSensitiveFilter_Sanitize(t *testing.T) {
	filter := NewSensitiveFilter()

	tests := []struct {
		name          string
		input         string
		notContain    string // the sanitized result should NOT contain this original secret value
	}{
		{
			name:       "sanitize password",
			input:      "password=secretValue123",
			notContain: "secretValue123",
		},
		{
			name:       "sanitize api key",
			input:      "api_key=sk_live_1234567890123456",
			notContain: "sk_live_1234567890123456",
		},
		{
			name:       "safe content unchanged",
			input:      "/var/log/nginx/access.log",
			notContain: "", // nothing to redact
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := filter.Sanitize(tt.input)
			if tt.notContain != "" && strings.Contains(result, tt.notContain) {
				t.Errorf("Sanitize() result still contains original secret %q, result: %q", tt.notContain, result)
			}
			// Sanitized result should contain REDACTED if the original was sensitive
			if tt.notContain != "" && !strings.Contains(result, "[REDACTED]") {
				t.Errorf("Sanitize() should replace sensitive data with [REDACTED], got %q", result)
			}
		})
	}
}

func TestSensitiveFilter_AddRule(t *testing.T) {
	filter := NewSensitiveFilter()

	// Custom rule for an internal token format
	err := filter.AddRule("internal_token", `ITKN_[A-Za-z0-9]{32}`, "Internal token format")
	if err != nil {
		t.Fatalf("AddRule failed: %v", err)
	}

	// Test the custom rule triggers
	matches := filter.Check("token is ITKN_abcdefghijklmnopqrstuvwxyz123456")
	found := false
	for _, m := range matches {
		if m == "internal_token" {
			found = true
			break
		}
	}
	if !found {
		t.Error("Custom rule 'internal_token' should have matched")
	}

	// Invalid regex should return error
	err = filter.AddRule("bad", "[invalid(", "bad pattern")
	if err == nil {
		t.Error("Expected error for invalid regex pattern")
	}
}

func TestSensitiveFilter_GetRules(t *testing.T) {
	filter := NewSensitiveFilter()
	rules := filter.GetRules()

	if len(rules) == 0 {
		t.Fatal("Expected non-empty default rules")
	}

	// Verify all rules have required fields
	for _, r := range rules {
		if r.Name == "" {
			t.Error("Rule Name should not be empty")
		}
		if r.Pattern == "" {
			t.Error("Rule Pattern should not be empty")
		}
		if r.Description == "" {
			t.Error("Rule Description should not be empty")
		}
	}
}

// ============================================================================
// 2. Convenience helper function tests
// ============================================================================

func TestIsSensitiveContent(t *testing.T) {
	if !IsSensitiveContent("password=abc123") {
		t.Error("Should detect password")
	}
	if IsSensitiveContent("/var/log/nginx") {
		t.Error("Should not flag safe path")
	}
}

func TestContainsPassword(t *testing.T) {
	tests := []struct {
		content string
		want    bool
	}{
		{"password=secret123", true},
		{"db_passwd: mypass123", true},
		{"http://host?password=xxx", true},
		{"/var/log/syslog", false},
		{"database_host=localhost", false},
	}
	for _, tt := range tests {
		if got := ContainsPassword(tt.content); got != tt.want {
			t.Errorf("ContainsPassword(%q) = %v, want %v", tt.content, got, tt.want)
		}
	}
}

func TestContainsAPIKey(t *testing.T) {
	tests := []struct {
		content string
		want    bool
	}{
		{"api_key=sk_live_1234567890123456", true},
		{"secret_key=abcdefghijklmnop", true},
		{"AKIAIOSFODNN7EXAMPLE", true},
		{"AIzaSyA1234567890abcdefghij_klmnopqrstuv", true},
		{"MySQL 8.0 on port 3306", false},
	}
	for _, tt := range tests {
		if got := ContainsAPIKey(tt.content); got != tt.want {
			t.Errorf("ContainsAPIKey(%q) = %v, want %v", tt.content, got, tt.want)
		}
	}
}

func TestContainsToken(t *testing.T) {
	tests := []struct {
		content string
		want    bool
	}{
		{"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U", true},
		{"ghp_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx", true},
		{"Bearer some_very_long_auth_token_value1", true},
		{"/etc/nginx/nginx.conf", false},
	}
	for _, tt := range tests {
		if got := ContainsToken(tt.content); got != tt.want {
			t.Errorf("ContainsToken(%q) = %v, want %v", tt.content, got, tt.want)
		}
	}
}

func TestValidateMemoryContent(t *testing.T) {
	// Should pass for safe content
	if err := ValidateMemoryContent("Nginx logs at /var/log/nginx/"); err != nil {
		t.Errorf("Safe content should pass validation: %v", err)
	}

	// Should fail for sensitive content
	err := ValidateMemoryContent("password=hunter2")
	if err == nil {
		t.Error("Sensitive content should fail validation")
	}
	if _, ok := err.(*SensitiveContentError); !ok {
		t.Error("Expected *SensitiveContentError type")
	}
}

func TestSanitizeForLogging(t *testing.T) {
	// Should sanitize sensitive content
	result := SanitizeForLogging("password=secret123")
	if strings.Contains(result, "secret123") {
		t.Error("SanitizeForLogging should remove the secret value")
	}

	// Should truncate long content
	longContent := strings.Repeat("a", 600)
	result = SanitizeForLogging(longContent)
	if len(result) > 510 { // 500 + "..."
		t.Errorf("SanitizeForLogging should truncate, got length %d", len(result))
	}
}

// ============================================================================
// 3. Manager CRUD Tests
// ============================================================================

func TestMemoryManager_Add(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	// 正面：添加安全的记忆
	entry := Entry{
		Title:    "Nginx Log Location",
		Content:  "Nginx logs are at /var/log/nginx/",
		Category: CategoryPath,
		Tags:     []string{"nginx", "log"},
	}

	err := manager.Add(entry)
	if err != nil {
		t.Errorf("Failed to add valid memory: %v", err)
	}

	memories := manager.List()
	if len(memories) != 1 {
		t.Errorf("Expected 1 memory, got %d", len(memories))
	}

	// Verify auto-set fields
	if memories[0].ID == "" {
		t.Error("ID should be auto-generated")
	}
	if !strings.HasPrefix(memories[0].ID, "mem_") {
		t.Errorf("ID should start with 'mem_', got %s", memories[0].ID)
	}
	if memories[0].Source != SourceManual {
		t.Errorf("Default source should be manual, got %s", memories[0].Source)
	}
	if memories[0].Confidence != 1.0 {
		t.Errorf("Default confidence should be 1.0, got %f", memories[0].Confidence)
	}
	if memories[0].CreatedAt.IsZero() {
		t.Error("CreatedAt should be set")
	}

	// 反面：添加含密码的记忆应失败
	sensitiveEntry := Entry{
		Title:    "DB Password",
		Content:  "password=secret123",
		Category: CategoryOther,
	}
	err = manager.Add(sensitiveEntry)
	if err == nil {
		t.Error("Expected error when adding sensitive content, got nil")
	}

	// 反面：标题含敏感信息也应失败
	sensitiveTitle := Entry{
		Title:    "password=admin123",
		Content:  "Some safe content",
		Category: CategoryOther,
	}
	err = manager.Add(sensitiveTitle)
	if err == nil {
		t.Error("Expected error when title contains sensitive info")
	}

	// 验证敏感记忆没有被添加
	memories = manager.List()
	if len(memories) != 1 {
		t.Errorf("Expected 1 memory after rejected adds, got %d", len(memories))
	}
}

func TestMemoryManager_Add_AllSafeCategories(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	// 正面：所有分类的安全记忆都应该能保存
	safeEntries := []Entry{
		{Title: "Log Path", Content: "Application logs at /var/log/app/", Category: CategoryPath, Tags: []string{"log"}},
		{Title: "MySQL Service", Content: "MySQL 8.0 running on port 3306", Category: CategoryService, Tags: []string{"mysql"}},
		{Title: "Vim Preference", Content: "User prefers vim with line numbers", Category: CategoryPreference, Tags: []string{"editor"}},
		{Title: "Cluster Architecture", Content: "3-node cluster with HAProxy", Category: CategoryArchitect, Tags: []string{"cluster"}},
		{Title: "Deploy Command", Content: "cd /opt/app && ./deploy.sh", Category: CategoryCommand, Tags: []string{"deploy"}},
		{Title: "Cred Location", Content: "Credentials stored in /etc/app/creds.yaml", Category: CategoryCredential, Tags: []string{"creds"}},
		{Title: "OS Info", Content: "Ubuntu 22.04 LTS", Category: CategoryOther, Tags: []string{"os"}},
	}

	for _, entry := range safeEntries {
		if err := manager.Add(entry); err != nil {
			t.Errorf("Failed to add safe %s memory: %v", entry.Category, err)
		}
	}

	if manager.Count() != len(safeEntries) {
		t.Errorf("Expected %d memories, got %d", len(safeEntries), manager.Count())
	}
}

func TestMemoryManager_Add_AllSensitiveBlocked(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	// 反面：各类敏感信息都应该被拦截
	sensitiveEntries := []struct {
		name  string
		entry Entry
	}{
		{"password in content", Entry{Title: "DB Creds", Content: "password=root123", Category: CategoryOther}},
		{"api key in content", Entry{Title: "API Key", Content: "api_key=sk_live_abcdefghij1234567890", Category: CategoryOther}},
		{"jwt in content", Entry{Title: "Auth Token", Content: "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U", Category: CategoryOther}},
		{"mysql conn string", Entry{Title: "DB Connection", Content: "mysql://root:secret@db.example.com:3306/mydb", Category: CategoryOther}},
		{"private key", Entry{Title: "SSH Key", Content: "-----BEGIN RSA PRIVATE KEY-----", Category: CategoryOther}},
		{"github token", Entry{Title: "GH Token", Content: "ghp_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx", Category: CategoryOther}},
		{"aws key in content", Entry{Title: "AWS Key", Content: "AKIAIOSFODNN7EXAMPLE", Category: CategoryOther}},
		{"bearer token", Entry{Title: "Bearer", Content: "Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9abc", Category: CategoryOther}},
		{"azure connection", Entry{Title: "Azure", Content: "DefaultEndpointsProtocol=https;AccountName=myaccount;AccountKey=mykey123", Category: CategoryOther}},
		{"credential assignment", Entry{Title: "Cred", Content: "credential=MyS3cretVal0", Category: CategoryOther}},
	}

	for _, tc := range sensitiveEntries {
		t.Run(tc.name, func(t *testing.T) {
			err := manager.Add(tc.entry)
			if err == nil {
				t.Errorf("Should have blocked sensitive entry: %s", tc.name)
			}
		})
	}

	if manager.Count() != 0 {
		t.Errorf("No sensitive memories should be stored, got %d", manager.Count())
	}
}

func TestMemoryManager_Get(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	entry := Entry{
		Title:    "Test Entry",
		Content:  "Some test content",
		Category: CategoryOther,
		Tags:     []string{"test"},
	}
	if err := manager.Add(entry); err != nil {
		t.Fatalf("Add failed: %v", err)
	}

	memories := manager.List()
	id := memories[0].ID

	// Get should return the entry and increment access count
	got, err := manager.Get(id)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if got.Title != "Test Entry" {
		t.Errorf("Expected title 'Test Entry', got %q", got.Title)
	}
	if got.AccessCount != 1 {
		t.Errorf("AccessCount should be 1 after first Get, got %d", got.AccessCount)
	}

	// Get again should increment
	got2, _ := manager.Get(id)
	if got2.AccessCount != 2 {
		t.Errorf("AccessCount should be 2 after second Get, got %d", got2.AccessCount)
	}

	// Get non-existent should error
	_, err = manager.Get("mem_nonexist")
	if err == nil {
		t.Error("Expected error for non-existent memory")
	}
}

func TestMemoryManager_Update(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	entry := Entry{
		Title:    "Original Title",
		Content:  "Original content",
		Category: CategoryPath,
		Tags:     []string{"original"},
	}
	if err := manager.Add(entry); err != nil {
		t.Fatalf("Add failed: %v", err)
	}

	id := manager.List()[0].ID

	// 正面：更新为安全内容
	updated := Entry{
		Title:    "Updated Title",
		Content:  "Updated content at /var/log/new/",
		Category: CategoryPath,
		Tags:     []string{"updated"},
	}
	if err := manager.Update(id, updated); err != nil {
		t.Errorf("Update with safe content failed: %v", err)
	}

	got, _ := manager.Get(id)
	if got.Title != "Updated Title" {
		t.Errorf("Title not updated, got %q", got.Title)
	}
	if got.Content != "Updated content at /var/log/new/" {
		t.Errorf("Content not updated, got %q", got.Content)
	}

	// 反面：更新为敏感内容应失败
	sensitiveUpdate := Entry{
		Title:    "DB Info",
		Content:  "password=newSecret456",
		Category: CategoryOther,
	}
	err := manager.Update(id, sensitiveUpdate)
	if err == nil {
		t.Error("Update with sensitive content should fail")
	}

	// Verify content was not changed
	got2, _ := manager.Get(id)
	if got2.Content == "password=newSecret456" {
		t.Error("Sensitive content should not have been saved")
	}

	// 反面：更新不存在的ID应失败
	err = manager.Update("mem_nonexist", updated)
	if err == nil {
		t.Error("Update of non-existent memory should fail")
	}
}

func TestMemoryManager_Delete(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	entry := Entry{
		Title:    "To Be Deleted",
		Content:  "This will be removed",
		Category: CategoryOther,
	}
	if err := manager.Add(entry); err != nil {
		t.Fatalf("Add failed: %v", err)
	}

	id := manager.List()[0].ID

	// Delete should succeed
	if err := manager.Delete(id); err != nil {
		t.Errorf("Delete failed: %v", err)
	}
	if manager.Count() != 0 {
		t.Errorf("Expected 0 memories after delete, got %d", manager.Count())
	}

	// Delete non-existent should fail
	if err := manager.Delete("mem_nonexist"); err == nil {
		t.Error("Delete of non-existent memory should fail")
	}
}

func TestMemoryManager_Clear(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	// Add several entries
	for i := 0; i < 5; i++ {
		manager.Add(Entry{
			Title:    "Entry " + string(rune('A'+i)),
			Content:  "Content",
			Category: CategoryOther,
		})
	}

	if manager.Count() != 5 {
		t.Fatalf("Expected 5, got %d", manager.Count())
	}

	if err := manager.Clear(); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	if manager.Count() != 0 {
		t.Errorf("Expected 0 after clear, got %d", manager.Count())
	}
}

// ============================================================================
// 4. Search & Relevance Tests
// ============================================================================

func TestMemoryManager_Search(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	entries := []Entry{
		{Title: "Nginx Log Location", Content: "Nginx access logs at /var/log/nginx/", Category: CategoryPath, Tags: []string{"nginx", "log"}},
		{Title: "MySQL Config", Content: "MySQL config at /etc/mysql/my.cnf", Category: CategoryPath, Tags: []string{"mysql", "config"}},
		{Title: "Redis Service", Content: "Redis 6.2 running on port 6379", Category: CategoryService, Tags: []string{"redis"}},
	}
	for _, e := range entries {
		manager.Add(e)
	}

	// Search by title keyword
	results := manager.Search("nginx")
	if len(results) != 1 {
		t.Errorf("Expected 1 result for 'nginx', got %d", len(results))
	}

	// Search by content keyword
	results = manager.Search("mysql")
	if len(results) != 1 {
		t.Errorf("Expected 1 result for 'mysql', got %d", len(results))
	}

	// Search by tag
	results = manager.Search("redis")
	if len(results) != 1 {
		t.Errorf("Expected 1 result for 'redis' tag, got %d", len(results))
	}

	// Search with no match
	results = manager.Search("postgresql")
	if len(results) != 0 {
		t.Errorf("Expected 0 results for 'postgresql', got %d", len(results))
	}

	// Case-insensitive search
	results = manager.Search("NGINX")
	if len(results) != 1 {
		t.Errorf("Case-insensitive search should match 'NGINX', got %d results", len(results))
	}
}

func TestMemoryManager_GetRelevant(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	testMemories := []Entry{
		{Title: "Nginx Log Location", Content: "Nginx logs are at /var/log/nginx/", Category: CategoryPath, Tags: []string{"nginx", "log", "web"}},
		{Title: "MySQL Config", Content: "MySQL config at /etc/mysql/my.cnf", Category: CategoryPath, Tags: []string{"mysql", "database", "config"}},
		{Title: "Redis Service", Content: "Redis 6.2 running on port 6379", Category: CategoryService, Tags: []string{"redis", "cache"}},
	}

	for _, mem := range testMemories {
		if err := manager.Add(mem); err != nil {
			t.Fatalf("Failed to add memory: %v", err)
		}
	}

	// Relevance: "nginx log error" should rank nginx first
	relevant := manager.GetRelevant("nginx log error", nil, 10)
	if len(relevant) == 0 {
		t.Fatal("Expected to find nginx-related memory")
	}
	if relevant[0].Title != "Nginx Log Location" {
		t.Errorf("Expected nginx memory first, got %s", relevant[0].Title)
	}

	// Category filter
	pathMemories := manager.GetByCategory(CategoryPath)
	if len(pathMemories) != 2 {
		t.Errorf("Expected 2 path memories, got %d", len(pathMemories))
	}

	serviceMemories := manager.GetByCategory(CategoryService)
	if len(serviceMemories) != 1 {
		t.Errorf("Expected 1 service memory, got %d", len(serviceMemories))
	}

	// Relevance with category filter
	relevant = manager.GetRelevant("redis cache", []Category{CategoryService}, 10)
	if len(relevant) == 0 {
		t.Fatal("Expected to find redis service memory with category filter")
	}
	if relevant[0].Title != "Redis Service" {
		t.Errorf("Expected Redis Service, got %s", relevant[0].Title)
	}

	// No matches
	relevant = manager.GetRelevant("kubernetes pods", nil, 10)
	if len(relevant) != 0 {
		t.Errorf("Expected 0 results for unrelated query, got %d", len(relevant))
	}
}

func TestMemoryManager_GetByCategory(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	manager.Add(Entry{Title: "Path 1", Content: "/var/log", Category: CategoryPath})
	manager.Add(Entry{Title: "Path 2", Content: "/etc/conf", Category: CategoryPath})
	manager.Add(Entry{Title: "Service 1", Content: "nginx on 80", Category: CategoryService})

	paths := manager.GetByCategory(CategoryPath)
	if len(paths) != 2 {
		t.Errorf("Expected 2 path entries, got %d", len(paths))
	}

	services := manager.GetByCategory(CategoryService)
	if len(services) != 1 {
		t.Errorf("Expected 1 service entry, got %d", len(services))
	}

	empty := manager.GetByCategory(CategoryArchitect)
	if len(empty) != 0 {
		t.Errorf("Expected 0 architect entries, got %d", len(empty))
	}
}

// ============================================================================
// 5. Duplicate Merge Tests
// ============================================================================

func TestMemoryManager_DuplicateMerge(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	entry1 := Entry{
		Title:    "Nginx Location",
		Content:  "/var/log/nginx/",
		Category: CategoryPath,
		Tags:     []string{"nginx"},
	}
	if err := manager.Add(entry1); err != nil {
		t.Fatalf("Failed to add first memory: %v", err)
	}

	// Same title + category = duplicate, should merge
	entry2 := Entry{
		Title:    "Nginx Location",
		Content:  "/var/log/nginx/ (access.log and error.log)",
		Category: CategoryPath,
		Tags:     []string{"nginx", "log"},
	}
	if err := manager.Add(entry2); err != nil {
		t.Fatalf("Failed to add duplicate memory: %v", err)
	}

	memories := manager.List()
	if len(memories) != 1 {
		t.Errorf("Expected 1 memory after merge, got %d", len(memories))
	}

	if memories[0].Content != entry2.Content {
		t.Errorf("Expected content to be updated to %q, got %q", entry2.Content, memories[0].Content)
	}

	// Tags should be merged
	if len(memories[0].Tags) != 2 {
		t.Errorf("Expected 2 tags, got %d: %v", len(memories[0].Tags), memories[0].Tags)
	}
}

func TestMemoryManager_DuplicateMerge_CaseInsensitiveTitle(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	manager.Add(Entry{Title: "MySQL Config", Content: "old content", Category: CategoryPath})
	manager.Add(Entry{Title: "mysql config", Content: "new content", Category: CategoryPath})

	if manager.Count() != 1 {
		t.Errorf("Case-insensitive title should merge, got %d entries", manager.Count())
	}

	memories := manager.List()
	if memories[0].Content != "new content" {
		t.Errorf("Content should be updated on merge, got %q", memories[0].Content)
	}
}

func TestMemoryManager_DuplicateMerge_DifferentCategory(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	// Same title but different category = NOT duplicate
	manager.Add(Entry{Title: "MySQL", Content: "/etc/mysql/my.cnf", Category: CategoryPath})
	manager.Add(Entry{Title: "MySQL", Content: "MySQL 8.0 on port 3306", Category: CategoryService})

	if manager.Count() != 2 {
		t.Errorf("Different categories should not merge, expected 2, got %d", manager.Count())
	}
}

// ============================================================================
// 6. Eviction Tests
// ============================================================================

func TestMemoryManager_Eviction(t *testing.T) {
	tmpDir, _ := os.MkdirTemp("", "memory_test_*")
	defer os.RemoveAll(tmpDir)

	cfg := DefaultConfig()
	cfg.StoragePath = filepath.Join(tmpDir, "memory.json")
	cfg.MaxMemories = 3 // Small limit for testing

	manager, err := NewManager(cfg)
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	// Add 3 entries
	for i := 0; i < 3; i++ {
		manager.Add(Entry{
			Title:    "Entry " + string(rune('A'+i)),
			Content:  "Content " + string(rune('A'+i)),
			Category: CategoryOther,
		})
	}

	if manager.Count() != 3 {
		t.Fatalf("Expected 3, got %d", manager.Count())
	}

	// Access entry C to boost its score
	memories := manager.List()
	for _, m := range memories {
		if m.Title == "Entry C" {
			manager.Get(m.ID)
			manager.Get(m.ID)
		}
	}

	// Adding a 4th should trigger eviction
	manager.Add(Entry{
		Title:    "Entry D",
		Content:  "Content D",
		Category: CategoryOther,
	})

	if manager.Count() != 3 {
		t.Errorf("After eviction, expected 3, got %d", manager.Count())
	}

	// Verify the frequently accessed entry C survived
	found := false
	for _, m := range manager.List() {
		if m.Title == "Entry C" {
			found = true
			break
		}
	}
	if !found {
		t.Error("Frequently accessed 'Entry C' should survive eviction")
	}
}

// ============================================================================
// 7. Persistence Tests
// ============================================================================

func TestMemoryManager_Persistence(t *testing.T) {
	tmpDir, _ := os.MkdirTemp("", "memory_test_*")
	defer os.RemoveAll(tmpDir)

	storagePath := filepath.Join(tmpDir, "memory.json")
	cfg := DefaultConfig()
	cfg.StoragePath = storagePath

	// Create manager and add data
	manager1, err := NewManager(cfg)
	if err != nil {
		t.Fatalf("Failed to create manager1: %v", err)
	}

	manager1.Add(Entry{Title: "Persistent Entry", Content: "This should survive restart", Category: CategoryPath, Tags: []string{"persist"}})
	manager1.Close()

	// Verify file exists on disk
	if _, err := os.Stat(storagePath); os.IsNotExist(err) {
		t.Fatal("Storage file should exist after Save")
	}

	// Create a new manager pointing to same file
	manager2, err := NewManager(cfg)
	if err != nil {
		t.Fatalf("Failed to create manager2: %v", err)
	}

	if manager2.Count() != 1 {
		t.Errorf("Expected 1 memory after reload, got %d", manager2.Count())
	}

	memories := manager2.List()
	if memories[0].Title != "Persistent Entry" {
		t.Errorf("Expected 'Persistent Entry', got %q", memories[0].Title)
	}
	if memories[0].Content != "This should survive restart" {
		t.Errorf("Content mismatch after reload")
	}
}

func TestMemoryManager_PersistenceFilePermissions(t *testing.T) {
	tmpDir, _ := os.MkdirTemp("", "memory_test_*")
	defer os.RemoveAll(tmpDir)

	storagePath := filepath.Join(tmpDir, "memory.json")
	cfg := DefaultConfig()
	cfg.StoragePath = storagePath

	manager, _ := NewManager(cfg)
	manager.Add(Entry{Title: "Check Perms", Content: "data", Category: CategoryOther})

	info, err := os.Stat(storagePath)
	if err != nil {
		t.Fatalf("Stat failed: %v", err)
	}

	perm := info.Mode().Perm()
	if perm != 0600 {
		t.Errorf("File permissions should be 0600, got %o", perm)
	}
}

// ============================================================================
// 8. Export / Import Tests
// ============================================================================

func TestMemoryManager_ExportImport(t *testing.T) {
	manager1, tmpDir1 := newTestManager(t)
	defer os.RemoveAll(tmpDir1)

	// Add safe entries
	manager1.Add(Entry{Title: "Export Test 1", Content: "Safe content 1", Category: CategoryPath})
	manager1.Add(Entry{Title: "Export Test 2", Content: "Safe content 2", Category: CategoryService})

	// Export
	data, err := manager1.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}

	// Verify it's valid JSON
	var store Store
	if err := json.Unmarshal(data, &store); err != nil {
		t.Fatalf("Exported data is not valid JSON: %v", err)
	}
	if len(store.Memories) != 2 {
		t.Errorf("Exported store should have 2 memories, got %d", len(store.Memories))
	}

	// Import into a new manager
	manager2, tmpDir2 := newTestManager(t)
	defer os.RemoveAll(tmpDir2)

	if err := manager2.Import(data); err != nil {
		t.Fatalf("Import failed: %v", err)
	}
	if manager2.Count() != 2 {
		t.Errorf("Expected 2 after import, got %d", manager2.Count())
	}
}

func TestMemoryManager_ImportFiltersSensitive(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	// Build import data with one safe and one sensitive entry
	importStore := Store{
		Version: "1.0",
		Memories: []Entry{
			{ID: "mem_safe1", Title: "Safe", Content: "Safe content", Category: CategoryOther},
			{ID: "mem_bad1", Title: "Bad", Content: "password=hackme123", Category: CategoryOther},
		},
		UpdatedAt: time.Now(),
	}

	data, _ := json.Marshal(importStore)
	if err := manager.Import(data); err != nil {
		t.Fatalf("Import failed: %v", err)
	}

	// Only the safe entry should be imported
	if manager.Count() != 1 {
		t.Errorf("Expected 1 safe entry after filtered import, got %d", manager.Count())
	}

	memories := manager.List()
	if memories[0].Title != "Safe" {
		t.Errorf("Expected safe entry, got %q", memories[0].Title)
	}
}

func TestMemoryManager_ImportInvalidJSON(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	err := manager.Import([]byte("not json"))
	if err == nil {
		t.Error("Import of invalid JSON should fail")
	}
}

// ============================================================================
// 9. Disabled Sensitive Filter Config
// ============================================================================

func TestMemoryManager_SensitiveFilterDisabled(t *testing.T) {
	tmpDir, _ := os.MkdirTemp("", "memory_test_*")
	defer os.RemoveAll(tmpDir)

	cfg := DefaultConfig()
	cfg.StoragePath = filepath.Join(tmpDir, "memory.json")
	cfg.SensitiveFilter = false // Disable filter

	manager, err := NewManager(cfg)
	if err != nil {
		t.Fatalf("Failed to create manager: %v", err)
	}

	// With filter disabled, sensitive content should be allowed
	entry := Entry{
		Title:    "DB Creds",
		Content:  "password=secret123",
		Category: CategoryOther,
	}
	err = manager.Add(entry)
	if err != nil {
		t.Errorf("With filter disabled, should allow sensitive content: %v", err)
	}

	if manager.Count() != 1 {
		t.Errorf("Expected 1, got %d", manager.Count())
	}
}

// ============================================================================
// 10. Category & ParseCategory Tests
// ============================================================================

func TestParseCategory(t *testing.T) {
	tests := []struct {
		input    string
		expected Category
	}{
		{"path", CategoryPath},
		{"service", CategoryService},
		{"preference", CategoryPreference},
		{"architect", CategoryArchitect},
		{"command", CategoryCommand},
		{"credential", CategoryCredential},
		{"other", CategoryOther},
		{"invalid", CategoryOther},
		{"", CategoryOther},
		{"PATH", CategoryOther}, // case-sensitive
		{"Service", CategoryOther},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			result := ParseCategory(tt.input)
			if result != tt.expected {
				t.Errorf("ParseCategory(%q) = %v, want %v", tt.input, result, tt.expected)
			}
		})
	}
}

func TestIsValidCategory(t *testing.T) {
	for _, cat := range ValidCategories() {
		if !IsValidCategory(string(cat)) {
			t.Errorf("IsValidCategory(%q) should be true", cat)
		}
	}
	if IsValidCategory("unknown") {
		t.Error("'unknown' should not be a valid category")
	}
}

func TestValidCategories(t *testing.T) {
	cats := ValidCategories()
	if len(cats) != 7 {
		t.Errorf("Expected 7 categories, got %d", len(cats))
	}
}

// ============================================================================
// 11. Loader Tests
// ============================================================================

func TestLoader_LoadContext(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	manager.Add(Entry{Title: "Nginx Logs", Content: "/var/log/nginx/", Category: CategoryPath, Tags: []string{"nginx", "log"}})
	manager.Add(Entry{Title: "MySQL Service", Content: "MySQL 8.0 on port 3306", Category: CategoryService, Tags: []string{"mysql", "database"}})

	loader := NewLoader(manager)

	// Should find nginx-related memory
	ctx := loader.LoadContext("where are the nginx logs", 10)
	if !strings.Contains(ctx, "Nginx Logs") {
		t.Errorf("LoadContext should contain 'Nginx Logs', got: %q", ctx)
	}

	// Empty query for unrelated topic
	ctx = loader.LoadContext("what is kubernetes", 10)
	// Might or might not match; just ensure no panic
}

func TestLoader_LoadContext_EmptyManager(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	loader := NewLoader(manager)
	ctx := loader.LoadContext("anything", 10)
	if ctx != "" {
		t.Errorf("Empty manager should return empty context, got %q", ctx)
	}
}

func TestLoader_LoadContext_NilManager(t *testing.T) {
	loader := NewLoader(nil)
	ctx := loader.LoadContext("anything", 10)
	if ctx != "" {
		t.Errorf("Nil manager should return empty context, got %q", ctx)
	}
}

func TestLoader_LoadAll(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	manager.Add(Entry{Title: "Entry A", Content: "Content A", Category: CategoryPath})
	manager.Add(Entry{Title: "Entry B", Content: "Content B", Category: CategoryService})

	loader := NewLoader(manager)
	all := loader.LoadAll()

	if !strings.Contains(all, "Entry A") || !strings.Contains(all, "Entry B") {
		t.Errorf("LoadAll should contain all entries, got: %q", all)
	}
}

func TestLoader_LoadByCategory(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	manager.Add(Entry{Title: "Path Entry", Content: "/var/log", Category: CategoryPath})
	manager.Add(Entry{Title: "Service Entry", Content: "nginx on 80", Category: CategoryService})

	loader := NewLoader(manager)

	result := loader.LoadByCategory([]Category{CategoryPath})
	if !strings.Contains(result, "Path Entry") {
		t.Error("Should contain path entry")
	}
	if strings.Contains(result, "Service Entry") {
		t.Error("Should not contain service entry")
	}
}

func TestLoader_GetMemorySummary(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	loader := NewLoader(manager)

	// Empty
	summary := loader.GetMemorySummary()
	if !strings.Contains(summary, "No memories") {
		t.Errorf("Expected 'No memories' in empty summary, got %q", summary)
	}

	// With data
	manager.Add(Entry{Title: "A", Content: "a", Category: CategoryPath})
	manager.Add(Entry{Title: "B", Content: "b", Category: CategoryService})

	summary = loader.GetMemorySummary()
	if !strings.Contains(summary, "2") {
		t.Errorf("Summary should mention count 2, got %q", summary)
	}
}

func TestLoader_FormatMemoryList(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	manager.Add(Entry{Title: "Test Entry", Content: "content", Category: CategoryPath, Tags: []string{"test"}})

	loader := NewLoader(manager)

	list := loader.FormatMemoryList("")
	if !strings.Contains(list, "Test Entry") {
		t.Errorf("FormatMemoryList should contain entry, got %q", list)
	}

	// Filter by category
	list = loader.FormatMemoryList("service")
	if strings.Contains(list, "Test Entry") {
		t.Error("Filtering by 'service' should not show 'path' entries")
	}
}

func TestLoader_FormatMemoryDetail(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	manager.Add(Entry{Title: "Detailed Entry", Content: "detailed content", Category: CategoryPath, Tags: []string{"detail"}})
	id := manager.List()[0].ID

	loader := NewLoader(manager)

	detail := loader.FormatMemoryDetail(id)
	if !strings.Contains(detail, "Detailed Entry") {
		t.Error("Detail should contain the title")
	}
	if !strings.Contains(detail, "detailed content") {
		t.Error("Detail should contain the content")
	}

	// Non-existent
	detail = loader.FormatMemoryDetail("mem_nonexist")
	if !strings.Contains(detail, "not found") {
		t.Error("Non-existent memory should return 'not found'")
	}
}

func TestLoader_AnalyzeMessageCategories(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	loader := NewLoader(manager)

	tests := []struct {
		message  string
		wantCats []Category
	}{
		{"where is the log file", []Category{CategoryPath}},
		{"nginx service status", []Category{CategoryService}},
		{"cluster architecture", []Category{CategoryArchitect}},
		{"how to run the command", []Category{CategoryCommand}},
		{"default editor preference", []Category{CategoryPreference}},
		{"日志在哪", []Category{CategoryPath}},
		{"服务端口", []Category{CategoryService}},
		{"集群节点", []Category{CategoryArchitect}},
		{"unrelated conversation", nil},
	}

	for _, tt := range tests {
		t.Run(tt.message, func(t *testing.T) {
			got := loader.analyzeMessageCategories(tt.message)
			if len(tt.wantCats) == 0 {
				if len(got) != 0 {
					t.Errorf("Expected no categories for %q, got %v", tt.message, got)
				}
				return
			}
			for _, wantCat := range tt.wantCats {
				found := false
				for _, g := range got {
					if g == wantCat {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("Expected category %s for message %q, got %v", wantCat, tt.message, got)
				}
			}
		})
	}
}

// ============================================================================
// 12. Concurrency Tests
// ============================================================================

func TestMemoryManager_ConcurrentAccess(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	var wg sync.WaitGroup
	errors := make(chan error, 100)

	// Concurrent adds
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			entry := Entry{
				Title:    "Concurrent " + string(rune('A'+idx%26)),
				Content:  "Content from goroutine",
				Category: CategoryOther,
			}
			if err := manager.Add(entry); err != nil {
				errors <- err
			}
		}(i)
	}

	// Concurrent reads
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = manager.List()
			_ = manager.Search("concurrent")
			_ = manager.GetRelevant("concurrent content", nil, 5)
		}()
	}

	wg.Wait()
	close(errors)

	for err := range errors {
		t.Errorf("Concurrent operation failed: %v", err)
	}

	// Should have some entries (exact count depends on merge behavior)
	if manager.Count() == 0 {
		t.Error("Expected some entries after concurrent adds")
	}
}

// ============================================================================
// 13. Tool Handler Tests
// ============================================================================

func TestToolHandler_UpdateMemory_Create(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	// 正面：创建安全记忆
	params := map[string]interface{}{
		"action":   "create",
		"title":    "Nginx Location",
		"content":  "Nginx logs at /var/log/nginx/",
		"category": "path",
		"tags":     []interface{}{"nginx", "log"},
	}

	result, err := handleUpdateMemory(manager, params)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if !strings.Contains(result, "created") {
		t.Errorf("Expected 'created' in result, got %q", result)
	}
	if manager.Count() != 1 {
		t.Errorf("Expected 1 memory, got %d", manager.Count())
	}
}

func TestToolHandler_UpdateMemory_CreateSensitive(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	// 反面：创建含敏感信息的记忆
	params := map[string]interface{}{
		"action":   "create",
		"title":    "DB Password",
		"content":  "password=mysecret123",
		"category": "other",
	}

	_, err := handleUpdateMemory(manager, params)
	if err == nil {
		t.Error("Should fail for sensitive content")
	}
	if manager.Count() != 0 {
		t.Error("Sensitive memory should not be stored")
	}
}

func TestToolHandler_UpdateMemory_CreateMissingFields(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	// Missing title
	params := map[string]interface{}{
		"action":  "create",
		"content": "some content",
	}
	_, err := handleUpdateMemory(manager, params)
	if err == nil {
		t.Error("Should fail with missing title")
	}

	// Missing content
	params = map[string]interface{}{
		"action": "create",
		"title":  "some title",
	}
	_, err = handleUpdateMemory(manager, params)
	if err == nil {
		t.Error("Should fail with missing content")
	}
}

func TestToolHandler_UpdateMemory_Update(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	// First create
	manager.Add(Entry{Title: "Original", Content: "original content", Category: CategoryPath})
	id := manager.List()[0].ID

	// Update
	params := map[string]interface{}{
		"action":  "update",
		"id":      id,
		"content": "updated content at /new/path",
	}

	result, err := handleUpdateMemory(manager, params)
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if !strings.Contains(result, "updated") {
		t.Errorf("Expected 'updated' in result, got %q", result)
	}
}

func TestToolHandler_UpdateMemory_Delete(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	manager.Add(Entry{Title: "To Delete", Content: "will be removed", Category: CategoryOther})
	id := manager.List()[0].ID

	params := map[string]interface{}{
		"action": "delete",
		"id":     id,
	}

	result, err := handleUpdateMemory(manager, params)
	if err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if !strings.Contains(result, "deleted") {
		t.Errorf("Expected 'deleted' in result, got %q", result)
	}
	if manager.Count() != 0 {
		t.Error("Memory should be deleted")
	}
}

func TestToolHandler_UpdateMemory_InvalidAction(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	params := map[string]interface{}{
		"action": "invalid_action",
	}
	_, err := handleUpdateMemory(manager, params)
	if err == nil {
		t.Error("Invalid action should return error")
	}
}

func TestToolHandler_ListMemories(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	// Empty list
	result, err := handleListMemories(manager, map[string]interface{}{})
	if err != nil {
		t.Fatalf("ListMemories failed: %v", err)
	}
	if !strings.Contains(result, "No memories") {
		t.Errorf("Expected 'No memories' for empty list, got %q", result)
	}

	// Add entries
	manager.Add(Entry{Title: "Path Entry", Content: "/var/log", Category: CategoryPath, Tags: []string{"log"}})
	manager.Add(Entry{Title: "Service Entry", Content: "nginx on 80", Category: CategoryService})

	// List all
	result, err = handleListMemories(manager, map[string]interface{}{})
	if err != nil {
		t.Fatalf("ListMemories failed: %v", err)
	}
	if !strings.Contains(result, "Path Entry") || !strings.Contains(result, "Service Entry") {
		t.Errorf("Should list all entries, got %q", result)
	}

	// Filter by category
	result, err = handleListMemories(manager, map[string]interface{}{"category": "path"})
	if err != nil {
		t.Fatalf("ListMemories with filter failed: %v", err)
	}
	if !strings.Contains(result, "Path Entry") {
		t.Error("Should contain path entry")
	}
	if strings.Contains(result, "Service Entry") {
		t.Error("Should not contain service entry when filtering by path")
	}
}

// ============================================================================
// 14. Edge Cases
// ============================================================================

func TestMemoryManager_EmptyTitleAndContent(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	// Entry with empty content (valid, just no content)
	entry := Entry{
		Title:    "Empty Content",
		Content:  "",
		Category: CategoryOther,
	}
	// This should succeed (empty string is not sensitive)
	err := manager.Add(entry)
	if err != nil {
		t.Errorf("Empty content should be allowed: %v", err)
	}
}

func TestMemoryManager_SpecialCharactersInContent(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	entry := Entry{
		Title:    "Special Chars",
		Content:  `Path with spaces: /opt/my app/data; special: '"<>&`,
		Category: CategoryPath,
	}
	if err := manager.Add(entry); err != nil {
		t.Errorf("Special characters should be allowed: %v", err)
	}

	memories := manager.List()
	if memories[0].Content != entry.Content {
		t.Errorf("Content with special chars should be preserved exactly")
	}
}

func TestMemoryManager_VeryLongContent(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	longContent := strings.Repeat("This is a safe line of content. ", 100)
	entry := Entry{
		Title:    "Long Content",
		Content:  longContent,
		Category: CategoryOther,
	}

	if err := manager.Add(entry); err != nil {
		t.Errorf("Long content should be allowed: %v", err)
	}

	memories := manager.List()
	if memories[0].Content != longContent {
		t.Error("Long content should be preserved")
	}
}

func TestMemoryManager_UnicodeContent(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	entry := Entry{
		Title:    "中文标题",
		Content:  "Nginx 日志位于 /var/log/nginx/，包含 access.log 和 error.log",
		Category: CategoryPath,
		Tags:     []string{"日志", "nginx"},
	}

	if err := manager.Add(entry); err != nil {
		t.Errorf("Unicode content should be allowed: %v", err)
	}

	memories := manager.List()
	if memories[0].Title != "中文标题" {
		t.Error("Unicode title should be preserved")
	}
}

func TestMemoryManager_StoragePath(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	path := manager.GetStoragePath()
	if path == "" {
		t.Error("GetStoragePath should return non-empty path")
	}
	if !strings.HasSuffix(path, "memory.json") {
		t.Errorf("Storage path should end with memory.json, got %q", path)
	}
}

// ============================================================================
// 15. Comprehensive Positive Examples: What SHOULD be saved
// ============================================================================

func TestPositiveExamples_WhatShouldBeSaved(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	positiveExamples := []struct {
		name  string
		entry Entry
	}{
		// Path information
		{"log path", Entry{Title: "App Log Path", Content: "Application logs at /var/log/myapp/app.log", Category: CategoryPath}},
		{"config path", Entry{Title: "Nginx Config", Content: "/etc/nginx/nginx.conf with 4 server blocks", Category: CategoryPath}},
		{"data directory", Entry{Title: "MySQL Data Dir", Content: "MySQL data directory at /data/mysql/3306", Category: CategoryPath}},
		{"backup path", Entry{Title: "Backup Location", Content: "Backups stored at /mnt/backup/daily/", Category: CategoryPath}},
		{"working directory", Entry{Title: "Project Dir", Content: "Main project at /home/ops/webapp", Category: CategoryPath}},

		// Service information
		{"service version", Entry{Title: "MySQL Version", Content: "MySQL 8.0.32 Community Edition", Category: CategoryService}},
		{"service port", Entry{Title: "Redis Port", Content: "Redis 7.0 running on port 6380 (non-default)", Category: CategoryService}},
		{"docker info", Entry{Title: "Docker Setup", Content: "Docker 24.0.5 with compose v2, using overlay2 driver", Category: CategoryService}},
		{"k8s info", Entry{Title: "K8s Cluster", Content: "Kubernetes 1.28 with 5 worker nodes", Category: CategoryService}},
		{"nginx config", Entry{Title: "Nginx Workers", Content: "Nginx with worker_processes 8, keepalive_timeout 65", Category: CategoryService}},

		// Architecture information
		{"cluster role", Entry{Title: "Machine Role", Content: "This is the primary MySQL master in a 3-node replication cluster", Category: CategoryArchitect}},
		{"network info", Entry{Title: "Network Segment", Content: "Internal network " + ip4CIDR(10, 0, 0, 0, 24) + " for application tier", Category: CategoryArchitect}},
		{"lb info", Entry{Title: "Load Balancer", Content: "HAProxy frontend on port 443 distributing to 3 backend nodes", Category: CategoryArchitect}},

		// User preferences
		{"editor pref", Entry{Title: "Editor Choice", Content: "User prefers vim with custom config at ~/.vimrc", Category: CategoryPreference}},
		{"shell pref", Entry{Title: "Shell Setup", Content: "Uses zsh with oh-my-zsh, theme: powerlevel10k", Category: CategoryPreference}},
		{"output pref", Entry{Title: "Output Format", Content: "Prefers concise output with Chinese language", Category: CategoryPreference}},

		// Commands
		{"deploy cmd", Entry{Title: "Deploy Command", Content: "cd /opt/app && git pull && ./deploy.sh --env=prod", Category: CategoryCommand}},
		{"restart cmd", Entry{Title: "Restart Services", Content: "systemctl restart nginx && systemctl restart php-fpm", Category: CategoryCommand}},
		{"monitoring", Entry{Title: "Log Monitoring", Content: "tail -f /var/log/app/error.log | grep -i exception", Category: CategoryCommand}},

		// Credential locations (NOT actual credentials)
		{"cred location", Entry{Title: "SSL Certs Location", Content: "SSL certificates stored at /etc/letsencrypt/live/example.com/", Category: CategoryCredential}},
		{"vault info", Entry{Title: "Vault Address", Content: "HashiCorp Vault at https://vault.internal:8200", Category: CategoryCredential}},

		// Other useful info
		{"os info", Entry{Title: "OS Version", Content: "Ubuntu 22.04.3 LTS (Jammy Jellyfish), kernel 5.15", Category: CategoryOther}},
		{"cpu info", Entry{Title: "Hardware Specs", Content: "8 vCPUs, 16GB RAM, 200GB SSD", Category: CategoryOther}},
		{"cron schedule", Entry{Title: "Backup Schedule", Content: "Full backup at 2:00 AM daily, incremental every 6 hours", Category: CategoryOther}},
	}

	for _, tc := range positiveExamples {
		t.Run(tc.name, func(t *testing.T) {
			if err := manager.Add(tc.entry); err != nil {
				t.Errorf("Safe entry '%s' should be saved but got error: %v", tc.name, err)
			}
		})
	}

	t.Logf("Successfully saved %d positive examples", manager.Count())
}

// ============================================================================
// 16. Comprehensive Negative Examples: What SHOULD NOT be saved
// ============================================================================

func TestNegativeExamples_WhatShouldNotBeSaved(t *testing.T) {
	manager, tmpDir := newTestManager(t)
	defer os.RemoveAll(tmpDir)

	negativeExamples := []struct {
		name  string
		entry Entry
	}{
		// Passwords
		{"plaintext password", Entry{Title: "DB Access", Content: "MySQL root password=P@ssw0rd!123", Category: CategoryOther}},
		{"env password", Entry{Title: "Env Var", Content: "DB_PASSWORD=superSecret2024", Category: CategoryOther}},
		{"config passwd", Entry{Title: "App Config", Content: "app.db.passwd: hunter2", Category: CategoryOther}},
		{"url password", Entry{Title: "Admin URL", Content: "http://admin.example.com?password=admin123", Category: CategoryOther}},

		// API Keys & Secrets
		{"api key", Entry{Title: "Third Party API", Content: "api_key=sk_live_4eC39HqLyjWDarjtT1zdp7dc", Category: CategoryOther}},
		{"secret key", Entry{Title: "Signing Key", Content: "secret_key=wJalrXUtnFEMI1234567890", Category: CategoryOther}},
		{"client secret", Entry{Title: "OAuth Secret", Content: "client_secret=dGhpcyBpcyBhIHNlY3JldA==12345678", Category: CategoryOther}},

		// Tokens
		{"jwt token", Entry{Title: "API Token", Content: "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U", Category: CategoryOther}},
		{"bearer token", Entry{Title: "Auth Header", Content: "Authorization: Bearer abc123def456ghi789jklmnopqrst", Category: CategoryOther}},
		{"github token", Entry{Title: "GH Token", Content: "My GitHub token: ghp_1234567890abcdefghijklmnopqrstuvwxyz", Category: CategoryOther}},
		{"github pat", Entry{Title: "GH PAT", Content: "github_pat_1234567890abcdefghijkl", Category: CategoryOther}},

		// Database connection strings with credentials
		{"mysql conn", Entry{Title: "MySQL Conn", Content: "mysql://admin:p@ssword@db.prod.internal:3306/appdb", Category: CategoryOther}},
		{"postgres conn", Entry{Title: "PG Conn", Content: "postgresql://dbuser:secret123@pg.internal:5432/maindb", Category: CategoryOther}},
		{"mongodb conn", Entry{Title: "Mongo Conn", Content: "mongodb://admin:MongoPass@mongo.cluster.internal:27017/admin", Category: CategoryOther}},
		{"redis conn", Entry{Title: "Redis Conn", Content: "redis://:RedisS3cret@redis.internal:6379/0", Category: CategoryOther}},

		// Private keys
		{"rsa key", Entry{Title: "RSA Key", Content: "-----BEGIN RSA PRIVATE KEY-----\nMIIEpA...", Category: CategoryOther}},
		{"ec key", Entry{Title: "EC Key", Content: "-----BEGIN EC PRIVATE KEY-----\nMHQCAQ...", Category: CategoryOther}},

		// Cloud provider credentials
		{"aws access key", Entry{Title: "AWS Creds", Content: "AWS_ACCESS_KEY_ID: AKIAIOSFODNN7EXAMPLE", Category: CategoryOther}},
		{"aws secret", Entry{Title: "AWS Secret", Content: "aws_secret_access_key=wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", Category: CategoryOther}},
		{"gcp key", Entry{Title: "GCP API Key", Content: "Use key: AIzaSyA1234567890abcdefghij_klmnopqrstuv", Category: CategoryOther}},
		{"azure conn string", Entry{Title: "Azure Storage", Content: "DefaultEndpointsProtocol=https;AccountName=store1;AccountKey=abc123key", Category: CategoryOther}},

		// JDBC with embedded credentials
		{"jdbc password", Entry{Title: "JDBC URL", Content: "jdbc:mysql://localhost:3306/db?user=root&password=secret", Category: CategoryOther}},

		// Generic secrets
		{"credential assign", Entry{Title: "App Cred", Content: "credential=MySuperSecretCredential", Category: CategoryOther}},
		{"secret assign", Entry{Title: "App Secret", Content: "secret=ThisIsASecretValue123", Category: CategoryOther}},
	}

	for _, tc := range negativeExamples {
		t.Run(tc.name, func(t *testing.T) {
			err := manager.Add(tc.entry)
			if err == nil {
				t.Errorf("Sensitive entry '%s' should be blocked but was allowed", tc.name)
			}
		})
	}

	if manager.Count() != 0 {
		t.Errorf("No sensitive entries should be stored, got %d", manager.Count())
	}
}

// ============================================================================
// 17. Edge Cases for Sensitive Filter
// ============================================================================

func TestSensitiveFilter_EdgeCases(t *testing.T) {
	filter := NewSensitiveFilter()

	tests := []struct {
		name    string
		content string
		wantHit bool
	}{
		// Mixed content: safe text with embedded sensitive data
		{"sensitive in paragraph", "The database is at localhost. Config uses password=abc123 for auth.", true},
		{"url with creds", "Connect to mysql://root:pass@localhost/db for data", true},

		// Content that looks like but isn't sensitive
		{"password mention without value", "You need to change your password", false},
		{"password policy", "Password must be 12+ characters", false},
		{"api_key as topic", "Please generate a new API key from the dashboard", false},
		{"path with secret in name", "/etc/secrets/config.yaml", false},

		// Empty and whitespace
		{"empty string", "", false},
		{"whitespace only", "   \n\t  ", false},

		// Short values that shouldn't match password pattern (< 3 chars)
		{"password too short", "password=ab", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			matches := filter.Check(tt.content)
			gotHit := len(matches) > 0
			if gotHit != tt.wantHit {
				t.Errorf("Check(%q) = %v (matches: %v), want %v", tt.content, gotHit, matches, tt.wantHit)
			}
		})
	}
}
