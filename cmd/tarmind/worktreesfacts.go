package main

import (
	"context"
	"errors"
	"slices"

	"github.com/Neuvelia/tarmind/internal/app/cleanup"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/worktree"
)

// runInStore is what the store says about one run.
type runInStore struct {
	run    cleanup.Run
	status string
	record cleanup.Record
}

// nodeRunRef names the node run whose worktree has a directory name: its own
// one, or with golden the temporary one of its golden proof (F1.4c).
type nodeRunRef struct {
	runID, nodeRunID string
	golden           bool
}

// directoryID is the ID the directory is named after and proven with.
func (r nodeRunRef) directoryID() string {
	if r.golden {
		return r.nodeRunID + run.GoldenNodeRunSuffix
	}
	return r.nodeRunID
}

// worktreeCleaner gathers the facts that the rules of package cleanup decide
// on, for one repository and one store.
type worktreeCleaner struct {
	store    store.Store
	reporter processReporter
	repo     string
	survey   worktree.Survey
	// same caches, until the next survey, whether a source root is of the
	// surveyed repository.
	same map[string]bool
	runs map[string]runInStore
	// names maps a worktree directory name to its node run, or to every one of
	// them when node runs of the store share the name.
	names map[string][]nodeRunRef
	// locked holds the runs whose lock this cleaner holds.
	locked map[string]func() error
	// removing is a test hook: runs right before an item is removed.
	removing func(cliWorktreeItem)
}

func newWorktreeCleaner(runStore store.Store, repo string) *worktreeCleaner {
	return &worktreeCleaner{store: runStore, reporter: newProcessReporter(runStore), repo: repo,
		runs: map[string]runInStore{}, names: map[string][]nodeRunRef{}, locked: map[string]func() error{}}
}

// errRepository marks a --repo that cannot be surveyed.
var errRepository = errors.New("--repo is not a usable Git repository")

func (c *worktreeCleaner) surveyRepository(ctx context.Context) error {
	survey, err := worktree.SurveyRepository(ctx, c.repo)
	if err != nil {
		return errors.Join(errRepository, err)
	}
	c.survey, c.same = survey, map[string]bool{}
	return nil
}

func (c *worktreeCleaner) loadRuns(ctx context.Context) error {
	ids, err := c.store.RunIDs()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.loadRun(ctx, id)
	}
	return nil
}

// loadRun reads one run again and remembers the names of its worktrees.
func (c *worktreeCleaner) loadRun(ctx context.Context, runID string) {
	loaded := c.readRun(runID)
	// A finished log stays finished under a lock; whoever holds it may still act.
	if _, ours := c.locked[runID]; !ours && c.heldElsewhere(runID) {
		loaded.run.State = cleanup.RunStateRunning
	}
	if loaded.run.State == cleanup.RunStateFinished {
		loaded.run.Alive = c.alive(ctx, runID, loaded.status)
	}
	c.runs[runID] = loaded
	for nodeRunID := range loaded.record.NodeRuns {
		for _, golden := range []bool{false, true} {
			owner := nodeRunRef{runID, nodeRunID, golden}
			name := worktree.DirectoryName(runID, owner.directoryID())
			if !slices.Contains(c.names[name], owner) { // a run is read more than once
				c.names[name] = append(c.names[name], owner)
			}
		}
	}
}

// heldElsewhere reports a held run lock. A lock that cannot be probed shows up
// in the process report, which then keeps the run.
func (c *worktreeCleaner) heldElsewhere(runID string) bool {
	held, err := c.store.RunLocked(runID)
	return err == nil && held
}

func (c *worktreeCleaner) readRun(runID string) runInStore {
	record, err := c.store.Read(runID)
	switch {
	case errors.Is(err, store.ErrRunStarting):
		return runInStore{run: cleanup.Run{State: cleanup.RunStateRunning}}
	case err != nil:
		return runInStore{run: cleanup.Run{State: cleanup.RunStateUnreadable}}
	}
	out := runInStore{record: cleanup.RecordOf(record.Events), run: cleanup.Run{State: cleanup.RunStateFinished}}
	switch status := record.Summary.Status; status {
	case store.StatusRunning:
		out.run.State = cleanup.RunStateRunning
	case store.StatusInterrupted:
		out.run.State = cleanup.RunStateInterrupted
	default:
		out.status = status
	}
	return out
}

// alive reports whether a runner or process of a finished run may still be
// running. Only a complete record with nothing left to report says that none is.
func (c *worktreeCleaner) alive(ctx context.Context, runID, status string) bool {
	report := cliProcessReport{RunID: runID}
	statusOf := func() string { return status }
	var ok bool
	if _, held := c.locked[runID]; held {
		report, ok = c.reporter.reportRecord(ctx, report, statusOf)
	} else {
		report, ok = c.reporter.report(ctx, runID, statusOf)
	}
	if !ok {
		return false
	}
	if report.State != processesRecorded || report.Complete == nil || !*report.Complete {
		return true
	}
	for _, segment := range report.Segments {
		if len(segment.Entries) > 0 {
			return true
		}
	}
	return false
}
