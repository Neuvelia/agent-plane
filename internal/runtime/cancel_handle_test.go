package runtime

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// heldExecutor hands its context to the test once it runs, waits for
// cancellation and then for release, so the run stays live until the test lets
// it end. No sleeps: every step is a channel.
type heldExecutor struct {
	started chan context.Context
	release chan struct{}
}

func newHeldExecutor() *heldExecutor {
	return &heldExecutor{started: make(chan context.Context, 1), release: make(chan struct{})}
}

func (h *heldExecutor) ExecuteNode(ctx context.Context, _ string, _ graph.NodeDefinition, _ map[string]graph.Value) (map[string]graph.Value, error) {
	h.started <- ctx
	<-ctx.Done()
	<-h.release
	return nil, ctx.Err()
}

// persistLog records every persisted event and can fail cancel_requested.
type persistLog struct {
	mu         sync.Mutex
	types      []events.Type
	failCancel bool
	// onCancel runs when cancel_requested is persisted, before it returns.
	onCancel func()
}

func (p *persistLog) persist(e events.Event) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e.Type == events.CancelRequested {
		if p.onCancel != nil {
			p.onCancel()
		}
		if p.failCancel {
			return errors.New("disk full")
		}
	}
	p.types = append(p.types, e.Type)
	return nil
}

type userCancelRun struct {
	handle *CancelHandle
	exec   *heldExecutor
	done   chan run.Result
}

// startUserCancelRun runs one held node with a cancel handle in the background.
func startUserCancelRun(t *testing.T, parent context.Context, log *persistLog) userCancelRun {
	t.Helper()
	r := userCancelRun{handle: NewCancelHandle(), exec: newHeldExecutor(), done: make(chan run.Result, 1)}
	options := timeoutOptions(time.Minute)
	options.CancelHandle = r.handle
	if log != nil {
		options.Persist = log.persist
	}
	go func() {
		result, err := Run(parent, definition(map[string]graph.NodeDefinition{"a": {Type: "shell"}}), nil, r.exec, options)
		if err != nil {
			t.Error(err)
		}
		r.done <- result
	}()
	return r
}

func runCancelFacts(result run.Result) []events.CancelRequestedPayload {
	var facts []events.CancelRequestedPayload
	for _, e := range result.Events {
		if p, ok := e.Payload.(events.CancelRequestedPayload); ok && e.Type == events.CancelRequested {
			facts = append(facts, p)
		}
	}
	return facts
}

// F3.4 D6: the cancel_requested fact of an API cancel is persisted while no
// executor has seen cancellation yet, and the run then ends user_cancel.
//
// roadmap: F3.4-AC2
func TestUserCancelIsPersistedBeforeAnyExecutorSeesCancellation(t *testing.T) {
	log := &persistLog{}
	r := startUserCancelRun(t, context.Background(), log)
	execCtx := <-r.exec.started
	cancelledAtPersist := true
	log.mu.Lock()
	log.onCancel = func() { cancelledAtPersist = execCtx.Err() != nil }
	log.mu.Unlock()
	outcome, err := r.handle.RequestUserCancel()
	if err != nil || outcome != (CancelOutcome{Status: CancelRecorded, Reason: run.CancelUserCancel}) {
		t.Fatalf("outcome %+v, err %v", outcome, err)
	}
	if cancelledAtPersist {
		t.Fatal("the executor saw cancellation before cancel_requested was persisted")
	}
	<-execCtx.Done()
	close(r.exec.release)
	result := <-r.done
	if result.State != run.RunCancelled || result.Reason != run.CancelUserCancel {
		t.Fatalf("run %s/%s", result.State, result.Reason)
	}
	if a := nodeResult(t, result, "a"); a.State != run.NodeCancelled || a.Reason != run.CancelUserCancel {
		t.Fatalf("node a = %+v", a)
	}
	want := events.CancelRequestedPayload{Scope: events.CancelScopeRun, Reason: events.ReasonUserCancel, Source: events.CancelSourceAPI}
	if facts := runCancelFacts(result); len(facts) != 1 || facts[0] != want {
		t.Fatalf("cancel_requested facts %+v", facts)
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	request, terminal := slices.Index(log.types, events.CancelRequested), slices.Index(log.types, events.NodeFinished)
	if request < 0 || terminal < request {
		t.Fatalf("persisted order %v", log.types)
	}
}

// A cancel_requested that cannot be persisted cancels nothing; a repeat is
// refused the same way and never claims an earlier request.
//
// roadmap: F3.4-AC2
func TestFailedUserCancelPersistCancelsNothing(t *testing.T) {
	parent, interrupt := context.WithCancelCause(context.Background())
	defer interrupt(nil)
	log := &persistLog{failCancel: true}
	r := startUserCancelRun(t, parent, log)
	execCtx := <-r.exec.started
	for range 2 {
		if outcome, err := r.handle.RequestUserCancel(); !errors.Is(err, ErrCancelNotRecorded) {
			t.Fatalf("outcome %+v, err %v; want ErrCancelNotRecorded", outcome, err)
		}
	}
	if execCtx.Err() != nil {
		t.Fatal("a cancel that was not recorded cancelled the run")
	}
	interrupt(run.CancelCause{Reason: run.CancelInterrupt})
	close(r.exec.release)
	result := <-r.done
	if facts := runCancelFacts(result); len(facts) != 1 {
		t.Fatalf("want exactly one cancel_requested, got %+v", facts)
	}
}

// A deadline that cancelled the run first keeps its reason: the API request is
// answered "already requested" with that reason and writes no second fact.
//
// roadmap: F3.4-AC2
func TestUserCancelAfterADeadlineKeepsTheDeadlineReason(t *testing.T) {
	parent, deadline := context.WithCancelCause(context.Background())
	defer deadline(nil)
	r := startUserCancelRun(t, parent, nil)
	<-r.exec.started
	deadline(run.CancelCause{Reason: run.CancelRunTimeout})
	outcome, err := r.handle.RequestUserCancel()
	if err != nil || outcome != (CancelOutcome{Status: CancelAlreadyRequested, Reason: run.CancelRunTimeout}) {
		t.Fatalf("outcome %+v, err %v", outcome, err)
	}
	close(r.exec.release)
	result := <-r.done
	if result.Reason != run.CancelRunTimeout {
		t.Fatalf("run reason %s", result.Reason)
	}
	if facts := runCancelFacts(result); len(facts) != 1 || facts[0].Reason != events.ReasonRunTimeout {
		t.Fatalf("cancel_requested facts %+v", facts)
	}
}

// An interrupt that arrives while the API cancel's fact is being persisted
// cannot overtake it: the fact came first, so the node and run_finished say
// user_cancel like the fact, and no second cancel_requested is written.
//
// roadmap: F3.4-AC2
func TestInterruptDuringUserCancelPersistKeepsTheRecordedReason(t *testing.T) {
	parent, interrupt := context.WithCancelCause(context.Background())
	defer interrupt(nil)
	log := &persistLog{}
	r := startUserCancelRun(t, parent, log)
	execCtx := <-r.exec.started
	log.mu.Lock()
	log.onCancel = func() { interrupt(run.CancelCause{Reason: run.CancelInterrupt}) }
	log.mu.Unlock()
	outcome, err := r.handle.RequestUserCancel()
	if err != nil || outcome != (CancelOutcome{Status: CancelRecorded, Reason: run.CancelUserCancel}) {
		t.Fatalf("outcome %+v, err %v", outcome, err)
	}
	<-execCtx.Done()
	close(r.exec.release)
	result := <-r.done
	if result.State != run.RunCancelled || result.Reason != run.CancelUserCancel {
		t.Fatalf("run %s/%s", result.State, result.Reason)
	}
	if a := nodeResult(t, result, "a"); a.Reason != run.CancelUserCancel {
		t.Fatalf("node a = %+v", a)
	}
	if facts := runCancelFacts(result); len(facts) != 1 || facts[0].Reason != events.ReasonUserCancel {
		t.Fatalf("cancel_requested facts %+v", facts)
	}
}

// A user cancel that arrives while another cause's fact is pending records
// that cause; when its persist fails nothing is claimed.
//
// roadmap: F3.4-AC2
func TestUserCancelDoesNotClaimAnotherCauseItCouldNotRecord(t *testing.T) {
	parent, interrupt := context.WithCancelCause(context.Background())
	defer interrupt(nil)
	log := &persistLog{failCancel: true}
	r := startUserCancelRun(t, parent, log)
	execCtx := <-r.exec.started
	// Hold the cancel lock so the interrupt reaches the run context but its
	// own cancel_requested cannot be emitted before the user cancel runs.
	machine := r.handle.machine
	machine.cancelMu.Lock()
	machine.cancelRun(run.CancelCause{Reason: run.CancelInterrupt})
	machine.cancelMu.Unlock()
	<-execCtx.Done()
	if outcome, err := r.handle.RequestUserCancel(); !errors.Is(err, ErrCancelNotRecorded) {
		t.Fatalf("outcome %+v, err %v; want ErrCancelNotRecorded", outcome, err)
	}
	close(r.exec.release)
	<-r.done
}

// A repeated API cancel is answered "already requested" with user_cancel and
// records exactly one fact.
//
// roadmap: F3.4-AC2
func TestRepeatedUserCancelIsIdempotent(t *testing.T) {
	r := startUserCancelRun(t, context.Background(), nil)
	<-r.exec.started
	first, err := r.handle.RequestUserCancel()
	if err != nil || first.Status != CancelRecorded {
		t.Fatalf("first %+v, err %v", first, err)
	}
	repeat, err := r.handle.RequestUserCancel()
	if err != nil || repeat != (CancelOutcome{Status: CancelAlreadyRequested, Reason: run.CancelUserCancel}) {
		t.Fatalf("repeat %+v, err %v", repeat, err)
	}
	close(r.exec.release)
	result := <-r.done
	if facts := runCancelFacts(result); len(facts) != 1 {
		t.Fatalf("want exactly one cancel_requested, got %+v", facts)
	}
	ended, err := r.handle.RequestUserCancel()
	if err != nil || ended != (CancelOutcome{Status: CancelRunEnded}) {
		t.Fatalf("after run_finished %+v, err %v", ended, err)
	}
}

// A cancel after run_finished changes nothing, and a handle no run started
// with reports that.
func TestUserCancelOfAFinishedOrUnstartedRunChangesNothing(t *testing.T) {
	if _, err := NewCancelHandle().RequestUserCancel(); !errors.Is(err, ErrRunNotAttached) {
		t.Fatalf("unattached handle: %v", err)
	}
	handle := NewCancelHandle()
	options := timeoutOptions(time.Minute)
	options.CancelHandle = handle
	exec := executorFunc(func(context.Context, string, graph.NodeDefinition, map[string]graph.Value) (map[string]graph.Value, error) {
		return nil, nil
	})
	result, err := Run(context.Background(), definition(map[string]graph.NodeDefinition{"a": {Type: "shell"}}), nil, exec, options)
	if err != nil || result.State != run.RunSucceeded {
		t.Fatalf("run %s, err %v", result.State, err)
	}
	outcome, err := handle.RequestUserCancel()
	if err != nil || outcome != (CancelOutcome{Status: CancelRunEnded}) {
		t.Fatalf("outcome %+v, err %v", outcome, err)
	}
	if facts := runCancelFacts(result); len(facts) != 0 {
		t.Fatalf("a finished run gained cancel_requested %+v", facts)
	}
}
