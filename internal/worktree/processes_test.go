package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func countedWorktree(t *testing.T, f fixture) (*Handle, *gitCalls) {
	t.Helper()
	h := f.create(t, nodeA)
	git := &gitCalls{}
	h.src.Recorder = git
	return h, git
}

// processes is a fake of the Processes port.
type processes func(directory string) error

func (p processes) End(_ context.Context, directory string) error { return p(directory) }

// roadmap: F3.1-AC9
func TestAWorktreeWhoseProcessesCannotBeEndedIsKept(t *testing.T) {
	f := newFixture(t)
	h, git := countedWorktree(t, f)
	stuck := errors.New("a process tree is not empty")
	f.mgr.EndProcessesWith(processes(func(string) error { return stuck }))
	err := f.mgr.Remove(context.Background(), h)
	wantCode(t, err, CodeProcessAlive)
	if !errors.Is(err, stuck) || git.started != 0 {
		t.Fatalf("%d Git removals: %v", git.started, err)
	}
	if _, err := os.Stat(filepath.Join(h.Path(), "a.txt")); err != nil {
		t.Fatal(err)
	}
	if f.mgr.requireLive(h) != nil {
		t.Fatal("the handle is no longer tracked")
	}
}

// roadmap: F3.1-AC9
func TestProcessesEndBeforeTheWorktreeIsRemoved(t *testing.T) {
	f := newFixture(t)
	h, git := countedWorktree(t, f)
	var ended []string
	f.mgr.EndProcessesWith(processes(func(directory string) error {
		if git.started != 0 {
			t.Error("Git ran before the processes ended")
		}
		ended = append(ended, directory)
		return nil
	}))
	if err := f.mgr.Remove(context.Background(), h); err != nil {
		t.Fatal(err)
	}
	// A handle that is no longer live ends nothing.
	wantCode(t, f.mgr.Remove(context.Background(), h), CodeInvalidInput)
	if len(ended) != 1 || ended[0] != h.Path() || git.started != 1 {
		t.Fatalf("ended %v, %d Git removals", ended, git.started)
	}
}

// The jobs are asked again before a retry of a failed removal, so what Git left
// stays while one cannot be emptied.
//
// roadmap: F3.1-AC9
func TestARetryDeletesNothingWhileAJobCannotBeEnded(t *testing.T) {
	f := newRemovalFixture(t)
	restore := f.failGit(t)
	f.onWait = restore
	asked := 0
	f.mgr.EndProcessesWith(processes(func(string) error {
		if asked++; asked == 1 {
			return nil // before Git
		}
		return errors.New("a process tree is not empty")
	}))
	wantCode(t, f.mgr.Remove(context.Background(), f.h), CodeProcessAlive)
	if _, err := os.Stat(filepath.Join(f.h.Path(), "dir", "new.txt")); err != nil {
		t.Fatal(err)
	}
	if asked != 2 || f.waits != 1 || f.calls.started != 1 {
		t.Fatalf("asked %d, waits %d, git calls %d", asked, f.waits, f.calls.started)
	}
}
