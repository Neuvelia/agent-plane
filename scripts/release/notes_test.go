package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func releaseFixture(t *testing.T, release version) (string, []string) {
	t.Helper()
	dir := t.TempDir()
	installers := []string{
		"Tarmind-" + string(release) + "-x64.dmg",
		"Tarmind-" + string(release) + "-arm64.dmg",
		"tarmind-desktop-" + string(release) + "-linux-amd64.deb",
		"tarmind-desktop-" + string(release) + "-linux-arm64.deb",
	}
	files := installers
	for _, platform := range targets {
		files = append(files, platform.archiveName(release)+".tar.gz")
	}
	var manifest strings.Builder
	for _, name := range files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		sum, _, err := checksum(path)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&manifest, "%s  %s\n", sum, name)
	}
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(manifest.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, installers
}

// roadmap: REL1-AC23
func TestDesktopNotesRequireVerifiedFiles(t *testing.T) {
	for _, release := range []version{testVersion, "1.2.3"} {
		tag := "v" + string(release)
		directory, installers := releaseFixture(t, release)
		var notes strings.Builder
		if err := run(&notes, []string{"notes", tag}); err != nil || strings.Contains(notes.String(), ".deb") || strings.Contains(notes.String(), ".dmg") {
			t.Fatalf("CLI notes include installers or failed: %v", err)
		}
		notes.Reset()
		if err := run(&notes, []string{"notes", tag, directory}); err != nil {
			t.Fatal(err)
		}
		text := notes.String()
		checkReleaseClaims(t, "desktop notes", text)
		if strings.Contains(text, "pre-release") != release.prerelease() || strings.Contains(text, "AppImage") {
			t.Errorf("unexpected channel or format for %s", tag)
		}
		for _, expected := range append(installers, "/blob/"+tag+"/docs/install.md#desktop-app", "SHA256SUMS", "gh attestation verify", "Open Anyway", "unsigned") {
			if !strings.Contains(text, expected) {
				t.Errorf("%s missing %s", tag, expected)
			}
		}
	}
}

// roadmap: REL1-AC23
func TestDesktopNotesRefusePartialInventory(t *testing.T) {
	dir, installers := releaseFixture(t, testVersion)
	for _, file := range []string{installers[0], "SHA256SUMS"} {
		path := filepath.Join(dir, file)
		original := read(t, path)
		for _, content := range [][]byte{[]byte("changed"), nil} {
			if content == nil {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, content, 0o644); err != nil {
				t.Fatal(err)
			}
			var notes strings.Builder
			if err := run(&notes, []string{"notes", testTag, dir}); err == nil || notes.Len() != 0 {
				t.Errorf("rendered notes with invalid %s", file)
			}
		}
		if err := os.WriteFile(path, original, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
