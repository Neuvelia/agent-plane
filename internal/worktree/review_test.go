package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/proctree"
)

// requireNoWorktree asserts that neither the directory nor its registration is left.
func requireNoWorktree(t *testing.T, f fixture) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(f.root, directoryName("run", "node"))); !os.IsNotExist(err) {
		t.Fatalf("the unfinished worktree was left behind: %v", err)
	}
	if list := gitIn(t, f.src, "worktree", "list", "--porcelain"); strings.Contains(list, directoryName("run", "node")) {
		t.Fatalf("the unfinished worktree is still registered: %s", list)
	}
}

func TestCreateLeavesNoWorktreeWhenTheCheckoutFails(t *testing.T) {
	f := newFixture(t)
	blob := gitIn(t, f.src, "rev-parse", "HEAD:a.txt")
	if err := os.Remove(filepath.Join(f.src, ".git", "objects", blob[:2], blob[2:])); err != nil {
		t.Fatal(err)
	}
	_, err := f.mgr.Create(context.Background(), f.pre, "run", "node")
	wantCode(t, err, CodeCreate)
	requireNoWorktree(t, f)
}

// cancelAt cancels when the n-th recorded Git command is about to start.
type cancelAt struct {
	n      int
	cancel context.CancelFunc
}

func (c *cancelAt) Starting() proctree.RecordEntry {
	if c.n--; c.n == 0 {
		c.cancel()
	}
	return silentEntry{}
}

type silentEntry struct{}

func (silentEntry) Started(proctree.Identity) {}
func (silentEntry) Ended()                    {}

func TestCreateLeavesNoWorktreeWhenCancelledDuringTheCheckout(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := f.pre
	src.Recorder = &cancelAt{n: 2, cancel: cancel} // worktree add, then the checkout
	_, err := f.mgr.Create(ctx, src, "run", "node")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	requireNoWorktree(t, f)
}

// emptyCommit is a commit with the parents of commit and no file.
func emptyCommit(t *testing.T, src, commit string) string {
	t.Helper()
	tree := gitIn(t, src, "mktree")
	args := []string{"commit-tree", tree, "-m", "empty"}
	for _, parent := range strings.Fields(gitIn(t, src, "rev-list", "--parents", "-n", "1", commit))[1:] {
		args = append(args, "-p", parent)
	}
	return gitIn(t, src, args...)
}

// Integrate reads the objects as they are stored, not through refs/replace.
func TestIntegrateMergesTheStoredObjects(t *testing.T) {
	f := newFixture(t)
	first, second := twoUnits(t, f)
	merged, err := f.mgr.Integrate(context.Background(), f.pre, tipRef(t), "", Unit{Commit: first})
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, f.src, "replace", merged.TipCommit, emptyCommit(t, f.src, merged.TipCommit))
	result, err := f.mgr.Integrate(context.Background(), f.pre, tipRef(t), merged.TipCommit, Unit{Commit: second})
	if err != nil || result.Conflict || result.ChangedPaths != 1 {
		t.Fatalf("%+v %v", result, err)
	}
	if got := gitIn(t, f.src, "--no-replace-objects", "show", result.TipCommit+":shared.txt"); got != "first\ntwo\nlast" {
		t.Fatalf("merged content %q", got)
	}
}

func TestSnapshotComparesWithTheStoredBase(t *testing.T) {
	f := newFixture(t)
	h, err := f.mgr.Create(context.Background(), f.pre, "run", "node")
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, f.src, "replace", f.pre.BaseSHA, emptyCommit(t, f.src, f.pre.BaseSHA))
	writeFile(t, filepath.Join(h.Path(), "new.txt"), "new\n")
	unit, err := f.mgr.Snapshot(context.Background(), h, unitRef(t, "node"))
	if err != nil || unit.ChangedPaths != 1 {
		t.Fatalf("%+v %v", unit, err)
	}
}

// A conditional include that applies to the worktree only is read there too.
func TestSnapshotRunsNoFilterDriverOfTheWorktreeOnly(t *testing.T) {
	f := newFixture(t)
	h, err := f.mgr.Create(context.Background(), f.pre, "run", "node")
	if err != nil {
		t.Fatal(err)
	}
	command, marker := canaryCommand(t)
	appendTo(t, filepath.Join(f.src, ".git", "extra"), "[filter \"late\"]\n\tclean = \""+command+"\"\n")
	appendTo(t, filepath.Join(f.src, ".git", "config"), "[includeIf \"gitdir:**/worktrees/**\"]\n\tpath = extra\n")
	appendTo(t, filepath.Join(f.src, ".git", "info", "attributes"), "* filter=late\n")
	writeFile(t, filepath.Join(h.Path(), "new.txt"), "new\n")
	_, err = f.mgr.Snapshot(context.Background(), h, unitRef(t, "node"))
	refused := wantCode(t, err, CodeFilterDriver)
	wantNoMarker(t, marker)
	if !strings.Contains(refused.Message, "kept") {
		t.Fatalf("the message does not say where the work is: %s", refused.Message)
	}
}
