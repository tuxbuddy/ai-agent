package securefile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWritePrivateCreatesPrivateDirectoryAndFile(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "private", "nested")
	path := filepath.Join(dir, "config.yaml")

	if err := WritePrivate(path, []byte("token: secret\n")); err != nil {
		t.Fatalf("WritePrivate: %v", err)
	}

	assertMode(t, dir, 0o700)
	assertMode(t, path, 0o600)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "token: secret\n" {
		t.Fatalf("content = %q", data)
	}
}

func TestWritePrivateTightensExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := WritePrivate(path, []byte("new")); err != nil {
		t.Fatalf("WritePrivate: %v", err)
	}
	assertMode(t, path, 0o600)

	matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".config.json.tmp-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("temporary files left behind: %v", matches)
	}
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s mode = %#o, want %#o", path, got, want)
	}
}
