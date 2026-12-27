//go:build !windows

package attemptdiff

import "testing"

// Issue #324: names that only Windows rewrites stay ordinary files elsewhere.
func TestDiffListsNamesWindowsRewrites(t *testing.T) {
	dir := newRepo(t, nil)
	names := []string{"CON", "dot", "dot.", "space "}
	got := compare(t, newRecorder(t), dir, nil, func() {
		for _, name := range names {
			write(t, dir, name, name+"\n")
		}
	})
	if !equalStrings(paths(got), names) || got.Summary.DiagnosticCode != "" {
		t.Fatalf("files=%q summary=%+v", paths(got), got.Summary)
	}
}
