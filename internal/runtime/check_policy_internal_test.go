package runtime

import (
	"path/filepath"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// A check that was moved out of the graph's directory by anything but a golden
// proof has no root for its writes, so the launcher starts nothing: it must not
// be granted the source directory.
//
// roadmap: F3.9f-AC10
func TestMovedCheckWithoutAProofHasNoWriteRoot(t *testing.T) {
	loop := &graph.LoopDefinition{Gate: graph.LoopGateDefinition{Config: graph.NodeConfig{"kind": "test_command", "cwd": "/source"}}}
	m := &runMachine{definition: &graph.Definition{Nodes: map[string]graph.NodeDefinition{"w": {Type: nodeTypeShell, Loop: loop}}}}
	at := func(cwd string) graph.NodeDefinition {
		return graph.NodeDefinition{Type: nodeTypeGate, Config: graph.NodeConfig{"cwd": cwd}}
	}
	if got := m.writesRootFor("w", at("/source"), "/source/node"); got != "/source/node" {
		t.Errorf("unmoved check: %q", got)
	}
	if got := m.writesRootFor("w", at("/worktree"), "/source/node"); got != "" {
		t.Errorf("moved check: %q", got)
	}
	m.golden = map[string]goldenProof{"w": {writes: "node"}}
	if got, want := m.writesRootFor("w", at("/worktree"), "/source/node"), filepath.Join("/worktree", "node"); got != want {
		t.Errorf("proof: %q, want %q", got, want)
	}
}

// The command of a Shell step that only reads a view runs there, so its
// patterns start in the view and not at the root preflight resolved in the
// source. Such a step takes no loop, so no check runs in a view.
func TestCommandOfAStepInAViewStartsItsWriteRootThere(t *testing.T) {
	m := &runMachine{
		definition: &graph.Definition{Nodes: map[string]graph.NodeDefinition{"w": {Type: nodeTypeShell}}},
		isolation:  isolationPlan{views: map[string]map[string]bool{"w": {}}},
	}
	node := graph.NodeDefinition{Type: nodeTypeShell, Config: graph.NodeConfig{"cwd": "/view"}}
	if got := m.writesRootFor("w", node, "/source"); got != "/view" {
		t.Errorf("view: %q", got)
	}
}
