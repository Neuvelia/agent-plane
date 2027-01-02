package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/app/cleanup"
	"github.com/Neuvelia/tarmind/internal/worktree"
)

// removal deletes one item that was just judged; nil when there is nothing that
// could be removed.
type removal func(context.Context) error

// list judges everything the repository holds of runs. It changes nothing.
func (c *worktreeCleaner) list(ctx context.Context) (cliWorktrees, error) {
	if err := c.surveyRepository(ctx); err != nil {
		return cliWorktrees{}, err
	}
	if err := c.loadRuns(ctx); err != nil {
		return cliWorktrees{}, err
	}
	report := cliWorktrees{Repository: c.survey.Root, Items: []cliWorktreeItem{}}
	for _, listed := range c.worktreeTargets(ctx) {
		item, _ := c.judgeWorktree(ctx, listed)
		report.Items = append(report.Items, item)
	}
	for _, ref := range c.survey.Refs {
		item, _ := c.judgeRef(ctx, ref)
		report.Items = append(report.Items, item)
	}
	return report, ctx.Err()
}

// worktreeTargets are the registered worktrees that carry a run's name, and the
// recorded directories of this repository that are still there though Git no
// longer lists them. Worktrees come before refs, ordered by path.
func (c *worktreeCleaner) worktreeTargets(ctx context.Context) []worktree.Listed {
	var targets []worktree.Listed
	seen := map[string]bool{}
	for _, w := range c.survey.Worktrees {
		if strings.HasPrefix(filepath.Base(w.Path), worktree.DirectoryPrefix) {
			targets, seen[comparablePath(w.Path)] = append(targets, w), true
		}
	}
	for _, run := range c.runs {
		if len(run.record.Paths) == 0 || !c.sameRepository(ctx, run.record.SourceRoot) {
			continue
		}
		for _, path := range run.record.Paths {
			if _, err := os.Lstat(path); err == nil && !seen[comparablePath(path)] {
				targets, seen[comparablePath(path)] = append(targets, worktree.Listed{Path: path}), true
			}
		}
	}
	slices.SortFunc(targets, func(a, b worktree.Listed) int { return strings.Compare(a.Path, b.Path) })
	return targets
}

// comparablePath is the form in which two spellings of a directory are equal, or the
// path itself when it cannot be resolved.
func comparablePath(path string) string {
	if canonical, err := worktree.CanonicalPath(path); err == nil {
		return canonical
	}
	return path
}

func (c *worktreeCleaner) sameRepository(ctx context.Context, sourceRoot string) bool {
	if !filepath.IsAbs(sourceRoot) {
		return false
	}
	same, known := c.same[sourceRoot]
	if !known {
		common, err := worktree.CommonDir(ctx, sourceRoot)
		same = err == nil && common == c.survey.Common
		c.same[sourceRoot] = same
	}
	return same
}

func verdictOn(item cliWorktreeItem, v cleanup.Verdict) cliWorktreeItem {
	item.State, item.Reason, item.Detail = v.State, v.Reason, v.Detail
	return item
}

// ofRun fills in what is known of the run and returns the verdict that the run
// or the repository alone forces.
func (c *worktreeCleaner) ofRun(ctx context.Context, item *cliWorktreeItem, runID string) (runInStore, cleanup.Verdict, bool) {
	run, found := c.runs[runID]
	if !found {
		run.run.State = cleanup.RunStateUnknown
	}
	item.RunID, item.RunState, item.RunStatus = runID, run.run.State, run.status
	if verdict, ok := run.run.Block(); !ok {
		return run, verdict, false
	}
	switch {
	case run.record.SourceRoot == "":
		return run, cleanup.Keep(cleanup.RunUnknown, "its run recorded no worktree"), false
	case !c.sameRepository(ctx, run.record.SourceRoot):
		return run, cleanup.Keep(cleanup.OtherRepository, "the source directory the run recorded is not in this repository, or no longer exists"), false
	}
	return run, cleanup.Verdict{}, true
}
