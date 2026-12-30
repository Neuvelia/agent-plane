package worktree

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/scope"
	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// MaxConflictPaths bounds the conflicting paths reported for one integration.
const MaxConflictPaths = 64

// Unit is one unit to integrate.
type Unit struct {
	// Commit is the snapshot of the unit, a child of the commit its worktree
	// was created at.
	Commit string
	// Rules, when set, are the only paths the unit may change (F3.9
	// requirement 15). Empty rules allow no change; nil restricts nothing.
	Rules *scope.Rules
	// Base is that commit, the merge base of the unit, when it is a view
	// (F3.1b); empty means the base commit of the run.
	Base string
}

// base is the merge base of the unit.
func (u Unit) base(src Source) string {
	if u.Base != "" {
		return u.Base
	}
	return src.BaseSHA
}

// IntegrateResult is the outcome of merging one unit onto the run's tip.
type IntegrateResult struct {
	Conflict      bool
	ConflictPaths []string // sorted, at most MaxConflictPaths
	Omitted       int      // conflicting paths beyond MaxConflictPaths
	TipCommit     string   // new tip on success; unchanged tip on conflict
	ChangedPaths  int      // paths this unit changed relative to the previous tip
	// OutOfScope lists, sorted, the paths outside the unit's rules. When it is
	// not empty nothing was integrated and TipCommit is the unchanged tip.
	OutOfScope []string
	// OutOfScopeByMerge says that the unit's own changes are inside the rules:
	// only the merge would put them outside, after another unit's rename.
	OutOfScopeByMerge bool
}

// Integrate three-way merges the unit's commit onto the commit at tipRef with
// the unit's base (src.BaseSHA unless it has one) as merge base, using `git merge-tree --write-tree`. That needs no
// working tree or index, so the user's checkout is never involved. recorded is
// the commit the run last recorded for tipRef, empty when it recorded none and
// the ref must not exist yet; a ref that is anywhere else is refused. On
// success tipRef advances to a merge commit
// (parents: previous tip, unit); on conflict nothing is written. There is no
// automatic resolution.
//
// A unit with rules is refused, and no ref moves, when it changes a path
// outside them: compared with the base commit, or, because a merge follows
// renames that other units made, by what it would change on the tip.
func (*Manager) Integrate(ctx context.Context, src Source, tipRef, recorded string, unit Unit) (IntegrateResult, error) {
	unitCommit := unit.Commit
	if err := validateIntegrateInput(src, tipRef, unitCommit, recorded); err != nil {
		return IntegrateResult{}, err
	}
	if unit.Base != "" && !shaPattern.MatchString(unit.Base) {
		return IntegrateResult{}, fail(CodeInvalidInput, "the base of the unit is not a full commit id", nil)
	}
	ctx = src.context(ctx)
	if err := rejectSymbolicRef(ctx, src, CodeIntegrate, tipRef); err != nil {
		return IntegrateResult{}, err
	}
	tip, expected, err := readTip(ctx, src, tipRef, recorded)
	if err != nil {
		return IntegrateResult{}, err
	}
	if err := rejectDrivers(ctx, src.Root); err != nil {
		return IntegrateResult{}, annotate(err, err, "the unit was not integrated; its snapshot commit is kept at its unit ref")
	}
	tree, stopped, err := mergeWithinRules(ctx, src, tip, unit)
	if err != nil {
		return IntegrateResult{}, err
	}
	if stopped != nil {
		return *stopped, nil
	}
	commit, err := src.commitTree(ctx, src.Root, tree, "tarmind integrate unit", tip, unitCommit)
	if err != nil {
		return IntegrateResult{}, err
	}
	changed, err := countChanged(ctx, src.Root, tip, commit)
	if err != nil {
		return IntegrateResult{}, err
	}
	// Last, so that a failure before it leaves the ref where the run recorded
	// it. Compare-and-swap: a concurrent writer of the same ref fails the
	// update instead of being overwritten.
	if _, err := gitstate.Run(ctx, src.Root, src.mutating(), "update-ref", "--no-deref", tipRef, commit, expected); err != nil {
		return IntegrateResult{}, fail(CodeIntegrate, "git could not advance the integration ref", err)
	}
	return IntegrateResult{TipCommit: commit, ChangedPaths: changed}, nil
}

// mergeWithinRules merges the unit onto tip, unless it has rules and leaves
// them. A refusal and a conflict are normal results: stopped holds it, with
// the unchanged tip.
func mergeWithinRules(ctx context.Context, src Source, tip string, unit Unit) (tree string, stopped *IntegrateResult, err error) {
	// Before the merge, so that a unit that also conflicts is refused.
	refused, err := outOfScope(ctx, src, unit.Rules, unit.base(src), unit.Commit)
	if err != nil || len(refused) > 0 {
		return "", &IntegrateResult{TipCommit: tip, OutOfScope: refused}, err
	}
	tree, stopped, err = mergeUnit(ctx, src, tip, unit)
	if err != nil || stopped != nil {
		return "", stopped, err
	}
	refused, err = outOfScope(ctx, src, unit.Rules, tip, tree)
	if err != nil || len(refused) > 0 {
		return "", &IntegrateResult{TipCommit: tip, OutOfScope: refused, OutOfScopeByMerge: len(refused) > 0}, err
	}
	return tree, nil, nil
}

// outOfScope lists the paths that differ between two tree-ish objects and that
// rules do not allow.
func outOfScope(ctx context.Context, src Source, rules *scope.Rules, from, to string) ([]string, error) {
	if rules == nil {
		return nil, nil
	}
	changed, err := changedBetween(ctx, src.Root, from, to)
	if err != nil {
		return nil, err
	}
	var outside []string
	for _, path := range changed {
		if !rules.Allows(path) {
			outside = append(outside, path)
		}
	}
	return outside, nil
}

func validateIntegrateInput(src Source, tipRef, unitCommit, recorded string) error {
	if err := validateRef(tipRef); err != nil || !strings.HasSuffix(tipRef, "/integrated") {
		return fail(CodeInvalidInput, "tip ref must be a run's integrated ref", nil)
	}
	if !shaPattern.MatchString(unitCommit) || !shaPattern.MatchString(src.BaseSHA) || !filepath.IsAbs(src.Root) {
		return fail(CodeInvalidInput, "source or unit commit is invalid", nil)
	}
	if recorded != "" && !shaPattern.MatchString(recorded) {
		return fail(CodeInvalidInput, "the recorded tip is not a full commit id", nil)
	}
	return nil
}

// isGitExit reports whether err is Git running and exiting with code.
func isGitExit(err error, code int) bool {
	var runErr *gitstate.RunError
	return errors.As(err, &runErr) && runErr.Class == gitstate.RunExit && runErr.ExitCode == code
}

// gitExited reports whether Git ran and ended with a failure status of its own.
// A Git ended by a signal has no such status.
func gitExited(err error) bool {
	var runErr *gitstate.RunError
	return errors.As(err, &runErr) && runErr.Class == gitstate.RunExit && runErr.ExitCode > 0
}

// readTip returns the commit to build on and the value the compare-and-swap
// must expect. Without a recorded tip it starts at the base commit and the ref
// must not exist.
func readTip(ctx context.Context, src Source, tipRef, recorded string) (tip, expected string, err error) {
	current := ""
	found, runErr := gitstate.Run(ctx, src.Root, gitstate.OfflineOptions(), "rev-parse", "--verify", "--quiet", tipRef)
	if runErr == nil {
		current = strings.TrimSpace(string(found.Stdout))
	} else if !isGitExit(runErr, 1) {
		return "", "", fail(CodeIntegrate, "git could not read the integration tip", runErr)
	}
	if current != recorded {
		return "", "", fail(CodeIntegrate, "the integration ref "+tipRef+" is not at the commit this run last recorded; something else changed it, so nothing was written", nil)
	}
	if recorded == "" {
		return src.BaseSHA, strings.Repeat("0", len(src.BaseSHA)), nil // zero id: the ref must not exist yet
	}
	return recorded, recorded, nil
}

// mergeUnit three-way merges the unit onto tip. A conflict is a normal result,
// not an error: it is returned with an unchanged tip and bounded paths.
func mergeUnit(ctx context.Context, src Source, tip string, unit Unit) (tree string, conflict *IntegrateResult, err error) {
	merged, runErr := gitstate.Run(ctx, src.Root, src.stored(), "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", "--merge-base="+unit.base(src), tip, unit.Commit)
	if runErr != nil {
		if !isGitExit(runErr, 1) {
			return "", nil, fail(CodeIntegrate, "git could not merge the unit", runErr)
		}
		return "", conflictResult(merged.Stdout, tip), nil
	}
	tree = strings.TrimSpace(strings.Split(string(merged.Stdout), "\x00")[0])
	if !shaPattern.MatchString(tree) {
		return "", nil, fail(CodeIntegrate, "git returned an unexpected merged tree id", nil)
	}
	return tree, nil, nil
}

func conflictResult(output []byte, tip string) *IntegrateResult {
	paths := conflictPaths(output)
	res := IntegrateResult{Conflict: true, TipCommit: tip}
	if len(paths) > MaxConflictPaths {
		res.Omitted = len(paths) - MaxConflictPaths
		paths = paths[:MaxConflictPaths]
	}
	res.ConflictPaths = paths
	return &res
}

// conflictPaths extracts the sorted unique path names from `merge-tree
// --name-only -z` output, which is the merged tree id followed by names.
func conflictPaths(output []byte) []string {
	fields := strings.Split(string(output), "\x00")
	seen := map[string]bool{}
	var paths []string
	for _, f := range fields[1:] {
		if f != "" && !seen[f] {
			seen[f] = true
			paths = append(paths, f)
		}
	}
	sort.Strings(paths)
	return paths
}
