// Package securefile writes private configuration files without exposing
// credentials through permissive modes or partial writes.
package securefile

import (
	"fmt"
	"os"
	"path/filepath"
)

// WritePrivate atomically writes data to path with mode 0600. Newly created
// parent directories use mode 0700; existing directories are left unchanged.
func WritePrivate(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temporary file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	closed := false
	defer func() {
		if !closed {
			_ = tmp.Close()
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		return fmt.Errorf("set temporary file mode: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("write temporary file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		closed = true
		return fmt.Errorf("close temporary file: %w", err)
	}
	closed = true

	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace destination: %w", err)
	}
	return nil
}
