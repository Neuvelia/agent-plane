package runtime_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// agentDiffFixture is the desktop F2.10 recording of a human gate whose
// upstream loop Agent ran with attempt diff capture (ADR-0026). The desktop
// tests and Storybook read it as engine output. Regenerate with:
//
//	TARMIND_UPDATE_FIXTURES=1 go test ./internal/runtime -run TestDesktopAgentDiffApprovalFixture
const agentDiffFixture = "../../desktop/test/fixtures/agent-diff-approval.json"

type approveAll struct{}

func (approveAll) Decide(context.Context, run.ApprovalRequest) (run.Decision, error) {
	return run.Decision{Approve: true}, nil
}

// diffApprovalDefinition is the scope loop of agent-scope-retry followed by a
// human node that depends on the accepted work through a data binding.
func diffApprovalDefinition(dir string) *graph.Definition {
	d := scopeDefinition(dir, "deny")
	d.ID = "agent-diff-approval"
	d.Nodes["work"].Loop.MaxAttempts = 3
	d.Nodes["approve"] = graph.NodeDefinition{
		Type:    "human",
		Config:  graph.NodeConfig{"prompt": "Apply the change?"},
		Inputs:  map[string]graph.PortDefinition{"change": {Type: graph.ValueTypeJSON, Required: true}},
		Outputs: map[string]graph.PortDefinition{"decision": {Type: graph.ValueTypeString, Required: true}},
	}
	d.Edges = append(d.Edges, graph.EdgeDefinition{From: "work.outputs.raw_metadata", To: "approve.inputs.change"})
	return d
}

// diffApprovalProducer edits outside the scope on attempt 1 (red), then restores
// outside.go, adds a source file and a binary file inside the scope (green).
// Restoring outside.go is an observed change of attempt 2, as an installed
// adapter's per-attempt Git snapshot reports it, so the approval request
// records blast_radius L3 scope_violation on outside.go (F3.9d FR1).
func diffApprovalProducer(dir string) func(context.Context, agent.AgentExecutionInput, int) (agent.AgentExecutionOutput, error) {
	return func(_ context.Context, _ agent.AgentExecutionInput, call int) (agent.AgentExecutionOutput, error) {
		files := map[string]string{"src/a.go": "package a\n\nconst A = 1\n", "outside.go": "forbidden\n"}
		observed := []string{"outside.go", "src/a.go"}
		if call > 1 {
			files = map[string]string{"outside.go": "initial", "src/b.go": "package b\n\nconst B = 2\n", "src/logo.bin": "\x00\x01\x02binary"}
			observed = []string{"outside.go", "src/a.go", "src/b.go", "src/logo.bin"}
		}
		for p, body := range files {
			if err := os.WriteFile(filepath.Join(dir, p), []byte(body), 0600); err != nil {
				return agent.AgentExecutionOutput{}, err
			}
		}
		changed := make([]agent.ChangedFile, 0, len(observed))
		for _, p := range observed {
			changed = append(changed, agent.ChangedFile{Path: p, Provenance: agent.ProvenanceObserved})
		}
		return agent.AgentExecutionOutput{RawMetadata: json.RawMessage(`{}`), ChangedFiles: changed}, nil
	}
}

// roadmap: F2.10-AC3
func TestDesktopAgentDiffApprovalFixture(t *testing.T) {
	dir := scopeRepo(t)
	a := newLoopAdapter()
	a.produce = diffApprovalProducer(dir)
	options := diffOptions(realDiffer{})
	options.Decisions = approveAll{}
	r, err := runtime.Run(context.Background(), diffApprovalDefinition(dir), nil, compose(a), options)
	if err != nil || r.State != run.RunSucceeded {
		t.Fatalf("run=%+v err=%v", r, err)
	}
	got, err := json.MarshalIndent(r.Events, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(bytes.ReplaceAll(got, []byte(dir), []byte("__WORKSPACE__")), '\n')
	if os.Getenv("TARMIND_UPDATE_FIXTURES") == "1" {
		if err := os.WriteFile(agentDiffFixture, got, 0644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(agentDiffFixture)
	if err != nil {
		t.Fatal(err)
	}
	if g, w := normalizeFixture(t, got), normalizeFixture(t, want); !reflect.DeepEqual(g, w) {
		t.Fatalf("%s is stale; regenerate with TARMIND_UPDATE_FIXTURES=1", agentDiffFixture)
	}
}
