package runtime

import (
	"path/filepath"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

func isolatedAgent(gateKey, gateDir string) graph.NodeDefinition {
	return graph.NodeDefinition{Type: "agent", Config: graph.NodeConfig{"workspace": "/src"}, Loop: &graph.LoopDefinition{
		Gate: graph.LoopGateDefinition{Config: graph.NodeConfig{gateKey: gateDir, "kind": "x"}},
	}}
}

// The embedded Gate's directory keeps its place in the repository: a cwd of
// <root>/service runs in <worktree>/service, not at the worktree root (review
// of #198). How preflight finds that place, and what it refuses, is covered
// with real repositories in isolation_gate_dir_test.go.
func TestPlacementMovesGateDirectoriesToTheSamePlaceInTheWorktree(t *testing.T) {
	worktree := filepath.FromSlash("/wt")
	for _, tc := range []struct{ key, dir, relative, want string }{
		{"workspace", "/src", ".", "/wt"},
		{"cwd", "/src", ".", "/wt"},
		{"cwd", "/src/service", "service", "/wt/service"},
		{"cwd", "/src/a/b", "a/b", "/wt/a/b"},
	} {
		node := isolatedAgent(tc.key, tc.dir)
		placement := nodePlacement{key: "workspace", producer: ".", gate: map[string]string{tc.key: tc.relative}}
		got := placement.apply(node, worktree)
		if got.Config["workspace"] != worktree || got.Loop.Gate.Config[tc.key] != filepath.FromSlash(tc.want) {
			t.Fatalf("%s=%s: agent=%v gate=%v, want gate %s", tc.key, tc.dir, got.Config, got.Loop.Gate.Config, tc.want)
		}
		if node.Config["workspace"] != "/src" || node.Loop.Gate.Config[tc.key] != tc.dir {
			t.Fatalf("%s: the graph definition was mutated", tc.key)
		}
	}
}
