package attemptdiff

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// writeVerbatim creates name under dir through a \\?\ path, which keeps the
// name Win32 would otherwise rewrite, and removes it the same way.
func writeVerbatim(t *testing.T, dir, name, content string) {
	t.Helper()
	parts := strings.Split(name, "/")
	full := `\\?\` + dir
	for _, part := range parts[:len(parts)-1] {
		full = mkdirVerbatim(t, full, part)
	}
	full += `\` + parts[len(parts)-1]
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(full) })
}

// mkdirVerbatim creates parent\name through a \\?\ path, if missing.
func mkdirVerbatim(t *testing.T, parent, name string) string {
	t.Helper()
	full := parent + `\` + name
	err := os.Mkdir(full, 0o700)
	if errors.Is(err, os.ErrExist) {
		return full
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(full) })
	return full
}

// Issue #324 (F2.8b).
func TestDiffNamesWindowsRewritesAreUnsupportedEntries(t *testing.T) {
	for _, name := range []string{"dot.", "space ", "CON"} {
		t.Run(name, func(t *testing.T) {
			dir := newRepo(t, nil)
			got := compare(t, newRecorder(t), dir, nil, func() {
				write(t, dir, "ok.txt", "x\n")
				writeVerbatim(t, dir, name, "new\n")
			})
			if !equalStrings(paths(got), []string{"ok.txt"}) || got.Summary.DiagnosticCode != events.DiffUnsupportedEntry {
				t.Fatalf("files=%q summary=%+v", paths(got), got.Summary)
			}
		})
	}
}

// Issue #324 (F2.8b): "dot." must not be read as the existing "dot".
func TestDiffTrailingDotNameIsNotReadAsItsSibling(t *testing.T) {
	dir := newRepo(t, nil)
	got := compare(t, newRecorder(t), dir, nil, func() {
		write(t, dir, "dot", "sibling\n")
		writeVerbatim(t, dir, "dot.", "other content\n")
	})
	if !equalStrings(paths(got), []string{"dot"}) || got.Summary.DiagnosticCode != events.DiffUnsupportedEntry {
		t.Fatalf("files=%q summary=%+v", paths(got), got.Summary)
	}
}

// Issue #324 (F2.8b): Git lists nothing below "dot.", with or without "dot".
func TestDiffNotesFilesBelowARewrittenFolder(t *testing.T) {
	for _, sibling := range []string{"", "dot"} {
		t.Run("sibling="+sibling, func(t *testing.T) {
			dir := newRepo(t, nil)
			if sibling != "" {
				if err := os.Mkdir(filepath.Join(dir, sibling), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			got := compare(t, newRecorder(t), dir, nil, func() { writeVerbatim(t, dir, "dot./evil.txt", "new\n") })
			if len(got.Files) != 0 || got.Summary.DiagnosticCode != events.DiffUnsupportedEntry {
				t.Fatalf("files=%q summary=%+v", paths(got), got.Summary)
			}
		})
	}
}
