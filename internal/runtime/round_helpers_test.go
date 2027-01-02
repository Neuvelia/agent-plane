package runtime_test

import (
	"context"
	"errors"
	"maps"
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

// Nodes that run together and end one after the other (ADR-0106): the round
// tests use one graph builder, one executor and a log they can wait for.

const (
	plainNode    = "plain"    // a Shell without a loop
	loopNode     = "loop"     // a Shell with a loop of two attempts, in the shared checkout
	isolatedNode = "isolated" // the same in a worktree
)

// roundGraph holds independent nodes of the given kinds; each has one graph
// output of its name.
func roundGraph(source string, kinds map[string]string) *graph.Definition {
	d := &graph.Definition{ID: "round", Inputs: map[string]graph.InputDefinition{}, Nodes: map[string]graph.NodeDefinition{}, Edges: []graph.EdgeDefinition{}, Outputs: map[string]graph.OutputDefinition{}}
	for _, id := range slices.Sorted(maps.Keys(kinds)) {
		node, port := isolatedShell(source, "true", 2), "json"
		switch kinds[id] {
		case plainNode:
			node, port = graph.NodeDefinition{Type: "shell", Outputs: map[string]graph.PortDefinition{"value": {Type: graph.ValueTypeString}}}, "value"
		case loopNode:
			delete(node.Config, "isolation")
		case isolatedNode:
			d.Units = append(d.Units, id)
		}
		d.Nodes[id] = node
		d.Outputs[id] = graph.OutputDefinition{From: graph.NodeOutputReference(id + ".outputs." + port)}
	}
	return d
}

// roundExecutor runs real Gates; act replaces every Shell command. It says
// whether the Gate of a loop node will accept the attempt.
type roundExecutor struct {
	shellRunner
	act   func(ctx context.Context, id string, attempt int) (bool, error)
	mu    sync.Mutex
	calls []string
}

func newRoundExecutor(act func(ctx context.Context, id string, attempt int) (bool, error)) *roundExecutor {
	return &roundExecutor{shellRunner: shellRunner{agents: compose(newLoopAdapter())}, act: act}
}

// accepting is a roundExecutor whose nodes all succeed at once.
func accepting() *roundExecutor {
	return newRoundExecutor(func(context.Context, string, int) (bool, error) { return true, nil })
}

func (e *roundExecutor) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	if n.Type == "gate" {
		return e.shellRunner.ExecuteNodeObserved(ctx, id, n, in, o)
	}
	e.mu.Lock()
	e.calls = append(e.calls, id)
	e.mu.Unlock()
	ok, err := e.act(ctx, id, o.AttemptNumber)
	if err != nil {
		return nil, nil, err
	}
	if _, plain := n.Outputs["value"]; plain {
		return map[string]graph.Value{"value": graph.NewStringValue(id)}, nil, nil
	}
	verdict := `{"ok":false}`
	if ok {
		verdict = `{"ok":true}`
	}
	value, err := graph.NewJSONValue([]byte(verdict))
	return map[string]graph.Value{"json": value}, nil, err
}

func (e *roundExecutor) ran() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Sorted(slices.Values(e.calls))
}

// roundRun is one run of a round graph with a resumable log.
type roundRun struct {
	definition *graph.Definition
	log        *failingLog
	values     *jsonShelf
	workspaces *fakeWorkspaces
	result     run.Result
}

func newRoundRun(t *testing.T, kinds map[string]string) *roundRun {
	t.Helper()
	return &roundRun{definition: roundGraph(t.TempDir(), kinds), log: &failingLog{}, values: &jsonShelf{}, workspaces: &fakeWorkspaces{root: "/fake"}}
}

func (r *roundRun) options() runtime.Options {
	options := baseOptions(r.log, r.values)
	options.MaxConcurrency = 8
	options.Workspaces = &resumingWorkspaces{fakeWorkspaces: r.workspaces}
	return options
}

func (r *roundRun) run(t *testing.T, ctx context.Context, executor runtime.Executor, change func(*runtime.Options)) {
	t.Helper()
	options := r.options()
	if change != nil {
		change(&options)
	}
	result, err := runtime.Run(ctx, r.definition, nil, executor, options)
	if err != nil {
		t.Fatal(err)
	}
	r.result = result
}

func (r *roundRun) requireSucceeded(t *testing.T) {
	t.Helper()
	if r.result.State != run.RunSucceeded {
		t.Fatalf("run %s: %+v", r.result.State, r.result.Failure)
	}
}

// at is the index of the first event of kind for node id in the log.
func (r *roundRun) at(t *testing.T, kind events.Type, id string) int {
	t.Helper()
	return indexIn(t, r.log.accepted, kind, id)
}

func indexIn(t *testing.T, log []events.Event, kind events.Type, id string) int {
	t.Helper()
	i := slices.IndexFunc(log, func(e events.Event) bool { return e.Type == kind && e.NodeID == id })
	if i < 0 {
		t.Fatalf("no %s of %q in %v", kind, id, kinds(log))
	}
	return i
}

// requireOrder requires the events, each written "type node", in this order.
func (r *roundRun) requireOrder(t *testing.T, names ...string) {
	t.Helper()
	last := -1
	for _, name := range names {
		kind, id, _ := strings.Cut(name, " ")
		at := r.at(t, events.Type(kind), id)
		if at <= last {
			t.Fatalf("%q is not where %v says: %v", name, names, kinds(r.log.accepted))
		}
		last = at
	}
}

// cut is the run as if its process had died after the first n events of the log.
func (r *roundRun) cut(n int) cutRound {
	return cutRound{roundRun: r, log: slices.Clone(r.log.accepted[:n])}
}

type cutRound struct {
	*roundRun
	log []events.Event
}

// facts are what a resume of the cut finds, with the integration ref given.
func (c cutRound) facts(ref resume.IntegrationRef) resume.Facts {
	facts := crashed{definition: c.definition, log: c.log, values: &valueShelf{}}.facts()
	for hash := range c.values.byHash {
		facts.ValueFiles[hash] = resume.ValueFileVerified
	}
	ref.Observed = true
	facts.Integration = ref
	return facts
}

// plan is a resume of the cut that retries every uncertain node, and those nodes.
func (c cutRound) plan(t *testing.T, facts resume.Facts) (runtime.Resumption, []string) {
	t.Helper()
	uncertain := undecided(t, c.log, facts)
	plan, err := resume.Build(c.log, facts, resume.Selection{Retry: uncertain})
	if err != nil {
		t.Fatalf("%v after %v", err, kinds(c.log))
	}
	outputs := map[string]map[string]graph.Value{}
	for _, e := range c.log {
		if p, ok := e.Payload.(events.NodeFinishedPayload); ok && slices.Contains(plan.Kept, e.NodeID) {
			outputs[e.NodeID] = map[string]graph.Value{}
			for port, hash := range p.ValueRef {
				outputs[e.NodeID][port] = c.values.byHash[hash]
			}
		}
	}
	return runtime.Resumption{Log: c.log, Plan: plan, Outputs: outputs}, uncertain
}

// resume resumes the cut with accepting nodes and returns what it executed.
func (c cutRound) resume(t *testing.T, resumption runtime.Resumption) (run.Result, []string) {
	t.Helper()
	next := &roundRun{definition: c.definition, log: &failingLog{}, values: c.values, workspaces: &fakeWorkspaces{root: "/fake"}}
	executor := accepting()
	result, err := runtime.Resume(context.Background(), c.definition, resumption, executor, next.options())
	if err != nil {
		t.Fatalf("%v after %v", err, kinds(c.log))
	}
	return result, executor.ran()
}

// undecided are those a resume without a selection refuses to decide.
func undecided(t *testing.T, log []events.Event, facts resume.Facts) []string {
	t.Helper()
	if _, err := resume.Build(log, facts, resume.Selection{}); err != nil {
		var refusal *resume.Refusal
		if !errors.As(err, &refusal) || refusal.Code != resume.CodeUncertainNodes {
			t.Fatalf("%v after %v", err, kinds(log))
		}
		return refusal.Nodes
	}
	return nil
}

// jsonShelf is a valueShelf for the values of any type.
type jsonShelf struct {
	mu     sync.Mutex
	byHash map[string]graph.Value
	refuse func(text string) bool
}

func (s *jsonShelf) KeepValue(value graph.Value) (string, error) {
	text, isText := value.AsString()
	if !isText {
		raw, _ := value.AsJSON()
		text = string(raw)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refuse != nil && s.refuse(text) {
		return "", errLogClosed
	}
	if s.byHash == nil {
		s.byHash = map[string]graph.Value{}
	}
	s.byHash[hashOf(text)] = value
	return hashOf(text), nil
}
