//go:build windows

package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/store"
)

const jobHelper = "TARMIND_WORKTREE_JOB_HELPER"

// TestWorktreeJobHelper is not a test: as "parent" it starts a grandchild in its
// own directory and ends, and as "hold" it stays.
func TestWorktreeJobHelper(t *testing.T) {
	switch os.Getenv(jobHelper) {
	case "parent":
		child := exec.Command(os.Args[0], "-test.run=^TestWorktreeJobHelper$")
		child.Env = append(os.Environ(), jobHelper+"=hold")
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
	case "hold":
		time.Sleep(time.Hour)
	}
}

// A grandchild that outlived its leader keeps the worktree open: it is ended
// through the job, then the worktree is removed.
//
// roadmap: F3.1-AC9
func TestAGrandchildIsEndedAndItsWorktreeRemoved(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	record := processRecorders{jobs: newWorktreeJobs("windows")}
	manager := &gitWorkspaces{root: filepath.Join(t.TempDir(), "wt")}
	manager.record = record
	source, err := manager.Preflight(ctx, jobRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := manager.Create(ctx, source, "run", "node")
	if err != nil {
		t.Fatal(err)
	}
	parent := exec.Command(os.Args[0], "-test.run=^TestWorktreeJobHelper$")
	parent.Env = append(os.Environ(), jobHelper+"=parent")
	parent.Dir = workspace.Path()
	tree, err := proctree.StartRecorded(parent, nil, record.of(store.ProcessShell, "node"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = tree.Terminate(context.Background(), proctree.Policy{}) })
	if err := tree.Wait(); err != nil {
		t.Fatal(err)
	}
	if tree.Empty() {
		t.Fatal("no grandchild is left to end")
	}
	if err := manager.Remove(ctx, workspace); err != nil {
		t.Fatal(err)
	}
	if !tree.Empty() {
		t.Fatal("the grandchild is still alive")
	}
	if _, err := os.Lstat(workspace.Path()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the worktree is left: %v", err)
	}
}

// The same through `tarmind run`: a process that an isolated Shell leaves in its
// worktree is ended, and the accepted worktree is removed.
//
// roadmap: F3.1-AC9, F3.1c-AC10
func TestCLIProcessLeftByAnIsolatedShellDoesNotKeepItsWorktree(t *testing.T) {
	f := newUnitsFixture(t)
	doc, stdout, exit := f.run(t, "[a]", unit("a", f.cwd, unitCommand("leave"), unitCommand("pass"), 1), "[]")
	if exit != exitOK || doc.Isolation == nil || len(doc.Isolation.Retained) != 0 {
		t.Fatalf("exit %d: %s", exit, stdout)
	}
	f.requireNoWorktree(t)
}
