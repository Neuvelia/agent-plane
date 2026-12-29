package main

import (
	"context"
	"errors"

	"github.com/Neuvelia/tarmind/internal/app/cleanup"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/worktree"
)

// removeAll removes what the report names removable, one item at a time, and
// writes each result into it. It reports whether any was not removed.
func (c *worktreeCleaner) removeAll(ctx context.Context, report *cliWorktrees, includeUnintegrated bool) (failed bool) {
	defer c.unlockAll()
	for i, item := range report.Items {
		if !(cleanup.Verdict{State: item.State}).Removable(includeUnintegrated) {
			continue
		}
		report.Items[i] = c.removeItem(ctx, item, includeUnintegrated)
		failed = failed || report.Items[i].State == cleanup.Failed
	}
	return failed
}

// removeItem locks the run of the item, judges the item again from new facts
// and removes it only if it is still removable.
func (c *worktreeCleaner) removeItem(ctx context.Context, item cliWorktreeItem, includeUnintegrated bool) cliWorktreeItem {
	if err := ctx.Err(); err != nil {
		return failedItem(item, item.Reason, "not removed: the command was interrupted")
	}
	if err := c.lock(item.RunID); err != nil {
		if errors.Is(err, store.ErrRunLocked) {
			return failedItem(item, cleanup.RunRunning, "not removed: another process holds the run lock")
		}
		return failedItem(item, item.Reason, "not removed: "+explainUnknownRun(err, item.RunID, c.store.Dir).Error())
	}
	fresh, remove, err := c.judgeAgain(ctx, item)
	switch {
	case err != nil:
		return failedItem(item, item.Reason, "not removed: "+err.Error())
	case !(cleanup.Verdict{State: fresh.State}).Removable(includeUnintegrated) || remove == nil:
		return failedItem(fresh, fresh.Reason, "not removed: "+fresh.Detail)
	}
	if c.removing != nil {
		c.removing(fresh)
	}
	if err := remove(ctx); err != nil {
		return failedItem(fresh, fresh.Reason, "not removed: "+err.Error())
	}
	fresh.State = cleanup.Removed
	return fresh
}

func failedItem(item cliWorktreeItem, reason cleanup.Reason, detail string) cliWorktreeItem {
	item.State, item.Reason, item.Detail = cleanup.Failed, reason, detail
	return item
}

func (c *worktreeCleaner) lock(runID string) error {
	if _, held := c.locked[runID]; held {
		return nil
	}
	release, err := c.store.LockRun(runID)
	if err != nil {
		return err
	}
	c.locked[runID] = release
	return nil
}

// unlockAll releases the run locks. The lock is the operating system's, which
// also releases it when the command ends, so a failure here changes nothing.
func (c *worktreeCleaner) unlockAll() {
	for _, release := range c.locked {
		_ = release()
	}
}

func (c *worktreeCleaner) judgeAgain(ctx context.Context, item cliWorktreeItem) (cliWorktreeItem, removal, error) {
	if err := c.surveyRepository(ctx); err != nil {
		return item, nil, err
	}
	c.loadRun(ctx, item.RunID)
	if item.Kind == kindWorktree {
		for _, target := range c.worktreeTargets(ctx) {
			if target.Path == item.Path {
				fresh, remove := c.judgeWorktree(ctx, target)
				return fresh, remove, nil
			}
		}
	}
	for _, ref := range c.survey.Refs {
		if item.Kind == kindRef && ref == (worktree.Ref{Name: item.Ref, Commit: item.Commit}) {
			fresh, remove := c.judgeRef(ctx, ref)
			return fresh, remove, nil
		}
	}
	return item, nil, errors.New("it is no longer there as it was listed")
}
