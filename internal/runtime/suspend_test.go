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
	return runSuspendedOn(t, ctx, &failingLog{}, definition, executor, change)
}

// runSuspendedOn is runSuspended with the run's log, for an executor that waits
// for its events.
func runSuspendedOn(t *testing.T, ctx context.Context, log *failingLog, definition *graph.Definition, executor runtime.Executor, change func(*runtime.Options)) suspendedRun {
	t.Helper()
	s := suspendedRun{log: log, values: &valueShelf{}}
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
// c is uncertain and b still pending, whether the end of a is recorded before the
// hangup (ADR-0106) or its result comes only after it.
//
// roadmap: F3.3-AC1, F3.3-AC2, F3.4-AC2
func TestHangupLeavesTheStoppedNodeUncertainAndTheRunOpen(t *testing.T) {
	for name, want := range map[string][]string{"a recorded before": nil, "a received after": {"node_finished a"}} {
		t.Run(name, func(t *testing.T) {
			ctx, hangUp := hangupContext(t)
			log, before := &failingLog{}, want == nil
			s := runSuspendedOn(t, ctx, log, resumableChain(), &scripted{hook: endsAround(t, log, hangUp, before)}, nil)
			s.assertSuspended(t, want...)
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
		})
	}
}

// endsAround is the hook of a run of a and c: c hangs up and is stopped by it. a
// succeeds, recorded before the hangup, or else only after the hangup is in the
// log.
func endsAround(t *testing.T, log *failingLog, hangUp func(), before bool) func(context.Context, string) error {
	runs := make(chan struct{}) // a has begun
	return func(ctx context.Context, id string) error {
		switch {
		case id == "c":
			if before {
				log.await(t, events.NodeFinished, "a")
			} else {
				<-runs
			}
			hangUp()
			<-ctx.Done()
			return ctx.Err()
		case id == "a" && !before:
			close(runs)
			<-ctx.Done()
		}
		return nil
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

// A node that failed by itself before the hangup ends the run: a resume could
// only do the same. Its end is recorded before the hangup, or after it when the
// coordinator was still recording another node.
//
// roadmap: F3.4-AC2
func TestFailureBeforeTheStopStillEndsTheRun(t *testing.T) {
	requireFailedByA := func(t *testing.T, s suspendedRun, want ...string) {
		t.Helper()
		if s.result.State != run.RunFailed || s.result.Failure == nil || s.result.Failure.NodeID != "a" {
			t.Fatalf("run %s, failure %+v", s.result.State, s.result.Failure)
		}
		if got := s.after(t); !slices.Equal(got, want) {
			t.Fatalf("after the hangup: %v, want %v", got, want)
		}
	}
	t.Run("recorded before", func(t *testing.T) {
		ctx, hangUp := hangupContext(t)
		log := &failingLog{}
		s := runSuspendedOn(t, ctx, log, resumableChain(), &scripted{hook: func(ctx context.Context, id string) error {
			if id == "a" {
				return errors.New("broken")
			}
			log.await(t, events.NodeFinished, "a")
			hangUp()
			<-ctx.Done()
			return ctx.Err()
		}}, nil)
		requireFailedByA(t, s, "run_interrupted", "node_finished c", "node_terminated b", "run_finished")
	})
	t.Run("received after", func(t *testing.T) {
		ctx, hangUp := hangupContext(t)
		log, recording, returned := &failingLog{}, make(chan struct{}), make(chan struct{})
		definition := withDeadlineOnA(resumableChain())
		definition.Nodes["first"] = definition.Nodes["c"]
		s := runSuspendedOn(t, ctx, log, definition, &scripted{hook: func(ctx context.Context, id string) error {
			switch id {
			case "a":
				<-recording
				context.AfterFunc(ctx, func() { close(returned) })
				return errors.New("broken")
			case "c":
				<-ctx.Done()
				return ctx.Err()
			}
			return nil
		}}, func(o *runtime.Options) {
			o.MaxConcurrency = 3
			o.AcceptedValues = slowValue{AcceptedValues: o.AcceptedValues, text: "first()", during: func() {
				close(recording)
				<-returned
				hangUp()
				log.await(t, events.RunInterrupted, "")
			}}
		})
		requireFailedByA(t, s, "run_interrupted", "node_finished first", "node_finished a", "node_finished c", "node_terminated b", "run_finished")
	})
}

// slowValue keeps the coordinator in the recording of the node with this value
// while during runs.
type slowValue struct {
	runtime.AcceptedValues
	text   string
	during func()
}

func (v slowValue) KeepValue(value graph.Value) (string, error) {
	if text, _ := value.AsString(); text == v.text {
		v.during()
	}
	return v.AcceptedValues.KeepValue(value)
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
