package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// valueShelf is an in-memory value store: what a resume reads back.
type valueShelf struct {
	mu     sync.Mutex
	byHash map[string]graph.Value
}

func (s *valueShelf) KeepValue(value graph.Value) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	text, _ := value.AsString()
	if s.byHash == nil {
		s.byHash = map[string]graph.Value{}
	}
	s.byHash[hashOf(text)] = value
	return hashOf(text), nil
}

// scripted is an executor that notes its calls. A node's value is its ID with
// the inputs it received; hook replaces that for chosen nodes.
type scripted struct {
	mu     sync.Mutex
	calls  []string
	inputs map[string]string
	hook   func(context.Context, string) error
}

func (s *scripted) ExecuteNode(ctx context.Context, id string, _ graph.NodeDefinition, in map[string]graph.Value) (map[string]graph.Value, error) {
	received, _ := in["value"].AsString()
	s.mu.Lock()
	s.calls = append(s.calls, id)
	if s.inputs == nil {
		s.inputs = map[string]string{}
	}
	s.inputs[id] = received
	s.mu.Unlock()
	if s.hook != nil {
		if err := s.hook(ctx, id); err != nil {
			return nil, err
		}
	}
	return map[string]graph.Value{"value": graph.NewStringValue(id + "(" + received + ")")}, nil
}

func (s *scripted) sortedCalls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	calls := slices.Clone(s.calls)
	slices.Sort(calls)
	return calls
}

// resumeGraph is a -> b -> d with the graph input job bound to a, and an
// independent node c. d and c are exposed as graph outputs.
func resumeGraph() *graph.Definition {
	port := graph.PortDefinition{Type: graph.ValueTypeString, Required: true}
	out := map[string]graph.PortDefinition{"value": {Type: graph.ValueTypeString}}
	in := map[string]graph.PortDefinition{"value": port}
	return &graph.Definition{
		ID: "resume", Inputs: map[string]graph.InputDefinition{"job": {Type: graph.ValueTypeString, Required: true}},
		Nodes: map[string]graph.NodeDefinition{
			"a": {Type: "shell", Inputs: in, Outputs: out}, "b": {Type: "shell", Inputs: in, Outputs: out},
			"c": {Type: "shell", Outputs: out}, "d": {Type: "shell", Inputs: in, Outputs: out},
		},
		Edges:              []graph.EdgeDefinition{{From: "a.outputs.value", To: "b.inputs.value"}, {From: "b.outputs.value", To: "d.inputs.value"}},
		GraphInputBindings: []graph.GraphInputBindingDefinition{{From: "inputs.job", To: "a.inputs.value"}},
		Outputs:            map[string]graph.OutputDefinition{"last": {From: "d.outputs.value"}, "side": {From: "c.outputs.value"}},
	}
}

// crashed is a run whose log stops after a chosen event.
type crashed struct {
	definition *graph.Definition
	inputs     map[string]graph.Value
	log        []events.Event
	values     *valueShelf
}

func baseOptions(log *failingLog, values runtime.AcceptedValues) runtime.Options {
	return runtime.Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, MaxConcurrency: 2, Persist: log.persist, AcceptedValues: values}
}

// interrupt runs the graph to its end and keeps the log up to and including the
// first event of kind for node, as if the process had died there.
func interrupt(t *testing.T, definition *graph.Definition, inputs map[string]graph.Value, executor runtime.Executor, kind events.Type, node string) crashed {
	t.Helper()
	return interruptOn(t, &failingLog{}, definition, inputs, executor, kind, node)
}

// interruptOn is interrupt with the run's log, for an executor that waits for
// its events.
func interruptOn(t *testing.T, log *failingLog, definition *graph.Definition, inputs map[string]graph.Value, executor runtime.Executor, kind events.Type, node string) crashed {
	t.Helper()
	values := &valueShelf{}
	if _, err := runtime.Run(context.Background(), definition, inputs, executor, baseOptions(log, values)); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(log.accepted, func(e events.Event) bool { return e.Type == kind && e.NodeID == node })
	if i < 0 {
		t.Fatalf("the run recorded no %s for %q", kind, node)
	}
	return crashed{definition: definition, inputs: inputs, log: log.accepted[:i+1], values: values}
}

func jobInput() map[string]graph.Value {
	return map[string]graph.Value{"job": graph.NewStringValue("job")}
}

// interruptedAtB leaves a and c succeeded, b uncertain and d pending.
func interruptedAtB(t *testing.T) crashed {
	t.Helper()
	return interrupt(t, resumeGraph(), jobInput(), &scripted{}, events.NodeStarted, "b")
}

// noProcesses is a record that was read and names nothing alive.
func noProcesses() resume.ProcessFacts {
	return resume.ProcessFacts{Record: resume.ProcessRecordRead}
}

// facts makes every precondition pass: all recorded values are readable.
func (c crashed) facts() resume.Facts {
	facts := resume.Facts{
		LockAcquired: true, Processes: noProcesses(), Manifest: true, Definition: c.definition, GraphVersion: c.log[0].GraphVersion,
		GraphInputs: map[string]string{}, ValueFiles: map[string]resume.ValueFileState{}, Workspace: true,
		Integration: resume.IntegrationRef{Observed: true},
	}
	for name, value := range c.inputs {
		text, _ := value.AsString()
		facts.GraphInputs[name], facts.ValueFiles[hashOf(text)] = hashOf(text), resume.ValueFileVerified
	}
	for hash := range c.values.byHash {
		facts.ValueFiles[hash] = resume.ValueFileVerified
	}
	return facts
}

func (c crashed) resumption(t *testing.T, facts resume.Facts, selection resume.Selection) runtime.Resumption {
	t.Helper()
	plan, err := resume.Build(c.log, facts, selection)
	if err != nil {
		t.Fatal(err)
	}
	outputs := map[string]map[string]graph.Value{}
	for _, e := range c.log {
		p, ok := e.Payload.(events.NodeFinishedPayload)
		if !ok || !slices.Contains(plan.Kept, e.NodeID) {
			continue
		}
		outputs[e.NodeID] = map[string]graph.Value{}
		for port, hash := range p.ValueRef {
			outputs[e.NodeID][port] = c.values.byHash[hash]
		}
	}
	return runtime.Resumption{Log: c.log, Plan: plan, Inputs: c.inputs, Outputs: outputs}
}

func (c crashed) retry(t *testing.T, nodes ...string) runtime.Resumption {
	t.Helper()
	return c.resumption(t, c.facts(), resume.Selection{Retry: nodes})
}

// resume resumes into a fresh failingLog, which holds only the new events.
func (c crashed) resume(t *testing.T, r runtime.Resumption, executor runtime.Executor, log *failingLog) run.Result {
	t.Helper()
	result, err := runtime.Resume(context.Background(), c.definition, r, executor, baseOptions(log, c.values))
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func nodeByID(t *testing.T, result run.Result, id string) run.NodeResult {
	t.Helper()
	for _, node := range result.Nodes {
		if node.NodeID == id {
			return node
		}
	}
	t.Fatalf("the result has no node %q", id)
	return run.NodeResult{}
}

func recordedNodeRun(log []events.Event, id string) events.NodeRunID {
	var found events.NodeRunID
	for _, e := range log {
		if e.NodeID == id {
			found = e.NodeRunID
		}
	}
	return found
}

func portTexts(ports []run.PortValue) map[string]string {
	texts := map[string]string{}
	for _, port := range ports {
		texts[port.Name], _ = port.Value.AsString()
	}
	return texts
}

func TestResumeRunsOnlyTheUnfinishedNodesWithRestoredValues(t *testing.T) {
	c := interruptedAtB(t)
	executor, log := &scripted{}, &failingLog{}
	result := c.resume(t, c.retry(t, "b"), executor, log)
	if calls := executor.sortedCalls(); !slices.Equal(calls, []string{"b", "d"}) {
		t.Fatalf("executed %v", calls)
	}
	if executor.inputs["b"] != "a(job)" || executor.inputs["d"] != "b(a(job))" {
		t.Errorf("inputs = %v", executor.inputs)
	}
	if result.State != run.RunSucceeded || result.RunID != c.log[0].RunID {
		t.Fatalf("result = %+v", result)
	}
	if got := portTexts(result.Outputs); !reflect.DeepEqual(got, map[string]string{"last": "d(b(a(job)))", "side": "c()"}) {
		t.Errorf("graph outputs = %v", got)
	}
	if len(result.Nodes) != 4 {
		t.Fatalf("the result describes %d nodes", len(result.Nodes))
	}
	for _, id := range []string{"a", "b", "c", "d"} {
		if node := nodeByID(t, result, id); node.State != run.NodeSucceeded || len(node.Outputs) != 1 {
			t.Errorf("node %s = %+v", id, node)
		}
	}
	for _, id := range []string{"a", "c"} {
		if nodeByID(t, result, id).NodeRunID != recordedNodeRun(c.log, id) {
			t.Errorf("kept node %s changed its node run", id)
		}
	}
	if nodeByID(t, result, "b").NodeRunID == recordedNodeRun(c.log, "b") {
		t.Error("the retried node kept its node run")
	}
}

func TestResumeAppendsRunResumedFirstAndContinuesTheLog(t *testing.T) {
	c := interruptedAtB(t)
	log := &failingLog{}
	result := c.resume(t, c.retry(t, "b"), &scripted{}, log)
	first := log.accepted[0]
	want := events.RunResumedPayload{RuntimeVersion: "unknown", Kept: []string{"a", "c"}, Pending: []string{"d"}, Uncertain: []string{"b"}, Retried: []string{"b"}, Waiting: []string{}}
	if first.Type != events.RunResumed || !reflect.DeepEqual(first.Payload, want) {
		t.Fatalf("first event = %s %+v", first.Type, first.Payload)
	}
	last := c.log[len(c.log)-1].Sequence
	for _, e := range log.accepted {
		if e.Sequence <= last || e.RunID != c.log[0].RunID || e.GraphVersion != c.log[0].GraphVersion {
			t.Fatalf("event %d (%s) does not continue the log after %d", e.Sequence, e.Type, last)
		}
		last = e.Sequence
		if e.Type == events.RunStarted || e.NodeID == "a" || e.NodeID == "c" {
			t.Errorf("%s of %q was appended again", e.Type, e.NodeID)
		}
	}
	if !reflect.DeepEqual(result.Events, log.accepted) {
		t.Error("Result.Events are not what this process appended")
	}
	finished := log.accepted[len(log.accepted)-1].Payload.(events.RunFinishedPayload)
	if finished.NodeCounts != (events.NodeCounts{Succeeded: 4}) {
		t.Errorf("counts = %+v", finished.NodeCounts)
	}
}

func TestResumeRecordsTheVersionOfTheNewProcessAndNoGraphInput(t *testing.T) {
	c := interruptedAtB(t)
	log := &failingLog{}
	options := baseOptions(log, c.values)
	options.RecordValues = true
	options.RunMetadata = func(context.Context) runtime.RunMetadata { return runtime.RunMetadata{RuntimeVersion: "v9"} }
	if _, err := runtime.Resume(context.Background(), c.definition, c.retry(t, "b"), &scripted{}, options); err != nil {
		t.Fatal(err)
	}
	if p := log.accepted[0].Payload.(events.RunResumedPayload); p.RuntimeVersion != "v9" {
		t.Errorf("version = %q", p.RuntimeVersion)
	}
	var ports []string
	for _, e := range log.accepted {
		if p, ok := e.Payload.(events.ValueRecordedPayload); ok {
			ports = append(ports, e.NodeID+"."+p.Port)
		}
	}
	if !slices.Equal(ports, []string{"b.value", "d.value"}) {
		t.Errorf("recorded values = %v", ports)
	}
}

// A second interruption: the log of the first resume is resumed again.
func TestResumeOfAResumedRunKeepsTheWorkOfBothProcesses(t *testing.T) {
	c := interruptedAtB(t)
	log := &failingLog{}
	c.resume(t, c.retry(t, "b"), &scripted{}, log)
	i := slices.IndexFunc(log.accepted, func(e events.Event) bool { return e.Type == events.NodeStarted && e.NodeID == "d" })
	c.log = append(c.log, log.accepted[:i+1]...)
	executor := &scripted{}
	result := c.resume(t, c.retry(t, "d"), executor, &failingLog{})
	if calls := executor.sortedCalls(); !slices.Equal(calls, []string{"d"}) || executor.inputs["d"] != "b(a(job))" || result.State != run.RunSucceeded {
		t.Fatalf("calls %v, inputs %v, %s", calls, executor.inputs, result.State)
	}
}

// Both pending nodes wait for the other one, so they must run at the same time.
func TestResumeRunsIndependentNodesConcurrently(t *testing.T) {
	definition := resumeGraph()
	definition.Edges = definition.Edges[:1]
	definition.Nodes["d"] = graph.NodeDefinition{Type: "shell", Outputs: definition.Nodes["c"].Outputs}
	log := &failingLog{}
	aFirst := &scripted{hook: func(_ context.Context, id string) error {
		if id == "c" {
			log.await(t, events.NodeFinished, "a")
		}
		return nil
	}}
	c := interruptOn(t, log, definition, jobInput(), aFirst, events.NodeFinished, "a")
	var arrived sync.WaitGroup
	arrived.Add(2)
	both := make(chan struct{})
	go func() { arrived.Wait(); close(both) }()
	executor := &scripted{}
	executor.hook = func(_ context.Context, id string) error {
		if id != "b" && id != "c" {
			return nil
		}
		arrived.Done()
		select {
		case <-both:
			return nil
		case <-time.After(10 * time.Second):
			return errors.New("the sibling never started")
		}
	}
	retry := []string{}
	for _, e := range c.log {
		if e.Type == events.NodeStarted && e.NodeID != "a" {
			retry = append(retry, e.NodeID)
		}
	}
	if result := c.resume(t, c.retry(t, retry...), executor, &failingLog{}); result.State != run.RunSucceeded {
		t.Fatalf("%s %+v", result.State, result.Failure)
	}
}

func TestResumeFailureSkipsTheDependentsAndKeepsAcceptedNodes(t *testing.T) {
	c := interruptedAtB(t)
	executor := &scripted{hook: func(_ context.Context, id string) error {
		if id == "b" {
			return errors.New("boom")
		}
		return nil
	}}
	result := c.resume(t, c.retry(t, "b"), executor, &failingLog{})
	if result.State != run.RunFailed || result.Failure == nil || result.Failure.NodeID != "b" || result.Failure.Kind != run.FailureExecutor {
		t.Fatalf("%s %+v", result.State, result.Failure)
	}
	want := map[string]run.NodeState{"a": run.NodeSucceeded, "b": run.NodeFailed, "c": run.NodeSucceeded, "d": run.NodeSkipped}
	for id, state := range want {
		if got := nodeByID(t, result, id).State; got != state {
			t.Errorf("node %s is %s, want %s", id, got, state)
		}
	}
}

func TestResumeIsCancelledThroughTheCancelHandle(t *testing.T) {
	c := interruptedAtB(t)
	handle := runtime.NewCancelHandle()
	executor := &scripted{hook: func(ctx context.Context, _ string) error {
		if _, err := handle.RequestUserCancel(); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	}}
	log := &failingLog{}
	options := baseOptions(log, c.values)
	options.CancelHandle = handle
	result, err := runtime.Resume(context.Background(), c.definition, c.retry(t, "b"), executor, options)
	if err != nil || result.State != run.RunCancelled || result.Reason != run.CancelUserCancel {
		t.Fatalf("%s %s %v", result.State, result.Reason, err)
	}
	if log.accepted[0].Type != events.RunResumed || log.count(events.CancelRequested, "") != 1 || nodeByID(t, result, "d").State != run.NodeCancelled {
		t.Errorf("events = %v", summary(log.accepted))
	}
}

func TestResumeWithACancelledContextStartsNoNode(t *testing.T) {
	c := interruptedAtB(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	executor, log := &scripted{}, &failingLog{}
	result, err := runtime.Resume(ctx, c.definition, c.retry(t, "b"), executor, baseOptions(log, c.values))
	if err != nil || result.State != run.RunCancelled || len(executor.calls) != 0 || log.accepted[0].Type != events.RunResumed {
		t.Fatalf("%s %v calls %v", result.State, err, executor.calls)
	}
}

// F3.3 "Complete log" holds for a resume too, at every event of it.
func TestResumeExecutesNoNodeWhoseStartIsNotDurable(t *testing.T) {
	c := interruptedAtB(t)
	complete := &failingLog{}
	c.resume(t, c.retry(t, "b"), &startRecorder{log: complete}, complete)
	for failAt := 1; failAt <= len(complete.accepted); failAt++ {
		log := &failingLog{failAt: failAt}
		executor := &startRecorder{log: log}
		result := c.resume(t, c.retry(t, "b"), executor, log)
		if !errors.Is(result.PersistError, errLogClosed) || len(executor.unlogged) != 0 {
			t.Errorf("failAt %d (%s): persist %v, unlogged %v", failAt, complete.accepted[failAt-1].Type, result.PersistError, executor.unlogged)
		}
		if len(executor.calls) < 2 && (result.State != run.RunFailed || result.Failure.Kind != run.FailureScheduler) {
			t.Errorf("failAt %d: %s %+v", failAt, result.State, result.Failure)
		}
	}
}

// summary renders events for comparisons and failure messages.
func summary(all []events.Event) []string {
	lines := make([]string, 0, len(all))
	for _, e := range all {
		line := string(e.Type)
		if e.NodeID != "" {
			line += " " + e.NodeID
		}
		switch p := e.Payload.(type) {
		case events.NodeFinishedPayload:
			line += fmt.Sprintf(" %s %s", p.Status, p.Reason)
		case events.NodeTerminatedPayload:
			line += fmt.Sprintf(" %s %s", p.Status, p.Reason)
		case events.AttemptFinishedPayload:
			line += fmt.Sprintf(" %s %s", p.Outcome, p.CheckID)
		case events.RunFinishedPayload:
			line += fmt.Sprintf(" %s %s %s %+v", p.Status, p.FailureKind, p.Reason, p.NodeCounts)
		}
		lines = append(lines, strings.TrimSpace(line))
	}
	return lines
}
