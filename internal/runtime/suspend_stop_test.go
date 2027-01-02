package runtime_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// hangingUp hangs up in the first attempt and waits for the stop.
func hangingUp(hangUp func(), produce producer) producer {
	return func(ctx context.Context, in agent.AgentExecutionInput, n int) (agent.AgentExecutionOutput, error) {
		if n > 1 {
			return produce(ctx, in, n)
		}
		hangUp()
		<-ctx.Done()
		return agent.AgentExecutionOutput{}, ctx.Err()
	}
}

type producer = func(context.Context, agent.AgentExecutionInput, int) (agent.AgentExecutionOutput, error)

// oneNode is a graph of the single Shell node work.
func oneNode() *graph.Definition {
	return &graph.Definition{ID: "one", Inputs: map[string]graph.InputDefinition{}, Outputs: map[string]graph.OutputDefinition{}, Edges: []graph.EdgeDefinition{},
		Nodes: map[string]graph.NodeDefinition{"work": {Type: "shell", Outputs: map[string]graph.PortDefinition{"value": {Type: graph.ValueTypeString}}}}}
}

// leakedStop is the error of a stop that left a process alive.
type leakedStop struct{ error }

func (leakedStop) ProcessTermination() *proctree.Outcome {
	return &proctree.Outcome{Method: proctree.MethodForced, Leaked: 1}
}

func (e leakedStop) Unwrap() error { return e.error }

// A stop that failed is not a failure of the node: the leak is recorded and the
// node stays uncertain.
//
// roadmap: F3.4-AC1, F3.4-AC2
func TestFailedStopLeavesTheNodeUncertain(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	s := runSuspended(t, ctx, oneNode(), &scripted{hook: func(ctx context.Context, _ string) error {
		hangUp()
		<-ctx.Done()
		return leakedStop{&proctree.LeakError{Leaked: 1}}
	}}, nil)
	s.assertSuspended(t, "process_terminated work")
	last := s.log.accepted[len(s.log.accepted)-1]
	if p := last.Payload.(events.ProcessTerminatedPayload); p.Leaked != 1 {
		t.Fatalf("%+v", p)
	}
	if got := s.uncertain(t, oneNode()); !slices.Equal(got, []string{"work"}) {
		t.Fatalf("uncertain %v", got)
	}
}

// withDeadlineOnA gives node a a distant deadline. Only a node with a deadline has
// a context of its own, whose end proves that its call returned.
func withDeadlineOnA(definition *graph.Definition) *graph.Definition {
	a, limit := definition.Nodes["a"], 600
	a.TimeoutSeconds = &limit
	definition.Nodes["a"] = a
	return definition
}

// A process that outlived its node before any stop is the node's own failure.
func TestLeakBeforeTheHangupStaysAFailure(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	definition, returned := withDeadlineOnA(resumableChain()), make(chan struct{})
	s := runSuspended(t, ctx, definition, &scripted{hook: func(ctx context.Context, id string) error {
		if id == "a" {
			context.AfterFunc(ctx, func() { close(returned) })
			return leakedStop{&proctree.LeakError{Leaked: 1}}
		}
		<-returned
		hangUp()
		<-ctx.Done()
		return ctx.Err()
	}}, nil)
	if s.result.State != run.RunFailed || s.result.Failure.NodeID != "a" {
		t.Fatalf("run %s: %v", s.result.State, kinds(s.log.accepted))
	}
}

// roadmap: F3.4-AC1, F3.4-AC2
func TestExecutorIgnoringTheHangupLeavesTheNodeUncertain(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	release := make(chan struct{})
	defer close(release)
	s := runSuspended(t, ctx, oneNode(), &scripted{hook: func(context.Context, string) error {
		hangUp()
		<-release
		return nil
	}}, func(o *runtime.Options) { o.TimeLimits.AbandonBound = 30 * time.Millisecond })
	s.assertSuspended(t, "executor_abandoned work")
	if got := s.uncertain(t, oneNode()); !slices.Equal(got, []string{"work"}) {
		t.Fatalf("uncertain %v", got)
	}
}

// Wherever the log fails, the stop goes on, nothing else starts and the stored
// log never claims an end that did not happen.
//
// roadmap: F3.4-AC1, F3.3-AC2
func TestLogFailureDuringTheStop(t *testing.T) {
	for name, before := range map[string]bool{"a recorded before": true, "a received after": false} {
		t.Run(name, func(t *testing.T) {
			attempt := func(failAt int) (suspendedRun, []string) {
				ctx, hangUp := hangupContext(t)
				log := &failingLog{failAt: failAt}
				hook := endsAround(t, log, hangUp, before)
				executor := &scripted{hook: func(ctx context.Context, id string) error {
					if err := hook(ctx, id); err != nil {
						return leakedStop{err}
					}
					return nil
				}}
				s := runSuspendedOn(t, ctx, log, resumableChain(), executor, nil)
				return s, executor.sortedCalls()
			}
			complete, _ := attempt(0)
			first := slices.IndexFunc(complete.result.Events, func(e events.Event) bool { return e.Type == events.RunInterrupted }) + 1
			if first == 0 || len(complete.result.Events) < first+1 {
				t.Fatalf("complete run: %v", kinds(complete.result.Events))
			}
			for failAt := first; failAt <= len(complete.result.Events); failAt++ {
				s, calls := attempt(failAt)
				if s.result.PersistError == nil || s.result.State != run.RunInterrupted || !slices.Equal(calls, []string{"a", "c"}) {
					t.Errorf("failAt %d: run %s, persist %v, executed %v", failAt, s.result.State, s.result.PersistError, calls)
				}
				for _, e := range s.result.Events {
					if e.Type == events.RunFinished || e.Type == events.NodeFinished && e.NodeID == "c" {
						t.Errorf("failAt %d: %v", failAt, kinds(s.result.Events))
					}
				}
			}
		})
	}
}

// A node deadline that fired just before the hangup leaves the node uncertain.
//
// roadmap: F3.4-AC2
func TestNodeDeadlineBeforeTheHangup(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	definition, limit := oneNode(), 1
	node := definition.Nodes["work"]
	node.TimeoutSeconds = &limit
	definition.Nodes["work"] = node
	s := runSuspended(t, ctx, definition, &scripted{hook: func(ctx context.Context, _ string) error {
		<-ctx.Done() // the node's deadline
		hangUp()
		return ctx.Err()
	}}, func(o *runtime.Options) { o.TimeLimits.SecondUnit = 20 * time.Millisecond })
	s.assertSuspended(t)
	if s.log.count(events.CancelRequested, "work") != 1 {
		t.Fatalf("%v", kinds(s.log.accepted))
	}
	if got := s.uncertain(t, definition); !slices.Equal(got, []string{"work"}) {
		t.Fatalf("uncertain %v", got)
	}
}

// The first cause decides: a run limit that passes during the stop changes
// nothing, and a hangup after the run limit does not save the run.
//
// roadmap: F3.4-AC2
func TestRunLimitAndHangupKeepTheFirstCause(t *testing.T) {
	limited := func(seconds int) (*graph.Definition, func(*runtime.Options)) {
		definition := oneNode()
		definition.Limits = &graph.LimitsDefinition{RunTimeoutSeconds: &seconds}
		return definition, func(o *runtime.Options) { o.TimeLimits.SecondUnit = 20 * time.Millisecond }
	}
	t.Run("hangup first", func(t *testing.T) {
		ctx, hangUp := hangupContext(t)
		definition, options := limited(1)
		s := runSuspended(t, ctx, definition, &scripted{hook: func(ctx context.Context, _ string) error {
			hangUp()
			<-ctx.Done()
			<-time.After(60 * time.Millisecond) // the limit itself has to pass
			return ctx.Err()
		}}, options)
		s.assertSuspended(t)
	})
	t.Run("limit first", func(t *testing.T) {
		ctx, hangUp := hangupContext(t)
		definition, options := limited(1)
		s := runSuspended(t, ctx, definition, &scripted{hook: func(ctx context.Context, _ string) error {
			<-ctx.Done()
			hangUp()
			return ctx.Err()
		}}, options)
		if s.result.State != run.RunCancelled || s.result.Reason != run.CancelRunTimeout || s.log.count(events.RunInterrupted, "") != 0 {
			t.Fatalf("run %s (%s): %v", s.result.State, s.result.Reason, kinds(s.log.accepted))
		}
	})
}

// roadmap: F3.4-AC2
func TestUserCancelAndHangupKeepTheFirstCause(t *testing.T) {
	stopWith := func(t *testing.T, stop func(hangUp func(), handle *runtime.CancelHandle)) suspendedRun {
		ctx, hangUp := hangupContext(t)
		handle := runtime.NewCancelHandle()
		return runSuspended(t, ctx, oneNode(), &scripted{hook: func(ctx context.Context, _ string) error {
			stop(hangUp, handle)
			<-ctx.Done()
			return ctx.Err()
		}}, func(o *runtime.Options) { o.CancelHandle = handle })
	}
	request := func(handle *runtime.CancelHandle, want runtime.CancelStatus) {
		if outcome, err := handle.RequestUserCancel(); err != nil || outcome.Status != want {
			t.Errorf("user cancel: %+v %v, want %s", outcome, err, want)
		}
	}
	cancelled := stopWith(t, func(hangUp func(), handle *runtime.CancelHandle) {
		request(handle, runtime.CancelRecorded)
		hangUp()
	})
	if cancelled.result.State != run.RunCancelled || cancelled.result.Reason != run.CancelUserCancel {
		t.Errorf("user cancel first: run %s (%s)", cancelled.result.State, cancelled.result.Reason)
	}
	stopWith(t, func(hangUp func(), handle *runtime.CancelHandle) {
		hangUp()
		request(handle, runtime.CancelRunEnded)
	}).assertSuspended(t)
}

// The scheduler returns with live delivery ended: the reader has a prefix of the
// log, and closing the channel cannot meet a late event.
//
// roadmap: F3.4-AC2
func TestLiveDeliveryEndsWithASuspendedRun(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	live, delivered := make(chan events.Event), make(chan []events.Event, 1)
	started := make(chan struct{})
	go func() {
		var got []events.Event
		for e := range live {
			got = append(got, e)
			if e.Type == events.NodeStarted {
				close(started)
			}
		}
		delivered <- got
	}()
	s := runSuspended(t, ctx, oneNode(), &scripted{hook: func(ctx context.Context, _ string) error {
		<-started // the reader has at least this prefix
		hangUp()
		<-ctx.Done()
		return leakedStop{ctx.Err()}
	}}, func(o *runtime.Options) { o.LiveEvents = live })
	close(live)
	got := <-delivered
	if len(got) == 0 || len(got) > len(s.log.accepted) || !slices.Equal(kinds(got), kinds(s.log.accepted[:len(got)])) {
		t.Fatalf("delivered %v of %v", kinds(got), kinds(s.log.accepted))
	}
}
