//go:build linux || darwin

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/cleanup"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// giveNodeRunID makes the log and the repository look as if the node run whose
// worktree is at path had another ID, and returns where the worktree is then.
func (f cleanupFixture) giveNodeRunID(t *testing.T, runID, path, id string) string {
	t.Helper()
	old := strings.TrimPrefix(filepath.Base(path), "tarmind-"+runID+"-")
	moved := filepath.Join(filepath.Dir(path), "tarmind-"+runID+"-"+id)
	isolationGit(t, f.source, "worktree", "move", path, moved)
	metadata := filepath.Join(f.source, ".git", "worktrees")
	must(t, os.Rename(filepath.Join(metadata, filepath.Base(path)), filepath.Join(metadata, filepath.Base(moved))))
	writeText(t, filepath.Join(moved, ".git"), "gitdir: "+filepath.Join(metadata, filepath.Base(moved))+"\n")
	f.rewriteLog(t, runID, old, id)
	return moved
}

func (f cleanupFixture) rewriteLog(t *testing.T, runID, old, text string) {
	t.Helper()
	path := filepath.Join(f.store, runID, "events.jsonl")
	log, err := os.ReadFile(path)
	must(t, err, os.Remove(filepath.Join(f.store, runID, "summary.json")))
	writeText(t, path, strings.ReplaceAll(string(log), old, text))
}

// A directory name that two node runs of the store have proves neither of them:
// here the ID of node run a is the one that the golden proof of node run b gives
// its directory.
//
// roadmap: F3.1-AC4
func TestWorktreesKeepsADirectoryNameOfTwoNodeRuns(t *testing.T) {
	t.Parallel()
	f := newCleanupFixture(t)
	runID := f.standard(t)
	listed, _ := f.report(t)
	a, b := worktreeOf(t, listed, "a"), worktreeOf(t, listed, "b")
	shared := strings.TrimPrefix(filepath.Base(b.Path), "tarmind-"+runID+"-") + run.GoldenNodeRunSuffix
	path := f.giveNodeRunID(t, runID, a.Path, shared)

	kept := goldenItem(t, f.removeEverything(t))
	wantItem(t, kept, cleanup.Kept, cleanup.NotProven)
	if kept.Path != path || kept.RunID != "" || !strings.Contains(kept.Detail, "more than one node run") {
		t.Errorf("item %+v", kept)
	}
	mustExist(t, path)
	mustBeGone(t, b.Path)
}

// The same worktree under an ID that nobody else has is removed.
//
// roadmap: F3.1-AC4
func TestWorktreesRemovesADirectoryNameOfOneNodeRun(t *testing.T) {
	t.Parallel()
	f := newCleanupFixture(t)
	runID := f.standard(t)
	listed, _ := f.report(t)
	path := f.giveNodeRunID(t, runID, worktreeOf(t, listed, "a").Path, "other"+run.GoldenNodeRunSuffix)
	wantItem(t, goldenItem(t, f.removeEverything(t)), cleanup.Removed, cleanup.Integrated)
	mustBeGone(t, path)
}

// The log and Git can write the path of one directory in two ways.
//
// roadmap: F3.1-AC4
func TestWorktreesComparesCanonicalPaths(t *testing.T) {
	t.Parallel()
	f := newCleanupFixture(t)
	runID, path := f.unchanged(t)
	alias := filepath.Join(t.TempDir(), "alias")
	must(t, os.Symlink(filepath.Dir(f.root), alias))
	respelled := filepath.Join(alias, filepath.Base(f.root), filepath.Base(path))
	f.rewriteLog(t, runID, path, respelled)

	report, code := f.report(t, "--remove")
	if code != exitOK || len(report.Items) != 1 {
		t.Fatalf("exit %d %+v", code, report.Items)
	}
	wantItem(t, report.Items[0], cleanup.Removed, cleanup.Unchanged)
	mustBeGone(t, path)
}
