package runtime_test

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// retriedThenHuman is work (loop Agent whose Gate needs ok=true) -> approve.
func retriedThenHuman() *graph.Definition {
	d := loopDefinition(2)
	d.Nodes["work"].Config["workspace"] = os.TempDir()
	d.Nodes["work"].Config["allowed_paths"] = []string{"src/"}
	delete(d.Nodes, "down")
	d.Nodes["approve"] = graph.NodeDefinition{
		Type: "human", Config: graph.NodeConfig{"prompt": "Apply the change?"},
		Inputs:  map[string]graph.PortDefinition{"seen": {Type: graph.ValueTypeJSON, Required: true}},
		Outputs: map[string]graph.PortDefinition{"decision": {Type: graph.ValueTypeString, Required: true}},
	}
	d.Edges = []graph.EdgeDefinition{{From: "work.outputs.raw_metadata", To: "approve.inputs.seen"}}
	return d
}

// attempts answers each call with its changed files; only the last passes.
// A nil list is an attempt that recorded no evidence.
func attempts(changed ...[]agent.ChangedFile) *loopAdapter {
	a := newLoopAdapter()
	a.produce = func(_ context.Context, _ agent.AgentExecutionInput, call int) (agent.AgentExecutionOutput, error) {
		metadata := `{"ok":false}`
		if call == len(changed) {
			metadata = `{"ok":true}`
		}
		return agent.AgentExecutionOutput{RawMetadata: json.RawMessage(metadata), ChangedFiles: changed[call-1]}, nil
	}
	return a
}

func observedFile(path string) []agent.ChangedFile {
	return []agent.ChangedFile{{Path: path, Provenance: agent.ProvenanceObserved}}
}

// The blast radius of an approval covers every attempt of a node run.
// roadmap: F3.9d-AC7
func TestBlastRadiusCoversEveryAttempt(t *testing.T) {
	violation := events.BlastRadiusReason{Code: events.BlastRadiusScopeViolation, NodeID: "work", Path: "other/a.yml"}
	missing := events.BlastRadiusReason{Code: events.BlastRadiusFactsMissing, NodeID: "work"}
	inScope := events.BlastRadiusReason{Code: events.BlastRadiusWritesInScope, NodeID: "work"}
	cases := map[string]struct {
		changed [][]agent.ChangedFile
		level   events.BlastRadiusLevel
		reason  events.BlastRadiusReason
	}{
		"earlier attempt wrote outside the scope": {
			[][]agent.ChangedFile{observedFile("other/a.yml"), observedFile("src/ok.txt")}, events.BlastRadiusL3, violation},
		"later attempt only reports the path": {
			[][]agent.ChangedFile{observedFile("other/a.yml"), {{Path: "other/a.yml", Provenance: agent.ProvenanceReported}}}, events.BlastRadiusL3, violation},
		"earlier attempt recorded no evidence": {
			[][]agent.ChangedFile{nil, observedFile("src/ok.txt")}, events.BlastRadiusL2, missing},
		"every attempt recorded evidence in scope": {
			[][]agent.ChangedFile{observedFile("src/a.txt"), observedFile("src/ok.txt")}, events.BlastRadiusL2, inScope},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var asked run.ApprovalRequest
			result, err := runtime.Run(context.Background(), retriedThenHuman(), nil, compose(attempts(tc.changed...)), runtime.Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, Decisions: approvalRecorder{request: &asked}})
			if err != nil || result.State != run.RunSucceeded {
				t.Fatalf("run = %+v, err = %v", result, err)
			}
			want := &events.BlastRadius{Level: tc.level, Reasons: []events.BlastRadiusReason{tc.reason}}
			if got := recordedBlastRadius(t, result); !reflect.DeepEqual(got, want) {
				t.Fatalf("blast_radius = %+v, want %+v", got, want)
			}
		})
	}
}
