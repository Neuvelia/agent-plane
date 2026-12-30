package runtime

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/blastradius"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// shellThenHuman is build (shell) -> approve (human) through a data edge.
func shellThenHuman() *graph.Definition {
	return definition(map[string]graph.NodeDefinition{
		"build":   {Type: "shell", Outputs: map[string]graph.PortDefinition{"text": {Type: graph.ValueTypeString, Required: true}}},
		"approve": {Type: "human", Config: map[string]any{"prompt": "ship it?"}, Inputs: map[string]graph.PortDefinition{"text": {Type: graph.ValueTypeString, Required: true}}, Outputs: map[string]graph.PortDefinition{"decision": {Type: graph.ValueTypeString, Required: true}}},
	}, graph.EdgeDefinition{From: "build.outputs.text", To: "approve.inputs.text"})
}

func shellOutputs() Executor {
	return executorFunc(func(context.Context, string, graph.NodeDefinition, map[string]graph.Value) (map[string]graph.Value, error) {
		return map[string]graph.Value{"text": graph.NewStringValue("built")}, nil
	})
}

// roadmap: F3.9d-AC3
func TestApprovalRequestedCarriesBlastRadius(t *testing.T) {
	var asked run.ApprovalRequest
	provider := providerFunc(func(_ context.Context, request run.ApprovalRequest) (run.Decision, error) {
		asked = request
		return run.Decision{Approve: true}, nil
	})
	result, err := Run(context.Background(), shellThenHuman(), nil, shellOutputs(), Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, Decisions: provider})
	if err != nil || result.State != run.RunSucceeded {
		t.Fatalf("run = %+v, err = %v", result, err)
	}
	requested, _ := humanEvents(result)
	if len(requested) != 1 || requested[0].SchemaVersion != events.SchemaVersion {
		t.Fatalf("approval_requested = %+v", requested)
	}
	// A Shell producer records no node_evidence: a missing fact, at least L2.
	want := &events.BlastRadius{Level: events.BlastRadiusL2, Reasons: []events.BlastRadiusReason{{Code: events.BlastRadiusFactsMissing, NodeID: "build"}}}
	recorded := requested[0].Payload.(events.ApprovalRequestedPayload).BlastRadius
	if !reflect.DeepEqual(recorded, want) {
		t.Fatalf("recorded blast_radius = %+v, want %+v", recorded, want)
	}
	if !reflect.DeepEqual(asked.BlastRadius, want) {
		t.Fatalf("the decision provider got %+v, want %+v", asked.BlastRadius, want)
	}
}

func TestHumanWithoutUpstreamRecordsL1WithNoReasons(t *testing.T) {
	approve := providerFunc(func(context.Context, run.ApprovalRequest) (run.Decision, error) {
		return run.Decision{Approve: true}, nil
	})
	result, err := Run(context.Background(), humanDef(nil), nil, noopExecutor(), Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, Decisions: approve})
	if err != nil || result.State != run.RunSucceeded {
		t.Fatalf("run = %+v, err = %v", result, err)
	}
	requested, _ := humanEvents(result)
	encoded, err := json.Marshal(requested[0])
	if err != nil || !strings.Contains(string(encoded), `"blast_radius":{"level":"L1","reasons":[]}`) {
		t.Fatalf("encoded approval_requested = %s (%v)", encoded, err)
	}
}

// FR7: the level only adds attention. A rejected L2 request still fails the
// node, and an approved one succeeds; the level decides neither.
func TestBlastRadiusNeverDecidesTheApproval(t *testing.T) {
	for _, approve := range []bool{true, false} {
		provider := providerFunc(func(context.Context, run.ApprovalRequest) (run.Decision, error) {
			return run.Decision{Approve: approve}, nil
		})
		result, err := Run(context.Background(), shellThenHuman(), nil, shellOutputs(), Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, Decisions: provider})
		if err != nil {
			t.Fatal(err)
		}
		want := run.NodeFailed
		if approve {
			want = run.NodeSucceeded
		}
		if got := nodeResult(t, result, "approve").State; got != want {
			t.Fatalf("approve=%v: human node %s, want %s", approve, got, want)
		}
	}
}

func TestBlastRadiusRecordMapsAnUnknownLevelToComputationFailed(t *testing.T) {
	got := blastRadiusRecord("approve", blastradius.Result{Level: 0})
	want := &events.BlastRadius{Level: events.BlastRadiusL3, Reasons: []events.BlastRadiusReason{{Code: events.BlastRadiusComputationFailed, NodeID: "approve"}}}
	if !reflect.DeepEqual(got, want) || got.Validate() != nil {
		t.Fatalf("defensive mapping = %+v", got)
	}
}

func TestBlastNodeReadsNamesNeverValues(t *testing.T) {
	d := definition(map[string]graph.NodeDefinition{
		"deploy": {Type: "shell", Config: graph.NodeConfig{"secret_env": map[string]any{"GH_TOKEN": "gh_token"}}},
		"edit":   {Type: "agent", Config: graph.NodeConfig{"allowed_paths": []any{"src/**"}, "environment_refs": []any{"OPENAI_API_KEY"}}},
		"tests":  {Type: "gate", Config: graph.NodeConfig{"kind": "test_command"}},
		"login":  {Type: "agent", Config: graph.NodeConfig{"secret_env": map[string]any{"LOGIN_KEY": "login"}}},
		"diff":   {Type: "gate", Config: graph.NodeConfig{"kind": "command"}},
	})
	machine := &runMachine{definition: d}
	shell, agent := machine.blastNode("deploy"), machine.blastNode("edit")
	if !reflect.DeepEqual(shell.SecretEnv, []string{"GH_TOKEN"}) || shell.Kind != blastradius.KindShell || shell.Evidence != nil {
		t.Fatalf("shell facts = %+v", shell)
	}
	if !reflect.DeepEqual(agent.AllowedPaths, []string{"src/**"}) || !reflect.DeepEqual(agent.EnvironmentRefs, []string{"OPENAI_API_KEY"}) || agent.Isolation != blastradius.IsolationShared {
		t.Fatalf("agent facts = %+v", agent)
	}
	if got := machine.blastNode("login").SecretEnv; !reflect.DeepEqual(got, []string{"LOGIN_KEY"}) {
		t.Fatalf("agent secret_env = %v", got)
	}
	if machine.blastNode("tests").Kind != blastradius.KindCommandGate || machine.blastNode("diff").Kind != blastradius.KindReadOnlyGate {
		t.Fatal("a test_command Gate runs a command; other Gate kinds are read-only")
	}
}

// A graph node ID has no length bound, so a reason must accept any ID the
// graph accepts: a long producer ID behind a Human node must not make the
// recorded approval_requested invalid (appendEvent would panic).
func TestBlastRadiusAcceptsAnyGraphNodeID(t *testing.T) {
	long := "build" + strings.Repeat("x", graph.MaxNodeIDLength-len("build"))
	d := definition(map[string]graph.NodeDefinition{
		long:      {Type: "shell", Outputs: map[string]graph.PortDefinition{"text": {Type: graph.ValueTypeString, Required: true}}},
		"approve": {Type: "human", Config: map[string]any{"prompt": "ship it?"}, Inputs: map[string]graph.PortDefinition{"text": {Type: graph.ValueTypeString, Required: true}}, Outputs: map[string]graph.PortDefinition{"decision": {Type: graph.ValueTypeString, Required: true}}},
	}, graph.EdgeDefinition{From: graph.NodeOutputReference(long + ".outputs.text"), To: "approve.inputs.text"})
	approve := providerFunc(func(context.Context, run.ApprovalRequest) (run.Decision, error) {
		return run.Decision{Approve: true}, nil
	})
	result, err := Run(context.Background(), d, nil, shellOutputs(), Options{GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, Decisions: approve})
	if err != nil || result.State != run.RunSucceeded {
		t.Fatalf("run = %+v, err = %v", result, err)
	}
	requested, _ := humanEvents(result)
	recorded := requested[0].Payload.(events.ApprovalRequestedPayload).BlastRadius
	if recorded == nil || len(recorded.Reasons) != 1 || recorded.Reasons[0].NodeID != long {
		t.Fatalf("recorded blast_radius = %+v", recorded)
	}
}
