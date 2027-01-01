package runtime_test

import (
	"context"
	"errors"
	"fmt"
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
	got, err := tryResumeAfterKill(context.Background(), t, definition, scanner, limit, retried...)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// tryResumeAfterKill also returns the error of a resume that did not begin.
func tryResumeAfterKill(ctx context.Context, t *testing.T, definition *graph.Definition, scanner *fakeScanner, limit time.Duration, retried ...string) (retriedSecretRun, error) {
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
	result, err := runtime.Resume(ctx, definition, c.resumption(t, facts, resume.Selection{Retry: retried}), executor, options)
	return retriedSecretRun{scanRun{result: result, events: resumed.accepted}, executor}, err
}

// requireRefused resumes over scanner and returns the refusal, which appended
// nothing and started nothing.
func requireRefused(t *testing.T, definition *graph.Definition, scanner *fakeScanner, retried ...string) *resume.Refusal {
	t.Helper()
	got, err := tryResumeAfterKill(context.Background(), t, definition, scanner, 0, retried...)
	var refusal *resume.Refusal
	if !errors.As(err, &refusal) || refusal.Code != resume.CodeSecretSearch {
		t.Fatalf("err = %v, state %s", err, got.result.State)
	}
	if len(got.events) != 0 || len(got.executor.deliveries) != 0 {
		t.Fatalf("a refusal appended %v and started %v", got.events, got.executor.deliveries)
	}
	if strings.Contains(refusal.Error(), deliveredCanary) || strings.Contains(strings.Join(shownPaths(refusal), " "), deliveredCanary) {
		t.Fatal("the refusal shows the value")
	}
	return refusal
}

func shownPaths(refusal *resume.Refusal) []string {
	var shown []string
	for _, path := range refusal.Paths {
		shown = append(shown, path.NodeID+":"+path.Path)
	}
	return shown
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
func TestResumeRefusesARetryOverAWorkspaceThatHoldsTheSecret(t *testing.T) {
	scanner := &fakeScanner{left: leakReport(".env")}
	refusal := requireRefused(t, oneGranted(t, enforcePolicy), scanner, "a")
	if !slices.Equal(refusal.Nodes, []string{"a"}) || !slices.Equal(shownPaths(refusal), []string{"a:.env"}) {
		t.Fatalf("nodes %v, paths %v", refusal.Nodes, refusal.Paths)
	}
	for _, want := range []string{`node a: secret_in_workspace ".env"`, "does not say who wrote", "resume again", "accepted work is kept"} {
		if !strings.Contains(refusal.Detail, want) {
			t.Fatalf("no %s in %q", want, refusal.Detail)
		}
	}
	if strings.Contains(refusal.Detail, "new run") {
		t.Fatalf("the refusal asks for a new run: %q", refusal.Detail)
	}
}

// A file name is untrusted text: a value in it is masked and the name quoted.
//
// roadmap: F3.8-AC11
func TestResumeRefusalMasksAndQuotesFileNames(t *testing.T) {
	refusal := requireRefused(t, oneGranted(t, enforcePolicy), &fakeScanner{left: leakReport("x\n" + deliveredCanary)}, "a")
	if !strings.Contains(refusal.Detail, `"x\n`) || strings.Contains(refusal.Detail, "\n") {
		t.Fatalf("the name is not quoted: %q", refusal.Detail)
	}
}

// roadmap: F3.8-AC11
func TestResumeRefusalNamesABoundedNumberOfFiles(t *testing.T) {
	var left secrets.ScanReport
	for i := range 200 {
		left.Findings = append(left.Findings, secrets.ScanFinding{Path: fmt.Sprintf("leak-%03d", i), Secret: "gh_token"})
	}
	refusal := requireRefused(t, oneGranted(t, enforcePolicy), &fakeScanner{left: left}, "a")
	if len(refusal.Paths) > 32 || strings.Count(refusal.Detail, "leak-") > 20 || !strings.Contains(refusal.Detail, "more not named") {
		t.Fatalf("%d paths, %q", len(refusal.Paths), refusal.Detail)
	}
}

// roadmap: F3.8-AC11
func TestResumeRefusesARetryItCannotSearch(t *testing.T) {
	unread := func(reason secrets.ScanGapReason, files ...string) secrets.ScanReport {
		return secrets.ScanReport{Gaps: []secrets.ScanGap{{Reason: reason, Count: 1}}, Unread: files}
	}
	for name, c := range map[string]struct {
		scanner *fakeScanner
		want    string
	}{
		"no evidence":     {&fakeScanner{leftErr: secrets.ErrUnobservable}, "not the root of a Git work tree"},
		"no window":       {&fakeScanner{beginErr: secrets.ErrUnobservable}, "could not be searched"},
		"unreadable file": {&fakeScanner{left: unread(secrets.GapUnreadable, "locked.txt")}, `"locked.txt"`},
		"closed folder":   {&fakeScanner{left: unread(secrets.GapUnreadable)}, "folder of its workspace could not be opened"},
		"no regular file": {&fakeScanner{left: unread(secrets.GapNotRegularFile, "pipe")}, `"pipe"`},
	} {
		t.Run(name, func(t *testing.T) {
			refusal := requireRefused(t, oneGranted(t, enforcePolicy), c.scanner, "a")
			if !strings.Contains(refusal.Detail, c.want) || !strings.Contains(refusal.Detail, events.PolicyReasonScanUnobserved) {
				t.Fatalf("no %s in %q", c.want, refusal.Detail)
			}
		})
		if name == "no window" { // only enforce mode opens the window that early
			continue
		}
		t.Run(name+" in audit mode", func(t *testing.T) {
			got := resumeAfterKill(t, oneGranted(t, auditPolicy), c.scanner, "a")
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

// The second line: a file with the value, or one that cannot be read, appeared
// after the search of the resume had passed. The node does not start, and the
// work tree is not searched again as a whole.
//
// roadmap: F3.8-AC11
func TestResumeBlocksARetryOverAFileThatAppearedAfterTheSearch(t *testing.T) {
	unread := secrets.ScanReport{Gaps: []secrets.ScanGap{{Reason: secrets.GapUnreadable, Count: 1}}, Unread: []string{"locked.txt"}}
	for name, c := range map[string]struct {
		scanner *fakeScanner
		reason  string
		wants   []string
	}{
		"a value":     {&fakeScanner{report: leakReport(".env")}, events.PolicyReasonSecretInWorkspace, []string{"does not say who wrote"}},
		"unread file": {&fakeScanner{report: unread}, events.PolicyReasonScanUnobserved, []string{`"locked.txt"`, "make it readable or remove it"}},
		"no evidence": {&fakeScanner{scanErr: secrets.ErrUnobservable}, events.PolicyReasonScanUnobserved, []string{"could not be searched", "too many files"}},
	} {
		t.Run(name, func(t *testing.T) {
			got := resumeAfterKill(t, oneGranted(t, enforcePolicy), c.scanner, "a")
			got.requireBlocked(t, c.reason)
			message := nodeByID(t, got.result, "a").Failure.Err.Error()
			for _, want := range append(c.wants, "not reused", "start a new run") {
				if !strings.Contains(message, want) {
					t.Fatalf("no %s in %q", want, message)
				}
			}
			if begins, scans := c.scanner.counts(); begins != 1 || scans != 1 || len(c.scanner.searchedRoots) != 1 {
				t.Fatalf("%d windows, %d reads, %d searches", begins, scans, len(c.scanner.searchedRoots))
			}
		})
	}
}

// A search that lets the node start is not repeated: the node keeps the window
// that is open since before it.
//
// roadmap: F3.8-AC11
func TestResumeSearchesTheWorkTreeOnce(t *testing.T) {
	for name, want := range map[string]struct {
		policy string
		reads  int
	}{"enforce": {enforcePolicy, 2}, "audit": {auditPolicy, 1}} {
		t.Run(name, func(t *testing.T) {
			scanner := &fakeScanner{}
			got := resumeAfterKill(t, oneGranted(t, want.policy), scanner, "a")
			begins, reads := scanner.counts()
			if got.result.State != run.RunSucceeded || len(scanner.searchedRoots) != 1 || begins != 1 || reads != want.reads {
				t.Fatalf("state %s, %d searches, %d windows, %d reads", got.result.State, len(scanner.searchedRoots), begins, reads)
			}
		})
	}
}

// A cancelled search is no refusal and leaves the log as it was.
//
// roadmap: F3.8-AC11
func TestResumeCancelledDuringTheSearchAppendsNothing(t *testing.T) {
	for _, policy := range []string{enforcePolicy, auditPolicy} {
		ctx, cancel := context.WithCancel(context.Background())
		scanner := &fakeScanner{left: leakReport(".env"), searching: func(context.Context) { cancel() }}
		got, err := tryResumeAfterKill(ctx, t, oneGranted(t, policy), scanner, 0, "a")
		if !errors.Is(err, context.Canceled) || len(got.events) != 0 {
			t.Fatalf("err = %v, events %v", err, got.events)
		}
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
	refusal := requireRefused(t, definition, &fakeScanner{left: leakReport(".env")}, "b", "a")
	if !slices.Equal(refusal.Nodes, []string{"a", "b"}) || !slices.Equal(shownPaths(refusal), []string{"a:.env", "b:.env"}) {
		t.Fatalf("nodes %v, paths %v", refusal.Nodes, refusal.Paths)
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

// The second look is inside the run limit, the search before it is not: the run
// has not gone on yet.
//
// roadmap: F3.8-AC11
func TestResumeRunLimitCoversTheSecondLook(t *testing.T) {
	var limited bool
	var ended error
	scanner := &fakeScanner{
		searching: func(ctx context.Context) {
			deadline, _ := ctx.Deadline()
			limited = time.Until(deadline) < 10*time.Second
		},
		scanning: func(ctx context.Context) {
			<-ctx.Done()
			ended = context.Cause(ctx)
		},
	}
	got := resumeAfterKillLimited(t, oneGranted(t, enforcePolicy), scanner, time.Second, "a")
	if limited || errors.Is(ended, context.DeadlineExceeded) || got.result.State != run.RunCancelled || len(got.executor.deliveries) != 0 {
		t.Fatalf("search limited: %t; look ended by %v, state %s", limited, ended, got.result.State)
	}
}
