package worktree

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/proctree"
)

// gitWatch counts the Git commands that change something and runs before each.
type gitWatch struct {
	started int
	before  func()
}

func (w *gitWatch) Starting() proctree.RecordEntry {
	w.started++
	w.before()
	return nil
}

// leftoverFixture is the worktree of an earlier process with a file of its unit
// in it, and a manager of a next process with the order of Windows.
type leftoverFixture struct {
	fixture
	path, metadata string
	git            *gitWatch
	// waits counts the retries; onWait runs before each.
	waits  int
	onWait func()
}

func newLeftoverFixture(t *testing.T) *leftoverFixture {
	t.Helper()
	f := &leftoverFixture{fixture: newFixture(t), git: &gitWatch{before: func() {}}, onWait: func() {}}
	h, err := f.mgr.Create(context.Background(), f.pre, runID, nodeA)
	if err != nil {
		t.Fatal(err)
	}
	f.path, f.metadata = h.Path(), metadataOf(f.fixture, h)
	writeFile(t, filepath.Join(f.path, "dir", "new.txt"), "new\n")
	if f.mgr, err = NewManager(f.root); err != nil {
		t.Fatal(err)
	}
	f.mgr.directoryFirst = true
	f.mgr.backoff = func(context.Context) error {
		f.waits++
		f.onWait()
		return nil
	}
	f.pre.Recorder = f.git
	return f
}

func (f *leftoverFixture) adopt(t *testing.T) *Handle {
	t.Helper()
	h, err := f.mgr.Adopt(context.Background(), f.pre, Abandoned{RunID: runID, NodeRunID: nodeA, RecordedPath: f.path})
	if err != nil || h == nil {
		t.Fatalf("adopt: %v %v", h, err)
	}
	return h
}

func (f *leftoverFixture) remove(t *testing.T) {
	t.Helper()
	if err := f.mgr.Remove(context.Background(), f.adopt(t)); err != nil {
		t.Fatal(err)
	}
	f.wantNothingLeft(t)
}

func (f *leftoverFixture) listed(t *testing.T, path string) bool {
	t.Helper()
	return strings.Contains(gitIn(t, f.src, "worktree", "list", "--porcelain"), filepath.ToSlash(path)+"\n")
}

func (f *leftoverFixture) wantNothingLeft(t *testing.T) {
	t.Helper()
	for _, path := range []string{f.path, f.metadata} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", path, err)
		}
	}
}

// wantRefusal checks that a removal failed with code and dropped no
// registration.
func (f *leftoverFixture) wantRefusal(t *testing.T, err error, code Code) *Error {
	t.Helper()
	refusal := wantCode(t, err, code)
	if _, err := os.Lstat(f.metadata); err != nil || f.git.started != 0 {
		t.Errorf("git calls %d, metadata %v", f.git.started, err)
	}
	return refusal
}

// deleteDirectory leaves what a removal leaves that was stopped between its two
// steps.
func (f *leftoverFixture) deleteDirectory(t *testing.T) {
	t.Helper()
	if err := os.RemoveAll(f.path); err != nil {
		t.Fatal(err)
	}
}

// usersMissing registers a worktree of the user whose directory is absent.
func (f *leftoverFixture) usersMissing(t *testing.T) string {
	t.Helper()
	path := filepath.Join(filepath.Dir(f.src), "users-own")
	gitIn(t, f.src, "worktree", "add", "--quiet", "--detach", path)
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	return path
}

// registrationGoesLast removes the worktree and looks at it when the only Git
// command starts.
func registrationGoesLast(t *testing.T, f *leftoverFixture) {
	t.Helper()
	f.git.before = func() {
		if _, err := os.Lstat(f.path); !os.IsNotExist(err) {
			t.Errorf("git runs while the directory is there: %v", err)
		}
		if !f.listed(t, f.path) {
			t.Error("the registration is gone before git runs")
		}
	}
	f.remove(t)
	if f.git.started != 1 || f.waits != 0 {
		t.Errorf("git calls %d, waits %d", f.git.started, f.waits)
	}
}

// roadmap: F3.1-AC7
func TestAdoptedWorktreeLosesItsRegistrationLast(t *testing.T) {
	registrationGoesLast(t, newLeftoverFixture(t))
}

// A worktree of a live run keeps the order of ADR-0082 section 4.
func TestALiveWorktreeIsRemovedByGitFirst(t *testing.T) {
	f := newRemovalFixture(t)
	f.mgr.directoryFirst = true
	if err := f.mgr.Remove(context.Background(), f.h); err != nil {
		t.Fatal(err)
	}
	if f.calls.started != 1 || f.h.before != nil {
		t.Errorf("git calls %d, %v", f.calls.started, f.h.before)
	}
}

// A lock entry that cannot be read stands for any failure that may pass.
func (f *leftoverFixture) obstruct(t *testing.T) (release func()) {
	t.Helper()
	lock := filepath.Join(f.metadata, "locked")
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Remove(lock); err != nil {
			t.Fatal(err)
		}
	}
}

// roadmap: F3.1-AC7
func TestAdoptedRemovalThatFailsIsFinishedByTheNextCall(t *testing.T) {
	f := newLeftoverFixture(t)
	h := f.adopt(t)
	release := f.obstruct(t)
	refusal := f.wantRefusal(t, f.mgr.Remove(context.Background(), h), CodeRemove)
	if f.waits != removalAttempts || !strings.Contains(refusal.Message, "run the command again") || !strings.Contains(refusal.Message, filepath.Base(f.path)) {
		t.Errorf("waits %d: %s", f.waits, refusal.Message)
	}
	release()
	f.remove(t)
}

func TestAdoptedRemovalIsRetried(t *testing.T) {
	f := newLeftoverFixture(t)
	h := f.adopt(t)
	f.onWait = f.obstruct(t)
	if err := f.mgr.Remove(context.Background(), h); err != nil {
		t.Fatal(err)
	}
	f.wantNothingLeft(t)
	if f.waits != 1 || f.git.started != 1 {
		t.Errorf("git calls %d, waits %d", f.git.started, f.waits)
	}
}

func TestFirstLeftNamesAnEntryWithoutFollowingALink(t *testing.T) {
	f := newLeftoverFixture(t)
	outside := filepath.Join(filepath.Dir(f.src), "outside")
	writeFile(t, filepath.Join(outside, "keep.txt"), "keep\n")
	h := f.adopt(t)
	for _, name := range []string{".git", "a.txt", "b.txt", "shared.txt"} {
		if err := os.Remove(filepath.Join(f.path, name)); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := f.mgr.firstLeft(h), filepath.Join(f.path, "dir", "new.txt"); got != want {
		t.Errorf("first left %q, want %q", got, want)
	}
	if err := os.Remove(filepath.Join(f.path, "dir", "new.txt")); err != nil {
		t.Fatal(err)
	}
	if got, want := f.mgr.firstLeft(h), filepath.Join(f.path, "dir"); got != want {
		t.Errorf("first left %q, want %q", got, want)
	}
	linkDirectory(t, filepath.Join(f.path, "dir", "link"), outside)
	if got, want := f.mgr.firstLeft(h), filepath.Join(f.path, "dir", "link"); got != want {
		t.Errorf("first left %q, want %q", got, want)
	}
}

// Nothing is deleted once the worktree is not what Adopt proved, whether that
// changes before the first attempt or before a retry.
func TestAdoptedRemovalDeletesNothingThatChanged(t *testing.T) {
	moved := func(t *testing.T, path string) {
		if err := os.Rename(path, path+".moved"); err != nil {
			t.Fatal(err)
		}
	}
	for name, test := range map[string]struct {
		change func(t *testing.T, f *leftoverFixture)
		code   Code
		kept   string // the file that must survive, below the root
	}{
		"locked": {func(t *testing.T, f *leftoverFixture) {
			gitIn(t, f.src, "worktree", "lock", f.path)
		}, CodeRemove, ""},
		"another directory with the same .git file": {func(t *testing.T, f *leftoverFixture) {
			pointer, err := os.ReadFile(filepath.Join(f.path, gitPointer))
			if err != nil {
				t.Fatal(err)
			}
			moved(t, f.path)
			writeFile(t, filepath.Join(f.path, gitPointer), string(pointer))
			writeFile(t, filepath.Join(f.path, "dir", "new.txt"), "theirs\n")
		}, CodeReplaced, ""},
		"moved away": {func(t *testing.T, f *leftoverFixture) { moved(t, f.path) }, CodeReplaced, ".moved"},
		"another .git file": {func(t *testing.T, f *leftoverFixture) {
			writeFile(t, filepath.Join(f.path, gitPointer), "gitdir: elsewhere\n")
		}, CodeReplaced, ""},
		"changed metadata": {func(t *testing.T, f *leftoverFixture) {
			writeFile(t, filepath.Join(f.metadata, "gitdir"), filepath.Join(f.src, gitPointer)+"\n")
		}, CodeReplaced, ""},
		"a mount": {func(_ *testing.T, f *leftoverFixture) {
			f.mgr.mountPoints = func() ([]string, error) { return []string{filepath.Join(f.path, "dir")}, nil }
		}, CodeMounted, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLeftoverFixture(t)
			h := f.adopt(t)
			test.change(t, f)
			f.wantRefusal(t, f.mgr.Remove(context.Background(), h), test.code)
			if _, err := os.Stat(filepath.Join(f.path+test.kept, "dir", "new.txt")); err != nil {
				t.Error(err)
			}
		})
		if name == "moved away" {
			continue // in a retry that is a deletion that was still pending
		}
		t.Run(name+" before a retry", func(t *testing.T) {
			f := newLeftoverFixture(t)
			h := f.adopt(t)
			release := f.obstruct(t)
			f.onWait = func() { release(); test.change(t, f) }
			f.wantRefusal(t, f.mgr.Remove(context.Background(), h), test.code)
			if _, err := os.Stat(filepath.Join(f.path, "dir", "new.txt")); err != nil || f.waits != 1 {
				t.Errorf("waits %d, %v", f.waits, err)
			}
		})
	}
}

func (f *leftoverFixture) replaceRoot(t *testing.T) (moved string) {
	t.Helper()
	moved = f.mgr.root + ".moved"
	if err := os.Rename(f.mgr.root, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(f.mgr.root, 0o700); err != nil {
		t.Fatal(err)
	}
	return moved
}

// The root checks of #699 hold for this order too.
func TestAdoptedRemovalKeepsTheDirectoryOfAReplacedRoot(t *testing.T) {
	f := newLeftoverFixture(t)
	h := f.adopt(t)
	release, moved := f.obstruct(t), ""
	f.onWait = func() { release(); moved = f.replaceRoot(t) }
	f.wantRefusal(t, f.mgr.Remove(context.Background(), h), CodeReplaced)
	if _, err := os.Stat(filepath.Join(moved, filepath.Base(f.path), "dir", "new.txt")); err != nil {
		t.Error(err)
	}
}

// The root is replaced while the last check before it, that of the mounts, runs.
func TestNoRegistrationIsDroppedOnceTheRootWasReplaced(t *testing.T) {
	f := newLeftoverFixture(t)
	f.deleteDirectory(t)
	h := f.adopt(t)
	checks := 0
	f.mgr.mountPoints = func() ([]string, error) {
		if checks++; checks == 3 { // after the two that precede every removal
			f.replaceRoot(t)
		}
		return nil, nil
	}
	f.wantRefusal(t, f.mgr.Remove(context.Background(), h), CodeReplaced)
	if checks != 3 {
		t.Errorf("%d mount checks", checks)
	}
}

// emptyLeftover removes an empty directory with its registration, and nothing
// else of the repository.
func emptyLeftover(t *testing.T, f *leftoverFixture) {
	t.Helper()
	away := f.usersMissing(t)
	f.deleteDirectory(t)
	if err := os.Mkdir(f.path, 0o700); err != nil {
		t.Fatal(err)
	}
	f.remove(t)
	if !f.listed(t, away) {
		t.Error("the user's own missing worktree is no longer registered")
	}
}

// roadmap: F3.1-AC7
func TestAdoptDropsTheRegistrationOfAnEmptyLeftover(t *testing.T) {
	emptyLeftover(t, newLeftoverFixture(t))
}

func TestAdoptRemovesAnEmptyLeftoverWithoutARegistration(t *testing.T) {
	f := newLeftoverFixture(t)
	f.deleteDirectory(t)
	if err := os.Mkdir(f.path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Dir(f.metadata)); err != nil {
		t.Fatal(err)
	}
	f.remove(t)
	if f.git.started != 0 {
		t.Errorf("git calls %d", f.git.started)
	}
}

// missingDirectory drops the one registration whose directory is gone.
func missingDirectory(t *testing.T, f *leftoverFixture) {
	t.Helper()
	away := f.usersMissing(t)
	f.deleteDirectory(t)
	f.remove(t)
	if !f.listed(t, away) {
		t.Error("the user's own missing worktree is no longer registered")
	}
	if f.git.started != 1 {
		t.Errorf("git calls %d", f.git.started)
	}
	again, err := f.mgr.Adopt(context.Background(), f.pre, Abandoned{RunID: runID, NodeRunID: nodeA, RecordedPath: f.path})
	if again != nil || err != nil {
		t.Errorf("something is left: %v %v", again, err)
	}
}

// roadmap: F3.1-AC7
func TestAdoptDropsTheRegistrationOfAMissingDirectory(t *testing.T) {
	missingDirectory(t, newLeftoverFixture(t))
}

func TestAdoptKeepsARegistrationItCannotProve(t *testing.T) {
	copyMetadata := func(t *testing.T, f *leftoverFixture, name string) {
		if err := os.CopyFS(filepath.Join(filepath.Dir(f.metadata), name), os.DirFS(f.metadata)); err != nil {
			t.Fatal(err)
		}
	}
	adoptErr := func(f *leftoverFixture) (*Handle, error) {
		return f.mgr.Adopt(context.Background(), f.pre, Abandoned{RunID: runID, NodeRunID: nodeA})
	}
	t.Run("locked", func(t *testing.T) {
		f := newLeftoverFixture(t)
		gitIn(t, f.src, "worktree", "lock", f.path)
		f.deleteDirectory(t)
		_, err := adoptErr(f)
		f.wantRefusal(t, err, CodeNotProven)
	})
	t.Run("two of the node run", func(t *testing.T) {
		f := newLeftoverFixture(t)
		copyMetadata(t, f, filepath.Base(f.metadata)+"1")
		f.deleteDirectory(t)
		_, err := adoptErr(f)
		f.wantRefusal(t, err, CodeNotProven)
	})
	t.Run("one with another name", func(t *testing.T) {
		f := newLeftoverFixture(t)
		if err := os.Rename(f.metadata, filepath.Join(filepath.Dir(f.metadata), "other")); err != nil {
			t.Fatal(err)
		}
		f.deleteDirectory(t)
		if h, err := adoptErr(f); h != nil || err != nil {
			t.Errorf("adopted %v, %v", h, err)
		}
	})
	t.Run("a second one with another name", func(t *testing.T) {
		f := newLeftoverFixture(t)
		copyMetadata(t, f, "other")
		f.deleteDirectory(t)
		f.wantRefusal(t, f.mgr.Remove(context.Background(), f.adopt(t)), CodeRemove)
	})
}

// Between Adopt and the targeted removal the registration can be locked and the
// place can be taken again.
func TestNoRegistrationIsDroppedOnceSomethingChanged(t *testing.T) {
	for name, test := range map[string]struct {
		change func(t *testing.T, f *leftoverFixture)
		code   Code
	}{
		"locked": {func(t *testing.T, f *leftoverFixture) {
			writeFile(t, filepath.Join(f.metadata, "locked"), "mine\n")
		}, CodeRemove},
		"a directory at its place": {func(t *testing.T, f *leftoverFixture) {
			writeFile(t, filepath.Join(f.path, "theirs.txt"), "theirs\n")
		}, CodeReplaced},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLeftoverFixture(t)
			f.deleteDirectory(t)
			h := f.adopt(t)
			test.change(t, f)
			f.wantRefusal(t, f.mgr.Remove(context.Background(), h), test.code)
			if _, err := os.Stat(filepath.Join(f.path, "theirs.txt")); name != "locked" && err != nil {
				t.Error(err)
			}
		})
	}
}

// Commits that only a left registration names are still found, and nothing
// claims a directory that is not there.
func TestContentsOfAMissingDirectoryAreItsCommits(t *testing.T) {
	f := newLeftoverFixture(t)
	gitIn(t, f.path, "commit", "-q", "--allow-empty", "-m", "only here")
	commit := gitIn(t, f.path, "rev-parse", "HEAD")
	f.deleteDirectory(t)
	h := f.adopt(t)
	contents, err := f.mgr.Contents(context.Background(), h, f.pre.BaseSHA)
	if err != nil {
		t.Fatal(err)
	}
	if contents.Empty || contents.Changed || !contents.Deleted || !contents.Partial || !strings.Contains(strings.Join(contents.Commits, " "), commit) {
		t.Errorf("contents %+v, want commit %s", contents, commit)
	}
	if err := f.mgr.CheckTree(h); err != nil {
		t.Error(err)
	}
	if got := f.mgr.inspect(context.Background(), f.pre, Abandoned{RunID: runID, NodeRunID: nodeA}); got != "" {
		t.Errorf("inspect claims %q", got)
	}
}
