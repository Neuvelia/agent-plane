//go:build !windows

package worktree

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// abandonedUnit is a worktree an earlier process left, and a fresh manager of
// the next process that did not create it.
func abandonedUnit(t *testing.T) (fixture, *Manager, *Handle) {
	t.Helper()
	f := newFixture(t)
	h, err := f.mgr.Create(context.Background(), f.pre, runID, nodeA)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(h.Path(), "half.txt"), "half\n")
	next, err := NewManager(f.root)
	if err != nil {
		t.Fatal(err)
	}
	return f, next, h
}

func adopt(t *testing.T, f fixture, m *Manager, recorded string) (*Handle, error) {
	t.Helper()
	return m.Adopt(context.Background(), f.pre, Abandoned{RunID: runID, NodeRunID: nodeA, RecordedPath: recorded})
}

func metadataOf(f fixture, h *Handle) string {
	return filepath.Join(f.pre.Root, ".git", "worktrees", filepath.Base(h.Path()))
}

func TestAdoptedWorktreeOfAnEarlierProcessIsRemoved(t *testing.T) {
	f, next, old := abandonedUnit(t)
	h, err := adopt(t, f, next, old.Path())
	if err != nil || h == nil {
		t.Fatalf("adopt: %v %v", h, err)
	}
	if err := next.Remove(context.Background(), h); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(old.Path()); !os.IsNotExist(err) {
		t.Fatalf("directory is still there: %v", err)
	}
	if got := gitIn(t, f.src, "worktree", "list"); strings.Contains(got, old.Path()) {
		t.Fatalf("still registered: %s", got)
	}
}

func TestAdoptOfAMissingDirectoryFindsNothing(t *testing.T) {
	f, next, old := abandonedUnit(t)
	if err := os.RemoveAll(old.Path()); err != nil {
		t.Fatal(err)
	}
	if h, err := adopt(t, f, next, old.Path()); h != nil || err != nil {
		t.Fatalf("want nothing, got %v %v", h, err)
	}
}

// What `git worktree add` or a removal leaves when it is killed: an empty
// directory, or a worktree that is still locked as initializing.
func TestAdoptRemovesWhatAnInterruptedAddOrRemovalLeft(t *testing.T) {
	cases := map[string]func(*testing.T, fixture, *Handle){
		"empty directory": func(t *testing.T, _ fixture, h *Handle) {
			if err := os.RemoveAll(h.Path()); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(h.Path(), 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"locked as initializing": func(t *testing.T, f fixture, h *Handle) {
			writeFile(t, filepath.Join(metadataOf(f, h), "locked"), "initializing\n")
		},
		"only the .git file": func(t *testing.T, _ fixture, h *Handle) {
			for _, name := range []string{"a.txt", "b.txt", "shared.txt", "half.txt"} {
				if err := os.Remove(filepath.Join(h.Path(), name)); err != nil {
					t.Fatal(err)
				}
			}
		},
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			f, next, old := abandonedUnit(t)
			damage(t, f, old)
			h, err := adopt(t, f, next, "")
			if err != nil || h == nil {
				t.Fatalf("adopt: %v %v", h, err)
			}
			if err := next.Remove(context.Background(), h); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(old.Path()); !os.IsNotExist(err) {
				t.Fatalf("directory is still there: %v", err)
			}
		})
	}
}

// Whatever cannot be proven to be the run's own is kept, and nothing that a
// link or a recorded path leads to is touched.
func TestAdoptKeepsWhatItCannotProve(t *testing.T) {
	cases := map[string]func(*testing.T, fixture, *Handle, string) string{
		"symlink to another directory": func(t *testing.T, _ fixture, h *Handle, outside string) string {
			swapForLink(t, h.Path(), outside)
			return ""
		},
		"no .git file and no metadata": func(t *testing.T, f fixture, h *Handle, _ string) string {
			if err := os.Remove(filepath.Join(h.Path(), ".git")); err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(metadataOf(f, h)); err != nil {
				t.Fatal(err)
			}
			return ""
		},
		"metadata outside the source": func(t *testing.T, f fixture, h *Handle, outside string) string {
			// Named and registered as the run's own, but not below worktrees/.
			elsewhere := filepath.Join(outside, filepath.Base(h.Path()))
			if err := os.Rename(metadataOf(f, h), elsewhere); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(h.Path(), ".git"), "gitdir: "+elsewhere+"\n")
			return ""
		},
		"link to an empty directory": func(t *testing.T, _ fixture, h *Handle, outside string) string {
			empty := filepath.Join(outside, "empty")
			if err := os.Mkdir(empty, 0o700); err != nil {
				t.Fatal(err)
			}
			swapForLink(t, h.Path(), empty)
			return ""
		},
		".git names another repository": func(t *testing.T, _ fixture, h *Handle, outside string) string {
			gitIn(t, outside, "init", "-q")
			writeFile(t, filepath.Join(h.Path(), ".git"), "gitdir: "+filepath.Join(outside, ".git")+"\n")
			return ""
		},
		".git names another worktree": func(t *testing.T, f fixture, h *Handle, _ string) string {
			other, err := f.mgr.Create(context.Background(), f.pre, runID, nodeB)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(h.Path(), ".git"), "gitdir: "+metadataOf(f, other)+"\n")
			return ""
		},
		"metadata gone": func(t *testing.T, f fixture, h *Handle, _ string) string {
			if err := os.RemoveAll(metadataOf(f, h)); err != nil {
				t.Fatal(err)
			}
			return ""
		},
		"locked by the user": func(t *testing.T, f fixture, h *Handle, _ string) string {
			gitIn(t, f.src, "worktree", "lock", "--reason", "mine", h.Path())
			return ""
		},
		"recorded path elsewhere": func(t *testing.T, _ fixture, h *Handle, outside string) string {
			if err := os.RemoveAll(h.Path()); err != nil {
				t.Fatal(err)
			}
			return outside
		},
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			f, next, old := abandonedUnit(t)
			outside := canonical(t, t.TempDir())
			writeFile(t, filepath.Join(outside, "precious.txt"), "mine\n")
			recorded := damage(t, f, old, outside)
			h, err := adopt(t, f, next, recorded)
			wantCode(t, err, CodeNotProven)
			if h == nil || h.Path() == "" {
				t.Fatal("the kept directory is not named")
			}
			wantCode(t, next.Remove(context.Background(), h), CodeInvalidInput)
			if _, err := os.Stat(filepath.Join(outside, "precious.txt")); err != nil {
				t.Fatalf("a foreign file is gone: %v", err)
			}
			if _, err := os.Lstat(h.Path()); err != nil {
				t.Fatalf("the directory is gone: %v", err)
			}
		})
	}
}

func swapForLink(t *testing.T, path, target string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveOfAnAdoptedWorktreeRefusesAMount(t *testing.T) {
	f, next, old := abandonedUnit(t)
	h, err := adopt(t, f, next, old.Path())
	if err != nil {
		t.Fatal(err)
	}
	next.mountPoints = func() ([]string, error) { return []string{filepath.Join(old.Path(), "data")}, nil }
	wantCode(t, next.Remove(context.Background(), h), CodeMounted)
	if _, err := os.Stat(filepath.Join(old.Path(), "half.txt")); err != nil {
		t.Fatal("the worktree was deleted through a mount")
	}
}

func TestPreflightAtKeepsTheRecordedBaseCommit(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(f.src, "later.txt"), "later\n")
	gitIn(t, f.src, "add", ".")
	gitIn(t, f.src, "commit", "-q", "-m", "later")
	src, err := PreflightAt(context.Background(), f.src, f.root, f.pre.BaseSHA)
	if err != nil || src.BaseSHA != f.pre.BaseSHA || src.Root != f.pre.Root {
		t.Fatalf("got %+v %v", src, err)
	}
	_, err = PreflightAt(context.Background(), f.src, f.root, strings.Repeat("1", 40))
	wantCode(t, err, CodeWorkspace)
}

func TestReadRefsAndResetIntegration(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	unit := unitCommit(t, f, nodeA)
	ref, err := IntegratedRef(runID)
	if err != nil {
		t.Fatal(err)
	}
	merged, err := f.mgr.Integrate(ctx, f.pre, ref, unit)
	if err != nil {
		t.Fatal(err)
	}
	refs, err := ReadRefs(ctx, f.pre.Root, runID, f.pre.BaseSHA, []string{"a"})
	if err != nil || refs.Problem != "" || refs.Tip != merged.TipCommit {
		t.Fatalf("got %+v %v", refs, err)
	}
	if len(refs.TipParents) != 2 || refs.TipParents[0] != f.pre.BaseSHA || refs.TipParents[1] != unit {
		t.Fatalf("parents %v", refs.TipParents)
	}
	if err := f.mgr.ResetIntegration(ctx, f.pre, ref, f.pre.BaseSHA, ""); err == nil {
		t.Fatal("a reset from a tip the ref does not have succeeded")
	}
	if got := gitIn(t, f.src, "rev-parse", ref); got != merged.TipCommit {
		t.Fatalf("a refused reset moved the ref to %s", got)
	}
	if err := f.mgr.ResetIntegration(ctx, f.pre, ref, merged.TipCommit, ""); err != nil {
		t.Fatal(err)
	}
	if refs, err = ReadRefs(ctx, f.pre.Root, runID, f.pre.BaseSHA, nil); err != nil || refs.Tip != "" {
		t.Fatalf("the ref is not deleted: %+v %v", refs, err)
	}
}

// unitCommit snapshots a unit of nodeID that added one file.
func unitCommit(t *testing.T, f fixture, nodeRun string) string {
	t.Helper()
	h, err := f.mgr.Create(context.Background(), f.pre, runID, nodeRun)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(h.Path(), "unit.txt"), "unit\n")
	ref, err := UnitRef(runID, "a")
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := f.mgr.Snapshot(context.Background(), h, ref)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot.Commit
}

func TestReadRefsReportsLocksAndSymbolicRefs(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	integrated, err := IntegratedRef(runID)
	if err != nil {
		t.Fatal(err)
	}
	unit, err := UnitRef(runID, "a")
	if err != nil {
		t.Fatal(err)
	}
	read := func() RunRefs {
		refs, err := ReadRefs(ctx, f.pre.Root, runID, f.pre.BaseSHA, []string{"a"})
		if err != nil {
			t.Fatal(err)
		}
		return refs
	}
	lock := filepath.Join(f.pre.Root, ".git", filepath.FromSlash(unit)+".lock")
	writeFile(t, lock, "")
	if refs := read(); !strings.Contains(refs.BlockedUnits["a"], ".lock") || refs.Problem != "" {
		t.Fatalf("unit lock: %+v", refs)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatal("the lock file was deleted")
	}
	gitIn(t, f.src, "symbolic-ref", integrated, "refs/heads/elsewhere")
	if refs := read(); !strings.Contains(refs.Problem, "symbolic") {
		t.Fatalf("symbolic ref: %+v", refs)
	}
	writeFile(t, filepath.Join(f.pre.Root, ".git", filepath.FromSlash(integrated)+".lock"), "")
	if refs := read(); !strings.Contains(refs.Problem, "integrated.lock") {
		t.Fatalf("lock: %+v", refs)
	}
}

func TestReadRefsRefusesAReplacedRepositoryAndAGoneBase(t *testing.T) {
	f := newFixture(t)
	for name, c := range map[string]struct{ root, base string }{
		"base gone":      {f.pre.Root, strings.Repeat("1", 40)},
		"no repository":  {canonical(t, t.TempDir()), f.pre.BaseSHA},
		"not the root":   {filepath.Join(f.pre.Root, ".git"), f.pre.BaseSHA},
		"malformed base": {f.pre.Root, "HEAD"},
		"a subdirectory": {subdirectory(t, f.pre.Root), f.pre.BaseSHA},
		"a link to it":   {linkTo(t, f.pre.Root), f.pre.BaseSHA},
	} {
		refs, err := ReadRefs(context.Background(), c.root, runID, c.base, nil)
		if err != nil || refs.Problem == "" {
			t.Errorf("%s: %+v %v", name, refs, err)
		}
	}
}

// The metadata must carry the name of the node run: another worktree of the
// same repository that is made to name the directory stays as it was.
func TestAdoptRequiresTheMetadataOfTheNodeRun(t *testing.T) {
	for name, keepPointer := range map[string]bool{"with a .git file": true, "without one": false} {
		t.Run(name, func(t *testing.T) {
			f, next, old := abandonedUnit(t)
			mine := filepath.Join(canonical(t, t.TempDir()), "mine")
			gitIn(t, f.src, "worktree", "add", "--quiet", "--detach", mine)
			other := filepath.Join(f.pre.Root, ".git", "worktrees", "mine")
			if err := os.RemoveAll(metadataOf(f, old)); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(other, "gitdir"), filepath.Join(old.Path(), ".git")+"\n")
			if keepPointer {
				writeFile(t, filepath.Join(old.Path(), ".git"), "gitdir: "+other+"\n")
			} else if err := os.Remove(filepath.Join(old.Path(), ".git")); err != nil {
				t.Fatal(err)
			}
			before := treeOf(t, other)
			h, err := adopt(t, f, next, old.Path())
			wantCode(t, err, CodeNotProven)
			wantCode(t, next.Remove(context.Background(), h), CodeInvalidInput)
			if after := treeOf(t, other); after != before {
				t.Fatalf("the other metadata changed:\n%s\n%s", before, after)
			}
		})
	}
}

// treeOf is every file below dir with its content.
func treeOf(t *testing.T, dir string) string {
	t.Helper()
	var out strings.Builder
	err := filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		out.WriteString(path + "\x00" + string(data) + "\x00")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestAdoptedMetadataMayHaveTheDigitsGitAdds(t *testing.T) {
	f, next, old := abandonedUnit(t)
	numbered := metadataOf(f, old) + "7"
	if err := os.Rename(metadataOf(f, old), numbered); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(old.Path(), ".git"), "gitdir: "+numbered+"\n")
	if h, err := adopt(t, f, next, ""); err != nil || h == nil {
		t.Fatalf("adopt: %v %v", h, err)
	}
}

// A removal that was cut off after .git still has the metadata as its proof.
func TestAdoptRemovesAHalfRemovedWorktree(t *testing.T) {
	f, next, old := abandonedUnit(t)
	for _, name := range []string{".git", "a.txt"} {
		if err := os.Remove(filepath.Join(old.Path(), name)); err != nil {
			t.Fatal(err)
		}
	}
	h, err := adopt(t, f, next, old.Path())
	if err != nil || h == nil {
		t.Fatalf("adopt: %v %v", h, err)
	}
	if _, err := os.Lstat(filepath.Join(old.Path(), ".git")); !os.IsNotExist(err) {
		t.Fatal("adopting wrote into the directory")
	}
	if err := next.Remove(context.Background(), h); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(old.Path()); !os.IsNotExist(err) {
		t.Fatalf("directory is still there: %v", err)
	}
	if got := gitIn(t, f.src, "worktree", "list"); strings.Contains(got, old.Path()) {
		t.Fatalf("still registered: %s", got)
	}
}

// A replaced worktree root is noticed also when nothing is below it.
func TestAdoptRefusesAReplacedRoot(t *testing.T) {
	f, next, old := abandonedUnit(t)
	swapForLink(t, f.mgr.Root(), canonical(t, t.TempDir()))
	_, err := adopt(t, f, next, old.Path())
	wantCode(t, err, CodeNotProven)
}

func TestInspectClaimsOnlyWhatAdoptWouldRemoveAndCreatesNothing(t *testing.T) {
	f, _, old := abandonedUnit(t)
	of := Abandoned{RunID: runID, NodeRunID: nodeA}
	if got := Inspect(context.Background(), f.root, f.pre, of); got != old.Path() {
		t.Fatalf("got %q", got)
	}
	gitIn(t, f.src, "worktree", "lock", "--reason", "mine", old.Path())
	if got := Inspect(context.Background(), f.root, f.pre, of); got != "" {
		t.Fatalf("a locked worktree is claimed: %q", got)
	}
	missing := filepath.Join(canonical(t, t.TempDir()), "none")
	if got := Inspect(context.Background(), missing, f.pre, of); got != "" {
		t.Fatalf("got %q", got)
	}
	if _, err := os.Lstat(missing); !os.IsNotExist(err) {
		t.Fatal("the worktree root was created")
	}
}

// The commits are read as stored, not through refs/replace, and a reset needs
// the ref to still be where it was read.
func TestRefsAreReadAsStoredAndResetOnlyFromTheSeenTip(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	unit := unitCommit(t, f, nodeA)
	ref, err := IntegratedRef(runID)
	if err != nil {
		t.Fatal(err)
	}
	merged, err := f.mgr.Integrate(ctx, f.pre, ref, unit)
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, f.src, "replace", merged.TipCommit, f.pre.BaseSHA)
	refs, err := ReadRefs(ctx, f.pre.Root, runID, f.pre.BaseSHA, nil)
	if err != nil || len(refs.TipParents) != 2 || refs.Ref != ref {
		t.Fatalf("got %+v %v", refs, err)
	}
	if err := f.mgr.ResetIntegration(ctx, f.pre, ref, unit, f.pre.BaseSHA); err == nil {
		t.Fatal("a reset from a tip the ref does not have succeeded")
	}
	if got := gitIn(t, f.src, "--no-replace-objects", "rev-parse", ref); got != merged.TipCommit {
		t.Fatalf("a refused reset moved the ref to %s", got)
	}
}

func subdirectory(t *testing.T, dir string) string {
	t.Helper()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	return sub
}

func linkTo(t *testing.T, dir string) string {
	t.Helper()
	link := filepath.Join(canonical(t, t.TempDir()), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	return link
}
