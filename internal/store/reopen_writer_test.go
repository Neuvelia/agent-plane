package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
)

func TestReopenedWriterRefusesEventsThatDoNotContinueTheLog(t *testing.T) {
	cases := map[string]struct {
		before []events.Event
		bad    events.Event
	}{
		"first is not run_resumed": {bad: ready(runA, 3)},
		"another run":              {bad: resumed(runB, 3)},
		"sequence repeated":        {bad: resumed(runA, 2)},
		"sequence lower":           {bad: resumed(runA, 1)},
		"later event repeats":      {before: []events.Event{resumed(runA, 3)}, bad: ready(runA, 3)},
		"later event of other run": {before: []events.Event{resumed(runA, 3)}, bad: ready(runB, 4)},
		"after run_finished":       {before: []events.Event{resumed(runA, 3), finished(runA, 4, "failed", reopenAt)}, bad: ready(runA, 5)},
		"second run_resumed":       {before: []events.Event{resumed(runA, 3)}, bad: resumed(runA, 4)},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s, path := interrupted(t)
			w := proceed(t, s)
			appendAll(t, w, tc.before...)
			before := readBytes(t, path)
			err := w.Append(tc.bad)
			if err == nil || readBytes(t, path) != before {
				t.Fatalf("refusal must write nothing: %v", err)
			}
			if again := w.Append(resumed(runA, 20)); !errors.Is(again, err) {
				t.Fatalf("the refusal must latch: %v", again)
			}
			entries, rerr := os.ReadDir(s.Dir)
			if rerr != nil || len(entries) != 2 { // the run and store.json
				t.Fatalf("%v %v", rerr, entries)
			}
		})
	}
}

func TestClosedReopenedWriterCreatesNoRun(t *testing.T) {
	s, _ := interrupted(t)
	w := proceed(t, s)
	closeWriter(t, w)
	if err := w.Append(started(runB, reopenAt)); err == nil {
		t.Fatal("append after Close succeeded")
	}
	if _, err := os.Lstat(filepath.Join(s.Dir, runB)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a new run directory appeared: %v", err)
	}
}

// The Writer owns the lock after Proceed: closing the Reopening, as a deferred
// Close does, must not let a second writer in.
func TestCloseAfterProceedKeepsTheWritersLock(t *testing.T) {
	s, _ := interrupted(t)
	s.lockPause = func(time.Duration) {}
	r := reopen(t, s)
	w, err := r.Proceed()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeWriter(t, w) })
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if second, err := s.Reopen(runA); !errors.Is(err, ErrRunLocked) {
		if err == nil {
			err = second.Close()
		}
		t.Fatalf("a second reopen got in: %v", err)
	}
}

// A resumable run stays resumable when it is reopened: the resume's accepted
// values are kept too. Another run keeps none.
func TestReopenedWriterKeepsValuesOfAResumableRunOnly(t *testing.T) {
	resumable := Store{Dir: t.TempDir()}
	first := openResumableRun(t, resumable, testManifest(t), nil)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	w := proceed(t, resumable)
	appendAll(t, w, resumed(runA, 2))
	hash := keepValue(t, w, graph.NewStringValue("later"))
	if value, state, err := resumable.ReadValue(runA, hash); err != nil || state != resume.ValueFileVerified {
		t.Fatalf("%v %v %v", value, state, err)
	}

	plain, _ := interrupted(t)
	other := proceed(t, plain)
	appendAll(t, other, resumed(runA, 3))
	if _, err := other.KeepValue(graph.NewStringValue("x")); !errors.Is(err, errNotResumable) {
		t.Fatalf("KeepValue = %v", err)
	}
}
