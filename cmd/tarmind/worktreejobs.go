package main

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync"

	"github.com/Neuvelia/tarmind/internal/proctree"
)

// ownedTree is what worktreeJobs needs of a *proctree.Tree.
type ownedTree interface {
	Empty() bool
	Terminate(context.Context, proctree.Policy) (proctree.Outcome, error)
}

type keptTree struct {
	directory string
	tree      ownedTree
}

// worktreeJobs keeps the process trees of one run with worktrees, by working
// directory, so that they end before their worktree is deleted (ADR-0082
// section 4). On Windows a tree is a Job Object, which also holds what a Shell
// left running after it ended, and such a process keeps its directory open.
type worktreeJobs struct {
	mu   sync.Mutex
	kept []keptTree
}

// newWorktreeJobs returns nil on other systems than Windows: there a process
// does not keep its directory from being deleted, and removal ends nothing.
func newWorktreeJobs(goos string) *worktreeJobs {
	if goos != "windows" {
		return nil
	}
	return &worktreeJobs{}
}

func (j *worktreeJobs) keep(directory string, tree ownedTree) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if directory != "" {
		j.kept = append(j.kept, keptTree{directory: directory, tree: tree})
	}
}

// End implements worktree.Processes: it terminates every tree that started in
// directory or below it, and fails unless each is proven empty.
func (j *worktreeJobs) End(ctx context.Context, directory string) error {
	var failures []error
	for _, kept := range j.startedIn(directory) {
		_, err := kept.tree.Terminate(ctx, proctree.Policy{})
		if err == nil && !kept.tree.Empty() {
			err = errors.New("a process tree is not empty")
		}
		if err != nil {
			failures = append(failures, err) // kept, so a later removal tries again
			continue
		}
		j.forget(kept)
	}
	return errors.Join(failures...)
}

func (j *worktreeJobs) startedIn(directory string) []keptTree {
	j.mu.Lock()
	defer j.mu.Unlock()
	var found []keptTree
	for _, kept := range j.kept {
		relative, err := filepath.Rel(directory, kept.directory)
		if err == nil && filepath.IsLocal(relative) {
			found = append(found, kept)
		}
	}
	return found
}

func (j *worktreeJobs) forget(ended keptTree) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.kept = slices.DeleteFunc(j.kept, func(kept keptTree) bool { return kept == ended })
}

// keepingRecorder records as base does, which may be nil, and keeps every tree
// for the removal of its worktree.
type keepingRecorder struct {
	base proctree.Recorder
	jobs *worktreeJobs
}

func (r keepingRecorder) Starting() proctree.RecordEntry {
	if r.base == nil {
		return nil
	}
	return r.base.Starting()
}

// Track implements proctree.Tracker for a base that does.
func (r keepingRecorder) Track(empty func() bool) func() {
	if tracker, ok := r.base.(proctree.Tracker); ok {
		return tracker.Track(empty)
	}
	return nil
}

// Keep implements proctree.Keeper.
func (r keepingRecorder) Keep(directory string, tree *proctree.Tree) { r.jobs.keep(directory, tree) }
