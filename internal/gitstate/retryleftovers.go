package gitstate

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
)

// ObserveRetryLeftovers asks Git about the entries of resume.RetryLeftovers, in
// the workspace each node's scope check used, and returns resume.Facts.Leftovers.
// Each path is compared with one baseline: that of the entry of the node naming
// it, else that of its first entry, in the given order, that widens to it. A node
// of which any entry could not be observed is absent, and the error says why.
// resume.Build fails with resume.ErrLeftoversNotObserved only when it needs such
// a node, so the caller reports this error then and drops it otherwise.
func ObserveRetryLeftovers(ctx context.Context, definition *graph.Definition, leftovers []resume.RetryLeftover) (map[string]resume.LeftoverState, error) {
	states := map[string]resume.LeftoverState{}
	failed := map[string]error{}
	named := namedPaths(leftovers)
	widened := map[string][]resume.RetryLeftover{} // earlier widening entries, by node
	for _, entry := range leftovers {
		observed, err := observeEntry(ctx, definition, entry)
		if err != nil {
			failed[entry.NodeID] = fmt.Errorf("node %q: %w", entry.NodeID, err)
			continue
		}
		earlier := widened[entry.NodeID]
		others := func(path string) bool {
			return !slices.Contains(entry.Paths, path) && (named[entry.NodeID][path] ||
				slices.ContainsFunc(earlier, func(e resume.RetryLeftover) bool { return e.Widens(path) }))
		}
		if !entry.Complete {
			widened[entry.NodeID] = append(earlier, entry)
		}
		state := states[entry.NodeID]
		states[entry.NodeID] = resume.LeftoverState{
			Observed:  true,
			Paths:     union(state.Paths, slices.DeleteFunc(observed.differing, others)),
			Committed: union(state.Committed, slices.DeleteFunc(observed.committed, others)),
		}
	}
	var errs []error
	for _, id := range slices.Sorted(maps.Keys(failed)) {
		delete(states, id)
		errs = append(errs, failed[id])
	}
	return states, errors.Join(errs...)
}

// namedPaths holds the paths that the entries of each node name.
func namedPaths(leftovers []resume.RetryLeftover) map[string]map[string]bool {
	named := map[string]map[string]bool{}
	for _, entry := range leftovers {
		if named[entry.NodeID] == nil {
			named[entry.NodeID] = map[string]bool{}
		}
		for _, path := range entry.Paths {
			named[entry.NodeID][path] = true
		}
	}
	return named
}

func union(a, b []string) []string {
	all := slices.Concat(a, b)
	slices.Sort(all)
	return slices.Compact(all)
}

func observeEntry(ctx context.Context, definition *graph.Definition, entry resume.RetryLeftover) (leftoverObservation, error) {
	var workspace string
	if definition != nil {
		workspace, _ = definition.Nodes[entry.NodeID].Config["workspace"].(string)
	}
	if workspace == "" {
		return leftoverObservation{}, errors.New("git scope: the graph names no workspace for the node")
	}
	return observeLeftovers(ctx, workspace, LeftoverRequest{
		BaselineHead: entry.BaselineHead, Paths: entry.Paths, AllowedPaths: entry.AllowedPaths, Complete: entry.Complete,
	})
}
