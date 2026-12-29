//go:build linux || darwin

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Neuvelia/tarmind/internal/gitstate"
	"github.com/Neuvelia/tarmind/internal/worktree"
)

// ADR-0082 section 1a: what the preflight of a resumed run read must reach the
// worktree, the snapshot and the integration of a node. The settings are given
// here, because only Windows reads them from the user's configuration.
func TestIsolationKeepsTheLineEndingsOfAResumedPreflight(t *testing.T) {
	settings, err := gitstate.NewLineEndings("true", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, source := context.Background(), canonicalDir(t)
	isolationGit(t, source, "init", "-q")
	writeText(t, filepath.Join(source, "base.txt"), "base\n")
	isolationGit(t, source, "add", "base.txt")
	isolationGit(t, source, "commit", "-qm", "base")
	base := isolationGit(t, source, "rev-parse", "HEAD")

	workspaces := &gitWorkspaces{root: filepath.Join(canonicalDir(t), "worktrees")}
	resumed, err := workspaces.preflight(func(root string) (worktree.Source, error) {
		src, err := worktree.PreflightAt(ctx, source, root, base)
		src.LineEndings = settings
		return src, err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := (nodeWorkspaces{}).source(resumed).LineEndings; got != settings {
		t.Fatalf("the source of a node has the line endings %+v, want %+v", got, settings)
	}
	node := workspaces.ForNode("a")
	workspace, err := node.Create(ctx, resumed, "run", "node-run")
	if err != nil {
		t.Fatal(err)
	}
	if text, err := os.ReadFile(filepath.Join(workspace.Path(), "base.txt")); err != nil || string(text) != "base\r\n" {
		t.Fatalf("checked out %q, %v", text, err)
	}
	writeText(t, filepath.Join(workspace.Path(), "made.txt"), "made\r\n")
	ref, err := node.UnitRef("run", "a")
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := node.Snapshot(ctx, workspace, ref)
	if err != nil {
		t.Fatal(err)
	}
	// The size tells LF from CRLF; isolationGit trims the text.
	if size := isolationGit(t, source, "cat-file", "-s", snapshot.Commit+":made.txt"); size != "5" || snapshot.ChangedPaths != 1 {
		t.Fatalf("made.txt has %s bytes in the snapshot, which changes %d paths", size, snapshot.ChangedPaths)
	}
}
