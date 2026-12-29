package runtime_test

import (
	"context"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// Wherever the log fails, a granted node whose scan window was opened ends with
// one secret_in_workspace result: a loop stopped between two attempts reports
// that its workspace was not scanned (F3.8 requirement 13), and the policy records
// the gap (#455).
func TestResumableLoopReportsItsScanWhereverTheLogFails(t *testing.T) {
	attempts := func(failAt int) (*failingLog, *fakeScanner, scanRun) {
		log, scanner := &failingLog{failAt: failAt}, &fakeScanner{}
		options := resumableOptions(log, &keptValues{log: log})
		options.SecretResolver, options.WorkspaceScanner = tokenResolver{}, scanner
		def := secretGraph(map[string]graph.NodeDefinition{"work": loopingShellNode(3)})
		r, err := runtime.Run(context.Background(), def, nil, &recordingExecutor{greenAfter: 3}, options)
		if err != nil {
			t.Fatal(err)
		}
		return log, scanner, scanRun{result: r, events: r.Events}
	}
	complete, _, got := attempts(0)
	if got.result.State != run.RunSucceeded {
		t.Fatalf("%+v", got.result.Failure)
	}
	unscanned := 0
	for failAt := 1; failAt <= len(complete.accepted); failAt++ {
		_, scanner, got := attempts(failAt)
		begins, scans := scanner.counts()
		if checks := got.secretChecks(); len(checks) != begins {
			t.Errorf("failAt %d (%s): %d windows opened, %d secret checks", failAt, complete.accepted[failAt-1].Type, begins, len(checks))
		} else if begins > scans {
			unscanned++
			if reference := checks[0].Evidence[0].Reference; reference == nil || reference.Reason != "scan_not_completed" {
				t.Errorf("failAt %d: check %+v, want scan_not_completed", failAt, checks[0])
			}
			if violations := violationsOf(got.events, "work"); len(violations) != 1 || violations[0].Reason != events.PolicyReasonScanUnobserved || violations[0].Outcome != events.PolicyOutcomeRecorded {
				t.Errorf("failAt %d: violations %+v, want one recorded scan_unobserved", failAt, violations)
			}
		}
	}
	if unscanned == 0 {
		t.Error("no failure stopped the loop between two attempts")
	}
}
