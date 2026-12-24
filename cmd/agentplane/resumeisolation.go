package main

import (
	"context"
	"maps"
	"slices"

	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/resume"
	"agentplane/internal/worktree"
)

// observeIntegration reads, under the run lock and changing nothing, what the
// planner needs about the refs of an isolated run (F3.3 FR2, FR6). The source
// repository and base commit are those the log records. A problem is left to the
// planner, which ignores it for a resume that only finishes the run.
func observeIntegration(ctx context.Context, loaded loadedResume, facts *resume.Facts) {
	if !usesIsolation(loaded.graph.def) || loaded.graph.version != loaded.log[0].GraphVersion {
		return
	}
	root, base := resume.IsolationOf(loaded.log)
	if root == "" {
		// No worktree was ever prepared, so the run has no integration history.
		facts.Integration = resume.IntegrationRef{Observed: true}
		return
	}
	refs, err := worktree.ReadRefs(ctx, root, string(loaded.log[0].RunID), base, isolatedNodeIDs(loaded.graph.def))
	if err != nil {
		refs.Problem = "the refs of the run could not be read: " + err.Error()
	}
	facts.Integration = resume.IntegrationRef{
		Observed: refs.Problem == "", Tip: refs.Tip, TipParents: refs.TipParents, UnitTips: refs.UnitTips,
		Problem: refs.Problem, BlockedUnits: refs.BlockedUnits,
	}
}

func isolatedNodeIDs(def *graph.Definition) []string {
	var ids []string
	for _, id := range slices.Sorted(maps.Keys(def.Nodes)) {
		if usesIsolation(&graph.Definition{Nodes: map[string]graph.NodeDefinition{id: def.Nodes[id]}}) {
			ids = append(ids, id)
		}
	}
	return ids
}
