package runtime_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// Hangups that arrive exactly while a chosen event is written, where no executor
// could place them.

// hangUpAt hangs up while the first event of kind is stored; fail then refuses
// that event.
func hangUpAt(kind events.Type, hangUp func(), fail error) func(*runtime.Options) {
	return func(o *runtime.Options) {
		persist, done := o.Persist, false
		o.Persist = func(e events.Event) error {
			if e.Type != kind || done {
				if done && fail != nil {
					return fail
				}
				return persist(e)
			}
			done = true
			hangUp()
			if fail != nil {
				return fail
			}
			return persist(e)
		}
	}
}

// Nothing new starts after the hangup, whatever was just beginning.
//
// roadmap: F3.4-AC2, F3.3-AC2
func TestNothingStartsAfterTheHangup(t *testing.T) {
	fresh := []events.Type{events.NodeReady, events.NodeStarted, events.AttemptStarted}
	for _, kind := range append([]events.Type{events.RunStarted}, fresh...) {
		for name, definition := range map[string]*graph.Definition{"chain": resumableChain(), "loop": loopDefinition(3)} {
			t.Run(string(kind)+"/"+name, func(t *testing.T) {
				if kind == events.AttemptStarted && name == "chain" {
					t.Skip("a node without a loop has no attempts")
				}
				ctx, hangUp := hangupContext(t)
				var executor runtime.Executor = &scripted{}
				if name == "loop" {
					executor = compose(newLoopAdapter())
				}
				s := runSuspended(t, ctx, definition, executor, hangUpAt(kind, hangUp, nil))
				if s.result.State != run.RunInterrupted {
					t.Fatalf("run %s: %v", s.result.State, kinds(s.log.accepted))
				}
				at := slices.IndexFunc(s.log.accepted, func(e events.Event) bool { return e.Type == kind })
				for _, e := range s.log.accepted[at+1:] {
					if slices.Contains(fresh, e.Type) || e.Type == events.RunFinished {
						t.Fatalf("after the hangup: %v", kinds(s.log.accepted[at+1:]))
					}
				}
			})
		}
	}
}

// A user cancel that is already recorded stays the cause, even when the hangup is
// the first to cancel the context.
//
// roadmap: F3.4-AC2
func TestHangupWhileAUserCancelIsStoredChangesNothing(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	handle := runtime.NewCancelHandle()
	s := runSuspended(t, ctx, oneNode(), &scripted{hook: func(ctx context.Context, _ string) error {
		if _, err := handle.RequestUserCancel(); err != nil {
			t.Error(err)
		}
		<-ctx.Done()
		return ctx.Err()
	}}, func(o *runtime.Options) {
		o.CancelHandle = handle
		hangUpAt(events.CancelRequested, hangUp, nil)(o)
	})
	if s.result.State != run.RunCancelled || s.result.Reason != run.CancelUserCancel || s.log.count(events.RunInterrupted, "") != 0 {
		t.Fatalf("run %s (%s): %v", s.result.State, s.result.Reason, kinds(s.log.accepted))
	}
}

// The log is lost while an attempt begins and the hangup arrives: the node was
// being stopped, so it does not fail.
//
// roadmap: F3.4-AC2, F3.3-AC2
func TestLostLogAtAnAttemptDuringTheHangup(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	s := runSuspended(t, ctx, loopDefinition(3), compose(newLoopAdapter()), hangUpAt(events.AttemptInput, hangUp, errors.New("disk full")))
	if s.result.State != run.RunInterrupted || s.result.PersistError == nil {
		t.Fatalf("run %s, persist %v, failure %+v", s.result.State, s.result.PersistError, s.result.Failure)
	}
}

// The last moment before run_finished: every node succeeded and the source check
// of an isolated run is being reported.
//
// roadmap: F3.3-AC1
func TestHangupJustBeforeTheEndLeavesTheRunOpen(t *testing.T) {
	source := shellRepo(t)
	ctx, hangUp := hangupContext(t)
	definition := shellUnits(map[string]graph.NodeDefinition{"a": isolatedShell(source, "echo x >'"+source+"/changed.txt'"+accept, 1)})
	s := runSuspended(t, ctx, definition, shellRunner{agents: compose(newLoopAdapter())}, func(o *runtime.Options) {
		o.Workspaces = newGitWorkspaces(t)
		hangUpAt(events.SourceWorkspaceChanged, hangUp, nil)(o)
	})
	if s.log.count(events.NodeFinished, "a") != 1 {
		t.Fatalf("%v", kinds(s.log.accepted))
	}
	s.assertSuspended(t)
}
