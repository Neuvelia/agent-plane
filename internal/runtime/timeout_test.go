package runtime

import (
	"context"
	"errors"
	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"sync/atomic"
	"testing"
	"time"
)

// timeoutOptions shortens one authored second to 20 ms and abandons an
// executor that ignores a timeout after bound.
func timeoutOptions(bound time.Duration) Options {
	return Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, TimeLimits: shortLimits(bound)}
}

func shortLimits(bound time.Duration) TimeLimits {
	return TimeLimits{SecondUnit: 20 * time.Millisecond, AbandonBound: bound}
}

func intp(v int) *int { return &v }

func eventIndex(result run.Result, typ events.Type, node string) int {
	for i, e := range result.Events {
		if e.Type == typ && e.NodeID == node {
			return i
		}
	}
	return -1
}

func waitForCtx(ctx context.Context, _ string, _ graph.NodeDefinition, _ map[string]graph.Value) (map[string]graph.Value, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// roadmap: F3.4-AC2
func TestNodeDeadlineFailsOnlyThatNodeWithTimeoutReason(t *testing.T) {
	def := definition(map[string]graph.NodeDefinition{"slow": {Type: "shell", TimeoutSeconds: intp(1)}, "fast": {Type: "shell"}})
	exec := executorFunc(func(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value) (map[string]graph.Value, error) {
		if id == "fast" {
			return nil, nil
		}
		return waitForCtx(ctx, id, n, in)
	})
	result, err := Run(context.Background(), def, nil, exec, timeoutOptions(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	slow := nodeResult(t, result, "slow")
	if slow.State != run.NodeFailed || slow.Failure == nil || slow.Failure.Kind != run.FailureTimeout || slow.Reason != run.CancelNodeTimeout {
		t.Fatalf("slow = %+v", slow)
	}
	if nodeResult(t, result, "fast").State != run.NodeSucceeded {
		t.Fatalf("fast = %+v", nodeResult(t, result, "fast"))
	}
	if result.State != run.RunFailed || result.Reason != run.CancelNodeTimeout {
		t.Fatalf("run = %v reason %q", result.State, result.Reason)
	}
	req, fin := eventIndex(result, events.CancelRequested, "slow"), eventIndex(result, events.NodeFinished, "slow")
	if req < 0 || fin < 0 || req > fin {
		t.Fatalf("cancel_requested %d node_finished %d", req, fin)
	}
	payload := result.Events[fin].Payload.(events.NodeFinishedPayload)
	if payload.Status != "failed" || payload.FailureKind != "timeout" || payload.Reason != "node_timeout" {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestOrdinaryFailureHasNoTimeoutReason(t *testing.T) {
	def := definition(map[string]graph.NodeDefinition{"a": {Type: "shell", TimeoutSeconds: intp(3600)}})
	exec := executorFunc(func(context.Context, string, graph.NodeDefinition, map[string]graph.Value) (map[string]graph.Value, error) {
		return nil, errors.New("node_timeout")
	})
	result, _ := Run(context.Background(), def, nil, exec, timeoutOptions(time.Second))
	a := nodeResult(t, result, "a")
	if a.State != run.NodeFailed || a.Failure.Kind != run.FailureExecutor || a.Reason != "" || result.Reason != "" {
		t.Fatalf("a = %+v run reason %q", a, result.Reason)
	}
}

// roadmap: F3.4-AC2
func TestRunDeadlineCancelsWithRunTimeoutReason(t *testing.T) {
	def := definition(map[string]graph.NodeDefinition{"a": {Type: "shell"}, "b": {Type: "shell"}})
	def.Limits = &graph.LimitsDefinition{RunTimeoutSeconds: intp(1)}
	result, err := Run(context.Background(), def, nil, executorFunc(waitForCtx), Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, MaxConcurrency: 1, TimeLimits: shortLimits(time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	if result.State != run.RunCancelled || result.Reason != run.CancelRunTimeout {
		t.Fatalf("run = %v reason %q", result.State, result.Reason)
	}
	for _, n := range result.Nodes {
		if n.State != run.NodeCancelled || n.Reason != run.CancelRunTimeout {
			t.Fatalf("node = %+v", n)
		}
	}
	finished, req, last := 0, -1, -1
	for i, e := range result.Events {
		switch e.Type {
		case events.CancelRequested:
			req = i
			p := e.Payload.(events.CancelRequestedPayload)
			if p.Scope != "run" || p.Reason != "run_timeout" || p.Source != "deadline" {
				t.Fatalf("cancel_requested = %+v", p)
			}
		case events.RunFinished:
			finished++
			last = i
			if p := e.Payload.(events.RunFinishedPayload); p.Status != "cancelled" || p.Reason != "run_timeout" || p.FailureKind != "" {
				t.Fatalf("run_finished = %+v", p)
			}
		case events.NodeFinished, events.NodeTerminated:
			if req < 0 {
				t.Fatal("node terminal before cancel_requested")
			}
		}
	}
	if finished != 1 || req < 0 || last != len(result.Events)-1 {
		t.Fatalf("finished=%d req=%d last=%d of %d", finished, req, last, len(result.Events))
	}
}

func TestCancelReasonComesFromTypedCauseNotErrorText(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		want  run.CancelReason
	}{
		{"interrupt", run.CancelCause{Reason: run.CancelInterrupt}, run.CancelInterrupt},
		{"user cancel", run.CancelCause{Reason: run.CancelUserCancel}, run.CancelUserCancel},
		{"untyped", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(context.Background())
			started := make(chan struct{})
			exec := executorFunc(func(ctx context.Context, _ string, _ graph.NodeDefinition, _ map[string]graph.Value) (map[string]graph.Value, error) {
				close(started)
				<-ctx.Done()
				return nil, errors.Join(errors.New("run_timeout"), ctx.Err()) // misleading text
			})
			done := make(chan run.Result, 1)
			go func() {
				r, _ := Run(ctx, definition(map[string]graph.NodeDefinition{"a": {Type: "shell"}}), nil, exec, timeoutOptions(time.Second))
				done <- r
			}()
			<-started
			cancel(tc.cause)
			result := <-done
			if result.State != run.RunCancelled || result.Reason != tc.want {
				t.Fatalf("state %v reason %q want %q", result.State, result.Reason, tc.want)
			}
			if got := eventIndex(result, events.CancelRequested, "") >= 0; got != (tc.want != "") {
				t.Fatalf("cancel_requested present = %v", got)
			}
		})
	}
}

// roadmap: F3.4-AC2
func TestExecutorIgnoringContextIsAbandonedAsShutdown(t *testing.T) {
	release := make(chan struct{})
	def := definition(map[string]graph.NodeDefinition{"stuck": {Type: "shell", TimeoutSeconds: intp(1)}})
	exec := executorFunc(func(context.Context, string, graph.NodeDefinition, map[string]graph.Value) (map[string]graph.Value, error) {
		<-release
		return nil, nil
	})
	done := make(chan run.Result, 1)
	go func() {
		r, _ := Run(context.Background(), def, nil, exec, timeoutOptions(30*time.Millisecond))
		done <- r
	}()
	var result run.Result
	select {
	case result = <-done:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("scheduler held by an executor that ignores its context")
	}
	close(release)
	n := nodeResult(t, result, "stuck")
	if n.State != run.NodeFailed || n.Failure.Kind != run.FailureShutdown || n.Reason != "" {
		t.Fatalf("node = %+v", n)
	}
	assertAbandoned(t, result, "stuck", events.ReasonNodeTimeout)
}

type terminationError struct{ outcome proctree.Outcome }

func (terminationError) Error() string                           { return "terminated" }
func (terminationError) Unwrap() error                           { return context.DeadlineExceeded }
func (e terminationError) ProcessTermination() *proctree.Outcome { return &e.outcome }

func TestProcessTerminatedIsEmittedBetweenCancelRequestedAndTerminal(t *testing.T) {
	def := definition(map[string]graph.NodeDefinition{"a": {Type: "shell", TimeoutSeconds: intp(1)}})
	exec := executorFunc(func(ctx context.Context, _ string, _ graph.NodeDefinition, _ map[string]graph.Value) (map[string]graph.Value, error) {
		<-ctx.Done()
		return nil, terminationError{proctree.Outcome{Method: proctree.MethodForced, Grace: time.Second, Elapsed: 2 * time.Second}}
	})
	result, _ := Run(context.Background(), def, nil, exec, timeoutOptions(time.Second))
	req, term, fin := eventIndex(result, events.CancelRequested, "a"), eventIndex(result, events.ProcessTerminated, "a"), eventIndex(result, events.NodeFinished, "a")
	if req < 0 || term < 0 || fin < 0 || req >= term || term >= fin {
		t.Fatalf("order cancel_requested=%d process_terminated=%d node_finished=%d", req, term, fin)
	}
	if p := result.Events[term].Payload.(events.ProcessTerminatedPayload); p.Method != "forced" || p.GraceMS != 1000 || p.ElapsedMS != 2000 {
		t.Fatalf("payload = %+v", p)
	}
}

// An executor that ignores a run deadline is abandoned: the node is cancelled
// with the run's reason, not failed as a shutdown, so the run stays cancelled
// (ADR-0028), and an executor_abandoned fact before the node terminal says the
// executor may still be running (ADR-0044); it is not a clean cancel.
//
// roadmap: F3.4-AC2
func TestAbandonedExecutorUnderRunTimeoutIsCancelledAndRecordedAsAbandoned(t *testing.T) {
	release := make(chan struct{})
	def := definition(map[string]graph.NodeDefinition{"stuck": {Type: "shell"}})
	def.Limits = &graph.LimitsDefinition{RunTimeoutSeconds: intp(1)}
	exec := executorFunc(func(context.Context, string, graph.NodeDefinition, map[string]graph.Value) (map[string]graph.Value, error) {
		<-release
		return nil, nil
	})
	done := make(chan run.Result, 1)
	go func() {
		r, _ := Run(context.Background(), def, nil, exec, timeoutOptions(30*time.Millisecond))
		done <- r
	}()
	var result run.Result
	select {
	case result = <-done:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("scheduler held by an executor that ignores the run deadline")
	}
	close(release)
	n := nodeResult(t, result, "stuck")
	if n.State != run.NodeCancelled || n.Failure != nil || n.Reason != run.CancelRunTimeout {
		t.Fatalf("node = %+v", n)
	}
	if result.State != run.RunCancelled || result.Reason != run.CancelRunTimeout {
		t.Fatalf("run = %v reason %q", result.State, result.Reason)
	}
	assertAbandoned(t, result, "stuck", events.ReasonRunTimeout)
}

// assertAbandoned checks the one executor_abandoned fact of node and that it
// precedes the node's terminal event.
func assertAbandoned(t *testing.T, result run.Result, node, reason string) {
	t.Helper()
	at, count := -1, 0
	for i, e := range result.Events {
		if e.Type == events.ExecutorAbandoned && e.NodeID == node {
			at, count = i, count+1
			if p := e.Payload.(events.ExecutorAbandonedPayload); p.Reason != reason || p.BoundMS != 30 {
				t.Fatalf("executor_abandoned = %+v", p)
			}
		}
	}
	terminal := max(eventIndex(result, events.NodeFinished, node), eventIndex(result, events.NodeTerminated, node))
	if count != 1 || terminal < 0 || at > terminal {
		t.Fatalf("executor_abandoned count=%d at=%d terminal=%d", count, at, terminal)
	}
	// The ignored request is recorded when it was made, before the abandonment
	// (review of #198): node-scoped for a node deadline, run-scoped otherwise.
	requestNode := node
	if reason != events.ReasonNodeTimeout {
		requestNode = ""
	}
	if req := eventIndex(result, events.CancelRequested, requestNode); req < 0 || req > at {
		t.Fatalf("cancel_requested at %d, executor_abandoned at %d", req, at)
	}
}

// An abandoned executor is never started a second time for the same node: the
// node fails as shutdown instead of retrying beside the still-running call.
func TestAbandonedExecutorIsNotRestarted(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	def := definition(map[string]graph.NodeDefinition{"stuck": {Type: "shell", TimeoutSeconds: intp(1)}})
	exec := executorFunc(func(context.Context, string, graph.NodeDefinition, map[string]graph.Value) (map[string]graph.Value, error) {
		calls.Add(1)
		<-release
		return nil, nil
	})
	result, _ := Run(context.Background(), def, nil, exec, timeoutOptions(30*time.Millisecond))
	close(release)
	if n := nodeResult(t, result, "stuck"); n.Failure == nil || n.Failure.Kind != run.FailureShutdown {
		t.Fatalf("node = %+v", n)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("executor started %d times", got)
	}
}

// A deadline that fires after the executor call has returned (settle first)
// records no cancel_requested and cancels nothing, so the call's own failure
// keeps its kind instead of becoming a timeout (final review of #198).
//
// roadmap: F3.4-AC2
func TestNodeDeadlineFiringAfterTheCallReturnedChangesNothing(t *testing.T) {
	recorded, cancelled := 0, 0
	d := &nodeDeadline{record: func() { recorded++ }, cancel: func() { cancelled++ }}
	if d.settle() {
		t.Fatal("settle reported a deadline that never fired")
	}
	d.fire()
	if recorded != 0 || cancelled != 0 || d.settle() {
		t.Fatalf("late deadline: recorded=%d cancelled=%d", recorded, cancelled)
	}
}

// A deadline that fires before the call returns records, cancels, and is
// reported by settle, so the attempt is classified as a timeout.
func TestNodeDeadlineFiringBeforeTheCallReturnedIsReported(t *testing.T) {
	recorded, cancelled := 0, 0
	d := &nodeDeadline{record: func() { recorded++ }, cancel: func() { cancelled++ }}
	d.fire()
	if recorded != 1 || cancelled != 1 || !d.settle() || !d.settle() {
		t.Fatalf("deadline: recorded=%d cancelled=%d", recorded, cancelled)
	}
}
