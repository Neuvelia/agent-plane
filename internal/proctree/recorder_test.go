package proctree

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

// fakeRecorder keeps every entry; one value serves concurrent starts.
type fakeRecorder struct {
	onStarted func(Identity) // runs inside Started when set
	mu        sync.Mutex
	entries   []*fakeEntry
}

type fakeEntry struct {
	recorder *fakeRecorder
	calls    []string
	id       Identity
}

func (r *fakeRecorder) Starting() RecordEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := &fakeEntry{recorder: r, calls: []string{"starting"}}
	r.entries = append(r.entries, e)
	return e
}

func (e *fakeEntry) Started(id Identity) {
	if e.recorder.onStarted != nil {
		e.recorder.onStarted(id)
	}
	e.recorder.mu.Lock()
	defer e.recorder.mu.Unlock()
	e.calls, e.id = append(e.calls, "started"), id
}

func (e *fakeEntry) Ended() {
	e.recorder.mu.Lock()
	defer e.recorder.mu.Unlock()
	e.calls = append(e.calls, "ended")
}

// only returns the single entry's identity after checking its calls.
func (r *fakeRecorder) only(t *testing.T, want ...string) Identity {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.entries) != 1 {
		t.Fatalf("recorded %d processes; want 1", len(r.entries))
	}
	if got := r.entries[0].calls; !slices.Equal(got, want) {
		t.Fatalf("recorder calls = %v; want %v", got, want)
	}
	return r.entries[0].id
}

func TestRecorderSeesAFailedStartAsEndedWithoutStarted(t *testing.T) {
	notExecutable := filepath.Join(t.TempDir(), "plain")
	if err := os.WriteFile(notExecutable, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Run("binary not found", func(t *testing.T) {
		recorder := &fakeRecorder{}
		_, err := StartRecorded(exec.Command("agentplane-proctree-no-such-binary"), nil, recorder)
		var execErr *exec.Error
		if !errors.As(err, &execErr) {
			t.Fatalf("start error %T must stay *exec.Error", err)
		}
		recorder.only(t, "starting", "ended")
	})
	t.Run("operating system refuses", func(t *testing.T) {
		recorder := &fakeRecorder{}
		_, err := StartRecorded(&exec.Cmd{Path: notExecutable}, nil, recorder)
		var pathErr *fs.PathError
		if !errors.As(err, &pathErr) {
			t.Fatalf("start error %T must stay *fs.PathError", err)
		}
		recorder.only(t, "starting", "ended")
	})
}

func TestRecorderIsNotCalledWhenPrepareFails(t *testing.T) {
	recorder := &fakeRecorder{}
	refuse := func(*exec.Cmd) error { return errors.New("refused") }
	if _, err := StartRecorded(helperCmd("exit"), refuse, recorder); err == nil {
		t.Fatal("StartRecorded ignored a Prepare error")
	}
	if len(recorder.entries) != 0 {
		t.Fatal("a process that was never going to start was recorded")
	}
}

func TestATreeThatWasNeverStartedIsEmpty(t *testing.T) {
	var tree *Tree
	if !tree.Empty() || !new(Tree).Empty() {
		t.Fatal("a tree without a process must be empty")
	}
}
