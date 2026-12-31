//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/cleanup"
)

// `runs worktrees` knows the refs and worktrees of views: a kept view that
// nothing wrote to holds nothing but its view commit, and its ref is one the
// run wrote.
//
// roadmap: F3.1b-AC9
func TestWorktreesKnowsViews(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		script string
		state  cleanup.State
		reason cleanup.Reason
	}{
		"untouched": {"true", cleanup.Removable, cleanup.Unchanged},
		"written":   {"echo x > new.txt", cleanup.Unintegrated, cleanup.Uncommitted},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCleanupFixture(t)
			var out, errOut bytes.Buffer
			graphPath := writeGraph(t, viewGraphText(f.source, tc.script, ""))
			if code := runCommand(context.Background(), f.runArgs(graphPath), &out, &errOut); code != exitOK {
				t.Fatalf("exit %d: %s %s", code, &errOut, &out)
			}
			report, _ := f.report(t)
			view := worktreeOf(t, report, "n")
			wantItem(t, view, tc.state, tc.reason)
			wantItem(t, refEnding(t, report, "/views/n-"), cleanup.Unintegrated, cleanup.NotContained)
			if removed, code := f.report(t, "--remove", "--include-unintegrated"); code != exitOK {
				t.Fatalf("exit %d: %+v", code, removed)
			}
			mustBeGone(t, view.Path)
			if refs := isolationGit(t, f.source, "for-each-ref", "refs/tarmind/"); refs != "" {
				t.Fatalf("refs left: %v", refs)
			}
		})
	}
}
