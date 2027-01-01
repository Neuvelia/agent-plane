//go:build linux || darwin

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/app/cleanup"
	"github.com/Neuvelia/tarmind/internal/store"
)

// outsideFile is a file that no removal may touch.
func outsideFile(t *testing.T) (dir, file string) {
	t.Helper()
	dir = t.TempDir()
	file = filepath.Join(dir, "precious.txt")
	writeText(t, file, "precious\n")
	return dir, file
}

func must(t *testing.T, errs ...error) {
	t.Helper()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// removeEverything is the widest removal the command offers.
func (f cleanupFixture) removeEverything(t *testing.T) cliWorktrees {
	t.Helper()
	report, code := f.report(t, "--remove", "--include-unintegrated")
	if code != exitOK {
		t.Errorf("exit %d %+v", code, report.Items)
	}
	return report
}

// roadmap: F3.1-AC6
func TestWorktreesKeepsAWorktreeThatIsNotAsTheRunLeftIt(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		change func(t *testing.T, f cleanupFixture, path, outside string) (left string)
		reason cleanup.Reason
	}{
		"locked": {func(t *testing.T, f cleanupFixture, path, _ string) string {
			isolationGit(t, f.source, "worktree", "lock", path)
			return path
		}, cleanup.NotProven},
		"replaced with a link": {func(t *testing.T, _ cleanupFixture, path, outside string) string {
			must(t, os.Rename(path, path+".aside"), os.Symlink(outside, path))
			return path + ".aside"
		}, cleanup.NotProven},
		"replaced with a link to the source": {func(t *testing.T, f cleanupFixture, path, _ string) string {
			must(t, os.Rename(path, path+".aside"), os.Symlink(f.source, path))
			return filepath.Join(f.source, "base.txt")
		}, cleanup.NotProven},
		"another .git file": {func(t *testing.T, f cleanupFixture, path, _ string) string {
			writeText(t, filepath.Join(path, ".git"), "gitdir: "+filepath.Join(f.source, ".git")+"\n")
			return path
		}, cleanup.NotProven},
		"moved": {func(t *testing.T, f cleanupFixture, path, outside string) string {
			moved := filepath.Join(outside, filepath.Base(path))
			isolationGit(t, f.source, "worktree", "move", path, moved)
			return moved
		}, cleanup.Moved},
		"branch checked out": {func(t *testing.T, _ cleanupFixture, path, _ string) string {
			isolationGit(t, path, "checkout", "-q", "-b", "mine")
			return path
		}, cleanup.CheckedOut},
		"nested repository": {func(t *testing.T, f cleanupFixture, path, _ string) string {
			f.initRepository(t, filepath.Join(path, "nested"))
			return filepath.Join(path, "nested", "base.txt")
		}, cleanup.NotInspectable},
		"merge in progress": {func(t *testing.T, _ cleanupFixture, path, _ string) string {
			metadata := isolationGit(t, path, "rev-parse", "--absolute-git-dir")
			writeText(t, filepath.Join(metadata, "MERGE_HEAD"), isolationGit(t, path, "rev-parse", "HEAD")+"\n")
			return path
		}, cleanup.NotInspectable},
		"filter driver configured": {func(t *testing.T, f cleanupFixture, path, _ string) string {
			isolationGit(t, f.source, "config", "filter.x.clean", "cat")
			return path
		}, cleanup.NotInspectable},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newCleanupFixture(t)
			f.run(t, f.source, map[string]string{"a": "echo a >made.txt"})
			listed, _ := f.report(t)
			outside, precious := outsideFile(t)
			left := tc.change(t, f, worktreeOf(t, listed, "a").Path, outside)

			report := f.removeEverything(t)
			var found cliWorktreeItem
			for _, item := range report.Items {
				if item.Kind == kindWorktree {
					found = item
				}
			}
			wantItem(t, found, cleanup.Kept, tc.reason)
			mustExist(t, left)
			mustExist(t, precious)
			mustExist(t, filepath.Join(f.source, "base.txt"))
		})
	}
}

// roadmap: F3.1-AC6
func TestWorktreesLeavesTheUsersOwnAlone(t *testing.T) {
	f := newCleanupFixture(t)
	f.run(t, f.source, map[string]string{"a": "echo a >made.txt"})
	mine := filepath.Join(filepath.Dir(f.source), "mine")
	isolationGit(t, f.source, "worktree", "add", "-q", "-b", "mine", mine)
	writeText(t, filepath.Join(mine, "draft.txt"), "draft\n")
	writeText(t, filepath.Join(f.source, "base.txt"), "staged\n")
	isolationGit(t, f.source, "add", "base.txt")
	isolationGit(t, f.source, "update-ref", "refs/other/kept", "HEAD")
	before := isolationGit(t, f.source, "for-each-ref", "refs/heads", "refs/other") + isolationGit(t, f.source, "status", "--porcelain")

	report := f.removeEverything(t)
	for _, item := range report.Items {
		if item.Path == mine || item.State != cleanup.Removed {
			t.Errorf("item %+v", item)
		}
	}
	mustExist(t, filepath.Join(mine, "draft.txt"))
	if after := isolationGit(t, f.source, "for-each-ref", "refs/heads", "refs/other") + isolationGit(t, f.source, "status", "--porcelain"); after != before {
		t.Errorf("changed:\n%s\n---\n%s", before, after)
	}
}

// roadmap: F3.1-AC6
func TestWorktreesKeepsARefThatIsNotAsTheRunWroteIt(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		// change returns a part of the name of the ref to look for.
		change func(t *testing.T, f cleanupFixture, integrated cliWorktreeItem) string
		reason cleanup.Reason
	}{
		"moved": {func(t *testing.T, f cleanupFixture, integrated cliWorktreeItem) string {
			isolationGit(t, f.source, "update-ref", integrated.Ref, "HEAD")
			return integrated.Ref
		}, cleanup.ChangedRef},
		"symbolic": {func(t *testing.T, f cleanupFixture, integrated cliWorktreeItem) string {
			isolationGit(t, f.source, "symbolic-ref", integrated.Ref, "refs/heads/main")
			return integrated.Ref
		}, cleanup.Symbolic},
		"a symbolic ref points to it": {func(t *testing.T, f cleanupFixture, integrated cliWorktreeItem) string {
			isolationGit(t, f.source, "symbolic-ref", "refs/heads/alias", integrated.Ref)
			return integrated.Ref
		}, cleanup.CheckedOut},
		"a name the run would not write": {func(t *testing.T, f cleanupFixture, integrated cliWorktreeItem) string {
			name := "refs/tarmind/" + integrated.RunID + "/units/mine-0000000000000000"
			isolationGit(t, f.source, "update-ref", name, "HEAD")
			return name
		}, cleanup.UnexpectedName},
		"not a ref of a run": {func(t *testing.T, f cleanupFixture, _ cliWorktreeItem) string {
			isolationGit(t, f.source, "update-ref", "refs/tarmind/mine", "HEAD")
			return "refs/tarmind/mine"
		}, cleanup.UnexpectedName},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newCleanupFixture(t)
			f.run(t, f.source, map[string]string{"a": "echo a >made.txt"})
			listed, _ := f.report(t)
			ref := tc.change(t, f, refEnding(t, listed, "/integrated"))
			head := isolationGit(t, f.source, "rev-parse", "main")

			report := f.removeEverything(t)
			wantItem(t, refEnding(t, report, ref), cleanup.Kept, tc.reason)
			isolationGit(t, f.source, "rev-parse", "--verify", ref)
			if got := isolationGit(t, f.source, "rev-parse", "main"); got != head {
				t.Errorf("main moved to %s", got)
			}
		})
	}
}

// A replacement ref is not a place that holds a commit.
//
// roadmap: F3.1-AC5
func TestWorktreesDoesNotCountAReplacementAsAHolder(t *testing.T) {
	f := newCleanupFixture(t)
	f.run(t, f.source, map[string]string{"a": "echo a >made.txt"})
	listed, _ := f.report(t)
	tip := refEnding(t, listed, "/integrated").Commit
	isolationGit(t, f.source, "update-ref", "refs/replace/"+isolationGit(t, f.source, "rev-parse", "HEAD"), tip)
	report, _ := f.report(t)
	wantItem(t, refEnding(t, report, "/integrated"), cleanup.Unintegrated, cleanup.NotContained)
}

// roadmap: F3.1-AC7
func TestWorktreesJudgesAgainBeforeEachRemoval(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		change func(t *testing.T, f cleanupFixture, a cliWorktreeItem)
		reason cleanup.Reason
	}{
		"files changed": {func(t *testing.T, _ cleanupFixture, a cliWorktreeItem) {
			writeText(t, filepath.Join(a.Path, "late.txt"), "late\n")
		}, cleanup.Uncommitted},
		"a resume holds the run": {func(t *testing.T, f cleanupFixture, a cliWorktreeItem) {
			release, err := store.Store{Dir: f.store}.LockRun(a.RunID)
			must(t, err)
			t.Cleanup(func() { _ = release() })
		}, cleanup.RunRunning},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newCleanupFixture(t)
			f.run(t, f.source, map[string]string{"a": "echo a >made.txt"})
			cleaner := newWorktreeCleaner(store.Store{Dir: f.store}, f.source)
			report, err := cleaner.list(context.Background())
			must(t, err)
			a := worktreeOf(t, report, "a")
			wantItem(t, a, cleanup.Removable, cleanup.Integrated)
			tc.change(t, f, a)
			if !cleaner.removeAll(context.Background(), &report, false) {
				t.Fatal("no failure reported")
			}
			wantItem(t, worktreeOf(t, report, "a"), cleanup.Failed, tc.reason)
			mustExist(t, a.Path)
		})
	}
}

// No resume can start while an item is being removed: the run lock is held,
// and released afterwards.
//
// roadmap: F3.1-AC7
func TestWorktreesHoldsTheRunLockWhileRemoving(t *testing.T) {
	t.Parallel()
	f := newCleanupFixture(t)
	runID := f.run(t, f.source, map[string]string{"a": "echo a >made.txt"})
	runStore := store.Store{Dir: f.store}
	cleaner := newWorktreeCleaner(runStore, f.source)
	removals := 0
	cleaner.removing = func(item cliWorktreeItem) {
		removals++
		if _, err := runStore.Reopen(item.RunID); !errors.Is(err, store.ErrRunLocked) {
			t.Errorf("removing %s%s: reopen gave %v", item.Path, item.Ref, err)
		}
	}
	report, err := cleaner.list(context.Background())
	must(t, err)
	if cleaner.removeAll(context.Background(), &report, true) || removals != len(report.Items) || removals < 3 {
		t.Fatalf("%d removals %+v", removals, report.Items)
	}
	release, err := runStore.LockRun(runID)
	must(t, err, release())
}

// roadmap: F3.1-AC7
func TestWorktreesReportsARemovalThatFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes read-only directories")
	}
	f := newCleanupFixture(t)
	f.run(t, f.source, map[string]string{"a": "echo a >made.txt"})
	listed, _ := f.report(t)
	path := worktreeOf(t, listed, "a").Path
	isolationGit(t, f.source, "branch", "keep", refEnding(t, listed, "/integrated").Commit)
	lock := filepath.Join(f.source, ".git", filepath.FromSlash(refEnding(t, listed, "/integrated").Ref)+".lock")
	writeText(t, lock, "")
	sealed := filepath.Join(path, "sealed")
	writeText(t, filepath.Join(sealed, "file"), "x\n")
	must(t, os.Chmod(sealed, 0o500))
	t.Cleanup(func() { _ = os.Chmod(sealed, 0o700) })

	report, code := f.report(t, "--remove", "--include-unintegrated")
	if code != exitInternal {
		t.Fatalf("exit %d %+v", code, report.Items)
	}
	wantItem(t, worktreeOf(t, report, "a"), cleanup.Failed, cleanup.Uncommitted)
	wantItem(t, refEnding(t, report, "/integrated"), cleanup.Failed, cleanup.Contained)
	wantItem(t, refEnding(t, report, "/units/a-"), cleanup.Removed, cleanup.Contained)

	// The next call reports what is there now, and finishes once it can.
	mustExist(t, filepath.Join(sealed, "file"))
	must(t, os.Chmod(sealed, 0o700), os.Remove(lock))
	report = f.removeEverything(t)
	for _, item := range report.Items {
		if item.State != cleanup.Removed && item.State != cleanup.Kept {
			t.Errorf("item %+v", item)
		}
	}
}

// A removal that was cut off leaves files missing, no .git file, or an empty
// directory. None of that is content.
//
// roadmap: F3.1-AC7
func TestWorktreesFinishesARemovalThatWasCutOff(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		cut    func(t *testing.T, path, metadata string)
		state  cleanup.State
		reason cleanup.Reason
	}{
		"files and .git gone": {func(t *testing.T, path, _ string) {
			must(t, os.Remove(filepath.Join(path, ".git")), os.Remove(filepath.Join(path, "base.txt")))
		}, cleanup.Removed, cleanup.Integrated},
		"with a new file": {func(t *testing.T, path, _ string) {
			must(t, os.Remove(filepath.Join(path, ".git")))
			writeText(t, filepath.Join(path, "new.txt"), "new\n")
		}, cleanup.Unintegrated, cleanup.Uncommitted},
		"empty and not registered": {func(t *testing.T, path, metadata string) {
			must(t, os.RemoveAll(path), os.Mkdir(path, 0o700), os.RemoveAll(metadata))
		}, cleanup.Removed, cleanup.Empty},
		"files left and not registered": {func(t *testing.T, _, metadata string) {
			must(t, os.RemoveAll(metadata))
		}, cleanup.Kept, cleanup.NotProven},
		"directory gone": {func(t *testing.T, path, _ string) {
			must(t, os.RemoveAll(path))
		}, cleanup.Kept, cleanup.DirectoryMissing},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newCleanupFixture(t)
			f.run(t, f.source, map[string]string{"a": "echo a >made.txt"})
			listed, _ := f.report(t)
			path := worktreeOf(t, listed, "a").Path
			tc.cut(t, path, isolationGit(t, path, "rev-parse", "--absolute-git-dir"))
			report, code := f.report(t, "--remove")
			if code != exitOK {
				t.Fatalf("exit %d %+v", code, report.Items)
			}
			wantItem(t, worktreeOf(t, report, "a"), tc.state, tc.reason)
		})
	}
}

// openFIFO opens one end of a FIFO; the guard ends a test that would hang.
func openFIFO(t *testing.T, path string, flag int) *os.File {
	t.Helper()
	opened := make(chan *os.File, 1)
	go func() {
		file, err := os.OpenFile(path, flag, 0)
		if err != nil {
			file = nil
		}
		opened <- file
	}()
	select {
	case file := <-opened:
		if file == nil {
			t.Fatalf("cannot open %s", path)
		}
		t.Cleanup(func() { _ = file.Close() })
		return file
	case <-time.After(60 * time.Second): // a hang guard, not a synchronization
		t.Fatalf("nothing opened the other end of %s", path)
		return nil
	}
}

// What a killed runner left is listed and stays: the run is interrupted. While
// the runner lives the run is running.
//
// roadmap: F3.1-AC4
func TestWorktreesKeepsALiveAndAKilledRun(t *testing.T) {
	f := newCleanupFixture(t)
	fifos := t.TempDir()
	ready, hold := filepath.Join(fifos, "ready"), filepath.Join(fifos, "hold")
	must(t, syscall.Mkfifo(ready, 0o600), syscall.Mkfifo(hold, 0o600))
	script := "echo x >made.txt; echo go >" + ready + "; cat " + hold
	args := f.runArgs(f.graph(t, f.source, map[string]string{"a": script}))
	child := startCrashChild(t, "TestCrashHelperProcess", "cli", true, args...)
	openFIFO(t, ready, os.O_RDONLY)
	openFIFO(t, hold, os.O_WRONLY) // closing it at the end lets the script end

	check := func(state cleanup.RunState, reason cleanup.Reason) {
		t.Helper()
		report := f.removeEverything(t)
		a := worktreeOf(t, report, "a")
		wantItem(t, a, cleanup.Kept, reason)
		if a.RunState != state || !strings.Contains(a.Path, f.root) {
			t.Errorf("item %+v", a)
		}
		mustExist(t, filepath.Join(a.Path, "made.txt"))
	}
	check(cleanup.RunStateRunning, cleanup.RunRunning)
	child.kill()
	check(cleanup.RunStateInterrupted, cleanup.RunInterrupted)
}
