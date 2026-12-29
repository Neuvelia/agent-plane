package runtime_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

func approvalRadius(t *testing.T, all []events.Event) *events.BlastRadius {
	t.Helper()
	for _, e := range all {
		if p, ok := e.Payload.(events.ApprovalRequestedPayload); ok {
			return p.BlastRadius
		}
	}
	t.Fatal("no approval was requested")
	return nil
}

// radiusGraph is a Shell node followed by the human node that approves it.
func radiusGraph() *graph.Definition {
	return &graph.Definition{
		ID: "radius", Inputs: map[string]graph.InputDefinition{}, Outputs: map[string]graph.OutputDefinition{},
		Edges: []graph.EdgeDefinition{{From: "work.outputs.value", To: "ok.inputs.value"}},
		Nodes: map[string]graph.NodeDefinition{
			"work": {Type: "shell", Outputs: map[string]graph.PortDefinition{"value": {Type: graph.ValueTypeString}}},
			"ok":   {Type: "human", Config: graph.NodeConfig{"prompt": "ok?"}, Inputs: map[string]graph.PortDefinition{"value": {Type: graph.ValueTypeString, Required: true}}, Outputs: map[string]graph.PortDefinition{"decision": {Type: graph.ValueTypeString}}},
		},
	}
}

// The blast radius of an approval asked after a resume is that of the live run:
// the recorded evidence of kept nodes counts.
func TestResumeKeepsTheFactsBehindTheBlastRadius(t *testing.T) {
	definition := radiusGraph()
	executor := composition{hook: func(context.Context, string, graph.NodeDefinition, map[string]graph.Value, runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
		return map[string]graph.Value{"value": graph.NewStringValue("done")},
			&events.NodeEvidencePayload{AdapterID: "fake", AdapterVersion: "1", ChangedFiles: []events.ChangedFile{{Path: "main.go", Provenance: "observed"}}}, nil
	}}
	log, values := &failingLog{}, &valueShelf{}
	options := baseOptions(log, values)
	options.Decisions = approveAll{}
	if _, err := runtime.Run(context.Background(), definition, nil, executor, options); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(log.accepted, func(e events.Event) bool { return e.Type == events.NodeFinished && e.NodeID == "work" })
	c := crashed{definition: definition, log: log.accepted[:i+1], values: values}
	resumed := &failingLog{}
	options = baseOptions(resumed, values)
	options.Decisions = approveAll{}
	if _, err := runtime.Resume(context.Background(), definition, c.retry(t), executor, options); err != nil {
		t.Fatal(err)
	}
	want, got := approvalRadius(t, log.accepted), approvalRadius(t, resumed.accepted)
	if want.Level != events.BlastRadiusL3 || !reflect.DeepEqual(got, want) {
		t.Fatalf("blast radius after resume = %+v, live = %+v", got, want)
	}
}

func TestResumeRestoresTheProvenanceOfKeptUnits(t *testing.T) {
	definition := loopDefinition(2)
	definition.Units = []string{"work"}
	adapter := newLoopAdapter()
	adapter.produce = func(context.Context, agent.AgentExecutionInput, int) (agent.AgentExecutionOutput, error) {
		return agent.AgentExecutionOutput{RawMetadata: []byte(`{"ok":true}`), ChangedFiles: []agent.ChangedFile{}}, nil
	}
	log, values := &failingLog{}, &valueShelf{}
	live, err := runtime.Run(context.Background(), definition, nil, compose(adapter), baseOptions(log, values))
	if err != nil || live.State != run.RunSucceeded {
		t.Fatalf("%+v %v", live.Failure, err)
	}
	i := slices.IndexFunc(log.accepted, func(e events.Event) bool { return e.Type == events.NodeFinished && e.NodeID == "work" })
	c := crashed{definition: definition, log: log.accepted[:i+1], values: values}
	result := c.resume(t, c.retry(t), compose(adapter), &failingLog{})
	got, want := nodeByID(t, result, "work"), nodeByID(t, live, "work")
	if got.AcceptedAttemptID == "" || got.AcceptedAttemptID != want.AcceptedAttemptID || !reflect.DeepEqual(got.Outputs[0].Provenance, want.Outputs[0].Provenance) {
		t.Fatalf("kept unit = %+v, live %+v", got, want)
	}
}

// The per-run budget of recorded values is shared by both processes.
func TestResumeChargesRecordedValuesToTheRunBudget(t *testing.T) {
	c := interruptedAtB(t)
	text := strings.Repeat("x", events.MaxValueBytes)
	c.log = slices.Clone(c.log)
	for range events.MaxRunValueBytes / events.MaxValueBytes {
		e := c.log[len(c.log)-1]
		e.Sequence++
		e.Type, e.NodeID, e.NodeRunID = events.ValueRecorded, "", ""
		e.Payload = events.ValueRecordedPayload{Port: events.GraphInputPortPrefix + "job", Type: "string", SizeBytes: int64(len(text)), SHA256: hashOf(text), Value: &text}
		if err := e.Validate(); err != nil {
			t.Fatal(err)
		}
		c.log = append(c.log, e)
	}
	log := &failingLog{}
	options := baseOptions(log, c.values)
	options.RecordValues = true
	r := c.resumption(t, c.facts(), resume.Selection{Retry: []string{"b"}})
	if _, err := runtime.Resume(context.Background(), c.definition, r, &scripted{}, options); err != nil {
		t.Fatal(err)
	}
	recorded := 0
	for _, e := range log.accepted {
		if p, ok := e.Payload.(events.ValueRecordedPayload); ok {
			recorded++
			if p.Value != nil || !p.Truncated {
				t.Errorf("%s.%s was carried beyond the budget", e.NodeID, p.Port)
			}
		}
	}
	if recorded != 2 {
		t.Errorf("recorded %d values", recorded)
	}
}
