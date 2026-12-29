package runtime_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// ADR-0091: a hangup stops a resumable run without ending it.

// hangupContext is a command context and the arrival of its SIGHUP.
func hangupContext(t *testing.T) (context.Context, func()) {
	t.Helper()
	ctx, cancel := context.WithCancelCause(context.Background())
	t.Cleanup(func() { cancel(nil) })
	return ctx, func() { cancel(run.CancelCause{Reason: run.CancelInterrupt, Hangup: true}) }
}

// suspendedRun is a run that a hangup stopped, and what it stored.
type suspendedRun struct {
	result run.Result
	log    *failingLog
	values *valueShelf
}

func runSuspended(t *testing.T, ctx context.Context, definition *graph.Definition, executor runtime.Executor, change func(*runtime.Options)) suspendedRun {
	t.Helper()
	s := suspendedRun{log: &failingLog{}, values: &valueShelf{}}
	options := baseOptions(s.log, s.values)
	if change != nil {
		change(&options)
	}
	result, err := runtime.Run(ctx, definition, nil, executor, options)
	if err != nil {
		t.Fatal(err)
	}
	s.result = result
	return s
}

// after is the log from run_interrupted on: each fact as type and node.
func (s suspendedRun) after(t *testing.T) []string {
	t.Helper()
	at := slices.IndexFunc(s.log.accepted, func(e events.Event) bool { return e.Type == events.RunInterrupted })
	if at < 0 {
		t.Fatalf("no run_interrupted in %v", kinds(s.log.accepted))
	}
	return kinds(s.log.accepted[at:])
}

func kinds(log []events.Event) []string {
	names := []string{}
	for _, e := range log {
		name := string(e.Type)
		if e.NodeID != "" {
			name += " " + e.NodeID
		}
		names = append(names, name)
	}
	return names
}

// assertSuspended requires the run to have stopped with exactly these facts.
func (s suspendedRun) assertSuspended(t *testing.T, want ...string) {
	t.Helper()
	if s.result.State != run.RunInterrupted || s.result.Failure != nil || s.result.Reason != "" {
		t.Errorf("run %s (%s), failure %+v", s.result.State, s.result.Reason, s.result.Failure)
	}
	if got := s.after(t); !slices.Equal(got, append([]string{"run_interrupted"}, want...)) {
		t.Errorf("after the hangup: %v, want %v", got, want)
	}
}

func (s suspendedRun) crashed(definition *graph.Definition) crashed {
	return crashed{definition: definition, log: s.log.accepted, values: s.values}
}

// uncertain is what a resume without --retry names.
func (s suspendedRun) uncertain(t *testing.T, definition *graph.Definition) []string {
	t.Helper()
	c := s.crashed(definition)
	_, err := resume.Build(c.log, c.facts(), resume.Selection{})
	var refusal *resume.Refusal
	if !errors.As(err, &refusal) || refusal.Code != resume.CodeUncertainNodes {
		t.Fatalf("resume without a selection: %v", err)
	}
	return refusal.Nodes
}

// a has ended and c is stopped while b, which needs a, never starts: a is kept,
// c is uncertain and b still pending.
//
// roadmap: F3.3-AC1, F3.3-AC2, F3.4-AC2
func TestHangupLeavesTheStoppedNodeUncertainAndTheRunOpen(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	executor := &scripted{}
	ended := make(chan struct{})
	executor.hook = func(ctx context.Context, id string) error {
		if id != "c" {
			close(ended)
			return nil
		}
		<-ended
		hangUp()
		<-ctx.Done()
		return ctx.Err()
	}
	s := runSuspended(t, ctx, resumableChain(), executor, nil)
	s.assertSuspended(t, "node_finished a")
	if got := s.uncertain(t, resumableChain()); !slices.Equal(got, []string{"c"}) {
		t.Fatalf("uncertain %v", got)
	}
	again, log := &scripted{}, &failingLog{}
	c := s.crashed(resumableChain())
	if result := c.resume(t, c.retry(t, "c"), again, log); result.State != run.RunSucceeded {
		t.Fatalf("resumed run %s: %+v", result.State, result.Failure)
	}
	if got := again.sortedCalls(); !slices.Equal(got, []string{"b", "c"}) {
		t.Fatalf("the resume executed %v", got)
	}
}

// Without accepted values nothing could be resumed, so the run is cancelled.
//
// roadmap: F3.4-AC2
func TestHangupCancelsARunThatCannotBeResumed(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	s := runSuspended(t, ctx, resumableChain(), &scripted{hook: func(ctx context.Context, _ string) error {
		hangUp()
		<-ctx.Done()
		return ctx.Err()
	}}, func(o *runtime.Options) { o.AcceptedValues = nil })
	if s.result.State != run.RunCancelled || s.result.Reason != run.CancelInterrupt || s.log.count(events.RunInterrupted, "") != 0 {
		t.Fatalf("run %s (%s): %v", s.result.State, s.result.Reason, kinds(s.log.accepted))
	}
}

// A run whose nodes had all succeeded is not finished either; the resume starts
// nothing and finishes it.
//
// roadmap: F3.3-AC1
func TestHangupAfterTheLastSuccessLeavesTheEndToTheResume(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	executor := &scripted{hook: func(_ context.Context, id string) error {
		if id == "b" {
			hangUp()
		}
		return nil
	}}
	s := runSuspended(t, ctx, resumableChain(), executor, nil)
	s.assertSuspended(t, "node_finished b")
	again := &scripted{}
	c := s.crashed(resumableChain())
	if result := c.resume(t, c.retry(t), again, &failingLog{}); result.State != run.RunSucceeded || len(again.calls) != 0 {
		t.Fatalf("resumed run %s executed %v", result.State, again.calls)
	}
}

// A node that failed by itself ends the run: a resume could only do the same.
//
// roadmap: F3.4-AC2
func TestFailureBeforeTheStopStillEndsTheRun(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	definition, returned := withDeadlineOnA(resumableChain()), make(chan struct{})
	s := runSuspended(t, ctx, definition, &scripted{hook: func(ctx context.Context, id string) error {
		if id == "a" {
			context.AfterFunc(ctx, func() { close(returned) })
			return errors.New("broken")
		}
		<-returned
		hangUp()
		<-ctx.Done()
		return ctx.Err()
	}}, nil)
	if s.result.State != run.RunFailed || s.result.Failure == nil || s.result.Failure.NodeID != "a" {
		t.Fatalf("run %s, failure %+v", s.result.State, s.result.Failure)
	}
	if got, want := s.after(t), []string{"run_interrupted", "node_finished a", "node_finished c", "node_terminated b", "run_finished"}; !slices.Equal(got, want) {
		t.Fatalf("after the hangup: %v, want %v", got, want)
	}
}

// The producer of the first attempt is stopped: the attempt ends as cancelled,
// the node has no end and no second attempt starts.
//
// roadmap: F3.4-AC2, F3.3-AC2
func TestHangupEndsTheAttemptButNotItsNode(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	adapter := newLoopAdapter()
	produce := adapter.produce
	adapter.produce = hangingUp(hangUp, produce)
	s := runSuspended(t, ctx, loopDefinition(3), compose(adapter), nil)
	if s.result.State != run.RunInterrupted || s.log.count(events.AttemptStarted, "work") != 1 {
		t.Fatalf("run %s: %v", s.result.State, kinds(s.log.accepted))
	}
	last := s.log.accepted[len(s.log.accepted)-1]
	if p, ok := last.Payload.(events.AttemptFinishedPayload); !ok || p.Outcome != "cancelled" {
		t.Fatalf("the log ends with %+v", last)
	}
	if got := s.uncertain(t, loopDefinition(3)); !slices.Equal(got, []string{"work"}) {
		t.Fatalf("uncertain %v", got)
	}
}

// A hangup before run_started stores nothing, neither for a run nor for a
// resume.
//
// roadmap: F3.4-AC2
func TestHangupBeforeTheStartRecordsNothing(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	hangUp()
	log := &failingLog{}
	if _, err := runtime.Run(ctx, resumableChain(), nil, &scripted{}, resumableOptions(log, &valueShelf{})); !errors.Is(err, context.Canceled) {
		t.Errorf("run: %v", err)
	}
	c := interruptedAtB(t)
	if _, err := runtime.Resume(ctx, c.definition, c.retry(t, "b"), &scripted{}, baseOptions(log, c.values)); !errors.Is(err, context.Canceled) {
		t.Errorf("resume: %v", err)
	}
	if len(log.accepted) != 0 {
		t.Errorf("recorded %v", kinds(log.accepted))
	}
}

// Each process records its own hangup, and the run stays resumable.
//
// roadmap: F3.3-AC2
func TestResumedRunCanBeSuspendedAgain(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	c := interruptedAtB(t)
	log := &failingLog{}
	stop := &scripted{hook: func(ctx context.Context, _ string) error { hangUp(); <-ctx.Done(); return ctx.Err() }}
	result, err := runtime.Resume(ctx, c.definition, c.retry(t, "b"), stop, baseOptions(log, c.values))
	if err != nil || result.State != run.RunInterrupted || log.count(events.RunInterrupted, "") != 1 {
		t.Fatalf("%v %s %v", err, result.State, kinds(log.accepted))
	}
	c.log = append(slices.Clone(c.log), log.accepted...)
	if result := c.resume(t, c.retry(t, "b"), &scripted{}, &failingLog{}); result.State != run.RunSucceeded {
		t.Fatalf("resumed run %s: %+v", result.State, result.Failure)
	}
}
