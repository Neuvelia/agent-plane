package worktree

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func (f fixture) create(t *testing.T, nodeRunID string) *Handle {
	t.Helper()
	h, err := f.mgr.Create(context.Background(), f.pre, runID, nodeRunID)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// swap moves path aside and puts a symlink to target in its place.
func swap(t *testing.T, path, target string) {
	t.Helper()
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
}

// pointToSource makes the worktree's .git file name the source repository. It
// removes the file first: Git hides it on Windows, where a hidden file cannot
// be opened for truncation.
func pointToSource(t *testing.T, f fixture, root string) {
	t.Helper()
	pointer := filepath.Join(root, ".git")
	remove(t, pointer)
	writeFile(t, pointer, "gitdir: "+filepath.Join(f.src, ".git")+"\n")
}

func TestCheckDirectoryFindsReplacements(t *testing.T) {
	const relative = "sub/dir"
	for _, tc := range []struct {
		name     string
		change   func(t *testing.T, f fixture, root string)
		replaced bool
	}{
		{"unchanged", func(*testing.T, fixture, string) {}, false},
		{"link beside the directory", func(t *testing.T, f fixture, root string) { swap(t, filepath.Join(root, "a.txt"), f.src) }, false},
		{"directory deleted", func(t *testing.T, _ fixture, root string) { remove(t, filepath.Join(root, relative)) }, false},
		{"parent deleted", func(t *testing.T, _ fixture, root string) { remove(t, filepath.Join(root, "sub")) }, false},
		{"parent made a file", func(t *testing.T, _ fixture, root string) {
			remove(t, filepath.Join(root, "sub"))
			writeFile(t, filepath.Join(root, "sub"), "file\n")
		}, false},
		{"directory", func(t *testing.T, f fixture, root string) {
			swap(t, filepath.Join(root, relative), filepath.Join(f.src, relative))
		}, true},
		{"directory, link inside the worktree", func(t *testing.T, _ fixture, root string) { swap(t, filepath.Join(root, relative), "dir.moved") }, true},
		{"directory, dangling link", func(t *testing.T, f fixture, root string) {
			swap(t, filepath.Join(root, relative), filepath.Join(f.src, "none"))
		}, true},
		{"parent", func(t *testing.T, f fixture, root string) {
			swap(t, filepath.Join(root, "sub"), filepath.Join(f.src, "sub"))
		}, true},
		{"parent, link to a place without the directory", func(t *testing.T, f fixture, root string) {
			swap(t, filepath.Join(root, "sub"), filepath.Dir(f.src))
		}, true},
		{"root", func(t *testing.T, f fixture, root string) { swap(t, root, f.src) }, true},
		{"root, by another real directory", func(t *testing.T, _ fixture, root string) {
			remove(t, root)
			writeFile(t, filepath.Join(root, relative, "f"), "f\n")
		}, true},
		{"root deleted", func(t *testing.T, _ fixture, root string) { remove(t, root) }, true},
		{"directory of all worktrees", func(t *testing.T, f fixture, _ string) { swap(t, f.root, f.root+".moved") }, true},
		{".git file, another repository", func(t *testing.T, f fixture, root string) {
			pointToSource(t, f, root)
		}, true},
		{".git file deleted", func(t *testing.T, _ fixture, root string) { remove(t, filepath.Join(root, ".git")) }, true},
		{".git file, a link to the same contents", func(t *testing.T, _ fixture, root string) {
			swap(t, filepath.Join(root, ".git"), ".git.moved")
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			writeFile(t, filepath.Join(f.src, relative, "f"), "f\n")
			h := f.create(t, nodeA)
			writeFile(t, filepath.Join(h.Path(), relative, "f"), "f\n")
			tc.change(t, f, h.Path())
			err := h.CheckDirectory(relative)
			if !tc.replaced {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			wantCode(t, err, CodeReplaced)
		})
	}
}

// A sparse file of 1 GiB costs a producer nothing; the check must not load it.
func TestCheckDirectoryDoesNotLoadAHugeGitFile(t *testing.T) {
	h := newFixture(t).create(t, nodeA)
	if err := os.Truncate(filepath.Join(h.Path(), ".git"), 1<<30); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	err := h.CheckDirectory(".")
	runtime.ReadMemStats(&after)
	wantCode(t, err, CodeReplaced)
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 1<<20 {
		t.Fatalf("the check allocated %d bytes", allocated)
	}
}

func TestCheckDirectoryRefusesAPathOutsideTheWorktree(t *testing.T) {
	h := newFixture(t).create(t, nodeA)
	for _, relative := range []string{"", "..", "../x", "/tmp", "sub/../.."} {
		wantCode(t, h.CheckDirectory(relative), CodeInvalidInput)
	}
}

// Manager roots reached through a symlink (macOS: /tmp) are resolved before a
// worktree is created, so an untouched worktree always passes.
func TestCheckDirectoryAcceptsARootGivenThroughASymlinkedParent(t *testing.T) {
	f := newFixture(t)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(filepath.Dir(f.src), alias); err != nil {
		t.Fatal(err)
	}
	mgr, err := NewManager(filepath.Join(alias, "through-link"))
	if err != nil {
		t.Fatal(err)
	}
	f.mgr = mgr
	if err := f.create(t, nodeA).CheckDirectory("."); err != nil {
		t.Fatal(err)
	}
}

// git add --all in a replaced root would stage the user's untracked file.
func TestSnapshotNeverStagesInTheSourceCheckout(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, f fixture, root string){
		"root": func(t *testing.T, f fixture, root string) { swap(t, root, f.src) },
		"git file": func(t *testing.T, f fixture, root string) {
			pointToSource(t, f, root)
			writeFile(t, filepath.Join(root, "made.txt"), "made\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			h := f.create(t, nodeA)
			writeFile(t, filepath.Join(f.src, "untracked.txt"), "mine\n")
			change(t, f, h.Path())
			ref, err := UnitRef(runID, "w")
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.mgr.Snapshot(context.Background(), h, ref)
			if staged := gitIn(t, f.src, "diff", "--cached", "--name-only"); staged != "" {
				t.Fatalf("staged in the source: %s", staged)
			}
			wantCode(t, err, CodeReplaced)
		})
	}
}

// Current Git refuses to remove through the link as well; the manager must not
// depend on that.
func TestRemoveNeverDeletesThroughAReplacedRoot(t *testing.T) {
	f := newFixture(t)
	a, b := f.create(t, nodeA), f.create(t, nodeB)
	swap(t, a.Path(), b.Path())
	err := f.mgr.Remove(context.Background(), a)
	if _, statErr := os.Stat(filepath.Join(b.Path(), "a.txt")); statErr != nil {
		t.Fatalf("the other worktree was deleted: %v", statErr)
	}
	if refused := wantCode(t, err, CodeReplaced); refused.CleanupAdvice() == "" || refused.MountRefused() {
		t.Fatalf("no advice against a forced removal: %v", err)
	}
}

func TestRemoveKeepsFilesBehindLinksInsideTheWorktree(t *testing.T) {
	f := newFixture(t)
	outside := filepath.Join(t.TempDir(), "outside")
	writeFile(t, filepath.Join(outside, "f"), "keep\n")
	h := f.create(t, nodeA)
	swap(t, filepath.Join(h.Path(), "a.txt"), outside)
	if err := f.mgr.Remove(context.Background(), h); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "f")); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveAcceptsAWorktreeThatIsAlreadyGone(t *testing.T) {
	f := newFixture(t)
	h := f.create(t, nodeA)
	remove(t, h.Path())
	if err := f.mgr.Remove(context.Background(), h); err != nil {
		t.Fatal(err)
	}
}

// Git would check the new worktree out in the directory the link names.
func TestCreateRefusesAReplacedManagerRoot(t *testing.T) {
	f := newFixture(t)
	swap(t, f.root, f.src)
	_, err := f.mgr.Create(context.Background(), f.pre, runID, nodeA)
	if status := gitIn(t, f.src, "status", "--porcelain"); status != "" {
		t.Fatalf("source checkout changed: %s", status)
	}
	wantCode(t, err, CodeReplaced)
}
