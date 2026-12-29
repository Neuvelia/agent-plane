package gate_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/gate"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// A command under launcher rules is not started by a runner that has no
// launcher check.
func TestTestCommandUnderRulesWithoutLauncherDoesNotStart(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	dir := t.TempDir()
	marker := filepath.Join(dir, "started")
	node := graph.NodeDefinition{Type: "gate",
		Inputs: map[string]graph.PortDefinition{"candidate": {Type: graph.ValueTypeString, Required: true}},
		Config: graph.NodeConfig{"check_id": "tests", "kind": "test_command", "command": "/bin/sh",
			"args": []string{"-c", `touch "$0"`, marker}, "cwd": dir, "side_effects": "workspace_writes", "input": "candidate"}}
	observation := runtime.ExecutionObservation{LoopGate: true,
		Launch: runtime.LaunchRestrictions{Enforce: runtime.LaunchRules{Shell: graph.ToggleOff}}}
	_, _, err := (gate.Executor{}).ExecuteNodeObserved(context.Background(), "w", node,
		map[string]graph.Value{"candidate": graph.NewStringValue("x")}, observation)
	if err == nil || !strings.Contains(err.Error(), "has no launcher check") {
		t.Fatalf("err = %v, want the missing launcher check", err)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatal("the restricted command started")
	}
}
