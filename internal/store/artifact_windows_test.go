//go:build windows

package store

import (
	"errors"
	"os"
	"os/exec"
	"testing"
)

// A junction needs no privilege on Windows and is the realistic stand-in for a
// symlinked artifacts directory; the symlink tests skip on an unprivileged host.
func TestJunctionInPlaceOfTheArtifactsDirectoryIsRefused(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 0)
	res := store1(t, a, "kept")
	target := t.TempDir()
	dir := artifactDir(s, run)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", dir, target).CombinedOutput(); err != nil {
		t.Skipf("cannot create a junction: %v %s", err, out)
	}
	t.Cleanup(func() { _ = os.Remove(dir) }) // removes the junction, never the target's content
	st := a.Begin()
	if _, err := st.Write([]byte("x")); err == nil {
		t.Fatal("write through a junction must fail")
	}
	if entries, _ := os.ReadDir(target); len(entries) != 0 {
		t.Fatalf("wrote through the junction: %d entries", len(entries))
	}
	if f, _, err := s.OpenArtifact(run, res.ID, res.Size); !errors.Is(err, ErrArtifactUnsafe) || f != nil {
		t.Fatalf("junction: %v %v", f, err)
	}
}
