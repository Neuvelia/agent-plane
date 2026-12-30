package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// roadmap: REL1-AC23
func TestDesktopNotesRefuseUnexpectedEntries(t *testing.T) {
	dir, _ := releaseFixture(t, testVersion)
	if err := os.WriteFile(filepath.Join(dir, "extra.AppImage"), []byte("extra"), 0o644); err != nil {
		t.Fatal(err)
	}
	requirePreviewRefusal(t, dir)
}

func requirePreviewRefusal(t *testing.T, directory string) {
	t.Helper()
	var notes strings.Builder
	if err := run(&notes, []string{"notes", testTag, directory}); err == nil || notes.Len() != 0 {
		t.Errorf("expected refusal with empty output for %q, got error %v and %d bytes", directory, err, notes.Len())
	}
}
