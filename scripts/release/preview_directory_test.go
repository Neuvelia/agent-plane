package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// roadmap: REL1-AC23
func TestDesktopNotesRefuseDirectoryLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks can require privileges on Windows")
	}
	dir, _ := releaseFixture(t, testVersion)
	link := filepath.Join(t.TempDir(), "release")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	requirePreviewRefusal(t, link)
	requirePreviewRefusal(t, link+string(filepath.Separator))
}

// roadmap: REL1-AC23
func TestDesktopNotesRefuseAmbiguousDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX resolution of .. after a symlink")
	}
	dir, _ := releaseFixture(t, testVersion)
	other := filepath.Join(t.TempDir(), filepath.Base(dir))
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(filepath.Dir(dir), "linked")
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	// Cleaning the path would silently select the valid fixture.
	requirePreviewRefusal(t, strings.Join([]string{link, "..", filepath.Base(dir)}, string(filepath.Separator)))
}
