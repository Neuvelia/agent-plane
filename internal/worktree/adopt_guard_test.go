//go:build !windows

package worktree

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A directory without .git is the run's own only on the word of exactly one
// metadata directory of the node run, unlocked, that names it.
func TestAdoptKeepsADirectoryWithoutGitFileThatTheMetadataDoesNotProve(t *testing.T) {
	cases := map[string]func(*testing.T, fixture, *Handle){
		"the worktree was moved": func(t *testing.T, f fixture, h *Handle) {
			writeFile(t, filepath.Join(metadataOf(f, h), "gitdir"), filepath.Join(h.Path()+"-moved", ".git")+"\n")
		},
		"a name with more than digits": func(t *testing.T, f fixture, h *Handle) {
			rename(t, metadataOf(f, h), metadataOf(f, h)+"x1")
		},
		"locked by the user": func(t *testing.T, f fixture, h *Handle) {
			writeFile(t, filepath.Join(metadataOf(f, h), "locked"), "mine\n")
		},
		"two that name it": func(t *testing.T, f fixture, h *Handle) {
			second := metadataOf(f, h) + "1"
			if err := os.CopyFS(second, os.DirFS(metadataOf(f, h))); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			f, next, old := abandonedUnit(t)
			damage(t, f, old)
			if err := os.Remove(filepath.Join(old.Path(), ".git")); err != nil {
				t.Fatal(err)
			}
			_, err := adopt(t, f, next, "")
			wantCode(t, err, CodeNotProven)
		})
	}
}

func rename(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

func TestWriteNewOverwritesAndFollowsNothing(t *testing.T) {
	dir := t.TempDir()
	existing, link, target := filepath.Join(dir, "existing"), filepath.Join(dir, "link"), filepath.Join(dir, "target")
	writeFile(t, existing, "mine")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{existing, link} {
		if err := writeNew(path, []byte("other")); err == nil {
			t.Errorf("%s was written", path)
		}
	}
	if data, err := os.ReadFile(existing); err != nil || string(data) != "mine" {
		t.Fatalf("got %q %v", data, err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("the link was followed")
	}
}

func TestInspectClaimsNothingWithAMountInside(t *testing.T) {
	f, next, old := abandonedUnit(t)
	of := Abandoned{RunID: runID, NodeRunID: nodeA}
	next.mountPoints = func() ([]string, error) { return []string{filepath.Join(old.Path(), "data")}, nil }
	if got := next.inspect(context.Background(), f.pre, of); got != "" {
		t.Fatalf("claimed %q", got)
	}
}
