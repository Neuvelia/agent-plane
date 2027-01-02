package runtime_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// isolatedBaseline is one isolated Shell unit that writes made.txt and whose
// check is script, run in the source directory as the graph names it.
func isolatedBaseline(source, script string) *graph.Definition {
	node := baselined(isolatedShell(source, "echo x >made.txt"+accept, 2), source, script)
	return feedTask(shellUnits(map[string]graph.NodeDefinition{"a": node}), "a")
}

func runIsolatedBaseline(t *testing.T, d *graph.Definition) run.Result {
	t.Helper()
	return runBaselined(t, context.Background(), d, shellRunner{agents: compose(newLoopAdapter())}, gitOptions(newGitWorkspaces(t), ""))
}

// roadmap: F1.4c-AC3
func TestIsolatedBaselineRunsInTheFreshWorktree(t *testing.T) {
	src := shellRepo(t)
	before := sourceFingerprint(t, src)
	result := runIsolatedBaseline(t, isolatedBaseline(src, "pwd -P; test -f made.txt"))
	requireSucceeded(t, result)
	p := onlyBaseline(t, result)
	if got, want := strings.TrimSpace(string(p.Check.Evidence[0].Stdout)), preparedPath(t, result); got != want {
		t.Fatalf("the baseline ran in %q, want %q", got, want)
	}
	if after := sourceFingerprint(t, src); after != before {
		t.Fatalf("the source checkout changed:\n%s\n---\n%s", before, after)
	}
}

// Files a red baseline leaves are the starting point of attempt 1 (spec FR6):
// integration delivers the whole worktree, but the attempt's diff does not claim
// them, because it is taken after the baseline.
func TestIsolatedBaselineResidueIsIntegratedButNotAttributedToTheAttempt(t *testing.T) {
	src := shellRepo(t)
	before := sourceFingerprint(t, src)
	a, _ := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, _ int) bool {
		if isoRead(t, in.Workspace, "residue.txt") != "x\n" {
			t.Error("attempt 1 does not see the file the baseline left")
		}
		isoWrite(t, in.Workspace, "made.txt", "made\n")
		return true
	})
	d := unitGraph(src, []string{"a"}, "a")
	node := baselined(d.Nodes["a"], src, "test -f made.txt || { echo x >residue.txt; echo changed >>a.txt; exit 1; }")
	node.Loop.Gate.Config["side_effects"] = "workspace_writes"
	delete(node.Config, "task")
	d.Nodes["a"] = node
	options := gitOptions(newGitWorkspaces(t), "")
	options.AttemptDiffs = realDiffer{}
	result := runBaselined(t, context.Background(), feedTask(d, "a"), compose(a), options)
	iso := requireSucceeded(t, result)
	if p := onlyBaseline(t, result); p.Classification != events.BaselineRed || !strings.Contains(p.Check.Reason, "workspace_writes") {
		t.Fatalf("baseline = %+v", p)
	}
	if changed := isoGit(t, src, "diff", "--name-only", iso.BaseSHA, iso.IntegratedRef); changed != "a.txt\nmade.txt\nresidue.txt" {
		t.Fatalf("integrated changes:\n%s", changed)
	}
	var claimed []string
	for _, e := range eventsOf(result, events.AttemptDiff) {
		if path := e.Payload.(events.AttemptDiffPayload).Path; path != "" {
			claimed = append(claimed, path)
		}
	}
	if !slices.Equal(claimed, []string{"made.txt"}) {
		t.Fatalf("the attempt's diff claims %v, want only made.txt", claimed)
	}
	if after := sourceFingerprint(t, src); after != before {
		t.Fatalf("the source checkout changed:\n%s\n---\n%s", before, after)
	}
}

func TestIsolatedBaselineIgnoredFilesAreNotIntegrated(t *testing.T) {
	src := shellRepo(t)
	isoWrite(t, src, ".gitignore", "cache/\n")
	isoGit(t, src, "add", ".")
	isoGit(t, src, "commit", "-qm", "ignore")
	result := runIsolatedBaseline(t, isolatedBaseline(src, "mkdir -p cache; echo x >cache/x; test -f made.txt"))
	iso := requireSucceeded(t, result)
	if files := isoGit(t, src, "ls-tree", "-r", "--name-only", iso.IntegratedRef); strings.Contains(files, "cache") {
		t.Fatalf("integrated files:\n%s", files)
	}
}

func TestIsolatedGreenBaselineReleasesTheWorktree(t *testing.T) {
	src := shellRepo(t)
	result := runIsolatedBaseline(t, isolatedBaseline(src, "exit 0"))
	requireStopped(t, result, "a", run.FailureBaselineGreen)
	path := preparedPath(t, result)
	if len(eventsOf(result, events.WorkspaceReleased)) != 1 {
		t.Fatalf("the worktree %s was not released", filepath.Base(path))
	}
}
