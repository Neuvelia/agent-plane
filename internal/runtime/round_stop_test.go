package runtime_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// Stops and failures between the ends of nodes that run together (ADR-0106
// decision 3, plan T4).

// A failure that is in the log is how the run ends, also when the process dies
// while a sibling still works (owner decision 2 of ADR-0106).
//
// roadmap: F3.3-AC2
func TestCrashAfterARecordedFailureOnlyFinishesTheRun(t *testing.T) {
	r := newRoundRun(t, map[string]string{"a": plainNode, "z": plainNode})
	r.run(t, context.Background(), newRoundExecutor(func(_ context.Context, id string, _ int) (bool, error) {
		if id == "a" {
			return false, errors.New("broken")
		}
		r.log.await(t, events.NodeFinished, "a")
		return true, nil
	}), nil)
	c := r.cut(r.at(t, events.NodeFinished, "a") + 1)
	for name, selection := range map[string]resume.Selection{"no selection": {}, "retry of the sibling": {Retry: []string{"z"}}} {
		t.Run(name, func(t *testing.T) {
			plan, err := resume.Build(c.log, c.facts(resume.IntegrationRef{}), selection)
			if err != nil || len(plan.Retried) != 0 {
				t.Fatalf("%v: retried %v", err, plan.Retried)
			}
			result, executed := c.resume(t, runtime.Resumption{Log: c.log, Plan: plan})
			if result.State != run.RunFailed || result.Failure.NodeID != "a" || len(executed) != 0 || nodeByID(t, result, "z").State != run.NodeCancelled {
				t.Fatalf("run %s %+v, executed %v", result.State, result.Failure, executed)
			}
		})
	}
}

// a was integrated and the red attempt of b recorded before the user cancelled:
// neither becomes a victim of the cancel. The retry of b does.
func TestCancelAfterANodeEndedKeepsItsResult(t *testing.T) {
	r, handle := newRoundRun(t, map[string]string{"a": isolatedNode, "b": loopNode, "z": plainNode}), runtime.NewCancelHandle()
	r.run(t, context.Background(), newRoundExecutor(func(ctx context.Context, id string, _ int) (bool, error) {
		if id != "z" {
			return id == "a", nil
		}
		r.log.await(t, events.NodeFinished, "a")
		r.log.await(t, events.AttemptFinished, "b")
		if _, err := handle.RequestUserCancel(); err != nil {
			t.Error(err)
		}
		<-ctx.Done()
		return false, ctx.Err()
	}), func(o *runtime.Options) { o.CancelHandle = handle })
	if r.result.State != run.RunCancelled || !slices.Equal(r.integrated(), []string{"a"}) {
		t.Fatalf("run %s, integrated %v", r.result.State, r.integrated())
	}
	r.requireOrder(t, "node_finished a", "cancel_requested ", "node_finished z")
	r.requireOrder(t, "attempt_finished b", "cancel_requested ", "node_finished b")
	if p := r.log.accepted[r.at(t, events.AttemptFinished, "b")].Payload.(events.AttemptFinishedPayload); p.Outcome != "rejected" {
		t.Errorf("the attempt of b is %s, want rejected", p.Outcome)
	}
	for id, want := range map[string]run.NodeState{"a": run.NodeSucceeded, "b": run.NodeCancelled, "z": run.NodeCancelled} {
		if got := nodeByID(t, r.result, id).State; got != want {
			t.Errorf("%s is %s, want %s", id, got, want)
		}
	}
}

// The hangup falls between the recorded end of a and the result of z, which
// succeeded although it was being stopped: both are kept.
//
// roadmap: F3.4-AC2, F3.3-AC2
func TestHangupBetweenTwoNodeEnds(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	r := newRoundRun(t, map[string]string{"a": plainNode, "z": plainNode})
	r.run(t, ctx, newRoundExecutor(func(ctx context.Context, id string, _ int) (bool, error) {
		if id == "z" {
			r.log.await(t, events.NodeFinished, "a")
			hangUp()
			<-ctx.Done()
		}
		return true, nil
	}), nil)
	r.requireOrder(t, "node_finished a", "run_interrupted ", "node_finished z")
	c := r.cut(len(r.log.accepted))
	resumption, uncertain := c.plan(t, c.facts(resume.IntegrationRef{}))
	if result, executed := c.resume(t, resumption); r.result.State != run.RunInterrupted || len(uncertain)+len(executed) != 0 || result.State != run.RunSucceeded {
		t.Fatalf("run %s, uncertain %v, resumed run %s executed %v", r.result.State, uncertain, result.State, executed)
	}
}

// b is done and waits for its turn behind a when the hangup stops a: accepted but
// not integrated is uncertain (ADR-0091 decision 3).
//
// roadmap: F3.4-AC2, F3.3-AC2
func TestHangupWhileAUnitWaitsForItsTurn(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	r, returned := newRoundRun(t, map[string]string{"a": isolatedNode, "b": isolatedNode, "m": plainNode}), make(chan struct{})
	executor := newRoundExecutor(func(ctx context.Context, id string, _ int) (bool, error) {
		switch id {
		case "m":
			<-returned
		case "a":
			r.log.await(t, events.NodeFinished, "m")
			hangUp()
			<-ctx.Done()
			return false, ctx.Err()
		}
		return true, nil
	})
	r.run(t, ctx, afterGate{executor, map[string]func(){"b": func() { close(returned) }}}, nil)
	c := r.cut(len(r.log.accepted))
	if got := undecided(t, c.log, c.facts(resume.IntegrationRef{})); r.result.State != run.RunInterrupted || !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("run %s, uncertain %v: %v", r.result.State, got, kinds(c.log))
	}
	if len(r.workspaces.integrated) != 0 || r.log.count(events.NodeFinished, "m") != 1 {
		t.Fatalf("integrated %v: %v", r.workspaces.integrated, kinds(c.log))
	}
}
