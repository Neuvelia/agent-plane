package runtime_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// gateLoopNode is a loop of nodeType under policy whose test_command Gate
// appends one line to marker each time its process starts.
func gateLoopNode(nodeType, marker string, policy map[string]any) graph.NodeDefinition {
	node := markerNode(marker+".producer", policy)
	node.Type = nodeType
	node.Outputs = map[string]graph.PortDefinition{"stdout": {Type: graph.ValueTypeString, Required: true}}
	node.Loop = &graph.LoopDefinition{
		MaxAttempts: 2,
		Gate: graph.LoopGateDefinition{
			Inputs: map[string]graph.PortDefinition{"candidate": {Type: graph.ValueTypeString, Required: true}},
			Config: graph.NodeConfig{"check_id": "tests", "kind": "test_command", "command": "/bin/sh",
				"args": []string{"-c", `echo started >> "$0"`, marker}, "cwd": filepath.Dir(marker),
				"side_effects": "workspace_writes", "input": "candidate"},
		},
		Bindings: []graph.LoopBinding{{From: "candidate.outputs.stdout", To: "gate.inputs.candidate"}},
	}
	return node
}

// shellOnlyRunner hands launcher rules to a Shell node's command only.
type shellOnlyRunner struct{ launchRunner }

func (shellOnlyRunner) EnforcesLaunch(nodeType string) bool { return nodeType == "shell" }

// roadmap: F3.9-AC4
func TestEnforceRunnerWithoutGateCheckFailsPreflightNamingTheGate(t *testing.T) {
	requirePOSIXShell(t)
	marker := filepath.Join(t.TempDir(), "started")
	def := launchGraph(map[string]graph.NodeDefinition{"w": gateLoopNode("shell", marker, map[string]any{"commands": []string{"/bin/sh"}})})
	var sink []events.Event
	_, err := runtime.Run(context.Background(), def, nil, shellOnlyRunner{}, launchOptions(graph.PolicyModeEnforce, &sink))
	var preflight *run.PreflightError
	if !errors.As(err, &preflight) {
		t.Fatalf("err = %v, want a preflight error", err)
	}
	got := preflight.Diagnostics.Diagnostics
	if len(got) != 1 || got[0].Code != "policy_unenforceable" || !strings.Contains(got[0].Message, "test_command Gate") {
		t.Fatalf("diagnostics = %+v, want one naming the Gate", got)
	}
	if len(sink) != 0 || starts(t, marker+".producer") != 0 {
		t.Fatalf("a refused run started something: %d events", len(sink))
	}
}

// agentLoopRunner stands in for an agent producer; the Gate is the real one.
type agentLoopRunner struct{ launchRunner }

func (r agentLoopRunner) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	if n.Type == "agent" {
		return map[string]graph.Value{"stdout": graph.NewStringValue("done")}, nil, nil
	}
	return r.launchRunner.ExecuteNodeObserved(ctx, id, n, in, o)
}

func (r agentLoopRunner) ValidateNodeConfig(id string, n graph.NodeDefinition) error {
	if n.Type == "agent" {
		return nil
	}
	return r.launchRunner.ValidateNodeConfig(id, n)
}

// An Agent's own commands cannot be held, but the runner starts its Gate's
// command, so audit mode records what the node's rules would refuse there.
//
// roadmap: F3.9-AC6
func TestAuditRecordsRefusedGateCommandOfAnAgentNode(t *testing.T) {
	requirePOSIXShell(t)
	marker := filepath.Join(t.TempDir(), "started")
	node := gateLoopNode("agent", marker, nil)
	node.Config = graph.NodeConfig{"workspace": filepath.Dir(marker), "allowed_paths": []string{"**"}, "policy": map[string]any{"shell": "off"}}
	result, sink := runLaunch(t, launchGraph(map[string]graph.NodeDefinition{"w": node}), agentLoopRunner{}, graph.PolicyModeAudit)
	if result.Failure != nil {
		t.Fatalf("failure = %+v", result.Failure)
	}
	got := nodeEvents(sink, "w", events.PolicyViolation)
	if len(got) != 1 || got[0].Payload.(events.PolicyViolationPayload).Outcome != events.PolicyOutcomeRecorded || got[0].AttemptID == "" {
		t.Fatalf("violations = %+v, want one recorded on the attempt", got)
	}
	if starts(t, marker) != 1 {
		t.Fatal("audit must not block the Gate")
	}
}
