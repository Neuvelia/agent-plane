package main

import (
	"context"
	"errors"
	"path/filepath"
	goruntime "runtime"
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

// runJobs keeps the process trees of one run that work below its worktree root,
// so that they end before their worktree is deleted.
type runJobs interface {
	// under names the worktree root, before anything starts below it.
	under(root string)
	keep(directory string, tree ownedTree)
	End(ctx context.Context, directory string) error
}

// jobsSource makes the jobs of one run; nil stands for those of the host system,
// and a result of nil for none. Tests replace it.
type jobsSource func() runJobs

func (s jobsSource) jobs() runJobs {
	if s != nil {
		return s()
	}
	if jobs := newWorktreeJobs(goruntime.GOOS); jobs != nil {
		return jobs
	}
	return nil
}

// worktreeJobs is the runJobs of Windows (ADR-0082 section 4). On Windows a tree is a Job Object, which also holds what a Shell
// left running after it ended, and such a process keeps its directory open.
// A tree elsewhere is never kept, and a kept one is dropped once it is proven
// empty, so that its command, output and environment are not held for the run.
type worktreeJobs struct {
	mu   sync.Mutex
	root string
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

func (j *worktreeJobs) under(root string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.root = root
}

func (j *worktreeJobs) keep(directory string, tree ownedTree) {
	j.dropEmpty()
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.root != "" && below(j.root, directory) {
		j.kept = append(j.kept, keptTree{directory: directory, tree: tree})
	}
}

// dropEmpty forgets the trees that are proven empty. Empty tells the recorder of
// the tree, so it is asked outside the lock.
func (j *worktreeJobs) dropEmpty() {
	for _, kept := range j.startedIn("") {
		if kept.tree.Empty() {
			j.forget(kept)
		}
	}
}

// below reports whether path is directory or lies in it.
func below(directory, path string) bool {
	relative, err := filepath.Rel(directory, path)
	return err == nil && filepath.IsLocal(relative)
}

// End implements worktree.Processes: it terminates every tree that started in
// directory or below it, and fails unless each is proven empty.
func (j *worktreeJobs) End(ctx context.Context, directory string) error {
	var failures []error
	for _, kept := range j.startedIn(directory) {
		_, err := kept.tree.Terminate(ctx, proctree.Policy{}.Under(ctx))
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

// startedIn returns the kept trees of directory; all of them for "".
func (j *worktreeJobs) startedIn(directory string) []keptTree {
	j.mu.Lock()
	defer j.mu.Unlock()
	var found []keptTree
	for _, kept := range j.kept {
		if directory == "" || below(directory, kept.directory) {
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
	jobs runJobs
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
