package resume

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

const testVersion = "sha256-v0:test"

var testStart = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

// hashOf is a distinct, well-formed value hash for name.
func hashOf(name string) string { return fmt.Sprintf("%064x", name) }

// chainGraph is a -> b -> d, c -> d, d -> review (human), with the graph input
// goal bound to a and d, the optional graph input hint bound to d, and the
// outputs of review and c exposed.
func chainGraph() *graph.Definition {
	port := graph.PortDefinition{Type: graph.ValueTypeString, Required: true}
	optional := graph.PortDefinition{Type: graph.ValueTypeString}
	out := map[string]graph.PortDefinition{"out": port}
	return &graph.Definition{
		ID: "chain", Name: "Chain",
		Inputs: map[string]graph.InputDefinition{"goal": {Type: graph.ValueTypeString, Required: true}, "hint": {Type: graph.ValueTypeString}},
		Nodes: map[string]graph.NodeDefinition{
			"a": {Type: "shell", Inputs: map[string]graph.PortDefinition{"goal": port}, Outputs: out},
			"b": {Type: "shell", Inputs: map[string]graph.PortDefinition{"in": port}, Outputs: out},
			"c": {Type: "gate", Outputs: out},
			"d": {Type: "agent", Inputs: map[string]graph.PortDefinition{"b": port, "c": port, "goal": port, "hint": optional}, Outputs: out},
			"review": {
				Type: nodeTypeHuman, Config: graph.NodeConfig{"prompt": "ok?"},
				Inputs:  map[string]graph.PortDefinition{"d": port},
				Outputs: map[string]graph.PortDefinition{"decision": port},
			},
		},
		Edges: []graph.EdgeDefinition{
			{From: "a.outputs.out", To: "b.inputs.in"}, {From: "b.outputs.out", To: "d.inputs.b"},
			{From: "c.outputs.out", To: "d.inputs.c"}, {From: "d.outputs.out", To: "review.inputs.d"},
		},
		GraphInputBindings: []graph.GraphInputBindingDefinition{
			{From: "inputs.goal", To: "a.inputs.goal"}, {From: "inputs.goal", To: "d.inputs.goal"}, {From: "inputs.hint", To: "d.inputs.hint"},
		},
		Outputs: map[string]graph.OutputDefinition{"decision": {From: "review.outputs.decision"}, "c": {From: "c.outputs.out"}},
	}
}

// logBuilder writes a synthetic log; each event is one second after the last.
type logBuilder struct {
	events []events.Event
	now    time.Time
}

func newLog() *logBuilder {
	l := &logBuilder{now: testStart}
	return l.add("", "", events.RunStarted, events.RunStartedPayload{NodeCount: 5})
}

func (l *logBuilder) add(node, nodeRun string, eventType events.Type, payload events.Payload) *logBuilder {
	l.events = append(l.events, events.Event{
		SchemaVersion: events.SchemaVersion, Type: eventType, Timestamp: l.now, Sequence: uint64(len(l.events) + 1),
		RunID: "run", GraphID: "chain", GraphVersion: testVersion, NodeID: node, NodeRunID: events.NodeRunID(nodeRun), Payload: payload,
	})
	l.now = l.now.Add(time.Second)
	return l
}

// attempt sets the attempt ID of the last event.
func (l *logBuilder) attempt(id events.AttemptID) *logBuilder {
	l.events[len(l.events)-1].AttemptID = id
	return l
}

func (l *logBuilder) wait(d time.Duration) *logBuilder { l.now = l.now.Add(d); return l }

func (l *logBuilder) start(node, nodeRun string) *logBuilder {
	return l.add(node, nodeRun, events.NodeStarted, events.NodeStartedPayload{})
}

func (l *logBuilder) succeed(node, nodeRun string) *logBuilder {
	port := "out"
	if node == "review" {
		port = "decision"
		l.start(node, nodeRun).ask(node, nodeRun).add(node, nodeRun, events.ApprovalDecided, events.ApprovalDecidedPayload{Decision: events.ApprovalApproved})
		return l.add(node, nodeRun, events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeSucceeded), ValueRef: map[string]string{port: hashOf(node)}})
	}
	return l.start(node, nodeRun).add(node, nodeRun, events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeSucceeded), ValueRef: map[string]string{port: hashOf(node)}})
}

func (l *logBuilder) fail(node, nodeRun string) *logBuilder {
	return l.add(node, nodeRun, events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeFailed), FailureKind: "executor"})
}

func (l *logBuilder) ask(node, nodeRun string) *logBuilder {
	return l.add(node, nodeRun, events.ApprovalRequested, events.ApprovalRequestedPayload{Context: []events.ApprovalContext{}})
}

func (l *logBuilder) resumed() *logBuilder {
	return l.add("", "", events.RunResumed, events.RunResumedPayload{RuntimeVersion: "test", Kept: []string{}, Pending: []string{}, Uncertain: []string{}, Retried: []string{}, Waiting: []string{}})
}

func (l *logBuilder) cancelRun(reason string) *logBuilder {
	return l.add("", "", events.CancelRequested, events.CancelRequestedPayload{Scope: events.CancelScopeRun, Reason: reason, Source: events.CancelSourceAPI})
}

// goodFacts lets every precondition pass for chainGraph.
func goodFacts() Facts {
	files := map[string]ValueFileState{}
	for _, name := range []string{"a", "b", "c", "d", "review", "goal"} {
		files[hashOf(name)] = ValueFileVerified
	}
	return Facts{
		LockAcquired: true, Processes: ProcessFacts{Record: ProcessRecordRead}, Manifest: true, Definition: chainGraph(), GraphVersion: testVersion,
		GraphInputs: map[string]string{"goal": hashOf("goal")}, ValueFiles: files, Workspace: true,
		Integration: IntegrationRef{Observed: true},
	}
}

func mustBeValid(t *testing.T, l *logBuilder) {
	t.Helper()
	for _, e := range l.events {
		if err := e.Validate(); err != nil {
			t.Fatalf("synthetic log holds an invalid event: %v", err)
		}
	}
}

func mustBuild(t *testing.T, l *logBuilder, facts Facts, selection Selection) Plan {
	t.Helper()
	mustBeValid(t, l)
	plan, err := Build(l.events, facts, selection)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	payload := events.RunResumedPayload{RuntimeVersion: "test", Kept: plan.Kept, Pending: plan.Pending, Uncertain: plan.Uncertain, Retried: plan.Retried, Waiting: plan.Waiting}
	if err := payload.Validate(); err != nil {
		t.Fatalf("the plan is not a valid run_resumed: %v", err)
	}
	return plan
}

func mustRefuse(t *testing.T, l *logBuilder, facts Facts, selection Selection, code Code) *Refusal {
	t.Helper()
	mustBeValid(t, l)
	plan, err := Build(l.events, facts, selection)
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Code != code {
		t.Fatalf("Build = %+v, %v; want refusal %s", plan, err, code)
	}
	if !strings.HasPrefix(refusal.Error(), string(code)+": ") {
		t.Fatalf("message %q does not start with its code", refusal)
	}
	return refusal
}
