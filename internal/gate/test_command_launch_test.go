package gate_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"agentplane/internal/domain/graph"
	"agentplane/internal/gate"
	"agentplane/internal/runtime"
)

// A command under launcher rules is not started by a runner that has no
// launcher check.
func TestTestCommandUnderRulesWithoutLauncherDoesNotStart(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "started")
	node := graph.NodeDefinition{Type: "gate",
		Inputs: map[string]graph.PortDefinition{"candidate": {Type: graph.ValueTypeString, Required: true}},
		Config: graph.NodeConfig{"check_id": "tests", "kind": "test_command", "command": os.Args[0],
			"args": []string{marker}, "cwd": dir, "side_effects": "none", "input": "candidate"}}
	observation := runtime.ExecutionObservation{LoopGate: true,
		Launch: runtime.LaunchRestrictions{Enforce: runtime.LaunchRules{Shell: graph.ToggleOff}}}
	_, _, err := (gate.Executor{}).ExecuteNodeObserved(context.Background(), "w", node,
		map[string]graph.Value{"candidate": graph.NewStringValue("x")}, observation)
	if err == nil {
		t.Fatal("the restricted command was accepted")
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("the restricted command started")
	}
}
