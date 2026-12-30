package main

import (
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/cleanup"
	"github.com/Neuvelia/tarmind/internal/worktree"
)

// A view ref that is not at a commit the run recorded for it was moved by
// someone else.
//
// roadmap: F3.1b-AC9
func TestAViewRefAtAnotherCommitIsMoved(t *testing.T) {
	name, err := worktree.ViewRef("run", "n")
	if err != nil {
		t.Fatal(err)
	}
	record := cleanup.Record{NodeIDs: map[string]bool{"n": true}, ViewCommits: map[string]map[string]bool{"n": {"recorded": true}}}
	for commit, moved := range map[string]bool{"recorded": false, "other": true} {
		if got := refOfRun(record, "run", worktree.Ref{Name: name, Commit: commit}); !got.Expected || got.Moved != moved {
			t.Errorf("%s: %+v", commit, got.Ref)
		}
	}
}
