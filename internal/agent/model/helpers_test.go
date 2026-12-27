package model

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// tree creates a workspace holding files; keys use "/".
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for path, content := range files {
		name := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// snapshot records every entry below root with its mode and content.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	entries := map[string]string{}
	err := filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
		if err != nil || name == root {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		value := info.Mode().String()
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(name)
			if err != nil {
				return err
			}
			value += " -> " + target
		case info.Mode().IsRegular():
			data, err := os.ReadFile(name)
			if err != nil {
				return err
			}
			value += " " + string(data)
		}
		rel, err := filepath.Rel(root, name)
		entries[filepath.ToSlash(rel)] = value
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func read(t *testing.T, root, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func rejected(t *testing.T, err error) *Rejection {
	t.Helper()
	var rejection *Rejection
	if !errors.As(err, &rejection) {
		t.Fatalf("error = %v, want a rejection", err)
	}
	return rejection
}

func edit(path string, hunks ...string) string {
	out := "=== EDIT " + path + " ===\n"
	for i := 0; i+1 < len(hunks); i += 2 {
		out += "<<<<<<< SEARCH\n" + hunks[i] + "=======\n" + hunks[i+1] + ">>>>>>> REPLACE\n"
	}
	return out + "=== END ===\n"
}

func create(path, content string) string {
	return "=== FILE " + path + " ===\n" + content + "=== END ===\n"
}
