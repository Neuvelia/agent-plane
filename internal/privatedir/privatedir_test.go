package privatedir

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMkdirAllCreatesAPrivateDirectoryAndKeepsAnExistingOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b")
	for range 2 {
		if err := MkdirAll(path + string(filepath.Separator)); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		t.Fatalf("directory %v, %v", info, err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Errorf("mode %o", info.Mode().Perm())
	}
	if err := os.WriteFile(filepath.Join(path, "f"), nil, 0o600); err != nil {
		t.Errorf("the user must be able to write in it: %v", err)
	}
}

func TestMkdirAllRefusesAPathThatCannotBeADirectory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", file, filepath.Join(file, "below"), "a\x00b"} {
		if err := MkdirAll(path); err == nil {
			t.Errorf("MkdirAll(%q) succeeded", path)
		}
	}
}

// The worktree root relies on both errors to tell what it created itself.
func TestMkdirReportsAnExistingDirectoryAndAMissingParent(t *testing.T) {
	dir := t.TempDir()
	if err := Mkdir(dir); !errors.Is(err, fs.ErrExist) {
		t.Errorf("existing directory: %v", err)
	}
	if err := Mkdir(filepath.Join(dir, "a", "b")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing parent: %v", err)
	}
}
