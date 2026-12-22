package attemptdiff

import (
	"os"
	"path/filepath"
	"testing"

	"agentplane/internal/domain/events"
)

// writeVerbatim creates name under dir through a \\?\ path, which keeps the
// name Win32 would otherwise rewrite, and removes it the same way.
func writeVerbatim(t *testing.T, dir, name, content string) {
	t.Helper()
	full := `\\?\` + dir + `\` + filepath.FromSlash(name)
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(full) })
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
