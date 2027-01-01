package worktree

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// Downstream views (F3.1b, ADR-0077): the run base plus the integrated units a
// node depends on, built as commits that only the view ref of that node holds.
// The integration ref does not move.

// ViewUnit is one unit of a view.
type ViewUnit struct {
	// Commit is the snapshot of the unit.
	Commit string
	// Base is the commit the unit's worktree was created at, its merge base:
	// empty means the base commit of the run.
	Base string
}

// ViewResult is the outcome of building a view.
type ViewResult struct {
	// Commit is the view; empty on a conflict, when nothing was written.
	Commit   string
	Conflict *ViewConflict
}

// ViewConflict says which unit did not merge onto the view built so far.
type ViewConflict struct {
	Unit      int // index into the units
	TipCommit string
	Paths     []string // sorted, at most MaxConflictPaths
	Omitted   int
}

// ViewRef names the view of one node, like UnitRef names its unit.
func ViewRef(runID, nodeID string) (string, error) { return nodeRef("views", runID, nodeID) }

// BuildView merges the units, in the given order, onto the base commit of src,
// each against its own base, and creates ref at the result. The ref must not
// exist yet; a conflict is a normal result and writes no ref.
func (*Manager) BuildView(ctx context.Context, src Source, ref string, units []ViewUnit) (ViewResult, error) {
	if err := validateViewInput(src, ref, units); err != nil {
		return ViewResult{}, err
	}
	ctx = src.context(ctx)
	if err := rejectSymbolicRef(ctx, src, CodeIntegrate, ref); err != nil {
		return ViewResult{}, err
	}
	if err := rejectDrivers(ctx, src.Root); err != nil {
		return ViewResult{}, err
	}
	result, err := mergeView(ctx, src, units)
	if err != nil || result.Conflict != nil {
		return result, err
	}
	// Compare-and-swap with the zero id: an existing ref is never overwritten.
	absent := strings.Repeat("0", len(src.BaseSHA))
	if _, err := gitstate.Run(ctx, src.Root, src.mutating(), "update-ref", "--no-deref", ref, result.Commit, absent); err != nil {
		return ViewResult{}, fail(CodeIntegrate, "git could not create the view ref; it may already exist", err)
	}
	return result, nil
}

// mergeView commits one merge for each unit on top of the previous one.
func mergeView(ctx context.Context, src Source, units []ViewUnit) (ViewResult, error) {
	tip := src.BaseSHA
	for i, unit := range units {
		tree, conflict, err := mergeUnit(ctx, src, tip, Unit{Commit: unit.Commit, Base: unit.Base})
		if err != nil {
			return ViewResult{}, err
		}
		if conflict != nil {
			return ViewResult{Conflict: &ViewConflict{Unit: i, TipCommit: tip, Paths: conflict.ConflictPaths, Omitted: conflict.Omitted}}, nil
		}
		if tip, err = src.commitTree(ctx, src.Root, tree, "tarmind view unit", tip, unit.Commit); err != nil {
			return ViewResult{}, err
		}
	}
	return ViewResult{Commit: tip}, nil
}

func validateViewInput(src Source, ref string, units []ViewUnit) error {
	if err := validateRef(ref); err != nil || !strings.Contains(ref, "/views/") {
		return fail(CodeInvalidInput, "the ref of a view must be a view ref of a run", err)
	}
	if !shaPattern.MatchString(src.BaseSHA) || !filepath.IsAbs(src.Root) || len(units) == 0 {
		return fail(CodeInvalidInput, "source or units of the view are invalid", nil)
	}
	for _, unit := range units {
		if !shaPattern.MatchString(unit.Commit) || unit.Base != "" && !shaPattern.MatchString(unit.Base) {
			return fail(CodeInvalidInput, "a unit of the view is not a full commit id", nil)
		}
	}
	return nil
}
