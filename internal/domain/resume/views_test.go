package resume

import (
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// A resume does not rebuild views, so it refuses before anything is written; a
// finished or changed run keeps its own refusal.
// roadmap: F3.1b-AC11
func TestBuildRefusesAGraphWithViews(t *testing.T) {
	facts := goodFacts()
	gate := facts.Definition.Nodes["c"]
	gate.Config = graph.NodeConfig{"workspace_view": "integrated"}
	facts.Definition.Nodes["c"] = gate
	refusal := mustRefuse(t, newLog(), facts, Selection{}, CodeWorkspaceView)
	if !slices.Equal(refusal.Nodes, []string{"c"}) {
		t.Fatalf("nodes %v", refusal.Nodes)
	}
	changed := facts
	changed.GraphVersion = "sha256-v0:other"
	mustRefuse(t, newLog(), changed, Selection{}, CodeGraphChanged)
	gate.Config = graph.NodeConfig{"workspace_view": "source"}
	facts.Definition.Nodes["c"] = gate
	mustBuild(t, newLog(), facts, Selection{})
}
