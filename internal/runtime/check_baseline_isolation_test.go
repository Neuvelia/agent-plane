package runtime_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/run"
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
	src := isoRepo(t)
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

// The integrated unit is the whole worktree, so files a baseline leaves would
// be delivered as the producer's change.
func TestIsolatedBaselineResidueStopsTheNode(t *testing.T) {
	for name, script := range map[string]string{
		"new file":             "echo x >residue.txt; exit 1",
		"changed tracked file": "echo x >>tracked.txt; exit 1",
	} {
		t.Run(name, func(t *testing.T) {
			src := isoRepo(t)
			isoWrite(t, src, "tracked.txt", "base\n")
			isoGit(t, src, "add", ".")
			isoGit(t, src, "commit", "-qm", "tracked")
			result := runIsolatedBaseline(t, isolatedBaseline(src, script))
			requireStopped(t, result, "a", run.FailureExecutor)
			finished := result.Events[indexOfEvent(result, events.NodeFinished, "a")].Payload.(events.NodeFinishedPayload)
			if err := result.Failure.Err.Error(); !slices.Contains(finished.DiagnosticCodes, "E_BASELINE_RESIDUE") || !strings.Contains(err, ".txt") {
				t.Fatalf("codes %v, error %s", finished.DiagnosticCodes, err)
			}
			if p := onlyBaseline(t, result); p.Classification != events.BaselineRed {
				t.Fatalf("classification = %s", p.Classification)
			}
			if len(result.Isolation.Units) != 0 || result.Isolation.IntegratedRef != "" {
				t.Fatalf("a stopped unit was integrated: %+v", result.Isolation)
			}
		})
	}
}

func TestIsolatedBaselineMayWriteIgnoredFiles(t *testing.T) {
	src := isoRepo(t)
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
	src := isoRepo(t)
	result := runIsolatedBaseline(t, isolatedBaseline(src, "exit 0"))
	requireStopped(t, result, "a", run.FailureBaselineGreen)
	path := preparedPath(t, result)
	if len(eventsOf(result, events.WorkspaceReleased)) != 1 {
		t.Fatalf("the worktree %s was not released", filepath.Base(path))
	}
}
