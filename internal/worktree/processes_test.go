package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Neuvelia/tarmind/internal/proctree"
)

// gitStarts counts the Git commands that change something, which during a
// removal are the Git removals.
type gitStarts struct{ count int }

func (g *gitStarts) Starting() proctree.RecordEntry { g.count++; return nil }

func countedWorktree(t *testing.T, f fixture) (*Handle, *gitStarts) {
	t.Helper()
	h := f.create(t, nodeA)
	git := &gitStarts{}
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
	wantCode(t, err, CodeRemove)
	if !errors.Is(err, stuck) || git.count != 0 {
		t.Fatalf("%d Git removals: %v", git.count, err)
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
		if git.count != 0 {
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
	if len(ended) != 1 || ended[0] != h.Path() || git.count != 1 {
		t.Fatalf("ended %v, %d Git removals", ended, git.count)
	}
}
