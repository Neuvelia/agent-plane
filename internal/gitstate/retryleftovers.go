package gitstate

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/resume"
)

// ObserveRetryLeftovers asks Git about the entries of resume.RetryLeftovers, in
// the workspace each node's scope check used, and returns resume.Facts.Leftovers.
// A node of which any entry could not be observed is absent, and the error says
// why. resume.Build fails with resume.ErrLeftoversNotObserved only when it needs
// such a node, so the caller reports this error then and drops it otherwise.
func ObserveRetryLeftovers(ctx context.Context, definition *graph.Definition, leftovers []resume.RetryLeftover) (map[string]resume.LeftoverState, error) {
	states := map[string]resume.LeftoverState{}
	failed := map[string]error{}
	for _, entry := range leftovers {
		paths, err := observeEntry(ctx, definition, entry)
		if err != nil {
			failed[entry.NodeID] = fmt.Errorf("node %q: %w", entry.NodeID, err)
			continue
		}
		state := states[entry.NodeID]
		all := slices.Concat(state.Paths, paths)
		slices.Sort(all)
		states[entry.NodeID] = resume.LeftoverState{Observed: true, Paths: slices.Compact(all)}
	}
	var errs []error
	for _, entry := range leftovers {
		if err := failed[entry.NodeID]; err != nil {
			delete(states, entry.NodeID)
			delete(failed, entry.NodeID)
			errs = append(errs, err)
		}
	}
	return states, errors.Join(errs...)
}

func observeEntry(ctx context.Context, definition *graph.Definition, entry resume.RetryLeftover) ([]string, error) {
	var workspace string
	if definition != nil {
		workspace, _ = definition.Nodes[entry.NodeID].Config["workspace"].(string)
	}
	if workspace == "" {
		return nil, errors.New("git scope: the graph names no workspace for the node")
	}
	return Leftovers(ctx, workspace, LeftoverRequest{
		BaselineHead: entry.BaselineHead, Paths: entry.Paths, AllowedPaths: entry.AllowedPaths, Complete: entry.Complete,
	})
}
