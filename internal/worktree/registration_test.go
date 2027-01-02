package worktree

import (
	"path/filepath"
	"testing"
)

// otherSpelling registers the worktree under another name of its directory and
// removes it. Without the directory only its parent can have another name.
func otherSpelling(t *testing.T, spell func(t *testing.T, path string) string) {
	t.Helper()
	for name, missing := range map[string]bool{"directory": false, "missing directory": true} {
		t.Run(name, func(t *testing.T) {
			f := newLeftoverFixture(t)
			written := spell(t, f.path)
			if missing {
				written = filepath.Join(spell(t, filepath.Dir(f.path)), filepath.Base(f.path))
			}
			if written == f.path || !SamePath(written, f.path) {
				t.Fatalf("%q is not another spelling of %q", written, f.path)
			}
			writeFile(t, filepath.Join(f.metadata, "gitdir"), filepath.ToSlash(filepath.Join(written, gitPointer))+"\n")
			if missing {
				f.deleteDirectory(t)
			}
			f.remove(t)
		})
	}
}

func TestSamePathComparesCanonicalForms(t *testing.T) {
	base := canonical(t, t.TempDir())
	target, other := filepath.Join(base, "target"), filepath.Join(base, "other")
	writeFile(t, filepath.Join(target, "dir", "f"), "")
	writeFile(t, filepath.Join(other, "dir", "f"), "")
	link := filepath.Join(base, "link")
	linkDirectory(t, link, target)
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{filepath.Join(target, "dir"), filepath.Join(link, "dir"), true},
		{filepath.Join(target, "gone"), filepath.Join(link, "gone"), true},
		{filepath.Join(target, "dir"), filepath.Join(other, "dir"), false},
		{filepath.Join(target, "gone"), filepath.Join(other, "gone"), false},
		{filepath.Join(base, "no", "gone"), filepath.Join(link, "gone"), false},
		{filepath.Join(base, "no", "gone"), filepath.Join(base, "no", "gone"), true},
	} {
		if got := SamePath(tc.a, tc.b); got != tc.want {
			t.Errorf("SamePath(%q, %q) = %v", tc.a, tc.b, got)
		}
	}
}
