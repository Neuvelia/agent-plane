package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/Neuvelia/tarmind/internal/app/cleanup"
	"github.com/Neuvelia/tarmind/internal/worktree"
)

// judgeWorktree observes one worktree directory and decides about it.
func (c *worktreeCleaner) judgeWorktree(ctx context.Context, listed worktree.Listed) (cliWorktreeItem, removal) {
	item := cliWorktreeItem{Kind: kindWorktree, Path: listed.Path}
	owner, verdict, ok := c.ownerOf(listed.Path)
	if !ok {
		return verdictOn(item, verdict), nil
	}
	run, verdict, ok := c.ofRun(ctx, &item, owner.runID)
	node := run.record.NodeRuns[owner.nodeRunID]
	item.NodeID = node.NodeID
	if owner.golden {
		// The directory and the unit the run recorded for the node run are those
		// of its own worktree. What this one holds was never integrated.
		node = cleanup.NodeRun{NodeID: node.NodeID}
		if !ok && verdict.Reason == cleanup.RunUnknown {
			verdict = goldenNotRecorded
		}
	}
	if !ok {
		return verdictOn(item, verdict), nil
	}
	if listed.Branch != "" {
		return verdictOn(item, cleanup.Keep(cleanup.CheckedOut, "a branch is checked out in it")), nil
	}
	if !expectedPlace(run.record, node, listed.Path) {
		return verdictOn(item, cleanup.Keep(cleanup.Moved, "it is not where the run recorded its worktrees")), nil
	}
	found, verdict, ok := adopt(ctx, run, owner, listed.Path)
	if !ok {
		return verdictOn(item, verdict), nil
	}
	item.Commit = node.Integrated
	verdict = found.judge(ctx, run.record, node)
	return verdictOn(item, verdict), found.remove
}

// ownerOf finds the one node run whose worktree has the name of path. A name
// that two of them have proves neither.
func (c *worktreeCleaner) ownerOf(path string) (nodeRunRef, cleanup.Verdict, bool) {
	switch owners := c.names[filepath.Base(path)]; len(owners) {
	case 0:
		return nodeRunRef{}, cleanup.Keep(cleanup.RunUnknown, "no readable run of this store records a node run with this directory name"), false
	case 1:
		return owners[0], cleanup.Verdict{}, true
	}
	return nodeRunRef{}, cleanup.Keep(cleanup.NotProven, "more than one node run of this store has this directory name; check what it holds before you remove it"), false
}

// goldenNotRecorded is the verdict on the worktree of a golden proof whose run
// recorded no source repository: its name belongs to the run, which proves
// nothing about where it came from.
var goldenNotRecorded = cleanup.Keep(cleanup.NotProven, "it has the name of the temporary worktree of a golden patch of this run, which records no source repository to prove that with; check what it holds, then remove this directory with `git worktree remove --force`")

// expectedPlace reports whether path is the recorded directory of the node run
// or, when none was recorded, lies where the run made its worktrees.
func expectedPlace(record cleanup.Record, node cleanup.NodeRun, path string) bool {
	if node.Path != "" {
		return worktree.SamePath(node.Path, path)
	}
	return slices.ContainsFunc(record.Paths, func(other string) bool { return worktree.SamePath(filepath.Dir(other), filepath.Dir(path)) })
}

// adopted is a worktree proven to be the run's own.
type adopted struct {
	manager *worktree.Manager
	handle  *worktree.Handle
}

// adopt proves the directory as the removal at resume does. The root is never
// created: it must be there.
func adopt(ctx context.Context, run runInStore, owner nodeRunRef, path string) (adopted, cleanup.Verdict, bool) {
	missing := cleanup.Keep(cleanup.DirectoryMissing, "the directory is gone; `git worktree prune` drops its registration")
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return adopted{}, missing, false
	}
	manager, err := worktree.NewManager(filepath.Dir(path))
	if err != nil {
		return adopted{}, cleanup.Keep(cleanup.NotProven, err.Error()), false
	}
	src := worktree.Source{Root: run.record.SourceRoot, BaseSHA: run.record.BaseSHA}
	handle, err := manager.Adopt(ctx, src, worktree.Abandoned{RunID: owner.runID, NodeRunID: owner.directoryID(), RecordedPath: path})
	switch {
	case err != nil:
		return adopted{}, cleanup.Keep(cleanup.NotProven, err.Error()), false
	case handle == nil:
		return adopted{}, missing, false
	case !worktree.SamePath(handle.Path(), path):
		return adopted{}, cleanup.Keep(cleanup.Moved, "it is not where the run recorded its worktrees"), false
	}
	return adopted{manager, handle}, cleanup.Verdict{}, true
}

// remove walks the worktree once more and removes it.
func (a adopted) remove(ctx context.Context) error {
	if err := a.manager.CheckTree(a.handle); err != nil {
		return err
	}
	return a.manager.Remove(ctx, a.handle)
}

// judge compares the worktree with what was integrated for its node run, while
// a ref still holds that, and with the base commit otherwise.
func (a adopted) judge(ctx context.Context, record cleanup.Record, node cleanup.NodeRun) cleanup.Verdict {
	root, against := record.SourceRoot, record.BaseSHA
	integrated, view := false, false
	if node.View != "" {
		held, _, err := worktree.Holders(ctx, root, node.View)
		if err == nil && held {
			against, view = node.View, true
		}
	}
	if node.Integrated != "" {
		held, _, err := worktree.Holders(ctx, root, node.Integrated)
		if err == nil && held {
			against, integrated, view = node.Integrated, true, false
		}
	}
	contents, err := a.manager.Contents(ctx, a.handle, against)
	if err != nil {
		return notInspected(err)
	}
	unreferenced, err := unreferencedCommits(ctx, root, contents.Commits)
	if err != nil {
		return notInspected(err)
	}
	unfamiliar := make([]string, len(contents.Unfamiliar))
	for i, name := range contents.Unfamiliar {
		unfamiliar[i] = strconv.Quote(name)
	}
	return cleanup.JudgeWorktree(cleanup.Worktree{Empty: contents.Empty, Unfamiliar: unfamiliar, Changed: contents.Changed,
		Deleted: contents.Deleted, Partial: contents.Partial, Unreferenced: unreferenced, Integrated: integrated, View: view})
}

func notInspected(err error) cleanup.Verdict {
	var failure *worktree.Error
	if errors.As(err, &failure) && failure.MountRefused() {
		return cleanup.Keep(cleanup.NotProven, err.Error())
	}
	return cleanup.Keep(cleanup.NotInspectable, err.Error())
}

// unreferencedCommits counts the commits that no ref holds, the base commit
// included.
func unreferencedCommits(ctx context.Context, root string, commits []string) (int, error) {
	count := 0
	for _, commit := range commits {
		held, _, err := worktree.Holders(ctx, root, commit)
		if err != nil {
			return 0, err
		}
		if !held {
			count++
		}
	}
	return count, nil
}

// judgeRef observes one ref under refs/tarmind and decides about it.
func (c *worktreeCleaner) judgeRef(ctx context.Context, ref worktree.Ref) (cliWorktreeItem, removal) {
	item := cliWorktreeItem{Kind: kindRef, Ref: ref.Name, Commit: ref.Commit}
	runID, ok := worktree.RunOfRef(ref.Name)
	if !ok {
		return verdictOn(item, cleanup.Keep(cleanup.UnexpectedName, "it does not have the form of a ref of a run")), nil
	}
	run, verdict, ok := c.ofRun(ctx, &item, runID)
	if !ok {
		return verdictOn(item, verdict), nil
	}
	facts := refOfRun(run.record, runID, ref)
	item.NodeID = facts.nodeID
	facts.Symbolic = ref.Symref != ""
	facts.CheckedOut = c.survey.Targets[ref.Name] || c.survey.Heads[ref.Name]
	if !facts.Symbolic && facts.Expected {
		var err error
		if _, facts.Contained, err = worktree.Holders(ctx, c.survey.Root, ref.Commit); err != nil {
			return verdictOn(item, cleanup.Keep(cleanup.NotInspectable, err.Error())), nil
		}
	}
	root := c.survey.Root
	return verdictOn(item, cleanup.JudgeRef(facts.Ref)), func(ctx context.Context) error { return worktree.DeleteRef(ctx, root, ref.Name, ref.Commit) }
}

type runRef struct {
	cleanup.Ref
	nodeID string
}

// refOfRun matches the name of a ref with those the run would write, computed
// from the IDs of its log.
func refOfRun(record cleanup.Record, runID string, ref worktree.Ref) runRef {
	if name, err := worktree.IntegratedRef(runID); err == nil && name == ref.Name {
		return runRef{Ref: cleanup.Ref{Expected: true, Moved: moved(record.IntegratedCommits, ref.Commit)}}
	}
	for nodeID := range record.NodeIDs {
		if name, err := worktree.UnitRef(runID, nodeID); err == nil && name == ref.Name {
			return runRef{Ref: cleanup.Ref{Expected: true, Moved: moved(record.UnitCommits[nodeID], ref.Commit)}, nodeID: nodeID}
		}
		if name, err := worktree.ViewRef(runID, nodeID); err == nil && name == ref.Name {
			return runRef{Ref: cleanup.Ref{Expected: true, Moved: moved(record.ViewCommits[nodeID], ref.Commit)}, nodeID: nodeID}
		}
	}
	return runRef{}
}

func moved(recorded map[string]bool, commit string) bool {
	return len(recorded) > 0 && !recorded[commit]
}
