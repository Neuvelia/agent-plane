package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// ADR-0106 decision 1: z works until the end of a is in the log, which never
// happens when results wait for the whole round.
//
// roadmap: F3.3-AC1
func TestResultIsRecordedWhileASiblingRuns(t *testing.T) {
	for _, kind := range []string{plainNode, loopNode, isolatedNode} {
		t.Run(kind, func(t *testing.T) {
			r := newRoundRun(t, map[string]string{"a": kind, "z": plainNode})
			r.run(t, context.Background(), newRoundExecutor(func(_ context.Context, id string, _ int) (bool, error) {
				if id == "z" {
					r.log.await(t, events.NodeFinished, "a")
				}
				return true, nil
			}), nil)
			r.requireSucceeded(t)
			r.requireOrder(t, "node_started z", "node_finished a", "node_finished z")
		})
	}
}

// The worktree of b is still being created when a has ended.
func TestStartsOfARoundPrecedeItsFirstResult(t *testing.T) {
	r, returned := newRoundRun(t, map[string]string{"a": plainNode, "b": isolatedNode, "c": loopNode}), make(chan struct{})
	r.workspaces.onCreate = func() { <-returned }
	r.run(t, context.Background(), newRoundExecutor(func(_ context.Context, id string, _ int) (bool, error) {
		if id == "a" {
			close(returned)
		}
		return true, nil
	}), nil)
	r.requireSucceeded(t)
	r.requireOrder(t, "node_started a", "node_started b", "workspace_prepared b", "attempt_started b", "node_started c", "attempt_started c")
	started := r.at(t, events.AttemptStarted, "c")
	for _, e := range r.log.accepted[:started] {
		if e.Type == events.NodeFinished || e.Type == events.GateCheck {
			t.Fatalf("a result was recorded before the last start: %v", kinds(r.log.accepted))
		}
	}
}

func TestRedAttemptIsRecordedAtOnceAndRetriedAfterTheRound(t *testing.T) {
	r := newRoundRun(t, map[string]string{"a": loopNode, "b": loopNode, "z": plainNode})
	r.run(t, context.Background(), newRoundExecutor(func(_ context.Context, id string, attempt int) (bool, error) {
		if id == "z" {
			r.log.await(t, events.AttemptFinished, "a")
			r.log.await(t, events.AttemptFinished, "b")
		}
		return attempt == 2, nil
	}), nil)
	r.requireSucceeded(t)
	ended := r.at(t, events.NodeFinished, "z")
	var second []string
	for i, e := range r.log.accepted {
		if p, ok := e.Payload.(events.AttemptStartedPayload); ok && p.Number == 2 {
			if second = append(second, e.NodeID); i < ended {
				t.Errorf("attempt 2 of %s started while a sibling worked", e.NodeID)
			}
		}
	}
	if !slices.Equal(second, []string{"a", "b"}) {
		t.Fatalf("second attempts of %v, want them in node-ID order", second)
	}
	r.requireOrder(t, "attempt_finished a", "node_finished z", "node_finished a")
}

// b has returned and m, which ended after it, is recorded, while a still works:
// nothing of b is in the log until a has returned (decision 2).
func TestIsolatedUnitWaitsForItsTurn(t *testing.T) {
	r := heldBehindA(t)
	r.requireSucceeded(t)
	r.requireOrder(t, "node_finished m", "gate_check a", "workspace_integrated a", "node_finished a", "gate_check b", "workspace_integrated b", "node_finished b")
	if want := []string{"refs/tarmind/fake/units/a", "refs/tarmind/fake/units/b"}; !slices.Equal(r.workspaces.snapshots, want) {
		t.Fatalf("integrated %v", r.workspaces.snapshots)
	}
}

// heldBehindA is a run of the units a and b and the plain node m. b returns
// first, then m, and a only when m is recorded.
func heldBehindA(t *testing.T) *roundRun {
	t.Helper()
	r, returned := newRoundRun(t, map[string]string{"a": isolatedNode, "b": isolatedNode, "m": plainNode}), make(chan struct{})
	executor := newRoundExecutor(func(_ context.Context, id string, _ int) (bool, error) {
		switch id {
		case "m":
			<-returned
		case "a":
			r.log.await(t, events.NodeFinished, "m")
			if n := r.log.count(events.AttemptFinished, "b") + r.log.count(events.GateCheck, "b"); n != 0 {
				t.Errorf("%d results of b were recorded before its turn", n)
			}
		}
		return true, nil
	})
	r.run(t, context.Background(), afterGate{executor, map[string]func(){"b": func() { close(returned) }}}, nil)
	return r
}

// afterGate calls a function when the embedded Gate of a node has returned.
type afterGate struct {
	*roundExecutor
	then map[string]func()
}

func (e afterGate) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	values, evidence, err := e.roundExecutor.ExecuteNodeObserved(ctx, id, n, in, o)
	if then := e.then[id]; n.Type == "gate" && then != nil {
		then()
	}
	return values, evidence, err
}

// z works until b is recorded: a unit that ended without an integration is not
// waited for, neither when it is red nor when it failed.
func TestRedUnitGivesUpItsTurn(t *testing.T) {
	for name, c := range map[string]struct {
		act   func(attempt int) (bool, error)
		state run.State
		refs  []string
	}{
		"red":    {func(attempt int) (bool, error) { return attempt == 2, nil }, run.RunSucceeded, []string{"b", "a"}},
		"failed": {func(int) (bool, error) { return false, errors.New("broken") }, run.RunFailed, []string{"b"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRun(t, map[string]string{"a": isolatedNode, "b": isolatedNode, "z": plainNode})
			r.run(t, context.Background(), newRoundExecutor(func(_ context.Context, id string, attempt int) (bool, error) {
				switch id {
				case "a":
					return c.act(attempt)
				case "z":
					r.log.await(t, events.NodeFinished, "b")
				}
				return true, nil
			}), nil)
			r.requireOrder(t, "attempt_finished a", "workspace_integrated b", "node_finished b", "node_finished z")
			if r.result.State != c.state || !slices.Equal(r.integrated(), c.refs) {
				t.Fatalf("run %s (%+v), integrated %v", r.result.State, r.result.Failure, r.integrated())
			}
		})
	}
}

// integrated lists the nodes of the workspace_integrated events.
func (r *roundRun) integrated() []string {
	var nodes []string
	for _, e := range r.log.accepted {
		if e.Type == events.WorkspaceIntegrated {
			nodes = append(nodes, e.NodeID)
		}
	}
	return nodes
}

// a has no worker, so b is not kept waiting for it: z works until b is recorded.
func TestUnpreparedUnitGivesUpItsTurn(t *testing.T) {
	r, creates := newRoundRun(t, map[string]string{"a": isolatedNode, "b": isolatedNode, "z": plainNode}), 0
	r.workspaces.onCreate = func() { // on the coordinator, in node-ID order
		r.workspaces.createErr = nil
		if creates++; creates == 1 {
			r.workspaces.createErr = errors.New("disk full")
		}
	}
	executor := newRoundExecutor(func(_ context.Context, id string, _ int) (bool, error) {
		if id == "z" {
			r.log.await(t, events.NodeFinished, "b")
		}
		return true, nil
	})
	r.run(t, context.Background(), executor, nil)
	r.requireOrder(t, "node_finished a", "workspace_integrated b", "node_finished b", "node_finished z")
	if r.result.State != run.RunFailed || r.result.Failure.NodeID != "a" || !slices.Equal(executor.ran(), []string{"b", "z"}) {
		t.Fatalf("run %s (%+v), executed %v", r.result.State, r.result.Failure, executor.ran())
	}
}

// stableFacts is what decision 1 keeps the same whatever ends first.
type stableFacts struct {
	State       run.State
	Failure     string
	Nodes       []string
	Outputs     []run.PortValue
	PerNode     map[string][]string
	Integration []string
	Commits     []string
}

func (r *roundRun) stable() stableFacts {
	facts := stableFacts{State: r.result.State, Outputs: r.result.Outputs, PerNode: map[string][]string{}, Integration: r.workspaces.snapshots, Commits: r.workspaces.integrated}
	if f := r.result.Failure; f != nil {
		facts.Failure = f.NodeID + " " + string(f.Kind)
	}
	for _, n := range r.result.Nodes {
		facts.Nodes = append(facts.Nodes, fmt.Sprint(n.NodeID, n.State, len(n.Outputs), n.Failure != nil))
	}
	for _, e := range r.log.accepted {
		facts.PerNode[e.NodeID] = append(facts.PerNode[e.NodeID], string(e.Type))
	}
	return facts
}

// The nodes end in every possible order. b and c conflict or nothing does; the
// result, the integration and the events of each node are always the same.
func TestResultIsStableWhateverTheOrderOfEnds(t *testing.T) {
	kinds := map[string]string{"a": isolatedNode, "b": isolatedNode, "c": loopNode, "d": plainNode}
	for name, conflict := range map[string]map[string][]string{"clean": nil, "conflict": {"b": {"same.txt"}}} {
		t.Run(name, func(t *testing.T) {
			var want *stableFacts
			for _, order := range permutations(slices.Sorted(maps.Keys(kinds))) {
				r := newRoundRun(t, kinds)
				r.workspaces.conflict = conflict
				ended := map[string]chan struct{}{}
				for _, id := range order {
					ended[id] = make(chan struct{})
				}
				r.run(t, context.Background(), newRoundExecutor(func(_ context.Context, id string, attempt int) (bool, error) {
					if attempt > 1 {
						return true, nil
					}
					if at := slices.Index(order, id); at > 0 {
						<-ended[order[at-1]]
					}
					close(ended[id])
					return id != "c", nil // c corrects itself in the next round
				}), nil)
				got := r.stable()
				if want == nil {
					want = &got
				}
				if !reflect.DeepEqual(*want, got) {
					t.Fatalf("ends in order %v:\n%+v\nwant\n%+v", order, got, *want)
				}
			}
		})
	}
}

func permutations(ids []string) [][]string {
	if len(ids) < 2 {
		return [][]string{ids}
	}
	var all [][]string
	for i, first := range ids {
		for _, rest := range permutations(slices.Delete(slices.Clone(ids), i, i+1)) {
			all = append(all, append([]string{first}, rest...))
		}
	}
	return all
}

// A worktree that goes while sibling processes work could disturb them, so the
// one of a stays until the last node of the round has ended.
func TestNoWorktreeIsReleasedDuringARound(t *testing.T) {
	r, removed := newRoundRun(t, map[string]string{"a": isolatedNode, "z": plainNode}), make(chan struct{}, 1)
	r.workspaces.onRemove = func() { removed <- struct{}{} }
	r.run(t, context.Background(), newRoundExecutor(func(_ context.Context, id string, _ int) (bool, error) {
		if id == "z" {
			r.log.await(t, events.NodeFinished, "a")
			if len(removed) != 0 || r.log.count(events.WorkspaceReleased, "") != 0 {
				t.Error("the worktree of a was released while z worked")
			}
		}
		return true, nil
	}), func(o *runtime.Options) { o.RetainWorktrees = runtime.RetainNever })
	r.requireSucceeded(t)
	if len(removed) != 1 {
		t.Fatal("the worktree was not removed after the round")
	}
	r.requireOrder(t, "node_finished a", "node_finished z", "workspace_released a")
}
