package ui

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/tuxbuddy/tuxai-agent/pkg/logger"
)

// friendlyError converts a raw Go error into a user-facing message that
// avoids leaking internal technical details (full system paths, Go
// standard-library wording, stack internals). The original error is
// logged via the default logger so developers can still diagnose issues.
//
// The mapping is intentionally conservative: only well-known error
// shapes (JSON syntax errors, fs permission errors, fs not-exist
// errors, network/timeout errors) are rewritten. Unknown errors fall
// back to a generic message so we never expose raw error text that
// might contain sensitive information.
func friendlyError(err error) string {
	if err == nil {
		return ""
	}

	// Log the original technical error so it is still available for
	// debugging without being shown to the end user.
	logger.Default().Warn("UI error: %v", err)

	// JSON syntax errors. encoding/json returns *json.SyntaxError or
	// *json.UnmarshalTypeError; both wrap a message like "invalid
	// character ... looking for beginning of value" / "unexpected end
	// of JSON input".
	if isJSONError(err) {
		return "配置文件 JSON 格式错误，请检查语法（括号/引号是否匹配、是否有多余逗号）"
	}

	// Filesystem permission errors.
	if isPermissionError(err) {
		return "文件权限不足，请检查配置文件读写权限"
	}

	// File / directory not found.
	if isNotExistError(err) {
		return "配置文件或目录不存在，请确认路径已正确创建"
	}

	// File already exists (used by some save paths).
	if isExistError(err) {
		return "文件或目录已存在"
	}

	// Network / connection errors.
	if isNetworkError(err) {
		return "网络连接失败，请检查服务地址是否可达或是否超时"
	}

	// Fallback: do not expose raw err.Error() to the UI.
	return "操作失败，请查看日志获取详细信息"
}

// isJSONError reports whether err is a JSON (un)marshalling error.
func isJSONError(err error) bool {
	if err == nil {
		return false
	}
	// errors.As catches wrapped json errors too.
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		return true
	}
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		return true
	}
	// Fallback: substring match on common json error phrases. This also
	// catches errors wrapped by fmt.Errorf("invalid JSON: %w", err)
	// where the wrapped error string still contains the json wording.
	msg := err.Error()
	for _, needle := range []string{
		"invalid character",
		"unexpected end of JSON input",
		"cannot unmarshal",
		"JSON syntax",
		"invalid JSON",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

// isPermissionError reports whether err indicates a filesystem
// permission failure (os.ErrPermission or fs.ErrPermission).
func isPermissionError(err error) bool {
	if errors.Is(err, os.ErrPermission) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "permission denied")
}

// isNotExistError reports whether err indicates a missing file/dir.
func isNotExistError(err error) bool {
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such file or directory") ||
		strings.Contains(msg, "does not exist")
}

// isExistError reports whether err indicates an existing file/dir.
func isExistError(err error) bool {
	if errors.Is(err, os.ErrExist) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "file exists") ||
		strings.Contains(msg, "already exists")
}

// isNetworkError reports whether err looks like a network/connection
// failure.
func isNetworkError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"connection refused",
		"connection reset",
		"connection timed out",
		"no such host",
		"i/o timeout",
		"deadline exceeded",
		"network is unreachable",
		"broken pipe",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

// simplifyPath replaces the user's home directory prefix with "~" so
// that absolute paths shown in the UI do not leak the full filesystem
// location. Example: /home/alice/.tuxai/mcp.json -> ~/.tuxai/mcp.json
func simplifyPath(path string) string {
	if path == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	// Only trim when path is strictly under home (avoids trimming a
	// sibling path that merely shares a prefix substring).
	rel, err := filepath.Rel(home, path)
	if err != nil {
		return path
	}
	if rel == "." {
		return "~"
	}
	if strings.HasPrefix(rel, "..") {
		// path is outside home; leave it alone rather than risk leaking
		// unrelated absolute prefix info via a partial trim.
		return path
	}
	return "~" + string(filepath.Separator) + rel
}
