package runtime_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/gitstate"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// gitObservedProducer edits src/a.go (in scope) and outside.go (out of scope)
// in a real Git repository and reports what Git observed, as an installed
// adapter does (F1.2), plus an in-scope provider claim that must be ignored.
func gitObservedProducer(dir string) func(context.Context, agent.AgentExecutionInput, int) (agent.AgentExecutionOutput, error) {
	return func(ctx context.Context, _ agent.AgentExecutionInput, _ int) (agent.AgentExecutionOutput, error) {
		baseline, err := gitstate.Capture(ctx, dir)
		if err != nil {
			return agent.AgentExecutionOutput{}, err
		}
		for _, path := range []string{"src/a.go", "outside.go"} {
			if err := os.WriteFile(filepath.Join(dir, path), []byte("changed"), 0600); err != nil {
				return agent.AgentExecutionOutput{}, err
			}
		}
		paths, err := gitstate.Changed(ctx, baseline)
		if err != nil {
			return agent.AgentExecutionOutput{}, err
		}
		changed := []agent.ChangedFile{{Path: "src/a.go", Provenance: agent.ProvenanceReported}}
		for _, path := range paths {
			changed = append(changed, agent.ChangedFile{Path: path, Provenance: agent.ProvenanceObserved})
		}
		return agent.AgentExecutionOutput{RawMetadata: json.RawMessage(`{"ok":true}`), ChangedFiles: changed}, nil
	}
}

// chainDefinition is work (loop Agent, changed_files_scope in warn mode, so
// the out-of-scope attempt is accepted) -> middle -> approve (human).
func chainDefinition(dir string, middle graph.NodeDefinition, port string) *graph.Definition {
	d := scopeDefinition(dir, "warn")
	d.ID = "blast-radius-chain"
	d.Nodes["middle"] = middle
	d.Nodes["approve"] = graph.NodeDefinition{
		Type: "human", Config: graph.NodeConfig{"prompt": "Apply the change?"},
		Inputs:  map[string]graph.PortDefinition{"seen": {Type: graph.ValueTypeString, Required: true}},
		Outputs: map[string]graph.PortDefinition{"decision": {Type: graph.ValueTypeString, Required: true}},
	}
	d.Edges = append(d.Edges,
		graph.EdgeDefinition{From: "work.outputs.raw_metadata", To: "middle.inputs.candidate"},
		graph.EdgeDefinition{From: graph.NodeOutputReference("middle.outputs." + port), To: "approve.inputs.seen"})
	return d
}

func readOnlyGate() graph.NodeDefinition {
	return graph.NodeDefinition{Type: "gate",
		Config:  graph.NodeConfig{"check_id": "ok", "kind": "json_predicate", "input": "candidate", "field": []string{"ok"}, "operator": "eq", "expected": true},
		Inputs:  map[string]graph.PortDefinition{"candidate": {Type: graph.ValueTypeJSON, Required: true}},
		Outputs: map[string]graph.PortDefinition{"verdict": {Type: graph.ValueTypeString, Required: true}}}
}

func shellStep() graph.NodeDefinition {
	return graph.NodeDefinition{Type: "shell",
		Inputs:  map[string]graph.PortDefinition{"candidate": {Type: graph.ValueTypeJSON, Required: true}},
		Outputs: map[string]graph.PortDefinition{"text": {Type: graph.ValueTypeString, Required: true}}}
}

// shellAware runs Shell nodes as a fixed output and every other node through
// the base composition.
func shellAware(base composition) composition {
	base.hook = func(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
		if n.Type == "shell" {
			return map[string]graph.Value{"text": graph.NewStringValue("tested")}, nil, nil
		}
		inner := base
		inner.hook = nil
		return inner.ExecuteNodeObserved(ctx, id, n, in, o)
	}
	return base
}

// roadmap: F3.9d-AC7
func TestChainsBehindAReadOnlyNodeSurfaceTheProducerLevel(t *testing.T) {
	cases := map[string]struct {
		middle graph.NodeDefinition
		port   string
		want   []events.BlastRadiusReason
	}{
		"agent -> gate -> human": {readOnlyGate(), "verdict", []events.BlastRadiusReason{
			{Code: events.BlastRadiusScopeViolation, NodeID: "work", Path: "outside.go"},
			{Code: events.BlastRadiusReadOnly, NodeID: "middle"},
		}},
		"agent -> shell -> human": {shellStep(), "text", []events.BlastRadiusReason{
			{Code: events.BlastRadiusScopeViolation, NodeID: "work", Path: "outside.go"},
			{Code: events.BlastRadiusFactsMissing, NodeID: "middle"},
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := scopeRepo(t)
			fake := newLoopAdapter()
			fake.produce = gitObservedProducer(dir)
			var asked run.ApprovalRequest
			provider := approvalRecorder{request: &asked}
			result, err := runtime.Run(context.Background(), chainDefinition(dir, tc.middle, tc.port), nil, shellAware(compose(fake)), runtime.Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, Decisions: provider})
			if err != nil || result.State != run.RunSucceeded {
				t.Fatalf("run = %+v, err = %v", result, err)
			}
			want := &events.BlastRadius{Level: events.BlastRadiusL3, Reasons: tc.want}
			if got := recordedBlastRadius(t, result); !reflect.DeepEqual(got, want) {
				t.Fatalf("blast_radius = %+v, want %+v", got, want)
			}
			if !reflect.DeepEqual(asked.BlastRadius, want) {
				t.Fatalf("the decision provider got %+v, want %+v", asked.BlastRadius, want)
			}
		})
	}
}

type approvalRecorder struct{ request *run.ApprovalRequest }

func (r approvalRecorder) Decide(_ context.Context, request run.ApprovalRequest) (run.Decision, error) {
	*r.request = request
	return run.Decision{Approve: true}, nil
}

func recordedBlastRadius(t *testing.T, result run.Result) *events.BlastRadius {
	t.Helper()
	for _, event := range result.Events {
		if event.Type == events.ApprovalRequested {
			return event.Payload.(events.ApprovalRequestedPayload).BlastRadius
		}
	}
	t.Fatal("no approval_requested")
	return nil
}
