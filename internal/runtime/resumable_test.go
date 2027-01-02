package runtime_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

var errLogClosed = errors.New("log closed")

// failingLog accepts events until the failAt-th one (1-based; 0 never fails),
// like a store writer that latches its first error.
type failingLog struct {
	mu       sync.Mutex
	failAt   int
	accepted []events.Event
	arrived  chan struct{} // closed by the next accepted event; nil without a waiter
}

func (l *failingLog) persist(e events.Event) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failAt != 0 && len(l.accepted)+1 >= l.failAt {
		return errLogClosed
	}
	l.accepted = append(l.accepted, e)
	if l.arrived != nil {
		close(l.arrived)
		l.arrived = nil
	}
	return nil
}

// await returns once the log holds an event of kind for node id (any node when
// empty). The guard only ends a test whose event never comes.
func (l *failingLog) await(t *testing.T, kind events.Type, id string) {
	t.Helper()
	guard := time.After(20 * time.Second)
	for l.count(kind, id) == 0 {
		select {
		case <-l.next(kind, id):
		case <-guard:
			t.Errorf("no %s of %q was recorded", kind, id)
			return
		}
	}
}

// next is closed by the next event, or at once when the awaited one is there.
func (l *failingLog) next(kind events.Type, id string) <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	if slices.ContainsFunc(l.accepted, func(e events.Event) bool { return e.Type == kind && (id == "" || e.NodeID == id) }) {
		there := make(chan struct{})
		close(there)
		return there
	}
	if l.arrived == nil {
		l.arrived = make(chan struct{})
	}
	return l.arrived
}

func (l *failingLog) count(kind events.Type, id string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, e := range l.accepted {
		if e.Type == kind && (id == "" || e.NodeID == id) {
			n++
		}
	}
	return n
}

// keptValues records what the run stores. late lists the values of nodes, named
// by their value, whose node_finished was durable before.
type keptValues struct {
	log    *failingLog
	refuse bool
	texts  []string
	late   []string
}

func (k *keptValues) KeepValue(value graph.Value) (string, error) {
	if k.refuse {
		return "", errors.New("disk full")
	}
	text, _ := value.AsString()
	k.texts = append(k.texts, text)
	if k.log.count(events.NodeFinished, text) != 0 {
		k.late = append(k.late, text)
	}
	return hashOf(text), nil
}

func hashOf(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }

func resumableOptions(log *failingLog, values runtime.AcceptedValues) runtime.Options {
	return runtime.Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, MaxConcurrency: 2, Persist: log.persist, AcceptedValues: values}
}

// resumableChain is a -> b with an independent node c.
func resumableChain() *graph.Definition {
	out := map[string]graph.PortDefinition{"value": {Type: graph.ValueTypeString}}
	return &graph.Definition{ID: "chain", Inputs: map[string]graph.InputDefinition{}, Outputs: map[string]graph.OutputDefinition{},
		Edges: []graph.EdgeDefinition{{From: "a.outputs.value", To: "b.inputs.value"}},
		Nodes: map[string]graph.NodeDefinition{
			"a": {Type: "shell", Outputs: out},
			"b": {Type: "shell", Inputs: map[string]graph.PortDefinition{"value": {Type: graph.ValueTypeString, Required: true}}, Outputs: out},
			"c": {Type: "shell", Outputs: out},
		}}
}

// startRecorder is an executor that notes, for every call, whether the node's
// node_started was durable at that moment.
type startRecorder struct {
	log      *failingLog
	mu       sync.Mutex
	calls    []string
	unlogged []string
}

func (r *startRecorder) ExecuteNode(_ context.Context, id string, _ graph.NodeDefinition, _ map[string]graph.Value) (map[string]graph.Value, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, id)
	if r.log.count(events.NodeStarted, id) == 0 {
		r.unlogged = append(r.unlogged, id)
	}
	return map[string]graph.Value{"value": graph.NewStringValue(id)}, nil
}

// F3.3 "Complete log": wherever the log fails, a resumable run executes no node
// whose node_started is not durable, so a resume can never run one twice.
func TestResumableRunExecutesNoNodeWhoseStartIsNotDurable(t *testing.T) {
	complete := &failingLog{}
	r, err := runtime.Run(context.Background(), resumableChain(), nil, &startRecorder{log: complete}, resumableOptions(complete, &keptValues{log: complete}))
	if err != nil || r.State != run.RunSucceeded {
		t.Fatalf("%+v %v", r, err)
	}
	for failAt := 1; failAt <= len(complete.accepted); failAt++ {
		log := &failingLog{failAt: failAt}
		executor := &startRecorder{log: log}
		r, err := runtime.Run(context.Background(), resumableChain(), nil, executor, resumableOptions(log, &keptValues{log: log}))
		if err != nil || !errors.Is(r.PersistError, errLogClosed) {
			t.Fatalf("failAt %d: persist error %v, %v", failAt, r.PersistError, err)
		}
		if len(executor.unlogged) != 0 {
			t.Errorf("failAt %d (%s): executed without a durable start: %v", failAt, complete.accepted[failAt-1].Type, executor.unlogged)
		}
		if len(executor.calls) < 3 && (r.State != run.RunFailed || r.Failure == nil || r.Failure.Kind != run.FailureScheduler) {
			t.Errorf("failAt %d: state %s, failure %+v; a run that stopped early must say so", failAt, r.State, r.Failure)
		}
	}
}

// A run without the option keeps the F2.9 behaviour: it continues and reports
// the persist error at the end.
func TestOrdinaryRunContinuesAfterAPersistError(t *testing.T) {
	log := &failingLog{failAt: 1}
	executor := &startRecorder{log: log}
	r, err := runtime.Run(context.Background(), resumableChain(), nil, executor, resumableOptions(log, nil))
	if err != nil || r.State != run.RunSucceeded || len(executor.calls) != 3 || !errors.Is(r.PersistError, errLogClosed) {
		t.Fatalf("calls %v, result %+v, %v", executor.calls, r, err)
	}
}

// The same rule for attempts: no producer runs for an attempt the log lacks.
func TestResumableLoopStartsNoAttemptAfterAPersistError(t *testing.T) {
	attempts := func(failAt int) (*failingLog, int, run.Result) {
		log := &failingLog{failAt: failAt}
		adapter := newLoopAdapter()
		undurable := 0
		produce := adapter.produce
		adapter.produce = func(ctx context.Context, in agent.AgentExecutionInput, n int) (agent.AgentExecutionOutput, error) {
			if log.count(events.AttemptInput, "work") < n {
				undurable++
			}
			return produce(ctx, in, n)
		}
		r, err := runtime.Run(context.Background(), loopDefinition(3), nil, compose(adapter), resumableOptions(log, &keptValues{log: log}))
		if err != nil {
			t.Fatal(err)
		}
		return log, undurable, r
	}
	complete, _, r := attempts(0)
	if r.Failure == nil || r.Failure.Kind != run.FailureNeedsIntervention {
		t.Fatalf("%+v", r.Failure)
	}
	for failAt := 1; failAt <= len(complete.accepted); failAt++ {
		if _, undurable, r := attempts(failAt); undurable != 0 || r.State != run.RunFailed {
			t.Errorf("failAt %d (%s): %d attempts ran without a durable start, state %s", failAt, complete.accepted[failAt-1].Type, undurable, r.State)
		}
	}
}

func finishedRefs(all []events.Event) map[string]map[string]string {
	refs := map[string]map[string]string{}
	for _, e := range all {
		if p, ok := e.Payload.(events.NodeFinishedPayload); ok {
			refs[e.NodeID] = p.ValueRef
		}
	}
	return refs
}

func TestAcceptedOutputsAreKeptBeforeTheirNodeFinishes(t *testing.T) {
	log := &failingLog{}
	values := &keptValues{log: log}
	if _, err := runtime.Run(context.Background(), resumableChain(), nil, &startRecorder{log: log}, resumableOptions(log, values)); err != nil {
		t.Fatal(err)
	}
	slices.Sort(values.texts)
	if !slices.Equal(values.texts, []string{"a", "b", "c"}) || len(values.late) != 0 {
		t.Fatalf("kept %v, after the end of their node: %v", values.texts, values.late)
	}
	want := map[string]map[string]string{"a": {"value": hashOf("a")}, "b": {"value": hashOf("b")}, "c": {"value": hashOf("c")}}
	if got := finishedRefs(log.accepted); !reflect.DeepEqual(got, want) {
		t.Fatalf("value_ref = %v", got)
	}
}

func TestRejectedAttemptKeepsNoValue(t *testing.T) {
	log := &failingLog{}
	values := &keptValues{log: log}
	if _, err := runtime.Run(context.Background(), loopDefinition(2), nil, compose(newLoopAdapter()), resumableOptions(log, values)); err != nil {
		t.Fatal(err)
	}
	if refs := finishedRefs(log.accepted); len(values.texts) != 0 || refs["work"] != nil {
		t.Fatalf("kept %v, refs %v", values.texts, refs)
	}
}

// A value that cannot be stored costs the resume, not the work that was done.
func TestValueThatCannotBeKeptLeavesTheNodeAccepted(t *testing.T) {
	log := &failingLog{}
	r, err := runtime.Run(context.Background(), resumableChain(), nil, &startRecorder{log: log}, resumableOptions(log, &keptValues{log: log, refuse: true}))
	if err != nil || r.State != run.RunSucceeded {
		t.Fatalf("%+v %v", r, err)
	}
	for id, ref := range finishedRefs(log.accepted) {
		if ref != nil {
			t.Errorf("node %s names a value that was not stored: %v", id, ref)
		}
	}
}

func TestAcceptedValuesRequirePersist(t *testing.T) {
	log := &failingLog{}
	options := resumableOptions(log, &keptValues{log: log})
	options.Persist = nil
	executor := &startRecorder{log: log}
	if r, err := runtime.Run(context.Background(), resumableChain(), nil, executor, options); err == nil || r.RunID != "" || len(executor.calls) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
}
