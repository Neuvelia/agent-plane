package runtime_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// Crashes between the ends of nodes that run together (ADR-0106, plan T3).

// gitAt is how far the fake refs had moved at one moment of a run.
type gitAt struct{ snapshots, merges int }

func (r *roundRun) git() gitAt {
	r.workspaces.mu.Lock()
	defer r.workspaces.mu.Unlock()
	return gitAt{len(r.workspaces.snapshots), len(r.workspaces.integrated)}
}

// refsAt is what a resume reads from the refs as they were then. Merge n of a
// fakeWorkspaces is commit 100+n.
func (r *roundRun) refsAt(at gitAt) resume.IntegrationRef {
	ref := resume.IntegrationRef{UnitTips: map[string]string{}}
	for i, unitRef := range r.workspaces.snapshots[:at.snapshots] {
		ref.UnitTips[strings.TrimPrefix(unitRef, "refs/tarmind/fake/units/")] = fakeCommit(i + 1)
	}
	if at.merges > 0 {
		previous := fakeBaseSHA
		if at.merges > 1 {
			previous = fakeCommit(100 + at.merges - 1)
		}
		ref.Tip, ref.TipParents = fakeCommit(100+at.merges), []string{previous, r.workspaces.integrated[at.merges-1]}
	}
	return ref
}

// endedIn lists the nodes with an end in log, sorted.
func endedIn(log []events.Event) []string {
	nodes := []string{}
	for _, e := range log {
		if e.Type == events.NodeFinished {
			nodes = append(nodes, e.NodeID)
		}
	}
	slices.Sort(nodes)
	return nodes
}

// oneAfterTheOther makes the nodes of order return in that order. A log that
// stops may keep one from starting; then the others no longer wait.
func oneAfterTheOther(order []string, lost <-chan struct{}) *roundExecutor {
	ended := map[string]chan struct{}{}
	for _, id := range order {
		ended[id] = make(chan struct{})
	}
	return newRoundExecutor(func(_ context.Context, id string, attempt int) (bool, error) {
		if attempt > 1 {
			return true, nil
		}
		if at := slices.Index(order, id); at > 0 {
			select {
			case <-ended[order[at-1]]:
			case <-lost:
			}
		}
		close(ended[id])
		return id != "b", nil // the loop node corrects itself once
	})
}

func crashKinds() map[string]string {
	return map[string]string{"a": isolatedNode, "b": loopNode, "c": plainNode, "d": isolatedNode}
}

// The process dies after any event of a round whose nodes end as c, a, d, b.
// Every node with an end is kept and only the others run again. The refs are at
// the kept commit, or one merge ahead of it.
//
// roadmap: F3.3-AC1, F3.3-AC2
func TestCrashAtEveryEventBetweenTwoNodeEnds(t *testing.T) {
	r := newRoundRun(t, crashKinds())
	var before, after []gitAt // the refs when event i is written, and once it is
	r.run(t, context.Background(), oneAfterTheOther([]string{"c", "a", "d", "b"}, nil), func(o *runtime.Options) {
		persist := o.Persist
		o.Persist = func(e events.Event) error {
			before = append(before, r.git())
			err := persist(e)
			after = append(after, r.git())
			return err
		}
	})
	r.requireSucceeded(t)
	all, ahead := []string{"a", "b", "c", "d"}, 0
	for n := 1; n < len(r.log.accepted); n++ {
		c := r.cut(n)
		ended := endedIn(c.log)
		for _, at := range []gitAt{after[n-1], before[n]} { // right after event n, and just before the next
			resumption, _ := c.plan(t, c.facts(r.refsAt(at)))
			if resumption.Plan.ResetIntegration != nil {
				ahead++
			}
			if got := slices.Sorted(slices.Values(resumption.Plan.Kept)); !slices.Equal(got, ended) {
				t.Fatalf("after %v: kept %v, want %v", kinds(c.log), got, ended)
			}
			result, executed := c.resume(t, resumption)
			left := slices.DeleteFunc(slices.Clone(all), func(id string) bool { return slices.Contains(ended, id) })
			if result.State != run.RunSucceeded || !slices.Equal(executed, left) {
				t.Fatalf("after %v: %s %+v, executed %v, want %v", kinds(c.log), result.State, result.Failure, executed, left)
			}
		}
	}
	if ahead == 0 {
		t.Error("no cut left the integration ref ahead of the log")
	}
}

// Wherever the log fails, no command runs without a durable start, at most one
// integration is missing from the log, and the run can be resumed from it.
//
// roadmap: F3.3-AC2
func TestLogFailureBetweenTwoNodeEnds(t *testing.T) {
	attempt := func(failAt int) (*roundRun, *roundExecutor) {
		r, lost, once := newRoundRun(t, crashKinds()), make(chan struct{}), sync.Once{}
		r.log.failAt = failAt
		executor := oneAfterTheOther([]string{"c", "a", "d", "b"}, lost)
		r.run(t, context.Background(), executor, func(o *runtime.Options) {
			persist := o.Persist
			o.Persist = func(e events.Event) error {
				err := persist(e)
				if err != nil {
					once.Do(func() { close(lost) })
				}
				return err
			}
		})
		return r, executor
	}
	complete, _ := attempt(0)
	complete.requireSucceeded(t)
	for failAt := 2; failAt <= len(complete.log.accepted); failAt++ {
		r, executor := attempt(failAt)
		if r.result.PersistError == nil {
			t.Fatalf("failAt %d: no persist error", failAt)
		}
		for _, id := range executor.ran() {
			if r.log.count(events.NodeStarted, id) == 0 {
				t.Errorf("failAt %d: %s ran without a durable start", failAt, id)
			}
		}
		if logged := r.log.count(events.WorkspaceIntegrated, ""); len(r.workspaces.integrated) > logged+1 {
			t.Errorf("failAt %d: %d integrations, %d in the log", failAt, len(r.workspaces.integrated), logged)
		}
		c := r.cut(len(r.log.accepted))
		resumption, _ := c.plan(t, c.facts(r.refsAt(r.git())))
		if result, executed := c.resume(t, resumption); result.State != run.RunSucceeded || len(executed)+len(endedIn(c.log)) != 4 {
			t.Fatalf("failAt %d: resumed run %s, executed %v after %v", failAt, result.State, executed, kinds(c.log))
		}
	}
}

// a ended while h still waits for its decision, when the process dies.
//
// roadmap: F3.3-AC1
func TestNodeThatEndedBesideAWaitingHumanIsKept(t *testing.T) {
	r, crash := newRoundRun(t, map[string]string{"a": plainNode}), 0
	r.definition.Nodes["h"] = graph.NodeDefinition{Type: "human", Config: graph.NodeConfig{"prompt": "ship it?"}, Outputs: map[string]graph.PortDefinition{"decision": {Type: graph.ValueTypeString, Required: true}}}
	r.run(t, context.Background(), accepting(), func(o *runtime.Options) {
		o.Decisions = decide(func(context.Context, run.ApprovalRequest) (run.Decision, error) {
			r.log.await(t, events.NodeFinished, "a") // the request of h is in the log
			r.log.mu.Lock()
			crash = len(r.log.accepted)
			r.log.mu.Unlock()
			return run.Decision{Approve: true}, nil
		})
	})
	c := r.cut(crash)
	plan, err := resume.Build(c.log, c.facts(resume.IntegrationRef{}), resume.Selection{})
	if err != nil || !slices.Equal(plan.Kept, []string{"a"}) || !slices.Equal(plan.Waiting, []string{"h"}) || len(plan.Uncertain) != 0 {
		t.Fatalf("%v: %+v after %v", err, plan, kinds(c.log))
	}
}

// The unit b had ended, but a, which integrates before it, still worked: b has
// nothing in the log and is done again (owner decision 1 of ADR-0106).
//
// roadmap: F3.3-AC2
func TestUnitWaitingForItsTurnIsUncertainAfterACrash(t *testing.T) {
	r := heldBehindA(t)
	c := r.cut(r.at(t, events.NodeFinished, "m") + 1)
	resumption, uncertain := c.plan(t, c.facts(resume.IntegrationRef{}))
	if !slices.Equal(uncertain, []string{"a", "b"}) {
		t.Fatalf("uncertain %v after %v", uncertain, kinds(c.log))
	}
	if result, executed := c.resume(t, resumption); result.State != run.RunSucceeded || !slices.Equal(executed, []string{"a", "b"}) {
		t.Fatalf("resumed run %s executed %v", result.State, executed)
	}
}

// The value of a, which a graph output reads, could not be stored. a is kept
// beside the running z, so the run can only end as failed (F3.3-Q13).
//
// roadmap: F3.3-AC2
func TestKeptNodeWithoutAValueBesideAnUnfinishedOneEndsTheRun(t *testing.T) {
	r := newRoundRun(t, map[string]string{"a": plainNode, "z": plainNode})
	r.values.refuse = func(text string) bool { return text == "a" }
	r.run(t, context.Background(), endsBefore(t, r.log, "a", "z"), nil)
	r.requireSucceeded(t)
	c := r.cut(r.at(t, events.NodeFinished, "a") + 1)
	if p := c.log[len(c.log)-1].Payload.(events.NodeFinishedPayload); len(p.ValueRef) != 0 {
		t.Fatalf("value_ref = %v", p.ValueRef)
	}
	plan, err := resume.Build(c.log, c.facts(resume.IntegrationRef{}), resume.Selection{})
	if err != nil {
		t.Fatal(err)
	}
	result, executed := c.resume(t, runtime.Resumption{Log: c.log, Plan: plan, Outputs: map[string]map[string]graph.Value{"a": {}}})
	states := map[string]string{}
	for _, n := range result.Nodes {
		states[n.NodeID] = string(n.State)
	}
	if result.State != run.RunFailed || result.Failure.Kind != run.FailureGraphOutput || len(executed) != 0 || !reflect.DeepEqual(states, map[string]string{"a": "succeeded", "z": "cancelled"}) {
		t.Fatalf("run %s %+v, nodes %v, executed %v", result.State, result.Failure, states, executed)
	}
}

// endsBefore is an executor whose node last works until the end of first is in
// the log.
func endsBefore(t *testing.T, log *failingLog, first, last string) *roundExecutor {
	return newRoundExecutor(func(_ context.Context, id string, _ int) (bool, error) {
		if id == last {
			log.await(t, events.NodeFinished, first)
		}
		return true, nil
	})
}

// decide is a DecisionProvider.
type decide func(context.Context, run.ApprovalRequest) (run.Decision, error)

func (d decide) Decide(ctx context.Context, request run.ApprovalRequest) (run.Decision, error) {
	return d(ctx, request)
}
