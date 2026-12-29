package runtime_test

import (
	"context"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// The golden patch of a node with a view is written against the files of its
// view, so it is proven there and not at the base commit of the run.
//
// roadmap: F3.1b-AC4
func TestViewGoldenPatchIsProvenInTheView(t *testing.T) {
	src := viewRepo(t)
	d := chain(src)
	n := baselined(d.Nodes["d"], src, "grep -q D shared.txt && test -f a.txt")
	n.Inputs["from_a"] = d.Nodes["d"].Inputs["from_a"]
	delete(n.Config, "task")
	n.Loop.MaxAttempts = 1
	// The line it removes exists only in the unit of a.
	n.Loop.Baseline.GoldenPatch = goldenPatch(t, "--- a/shared.txt\n+++ b/shared.txt\n@@ -1,3 +1,3 @@\n one\n-A\n+D\n three\n")
	d.Nodes["d"] = n
	feedTask(d, "d")
	a, _ := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, _ int) bool {
		if in.Task == "a" {
			isoWrite(t, in.Workspace, "shared.txt", "one\nA\nthree\n")
			isoWrite(t, in.Workspace, "a.txt", "by a\n")
			return true
		}
		isoWrite(t, in.Workspace, "shared.txt", "one\nD\nthree\n")
		return true
	})
	result := runBaselined(t, context.Background(), d, shellRunner{agents: compose(a)}, gitOptions(newGitWorkspaces(t), ""))
	if result.State != run.RunSucceeded {
		t.Fatalf("%+v", result.Failure)
	}
}
