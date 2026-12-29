package runtime_test

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// agentProgressFixture is the desktop F2.7 recording (desktop/test/fixtures/agent-progress.json):
// one Agent node without a loop that reports normalized progress and leaves
// node_evidence without an attempt ID. Regenerate with:
//
//	TARMIND_UPDATE_FIXTURES=1 go test ./internal/runtime -run TestDesktopAgentProgressFixture
const agentProgressFixture = "../../desktop/test/fixtures/agent-progress.json"

// progressAdapter is the fake Agent adapter with normalized progress (ADR-0011).
type progressAdapter struct {
	*loopAdapter
	report func(func(events.Type, events.Payload))
}

// Detect reports a version, so the fixture shows adapter ID and version in node_evidence.
func (a progressAdapter) Detect(ctx context.Context) (agent.CapabilityReport, error) {
	report, err := a.loopAdapter.Detect(ctx)
	version := "1.2.3-fake"
	report.Version = &version
	return report, err
}

func (a progressAdapter) ExecuteWithNormalizedProgress(ctx context.Context, in agent.AgentExecutionInput, progress func(events.Type, events.Payload)) (agent.AgentExecutionOutput, error) {
	a.report(progress)
	return a.Execute(ctx, in)
}

func progressFixtureDefinition(dir string) *graph.Definition {
	return &graph.Definition{SchemaVersion: 0, ID: "agent-progress", Inputs: map[string]graph.InputDefinition{}, Edges: []graph.EdgeDefinition{}, Outputs: map[string]graph.OutputDefinition{}, Nodes: map[string]graph.NodeDefinition{
		"work": {Type: "agent", Config: graph.NodeConfig{"adapter": "fake", "task": "edit", "workspace": dir, "allowed_paths": []string{"src/**"}}, Outputs: map[string]graph.PortDefinition{"raw_metadata": {Type: graph.ValueTypeJSON, Required: true}}},
	}}
}

func reportProgress(progress func(events.Type, events.Payload)) {
	exit := 0
	progress(events.Status, events.StatusPayload{Code: "turn_started"})
	progress(events.TextDelta, events.TextDeltaPayload{SourceID: "msg-1", Text: "Reading src/a.go. "})
	progress(events.ToolCallStarted, events.ToolCallPayload{CallID: "call-1", Name: "read_file", Status: "in_progress"})
	progress(events.ToolCallFinished, events.ToolCallPayload{CallID: "call-1", Name: "read_file", Status: "completed"})
	progress(events.TextDelta, events.TextDeltaPayload{SourceID: "msg-1", Text: "Updating it now."})
	progress(events.CommandStarted, events.CommandPayload{CommandID: "cmd-1", Status: "in_progress"})
	progress(events.CommandFinished, events.CommandPayload{CommandID: "cmd-1", Status: "completed", ExitCode: &exit})
	progress(events.FileChanged, events.FileChangedPayload{Path: "src/a.go", Action: "update", Provenance: "reported"})
	progress(events.FileChanged, events.FileChangedPayload{Path: "src/claimed.go", Action: "add", Provenance: "reported"})
	progress(events.TextDelta, events.TextDeltaPayload{SourceID: "msg-2", Text: "Done."})
	progress(events.Status, events.StatusPayload{Code: "turn_completed"})
}

func TestDesktopAgentProgressFixture(t *testing.T) {
	dir := scopeRepo(t)
	a := newLoopAdapter()
	a.produce = func(context.Context, agent.AgentExecutionInput, int) (agent.AgentExecutionOutput, error) {
		if err := os.WriteFile(filepath.Join(dir, "src/a.go"), []byte("changed"), 0600); err != nil {
			return agent.AgentExecutionOutput{}, err
		}
		return agent.AgentExecutionOutput{RawMetadata: json.RawMessage(`{}`), ChangedFiles: []agent.ChangedFile{{Path: "src/a.go", Provenance: agent.ProvenanceObserved}}}, nil
	}
	adapter := progressAdapter{loopAdapter: a, report: reportProgress}
	executor := composition{agents: agent.Executor{Adapters: map[agent.AdapterID]agent.AgentAdapter{"fake": adapter}}}
	r, err := runtime.Run(context.Background(), progressFixtureDefinition(dir), nil, executor, runtime.Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}})
	if err != nil || r.State != run.RunSucceeded {
		t.Fatalf("run=%+v err=%v", r, err)
	}
	got, err := json.MarshalIndent(r.Events, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(bytes.ReplaceAll(got, []byte(dir), []byte("__WORKSPACE__")), '\n')
	if os.Getenv("TARMIND_UPDATE_FIXTURES") == "1" {
		if err := os.WriteFile(agentProgressFixture, got, 0644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(agentProgressFixture)
	if err != nil {
		t.Fatal(err)
	}
	if g, w := normalizeFixture(t, got), normalizeFixture(t, want); !reflect.DeepEqual(g, w) {
		gj, _ := json.MarshalIndent(g, "", " ")
		t.Fatalf("%s is stale; regenerate with TARMIND_UPDATE_FIXTURES=1\n--- engine:\n%s", agentProgressFixture, gj)
	}
}
