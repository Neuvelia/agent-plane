package worktree

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Remove hands the directory to Git only while the links between it and the
// source repository are the ones written at creation.
func TestRemoveKeepsAWorktreeWithChangedGitLinks(t *testing.T) {
	overwrite := func(path string) func(*testing.T, fixture, *Handle) {
		return func(t *testing.T, f fixture, h *Handle) {
			writeFile(t, filepath.Join(metadataOf(f, h), path), filepath.ToSlash(f.src)+"\n")
		}
	}
	for name, change := range map[string]func(*testing.T, fixture, *Handle){
		".git file changed": func(t *testing.T, f fixture, h *Handle) {
			writeFile(t, filepath.Join(h.Path(), ".git"), "gitdir: "+filepath.ToSlash(filepath.Join(f.src, ".git"))+"\n")
		},
		".git file removed": func(t *testing.T, _ fixture, h *Handle) {
			if err := os.Remove(filepath.Join(h.Path(), ".git")); err != nil {
				t.Fatal(err)
			}
		},
		"gitdir changed":    overwrite("gitdir"),
		"commondir changed": overwrite("commondir"),
		"metadata directory replaced with a link": func(t *testing.T, f fixture, h *Handle) {
			moved := filepath.Join(t.TempDir(), "moved")
			if err := os.Rename(metadataOf(f, h), moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, metadataOf(f, h)); err != nil {
				t.Skipf("symlinks are not available: %v", err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			h, err := f.mgr.Create(context.Background(), f.pre, "run", "node")
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(h.Path(), "work.txt"), "work\n")
			change(t, f, h)
			err = f.mgr.Remove(context.Background(), h)
			wantCode(t, err, CodeReplaced)
			if _, err := os.Stat(filepath.Join(h.Path(), "work.txt")); err != nil {
				t.Fatalf("the worktree was not kept: %v", err)
			}
		})
	}
}
