package runtime_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// runIsolatedPair runs two isolated units with a check baseline on a log that
// fails at failAt. It returns the log, how many baselines and attempts ran, and
// how many integrations the ref holds.
func runIsolatedPair(t *testing.T, failAt int) (log *failingLog, checks, integrations int) {
	t.Helper()
	src := shellRepo(t)
	marker := filepath.Join(t.TempDir(), "checks")
	nodes := map[string]graph.NodeDefinition{}
	for _, id := range []string{"a", "b"} {
		check := "echo " + id + " >>'" + marker + "'; test -f made-" + id + ".txt"
		nodes[id] = baselined(isolatedShell(src, "echo x >made-"+id+".txt"+accept, 2), src, check)
	}
	log = &failingLog{failAt: failAt}
	options := gitOptions(newGitWorkspaces(t), "")
	options.Persist, options.AcceptedValues = log.persist, &keptValues{log: log}
	result := runBaselined(t, context.Background(), feedTask(shellUnits(nodes), "a", "b"), shellRunner{agents: compose(newLoopAdapter())}, options)
	ran, err := os.ReadFile(marker)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if iso := result.Isolation; iso != nil && iso.IntegratedRef != "" {
		commits := isoGit(t, src, "rev-list", "--first-parent", iso.BaseSHA+".."+iso.IntegratedRef)
		integrations = len(strings.Fields(commits))
	}
	return log, len(strings.Fields(string(ran))), integrations
}

// Wherever the log fails, no baseline runs in a worktree the log does not show,
// and the integration ref is at most one unit ahead of the finished nodes, which
// is what a resume can undo (F3.3 FR6).
func TestResumableIsolatedRunStaysWithinWhatAResumeCanUndo(t *testing.T) {
	complete, checks, integrations := runIsolatedPair(t, 0)
	if checks != 4 || integrations != 2 {
		t.Fatalf("complete run: %d checks, %d integrations", checks, integrations)
	}
	for failAt := 1; failAt <= len(complete.accepted); failAt++ {
		kind := complete.accepted[failAt-1].Type
		log, checks, integrations := runIsolatedPair(t, failAt)
		if ahead := integrations - log.count(events.NodeFinished, ""); ahead > 1 {
			t.Errorf("failAt %d (%s): the ref is %d units ahead of the log", failAt, kind, ahead)
		}
		// Each check belongs to a prepared worktree (baseline) or a started attempt.
		if allowed := log.count(events.WorkspacePrepared, "") + log.count(events.AttemptStarted, ""); checks > allowed {
			t.Errorf("failAt %d (%s): %d checks ran, the log shows %d", failAt, kind, checks, allowed)
		}
	}
}
