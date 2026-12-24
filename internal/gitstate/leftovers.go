package gitstate

import (
	"context"
	"slices"
)

// LeftoverRequest names what an abandoned node run is recorded to have changed
// (F3.3-Q14). Every field comes from the event log and is untrusted.
type LeftoverRequest struct {
	// BaselineHead is the commit the workspace is compared with.
	BaselineHead string
	// Paths are workspace-relative, slash-separated paths.
	Paths []string
	// AllowedPaths is the recorded scope; read only when Complete is false.
	AllowedPaths []string
	// Complete reports that Paths names every recorded change. When it is false,
	// every differing path outside AllowedPaths counts as well: a tracked one, or
	// an untracked one that is not ignored. Ignored files that Paths does not
	// name are never looked at.
	Complete bool
}

// Leftovers returns, sorted, the paths of request that still differ from the
// baseline commit, in the index or in the working tree. A path of that commit
// differs when its index entry or its content, type or mode in the working tree
// is not the committed one; another path differs when the index holds it or
// anything exists there, ignored or not. Links are not followed. It changes
// nothing, runs no program the repository names and fetches nothing. A baseline
// that cannot be used and a path that leaves the workspace are errors.
func Leftovers(ctx context.Context, workspace string, request LeftoverRequest) ([]string, error) {
	observed, err := observeLeftovers(ctx, workspace, request)
	return observed.differing, err
}

// leftoverObservation is what Git shows of the paths of a request, both sorted.
type leftoverObservation struct {
	differing []string
	// committed are those that HEAD holds differently from the baseline: a
	// commit keeps that change whatever the files say.
	committed []string
}

func observeLeftovers(ctx context.Context, workspace string, request LeftoverRequest) (leftoverObservation, error) {
	root, err := CanonicalWorkspace(ctx, workspace)
	if err != nil {
		return leftoverObservation{}, err
	}
	tree, err := readBaseline(ctx, root, request.BaselineHead)
	if err != nil {
		return leftoverObservation{}, err
	}
	candidates := request.Paths
	if !request.Complete {
		outside, err := tree.outsideScope(ctx, request.AllowedPaths)
		if err != nil {
			return leftoverObservation{}, err
		}
		candidates = slices.Concat(candidates, outside)
	}
	return tree.observe(ctx, candidates)
}

func (t *baselineTree) observe(ctx context.Context, candidates []string) (leftoverObservation, error) {
	observed := leftoverObservation{differing: []string{}, committed: []string{}}
	for _, recorded := range slices.Compact(slices.Sorted(slices.Values(candidates))) {
		if err := ctx.Err(); err != nil {
			return leftoverObservation{}, err
		}
		name, err := t.entryName(recorded)
		if err != nil {
			return leftoverObservation{}, err
		}
		differs, err := t.differs(ctx, name)
		if err != nil {
			return leftoverObservation{}, err
		}
		if differs {
			observed.differing = append(observed.differing, name)
		}
		if t.head[name] != t.entries[name] {
			observed.committed = append(observed.committed, name)
		}
	}
	return observed, nil
}
