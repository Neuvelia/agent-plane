package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	// ignoreFile keeps Git from offering the store for a commit. Its one rule
	// also covers the file itself.
	ignoreFile    = ".gitignore"
	ignoreContent = "*\n"
	// projectDir is the parent of the default store directory.
	projectDir = ".agentplane"
)

// createDir makes the store directory and writes ignoreFile into a directory
// this call created: the project directory above the store when it is new,
// otherwise the store directory. A directory that already existed may hold the
// user's own files and is left alone, and an ignore file is never overwritten.
func (s Store) createDir() error {
	dir := filepath.Clean(s.Dir)
	ignored := ""
	if missing(dir) {
		ignored = dir
	}
	if parent := filepath.Dir(dir); filepath.Base(parent) == projectDir && missing(parent) {
		ignored = parent
	}
	ops := s.ops()
	if err := ops.MkdirAll(s.Dir); err != nil {
		return fmt.Errorf("create store directory: %w", err)
	}
	if ignored == "" {
		return nil
	}
	err := ops.WriteFileSync(filepath.Join(ignored, ignoreFile), []byte(ignoreContent))
	if err != nil && !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("create store %s: %w", ignoreFile, err)
	}
	return nil
}

func missing(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}
