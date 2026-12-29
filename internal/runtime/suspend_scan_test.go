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

// A hangup around the workspace scan of a node (F3.8, F3.9a): a node whose
// workspace nobody read is never accepted, and a scan that the stop cut short is
// not a finding.

// stoppingScanner calls stop while it scans and then reads its window as report,
// or fails like a Git command that the stop killed.
type stoppingScanner struct {
	fakeScanner
	stop     func()
	cutShort bool
}

func (s *stoppingScanner) Begin(ctx context.Context, root string) (runtime.ScanWindow, error) {
	_, err := s.fakeScanner.Begin(ctx, root)
	return s, err
}

func (s *stoppingScanner) Scan(ctx context.Context, targets []secrets.ScanTarget) (secrets.ScanReport, error) {
	report, err := s.fakeScanner.Scan(ctx, targets)
	s.stop()
	<-ctx.Done()
	if s.cutShort {
		return secrets.ScanReport{}, ctx.Err()
	}
	return report, err
}

// scannedCase is a graph with an open scan window around its node a.
type scannedCase struct {
	definition *graph.Definition
	trees      namedWorkTrees
}

func scannedCases(t *testing.T) map[string]scannedCase {
	t.Helper()
	repo := t.TempDir()
	return map[string]scannedCase{
		"enforce secrets": {definition: workspaceGraph(t, "{mode: enforce, defaults: {network: on}}", grantedNode("a")), trees: namedWorkTrees{"": true}},
		"audit secrets":   {definition: workspaceGraph(t, "{mode: audit}", grantedNode("a"))},
		"audit writes":    {definition: workspaceGraph(t, "{mode: audit}", pathsNode("a", repo)), trees: namedWorkTrees{repo: true}},
	}
}

func (c scannedCase) options(scanner runtime.WorkspaceScanner) func(*runtime.Options) {
	return func(o *runtime.Options) {
		o.SecretResolver, o.WorkspaceScanner = tokenResolver{}, scanner
		o.Policy = runtime.PolicyOptions{Prober: fakeFacts{permissions.Facts{GitEvidence: true}}, WorkTrees: c.trees, Paths: absoluteRoots{}}
	}
}

// hookedExecutor calls hook when a call of a node type has done its work.
type hookedExecutor struct {
	recordingExecutor
	hook func(nodeType string)
}

func (h *hookedExecutor) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	outputs, evidence, err := h.recordingExecutor.ExecuteNodeObserved(ctx, id, n, in, o)
	h.hook(n.Type)
	return outputs, evidence, err
}

func assertUnscannedNode(t *testing.T, s suspendedRun, definition *graph.Definition) {
	t.Helper()
	if s.result.State != run.RunInterrupted || s.log.count(events.NodeFinished, "") != 0 {
		t.Errorf("run %s (%+v)", s.result.State, s.result.Failure)
	}
	if s.log.count(events.PolicyViolation, "")+s.log.count(events.GateCheck, "") != 0 {
		t.Errorf("findings in %v", kinds(s.log.accepted))
	}
	if got := s.uncertain(t, definition); !slices.Equal(got, []string{"a"}) {
		t.Errorf("uncertain %v", got)
	}
}

// The node succeeded, but the hangup came before its workspace was scanned.
//
// roadmap: F3.4-AC2, F3.9-AC9, F3.3-AC2
func TestHangupBeforeTheScanAcceptsNothing(t *testing.T) {
	for name, c := range scannedCases(t) {
		t.Run(name, func(t *testing.T) {
			ctx, hangUp := hangupContext(t)
			scanner := &fakeScanner{report: leakReport("leak.txt")}
			s := runSuspended(t, ctx, c.definition, &hookedExecutor{hook: func(string) { hangUp() }}, c.options(scanner))
			assertUnscannedNode(t, s, c.definition)
			if begins, scans := scanner.counts(); begins != 1 || scans != 0 {
				t.Errorf("%d windows, %d scans", begins, scans)
			}
		})
	}
}

// The hangup ends the Git command of the scan: the gap is the stop's own.
//
// roadmap: F3.4-AC2, F3.9-AC9, F3.3-AC2
func TestHangupDuringTheScanIsNotAFinding(t *testing.T) {
	for name, c := range scannedCases(t) {
		t.Run(name, func(t *testing.T) {
			ctx, hangUp := hangupContext(t)
			s := runSuspended(t, ctx, c.definition, &recordingExecutor{}, c.options(&stoppingScanner{stop: hangUp, cutShort: true}))
			assertUnscannedNode(t, s, c.definition)
		})
	}
}

// A scan that read its window during the hangup counts: the finding blocks.
//
// roadmap: F3.4-AC2, F3.9-AC9
func TestFindingDuringTheHangupStillBlocks(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	c := scannedCases(t)["enforce secrets"]
	scanner := &stoppingScanner{stop: hangUp, fakeScanner: fakeScanner{report: leakReport("leak.txt")}}
	s := runSuspended(t, ctx, c.definition, &recordingExecutor{}, c.options(scanner))
	requireBlocked(t, s.result, s.log.accepted, "a", events.PolicyPermissionSecrets, events.PolicyReasonSecretInWorkspace)
}

// A cancel that ends the run for good keeps its behaviour: an unscanned node that
// succeeded stays accepted, and a scan that the cancel cut short is unobserved.
//
// roadmap: F3.4-AC2
func TestPlainCancelAroundTheScanIsUnchanged(t *testing.T) {
	c := scannedCases(t)["enforce secrets"]
	cancelled := func(t *testing.T) (context.Context, func()) {
		ctx, cancel := context.WithCancelCause(context.Background())
		t.Cleanup(func() { cancel(nil) })
		return ctx, func() { cancel(run.CancelCause{Reason: run.CancelInterrupt}) }
	}
	t.Run("before", func(t *testing.T) {
		ctx, cancel := cancelled(t)
		s := runSuspended(t, ctx, c.definition, &hookedExecutor{hook: func(string) { cancel() }}, c.options(&fakeScanner{}))
		if s.log.count(events.RunFinished, "") != 1 || nodeByID(t, s.result, "a").State != run.NodeSucceeded {
			t.Fatalf("run %s: %v", s.result.State, kinds(s.log.accepted))
		}
	})
	t.Run("during", func(t *testing.T) {
		ctx, cancel := cancelled(t)
		s := runSuspended(t, ctx, c.definition, &recordingExecutor{}, c.options(&stoppingScanner{stop: cancel, cutShort: true}))
		requireBlocked(t, s.result, s.log.accepted, "a", events.PolicyPermissionSecrets, events.PolicyReasonScanUnobserved)
	})
}

// loopingCase is enforce mode around a granted loop of the given budget.
func loopingCase(t *testing.T, budget int) scannedCase {
	t.Helper()
	c := scannedCases(t)["enforce secrets"]
	c.definition.Nodes["a"] = loopingShellNode(budget)
	return c
}

// An accepted check does not make an unscanned attempt an accepted one.
//
// roadmap: F3.4-AC2, F3.9-AC9, F3.3-AC2
func TestHangupBeforeTheScanOfAGreenAttempt(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	c := loopingCase(t, 3)
	executor := &hookedExecutor{hook: func(nodeType string) {
		if nodeType == "gate" {
			hangUp()
		}
	}}
	s := runSuspended(t, ctx, c.definition, executor, c.options(&fakeScanner{report: leakReport("leak.txt")}))
	if s.result.State != run.RunInterrupted || s.log.count(events.NodeFinished, "a") != 0 {
		t.Fatalf("run %s (%+v): %v", s.result.State, s.result.Failure, kinds(s.log.accepted))
	}
	if len(checksOf(s.log.accepted, "a", events.CheckJSONPredicate)) != 1 {
		t.Fatalf("no check in %v", kinds(s.log.accepted))
	}
	finished := nodeEvents(s.log.accepted, "a", events.AttemptFinished)
	if len(finished) != 1 || finished[0].Payload.(events.AttemptFinishedPayload).Outcome != "cancelled" {
		t.Fatalf("attempts %+v", finished)
	}
}

// The policy blocked the node although its last, rejected attempt was stopped as
// well: the block is the node's own failure.
//
// roadmap: F3.4-AC2, F3.9-AC9
func TestBlockedRejectedAttemptDuringTheHangupStillFails(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	c := loopingCase(t, 1)
	scanner := &stoppingScanner{stop: hangUp, fakeScanner: fakeScanner{report: leakReport("leak.txt")}}
	s := runSuspended(t, ctx, c.definition, &recordingExecutor{greenAfter: 9}, c.options(scanner))
	requireBlocked(t, s.result, s.log.accepted, "a", events.PolicyPermissionSecrets, events.PolicyReasonSecretInWorkspace)
}
