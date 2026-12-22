package gitstate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

// Issue #324 (F1.8).
func TestConfinedPathRefusesNamesWindowsRewrites(t *testing.T) {
	root := t.TempDir()
	for _, bad := range []string{"dot.", "tail ", "CON", "nul", "COM1", "trail./f", "a/sp /f", "a/aux"} {
		_, err := ConfinedPath(root, bad)
		if err == nil {
			t.Errorf("accepted %q", bad)
		} else if !strings.Contains(err.Error(), "rename") || strings.Contains(err.Error(), bad) {
			t.Errorf("%q: error must say what to do without the path: %v", bad, err)
		}
	}
	for _, good := range []string{"a.b", ".gitignore", "console", "a b/c.d"} {
		if _, err := ConfinedPath(root, good); err != nil {
			t.Errorf("refused %q: %v", good, err)
		}
	}
}

// Issue #324 (F1.8): a file the Gate cannot observe is an inspection error,
// also when the name Win32 would resolve to exists.
func TestChangedFailsForNamesWindowsRewrites(t *testing.T) {
	for _, tc := range []struct{ name, sibling string }{
		{name: "dot."}, {name: "dot.", sibling: "dot"}, {name: "space "}, {name: "CON"},
	} {
		t.Run(tc.name+"|"+tc.sibling, func(t *testing.T) {
			ctx := context.Background()
			dir := anyRepo(t)
			if tc.sibling != "" {
				write(t, dir, tc.sibling, "sibling")
			}
			baseline, err := Capture(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			writeVerbatim(t, dir, tc.name, "new")
			if got, err := Changed(ctx, baseline); err == nil {
				t.Fatalf("Changed reported %q instead of an inspection error", got)
			}
			if _, err := Capture(ctx, dir); err == nil {
				t.Fatal("Capture accepted the file")
			}
			if _, err := SnapshotNow(ctx, dir); err == nil {
				t.Fatal("SnapshotNow accepted the file")
			}
		})
	}
}
