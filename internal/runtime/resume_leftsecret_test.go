package runtime_test

import (
	"context"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

const (
	enforcePolicy = "{mode: enforce, defaults: {network: on}}"
	auditPolicy   = "{mode: audit}"
)

// retriedSecretRun is a resume that retried the interrupted nodes.
type retriedSecretRun struct {
	scanRun
	executor *recordingExecutor
}

// resumeAfterKill runs definition, keeps the log up to the start of the last of
// retried, and resumes it with --retry over scanner.
func resumeAfterKill(t *testing.T, definition *graph.Definition, scanner *fakeScanner, retried ...string) retriedSecretRun {
	t.Helper()
	log, values := &failingLog{}, &valueShelf{}
	options := resumableOptions(log, nil)
	options.AcceptedValues, options.SecretResolver, options.WorkspaceScanner = values, tokenResolver{}, &fakeScanner{}
	options.Policy = runtime.PolicyOptions{Prober: fakeFacts{permissions.Facts{GitEvidence: true}}, WorkTrees: everyWorkTree{}, Paths: absoluteRoots{}}
	options.MaxConcurrency = len(retried)
	if _, err := runtime.Run(context.Background(), definition, nil, &recordingExecutor{}, options); err != nil {
		t.Fatal(err)
	}
	cut := 0
	for _, node := range retried {
		started := slices.IndexFunc(log.accepted, func(e events.Event) bool { return e.Type == events.NodeStarted && e.NodeID == node })
		cut = max(cut, started)
	}
	c := crashed{definition: definition, log: log.accepted[:cut+1], values: values}
	resumed, executor := &failingLog{}, &recordingExecutor{}
	options.Persist, options.WorkspaceScanner = resumed.persist, scanner
	result, err := runtime.Resume(context.Background(), definition, c.retry(t, retried...), executor, options)
	if err != nil {
		t.Fatal(err)
	}
	return retriedSecretRun{scanRun{result: result, events: resumed.accepted}, executor}
}

func (r retriedSecretRun) violations() []events.PolicyViolationPayload {
	var found []events.PolicyViolationPayload
	for _, e := range r.events {
		if violation, ok := e.Payload.(events.PolicyViolationPayload); ok {
			found = append(found, violation)
		}
	}
	return found
}

func (r retriedSecretRun) requireBlocked(t *testing.T, reason string) {
	t.Helper()
	node := nodeByID(t, r.result, "a")
	if r.result.State != run.RunFailed || node.Failure == nil || node.Failure.Kind != run.FailurePolicyBlocked {
		t.Fatalf("state %s, failure %+v", r.result.State, node.Failure)
	}
	if calls := r.executor.deliveries; len(calls) != 0 {
		t.Fatalf("a blocked resume started %v", calls)
	}
	violations := r.violations()
	if len(violations) != 1 || violations[0].Reason != reason || violations[0].Outcome != events.PolicyOutcomeBlocked {
		t.Fatalf("violations %+v", violations)
	}
	policy := r.indexOf(events.GateCheck, func(e events.Event) bool {
		check := e.Payload.(events.GateCheckPayload)
		return check.Kind == events.CheckExecutionPolicy && check.Verdict == events.CheckRed
	})
	if policy < 0 {
		t.Fatal("no red execution_policy check")
	}
	r.requireNoSecretForms(t, deliveredCanary)
}

func oneGranted(t *testing.T, policy string) *graph.Definition {
	t.Helper()
	return workspaceGraph(t, policy, grantedNode("a"))
}

// roadmap: F3.8-AC11
func TestResumeBlocksARetryOverAWorkspaceThatHoldsTheSecret(t *testing.T) {
	got := resumeAfterKill(t, oneGranted(t, enforcePolicy), &fakeScanner{left: leakReport(".env")}, "a")
	got.requireBlocked(t, events.PolicyReasonSecretInWorkspace)
	checks := got.secretChecks()
	if len(checks) != 1 || checks[0].Verdict != events.CheckRed || checks[0].Evidence[0].Path != ".env" {
		t.Fatalf("checks %+v", checks)
	}
}

// roadmap: F3.8-AC11
func TestResumeBlocksARetryItCannotSearch(t *testing.T) {
	gap := func(reason secrets.ScanGapReason) secrets.ScanReport {
		return secrets.ScanReport{Gaps: []secrets.ScanGap{{Reason: reason, Count: 1}}}
	}
	for name, scanner := range map[string]*fakeScanner{
		"no evidence":     {leftErr: secrets.ErrUnobservable},
		"unreadable file": {left: gap(secrets.GapUnreadable)},
		"no regular file": {left: gap(secrets.GapNotRegularFile)},
	} {
		t.Run(name, func(t *testing.T) {
			got := resumeAfterKill(t, oneGranted(t, enforcePolicy), scanner, "a")
			got.requireBlocked(t, events.PolicyReasonScanUnobserved)
		})
		t.Run(name+" in audit mode", func(t *testing.T) {
			got := resumeAfterKill(t, oneGranted(t, auditPolicy), scanner, "a")
			checks, violations := got.secretChecks(), got.violations()
			if got.result.State != run.RunSucceeded || len(checks) != 1 || checks[0].Reason != "secret_scan_unobserved" {
				t.Fatalf("state %s, checks %+v", got.result.State, checks)
			}
			if len(violations) != 1 || violations[0].Reason != events.PolicyReasonScanUnobserved || violations[0].Outcome != events.PolicyOutcomeRecorded {
				t.Fatalf("violations %+v", violations)
			}
		})
	}
}

// roadmap: F3.8-AC11
func TestResumeRecordsWhatWasLeftInAuditMode(t *testing.T) {
	scanner := &fakeScanner{left: leakReport(".env"), report: leakReport("new.txt")}
	got := resumeAfterKill(t, oneGranted(t, auditPolicy), scanner, "a")
	checks, violations := got.secretChecks(), got.violations()
	if got.result.State != run.RunSucceeded || len(checks) != 1 || len(checks[0].Evidence) != 2 {
		t.Fatalf("state %s, checks %+v", got.result.State, checks)
	}
	if len(violations) != 1 || !slices.Equal(violations[0].Evidence, []string{".env", "new.txt"}) || violations[0].Outcome != events.PolicyOutcomeRecorded {
		t.Fatalf("violations %+v", violations)
	}
}

// A file or byte over a bound is an incomplete search, as for any node run.
//
// roadmap: F3.8-AC11
func TestResumeRunsARetryWhoseSearchIsOverABound(t *testing.T) {
	left := secrets.ScanReport{Gaps: []secrets.ScanGap{{Reason: secrets.GapFileLimitReached, Count: 3}}}
	got := resumeAfterKill(t, oneGranted(t, enforcePolicy), &fakeScanner{left: left}, "a")
	checks := got.secretChecks()
	if got.result.State != run.RunSucceeded || len(checks) != 1 || checks[0].Reason != "secret_scan_incomplete" {
		t.Fatalf("state %s, checks %+v", got.result.State, checks)
	}
}

// Two interrupted nodes share the workspace: each that holds the value is
// blamed, and neither starts.
//
// roadmap: F3.8-AC11
func TestResumeBlamesEveryRetriedNodeThatHoldsTheValue(t *testing.T) {
	definition := workspaceGraph(t, enforcePolicy, grantedNode("a")+grantedNode("b"))
	got := resumeAfterKill(t, definition, &fakeScanner{left: leakReport(".env")}, "a", "b")
	if calls := got.executor.deliveries; len(calls) != 0 || len(got.violations()) != 2 {
		t.Fatalf("calls %v, violations %+v", calls, got.violations())
	}
}

func TestResumeSearchesOnlyForARetriedNodeWithASecret(t *testing.T) {
	const plain = "  a:\n    type: shell\n    config: {command: /bin/true}\n"
	scanner := &fakeScanner{left: leakReport(".env")}
	definition := workspaceGraph(t, enforcePolicy, plain+grantedNode("b"))
	got := resumeAfterKill(t, definition, scanner, "a")
	if len(scanner.searchedRoots) != 0 {
		t.Fatalf("searched %v for a node without a secret, or for one that was not retried", scanner.searchedRoots)
	}
	if got.result.State != run.RunSucceeded {
		t.Fatalf("state %s", got.result.State)
	}
}
