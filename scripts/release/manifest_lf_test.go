package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// roadmap: REL1-AC23
func TestDesktopNotesRequireFinalLF(t *testing.T) {
	dir, _ := releaseFixture(t, testVersion)
	path := filepath.Join(dir, "SHA256SUMS")
	if err := os.WriteFile(path, bytes.TrimSuffix(read(t, path), []byte("\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	requirePreviewRefusal(t, dir)
}
