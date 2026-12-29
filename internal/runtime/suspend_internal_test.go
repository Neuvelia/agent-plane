package runtime

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// keptNothing accepts every value.
type keptNothing struct{}

func (keptNothing) KeepValue(graph.Value) (string, error) { return "", nil }

// The scheduler itself ends live delivery: here nobody reads and the context
// never signals the pump, which would otherwise still be sending when the caller
// closes the channel, and panic.
//
// roadmap: F3.4-AC2
func TestSuspendedRunLeavesNoSenderOnTheLiveChannel(t *testing.T) {
	parent, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	exec := executorFunc(func(context.Context, string, graph.NodeDefinition, map[string]graph.Value) (map[string]graph.Value, error) {
		cancel(run.CancelCause{Reason: run.CancelInterrupt, Hangup: true})
		return nil, nil
	})
	live := make(chan events.Event)
	options := timeoutOptions(time.Second)
	options.Persist, options.AcceptedValues, options.LiveEvents = func(events.Event) error { return nil }, keptNothing{}, live
	result, err := Run(unsignalledContext{parent}, definition(map[string]graph.NodeDefinition{"a": {Type: "shell"}}), nil, exec, options)
	if err != nil || result.State != run.RunInterrupted {
		t.Fatalf("%v %s", err, result.State)
	}
	select {
	case e := <-live:
		t.Fatalf("%s is still being sent", e.Type)
	case <-time.After(20 * time.Millisecond): // a wrong sender is already waiting; a slow machine can only miss it
	}
	close(live)
}

// hungUpMachine is a machine of the single node a whose hangup has arrived but
// has not been noticed: what a coordinator sees that checked its context a moment
// ago. recorded holds the event types it stores.
func hungUpMachine(t *testing.T) (m *runMachine, recorded *[]events.Type) {
	t.Helper()
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(run.CancelCause{Reason: run.CancelInterrupt, Hangup: true})
	recorded = &[]events.Type{}
	options := timeoutOptions(time.Second)
	options.AcceptedValues, options.Persist = keptNothing{}, func(e events.Event) error {
		*recorded = append(*recorded, e.Type)
		return nil
	}
	single := definition(map[string]graph.NodeDefinition{"a": {Type: "shell"}})
	m, err := newRunMachine(context.Background(), single, options)
	if err != nil {
		t.Fatal(err)
	}
	m.definition, m.ctx = single, ctx
	return m, recorded
}

// The start of a node is held back by the fact itself, not only by the checks the
// scheduler makes before it.
//
// roadmap: F3.4-AC2, F3.3-AC2
func TestHangupRightAfterTheLastCheckStartsNothing(t *testing.T) {
	assertHeldBack := func(t *testing.T, m *runMachine, recorded []events.Type, state run.NodeState) {
		t.Helper()
		if !slices.Equal(recorded, []events.Type{events.RunInterrupted}) || m.nodes["a"].State != state {
			t.Fatalf("recorded %v, node %s", recorded, m.nodes["a"].State)
		}
	}
	t.Run("node_ready", func(t *testing.T) {
		m, recorded := hungUpMachine(t)
		plan, compiled := graph.CompileBindings(m.definition)
		if !compiled.Valid() {
			t.Fatal(compiled)
		}
		m.promoteReady(context.Background(), plan, nil, nil)
		assertHeldBack(t, m, *recorded, run.NodePending)
	})
	t.Run("node_started", func(t *testing.T) {
		m, recorded := hungUpMachine(t)
		m.nodes["a"].State = run.NodeReady
		exec := executorFunc(func(context.Context, string, graph.NodeDefinition, map[string]graph.Value) (map[string]graph.Value, error) {
			t.Error("the node was executed")
			return nil, nil
		})
		m.runBatchWorkers(context.Background(), exec, []string{"a"}, &batchState{}, nil)
		assertHeldBack(t, m, *recorded, run.NodeReady)
	})
}
