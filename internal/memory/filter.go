package memory

import (
	"regexp"
	"strings"

	"github.com/oekit/pkg/stringx"
)

// PatternRule defines a sensitive pattern rule.
type PatternRule struct {
	Name        string         // Rule name
	Pattern     string         // Regex pattern
	Description string         // Description
	compiled    *regexp.Regexp // Compiled regex
}

// SensitiveFilter detects sensitive information in content.
type SensitiveFilter struct {
	rules []PatternRule
}

// NewSensitiveFilter creates a new sensitive filter with default rules.
func NewSensitiveFilter() *SensitiveFilter {
	f := &SensitiveFilter{}
	f.initDefaultRules()
	return f
}

// initDefaultRules initializes the default sensitive patterns.
func (f *SensitiveFilter) initDefaultRules() {
	rules := []PatternRule{
		// Password patterns
		{
			Name:        "password_assignment",
			Pattern:     `(?i)(password|passwd|pwd)\s*[:=]\s*['"]?[^\s'"]{3,}['"]?`,
			Description: "Password assignment",
		},
		{
			Name:        "password_param",
			Pattern:     `(?i)[?&](password|passwd|pwd)=[^&\s]{3,}`,
			Description: "Password in URL parameter",
		},

		// API Key patterns
		{
			Name:        "api_key",
			Pattern:     `(?i)(api[_-]?key|apikey)\s*[:=]\s*['"]?[A-Za-z0-9_\-]{16,}['"]?`,
			Description: "API key assignment",
		},
		{
			Name:        "secret_key",
			Pattern:     `(?i)(secret[_-]?key|secretkey|client[_-]?secret)\s*[:=]\s*['"]?[A-Za-z0-9_\-]{16,}['"]?`,
			Description: "Secret key assignment",
		},
		{
			Name:        "access_key",
			Pattern:     `(?i)(access[_-]?key|accesskey)\s*[:=]\s*['"]?[A-Za-z0-9_\-]{16,}['"]?`,
			Description: "Access key assignment",
		},

		// Token patterns
		{
			Name:        "auth_token",
			Pattern:     `(?i)(auth[_-]?token|token|bearer)\s*[:=]\s*['"]?[A-Za-z0-9_\-\.]{20,}['"]?`,
			Description: "Auth token assignment",
		},
		{
			Name:        "bearer_token",
			Pattern:     `(?i)bearer\s+[A-Za-z0-9_\-\.]{20,}`,
			Description: "Bearer token in header",
		},
		{
			Name:        "jwt_token",
			Pattern:     `eyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`,
			Description: "JWT token",
		},

		// Database connection strings (with credentials)
		{
			Name:        "mysql_connection",
			Pattern:     `(?i)mysql://[^:]+:[^@]+@`,
			Description: "MySQL connection with password",
		},
		{
			Name:        "postgres_connection",
			Pattern:     `(?i)postgres(ql)?://[^:]+:[^@]+@`,
			Description: "PostgreSQL connection with password",
		},
		{
			Name:        "mongodb_connection",
			Pattern:     `(?i)mongodb(\+srv)?://[^:]+:[^@]+@`,
			Description: "MongoDB connection with password",
		},
		{
			Name:        "redis_connection",
			Pattern:     `(?i)redis://:[^@]+@`,
			Description: "Redis connection with password",
		},

		// SSH/Private keys
		{
			Name:        "private_key_header",
			Pattern:     `-----BEGIN\s+(RSA|DSA|EC|OPENSSH|PGP)?\s*PRIVATE\s+KEY-----`,
			Description: "Private key header",
		},
		{
			Name:        "ssh_key_content",
			Pattern:     `(?i)ssh-rsa\s+[A-Za-z0-9+/=]{100,}`,
			Description: "SSH public key (often paired with private)",
		},

		// Cloud provider credentials
		{
			Name:        "aws_access_key",
			Pattern:     `AKIA[0-9A-Z]{16}`,
			Description: "AWS access key ID",
		},
		{
			Name:        "aws_secret_key",
			Pattern:     `(?i)aws[_-]?secret[_-]?access[_-]?key\s*[:=]\s*['"]?[A-Za-z0-9/+=]{40}['"]?`,
			Description: "AWS secret access key",
		},
		{
			Name:        "gcp_api_key",
			Pattern:     `AIza[0-9A-Za-z_-]{35}`,
			Description: "Google Cloud API key",
		},
		{
			Name:        "azure_connection",
			Pattern:     `(?i)DefaultEndpointsProtocol=https;AccountName=[^;]+;AccountKey=[^;]+`,
			Description: "Azure storage connection string",
		},

		// GitHub tokens
		{
			Name:        "github_token",
			Pattern:     `gh[pousr]_[A-Za-z0-9_]{36,}`,
			Description: "GitHub token",
		},
		{
			Name:        "github_classic_token",
			Pattern:     `github_pat_[A-Za-z0-9_]{22,}`,
			Description: "GitHub classic personal access token",
		},

		// Generic sensitive assignments
		{
			Name:        "credential_assignment",
			Pattern:     `(?i)(credential|cred|secret|private)\s*[:=]\s*['"]?[^\s'"]{8,}['"]?`,
			Description: "Generic credential assignment",
		},

		// Connection strings with embedded passwords
		{
			Name:        "jdbc_password",
			Pattern:     `(?i)jdbc:[^?]+\?[^&]*password=[^&]+`,
			Description: "JDBC connection with password",
		},
	}

	// Compile all patterns
	for i := range rules {
		rules[i].compiled = regexp.MustCompile(rules[i].Pattern)
	}

	f.rules = rules
}

// Check checks content for sensitive information.
// Returns a list of matched rule names.
func (f *SensitiveFilter) Check(content string) []string {
	var matches []string
	seen := make(map[string]bool)

	for _, rule := range f.rules {
		if rule.compiled.MatchString(content) {
			if !seen[rule.Name] {
				matches = append(matches, rule.Name)
				seen[rule.Name] = true
			}
		}
	}

	return matches
}

// CheckWithDetails checks content and returns detailed matches.
func (f *SensitiveFilter) CheckWithDetails(content string) []SensitiveMatch {
	var matches []SensitiveMatch

	for _, rule := range f.rules {
		locs := rule.compiled.FindAllStringIndex(content, -1)
		for _, loc := range locs {
			matches = append(matches, SensitiveMatch{
				RuleName:    rule.Name,
				Description: rule.Description,
				Position:    loc[0],
				Length:      loc[1] - loc[0],
				// Don't include the actual matched content for security
			})
		}
	}

	return matches
}

// SensitiveMatch represents a detected sensitive pattern.
type SensitiveMatch struct {
	RuleName    string
	Description string
	Position    int
	Length      int
}

// Sanitize attempts to sanitize content by replacing sensitive parts.
// This is a best-effort operation and may not catch all sensitive data.
func (f *SensitiveFilter) Sanitize(content string) string {
	result := content

	for _, rule := range f.rules {
		result = rule.compiled.ReplaceAllStringFunc(result, func(match string) string {
			// Try to preserve the key name but redact the value
			parts := regexp.MustCompile(`[:=]\s*`).Split(match, 2)
			if len(parts) == 2 {
				return parts[0] + "=[REDACTED]"
			}
			return "[REDACTED]"
		})
	}

	return result
}

// AddRule adds a custom sensitive pattern rule.
func (f *SensitiveFilter) AddRule(name, pattern, description string) error {
	compiled, err := regexp.Compile(pattern)
	if err != nil {
		return err
	}

	f.rules = append(f.rules, PatternRule{
		Name:        name,
		Pattern:     pattern,
		Description: description,
		compiled:    compiled,
	})

	return nil
}

// GetRules returns the list of active rules.
func (f *SensitiveFilter) GetRules() []PatternRule {
	result := make([]PatternRule, len(f.rules))
	copy(result, f.rules)
	return result
}

// IsSensitiveContent is a convenience function to check if content contains sensitive data.
func IsSensitiveContent(content string) bool {
	filter := NewSensitiveFilter()
	return len(filter.Check(content)) > 0
}

// ContainsPassword checks specifically for password patterns.
func ContainsPassword(content string) bool {
	patterns := []string{
		`(?i)(password|passwd|pwd)\s*[:=]\s*['"]?[^\s'"]{3,}['"]?`,
		`(?i)[?&](password|passwd|pwd)=[^&\s]{3,}`,
	}

	for _, p := range patterns {
		if regexp.MustCompile(p).MatchString(content) {
			return true
		}
	}
	return false
}

// ContainsAPIKey checks specifically for API key patterns.
func ContainsAPIKey(content string) bool {
	patterns := []string{
		`(?i)(api[_-]?key|apikey)\s*[:=]\s*['"]?[A-Za-z0-9_\-]{16,}['"]?`,
		`(?i)(secret[_-]?key|secretkey)\s*[:=]\s*['"]?[A-Za-z0-9_\-]{16,}['"]?`,
		`AKIA[0-9A-Z]{16}`,
		`AIza[0-9A-Za-z_-]{35}`,
	}

	for _, p := range patterns {
		if regexp.MustCompile(p).MatchString(content) {
			return true
		}
	}
	return false
}

// ContainsToken checks specifically for token patterns.
func ContainsToken(content string) bool {
	patterns := []string{
		`(?i)(auth[_-]?token|token|bearer)\s*[:=]\s*['"]?[A-Za-z0-9_\-\.]{20,}['"]?`,
		`(?i)bearer\s+[A-Za-z0-9_\-\.]{20,}`,
		`eyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`,
		`gh[pousr]_[A-Za-z0-9_]{36,}`,
	}

	for _, p := range patterns {
		if regexp.MustCompile(p).MatchString(content) {
			return true
		}
	}
	return false
}

// SanitizeForLogging sanitizes content for safe logging.
func SanitizeForLogging(content string) string {
	// Truncate long content (UTF-8 安全截断)
	if out, truncated := stringx.TruncBytes(content, 500); truncated {
		content = out + "..."
	}

	// Remove potential secrets
	filter := NewSensitiveFilter()
	return filter.Sanitize(content)
}

// ValidateMemoryContent validates that content is safe to store.
func ValidateMemoryContent(content string) error {
	filter := NewSensitiveFilter()
	matches := filter.Check(content)

	if len(matches) > 0 {
		return &SensitiveContentError{
			Matches: matches,
		}
	}

	return nil
}

// SensitiveContentError is returned when sensitive content is detected.
type SensitiveContentError struct {
	Matches []string
}

func (e *SensitiveContentError) Error() string {
	return "content contains sensitive information: " + strings.Join(e.Matches, ", ")
}
