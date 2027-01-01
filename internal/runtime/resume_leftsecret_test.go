package runtime_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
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
	return resumeAfterKillLimited(t, definition, scanner, 0, retried...)
}

// resumeAfterKillLimited is resumeAfterKill with a run limit on the resume.
func resumeAfterKillLimited(t *testing.T, definition *graph.Definition, scanner *fakeScanner, limit time.Duration, retried ...string) retriedSecretRun {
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
	facts := c.facts()
	if limit > 0 {
		options.TimeLimits.RunTimeoutCap, facts.RunLimit = limit, &limit
	}
	result, err := runtime.Resume(context.Background(), definition, c.resumption(t, facts, resume.Selection{Retry: retried}), executor, options)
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

// A file or byte over a bound makes the search incomplete and does not block.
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

// The node's own window can fail although the search found a value: the finding
// stays, and the window is recorded as unobserved too.
//
// roadmap: F3.8-AC11
func TestResumeKeepsAFindingWhenTheWindowFails(t *testing.T) {
	for name, scanner := range map[string]*fakeScanner{
		"at its start": {left: leakReport(".env"), beginErr: secrets.ErrUnobservable},
		"at its end":   {left: leakReport(".env"), scanErr: secrets.ErrUnobservable},
		// Here the window finds the value and the search gave no evidence.
		"at the search": {leftErr: secrets.ErrUnobservable, report: leakReport(".env")},
	} {
		t.Run(name, func(t *testing.T) {
			got := resumeAfterKill(t, oneGranted(t, auditPolicy), scanner, "a")
			checks, violations := got.secretChecks(), got.violations()
			if len(checks) != 1 || checks[0].Verdict != events.CheckRed {
				t.Fatalf("checks %+v", checks)
			}
			reasons := []string{}
			for _, violation := range violations {
				reasons = append(reasons, violation.Reason)
			}
			if !slices.Equal(reasons, []string{events.PolicyReasonSecretInWorkspace, events.PolicyReasonScanUnobserved}) {
				t.Fatalf("violations %+v", violations)
			}
		})
	}
}

// The search runs inside the run limit: the limit ends it.
//
// roadmap: F3.8-AC11
func TestResumeRunLimitCoversTheSearch(t *testing.T) {
	var ended error
	scanner := &fakeScanner{searching: func(ctx context.Context) {
		<-ctx.Done()
		ended = context.Cause(ctx)
	}}
	got := resumeAfterKillLimited(t, oneGranted(t, enforcePolicy), scanner, time.Second, "a")
	if errors.Is(ended, context.DeadlineExceeded) || got.result.State != run.RunCancelled || len(got.executor.deliveries) != 0 {
		t.Fatalf("search ended by %v, state %s", ended, got.result.State)
	}
}

// The message names what was not read, and says that the run is over.
//
// roadmap: F3.8-AC11
func TestResumeBlockMessageNamesTheUnreadFile(t *testing.T) {
	left := secrets.ScanReport{Gaps: []secrets.ScanGap{{Reason: secrets.GapUnreadable, Count: 1}}, Unread: []string{"locked.txt"}}
	for name, c := range map[string]struct {
		scanner *fakeScanner
		wants   []string
	}{
		"unread file": {&fakeScanner{left: left}, []string{`"locked.txt"`, "make it readable or remove it", "start a new run"}},
		"no evidence": {&fakeScanner{leftErr: secrets.ErrUnobservable}, []string{"could not be searched", "not the root of a Git work tree", "cannot give as UTF-8", "too many files", "start a new run"}},
		"a value":     {&fakeScanner{left: leakReport(".env")}, []string{"does not say who wrote", "not reused", "start a new run"}},
	} {
		t.Run(name, func(t *testing.T) {
			got := resumeAfterKill(t, oneGranted(t, enforcePolicy), c.scanner, "a")
			message := nodeByID(t, got.result, "a").Failure.Err.Error()
			for _, want := range c.wants {
				if !strings.Contains(message, want) {
					t.Fatalf("no %s in %q", want, message)
				}
			}
		})
	}
}
