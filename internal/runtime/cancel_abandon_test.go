package runtime

import (
	"context"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/proctree"
)

// An executor that ignores a typed run cancel cause other than a timeout cannot
// hold the scheduler past the abandon bound either (F3.4, ADR-0044).
//
// roadmap: F3.4-AC2
func TestAbandonedExecutorUnderTypedRunCancelIsCancelledAndRecordedAsAbandoned(t *testing.T) {
	for _, reason := range []run.CancelReason{run.CancelInterrupt, run.CancelUserCancel} {
		t.Run(string(reason), func(t *testing.T) {
			release := make(chan struct{})
			started := make(chan struct{})
			exec := executorFunc(func(context.Context, string, graph.NodeDefinition, map[string]graph.Value) (map[string]graph.Value, error) {
				close(started)
				<-release
				return map[string]graph.Value{"late": graph.NewStringValue("value")}, nil
			})
			def := definition(map[string]graph.NodeDefinition{"stuck": {Type: "shell"}})
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			done := make(chan run.Result, 1)
			go func() {
				r, _ := Run(ctx, def, nil, exec, timeoutOptions(50*time.Millisecond))
				done <- r
			}()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				close(release)
				t.Fatal("executor never started")
			}
			cancel(run.CancelCause{Reason: reason})
			var result run.Result
			select {
			case result = <-done:
			case <-time.After(5 * time.Second):
				close(release)
				t.Fatalf("scheduler held by an executor that ignores %s", reason)
			}
			// Release the executor and let its late result prove it is discarded.
			close(release)
			if result.State != run.RunCancelled || result.Reason != reason {
				t.Fatalf("run = %v reason %q", result.State, result.Reason)
			}
			n := nodeResult(t, result, "stuck")
			if n.State != run.NodeCancelled || n.Failure != nil || n.Reason != reason || len(n.Outputs) != 0 {
				t.Fatalf("node = %+v", n)
			}
			assertAbandonedUnderRunCancel(t, result, "stuck", string(reason))
		})
	}
}

// assertAbandonedUnderRunCancel checks one executor_abandoned with reason and
// the bound, and the order cancel_requested < executor_abandoned < node terminal
// < run_finished with a strictly increasing sequence.
func assertAbandonedUnderRunCancel(t *testing.T, result run.Result, node, reason string) {
	t.Helper()
	abandoned, finishedRuns := 0, 0
	at := -1
	for i, e := range result.Events {
		if i > 0 && e.Sequence <= result.Events[i-1].Sequence {
			t.Fatalf("sequence not increasing at %d: %d after %d", i, e.Sequence, result.Events[i-1].Sequence)
		}
		switch e.Type {
		case events.ExecutorAbandoned:
			abandoned, at = abandoned+1, i
			if p := e.Payload.(events.ExecutorAbandonedPayload); e.NodeID != node || p.Reason != reason || p.BoundMS != 50 {
				t.Fatalf("executor_abandoned = %+v on %q", p, e.NodeID)
			}
		case events.RunFinished:
			finishedRuns++
		}
	}
	request := eventIndex(result, events.CancelRequested, "")
	terminal := max(eventIndex(result, events.NodeFinished, node), eventIndex(result, events.NodeTerminated, node))
	finished := eventIndex(result, events.RunFinished, "")
	if abandoned != 1 || finishedRuns != 1 {
		t.Fatalf("executor_abandoned count %d, run_finished count %d", abandoned, finishedRuns)
	}
	if request < 0 || request >= at || at >= terminal || terminal >= finished {
		t.Fatalf("order: cancel_requested %d, executor_abandoned %d, node terminal %d, run_finished %d", request, at, terminal, finished)
	}
}

// A bare context.Canceled has no typed cause, so there is no valid
// executor_abandoned reason: an executor that ignores the cancel for longer than
// the abandon bound is still waited for, not abandoned.
func TestBareContextCancelIsNotAbandoned(t *testing.T) {
	const bound = 50 * time.Millisecond
	started, release := make(chan struct{}), make(chan struct{})
	exec := executorFunc(func(ctx context.Context, _ string, _ graph.NodeDefinition, _ map[string]graph.Value) (map[string]graph.Value, error) {
		close(started)
		<-release
		return nil, ctx.Err()
	})
	def := definition(map[string]graph.NodeDefinition{"slow": {Type: "shell"}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan run.Result, 1)
	go func() {
		r, _ := Run(ctx, def, nil, exec, timeoutOptions(bound))
		done <- r
	}()
	<-started
	cancel()
	// The run must still be held well past the bound. A timer is acceptable here:
	// proving that something does not happen has no channel to wait on.
	select {
	case <-done:
		close(release)
		t.Fatal("a bare cancel must keep waiting for the executor")
	case <-time.After(4 * bound):
	}
	close(release)
	result := <-done
	for _, typ := range []events.Type{events.ExecutorAbandoned, events.CancelRequested} {
		for _, node := range []string{"", "slow"} {
			if i := eventIndex(result, typ, node); i >= 0 {
				t.Fatalf("unexpected %s at %d", typ, i)
			}
		}
	}
	if n := nodeResult(t, result, "slow"); n.State != run.NodeCancelled {
		t.Fatalf("node = %+v", n)
	}
}

// The abandon bound follows the grace: the process tree gets its SIGTERM grace
// and the forced kill before the executor is given up on (ADR-0028).
// roadmap: F3.4-AC1
func TestAbandonBoundForIsGracePlusTwoSeconds(t *testing.T) {
	for _, grace := range []time.Duration{time.Second, 5 * time.Second, 90 * time.Second} {
		if got, want := AbandonBoundFor(grace), grace+2*time.Second; got != want {
			t.Errorf("AbandonBoundFor(%s) = %s, want %s", grace, got, want)
		}
	}
	if got := AbandonBoundFor(0); got != defaultAbandonBound {
		t.Errorf("AbandonBoundFor(0) = %s, want the default %s", got, defaultAbandonBound)
	}
	if defaultAbandonBound != proctree.DefaultGrace+2*time.Second {
		t.Errorf("default abandon bound = %s", defaultAbandonBound)
	}
}
