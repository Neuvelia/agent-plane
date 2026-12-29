package runtime_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// Scan windows that a loop left open for an attempt that never came (#455
// decision 2 = A), in whole runs.

// unscannedModes maps each policy to the outcome of the violation it records.
var unscannedModes = map[string]string{
	"{mode: audit}": events.PolicyOutcomeRecorded,
	"{mode: enforce, defaults: {network: on}}": events.PolicyOutcomeBlocked,
}

// brokenSiblingExecutor fails z_broken; the loop's Gate never turns green.
type brokenSiblingExecutor struct{ recordingExecutor }

func (b *brokenSiblingExecutor) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	if id == "z_broken" {
		return nil, nil, errors.New("sibling failed")
	}
	return b.recordingExecutor.ExecuteNodeObserved(ctx, id, n, in, o)
}

// runUnscanned runs the granted loop a_loop beside z_broken in one batch.
// configure may change the options.
func runUnscanned(t *testing.T, ctx context.Context, policy string, configure func(*runtime.Options)) scanRun {
	t.Helper()
	def := workspaceGraph(t, policy, "  z_broken:\n    type: shell\n    config: {command: /bin/true}\n")
	def.Nodes["a_loop"] = loopingShellNode(3)
	var sink []events.Event
	options := deliveryOptions(tokenResolver{}, &sink)
	options.MaxConcurrency = 2
	options.WorkspaceScanner = &fakeScanner{}
	options.Policy = runtime.PolicyOptions{Prober: fakeFacts{permissions.Facts{GitEvidence: true}}, WorkTrees: everyWorkTree{}, Paths: absoluteRoots{}}
	configure(&options)
	result, err := runtime.Run(ctx, def, nil, &brokenSiblingExecutor{recordingExecutor{greenAfter: 4}}, options)
	if err != nil {
		t.Fatal(err)
	}
	return scanRun{result: result, events: sink}
}

func (s scanRun) nodeResult(t *testing.T, id string) run.NodeResult {
	t.Helper()
	for _, node := range s.result.Nodes {
		if node.NodeID == id {
			return node
		}
	}
	t.Fatalf("no result of node %s", id)
	return run.NodeResult{}
}

// requireUnscannedLoop asserts the trace of a window closed unread after a_loop
// ended: one green scan_not_completed check, one scan_unobserved violation after
// node_finished and no execution_policy check.
func requireUnscannedLoop(t *testing.T, got scanRun, outcome string) {
	t.Helper()
	requireUnobservedSecretCheck(t, got.events, "a_loop")
	if reference := got.secretChecks()[0].Evidence[0].Reference; reference == nil || reference.Reason != "scan_not_completed" {
		t.Errorf("reference = %+v, want scan_not_completed", reference)
	}
	want := events.PolicyViolationPayload{Permission: events.PolicyPermissionSecrets, Reason: events.PolicyReasonScanUnobserved, Outcome: outcome}
	if violations := violationsOf(got.events, "a_loop"); len(violations) != 1 || !equalViolation(violations[0], want) {
		t.Errorf("violations = %+v, want one %+v", violations, want)
	}
	if checks := checksOf(got.events, "a_loop", events.CheckExecutionPolicy); len(checks) != 0 {
		t.Errorf("execution_policy checks = %+v, want none: the outcome was settled", checks)
	}
	ofLoop := func(e events.Event) bool { return e.NodeID == "a_loop" }
	if finished, violation := got.indexOf(events.NodeFinished, ofLoop), got.indexOf(events.PolicyViolation, ofLoop); finished < 0 || violation < finished {
		t.Errorf("node_finished at %d, violation at %d, want the violation after it", finished, violation)
	}
}

// A loop that waits for a retry when its sibling fails is cancelled with its
// window open. The gap is recorded and the node stays cancelled.
//
// roadmap: F3.9-AC12
func TestLoopCancelledBeforeItsRetryRecordsItsOpenScanWindow(t *testing.T) {
	for policy, outcome := range unscannedModes {
		t.Run(policy, func(t *testing.T) {
			got := runUnscanned(t, context.Background(), policy, func(*runtime.Options) {})
			requireUnscannedLoop(t, got, outcome)
			if node := got.nodeResult(t, "a_loop"); node.State != run.NodeCancelled || node.Reason != run.CancelSiblingFailed || node.Failure != nil {
				t.Errorf("loop = %s/%s/%+v, want cancelled by sibling_failed", node.State, node.Reason, node.Failure)
			}
			if got.result.State != run.RunFailed || got.result.Failure.NodeID != "z_broken" {
				t.Errorf("run = %s/%+v, want failed by z_broken", got.result.State, got.result.Failure)
			}
		})
	}
}

// The same loop in a run that is cancelled or hung up at that moment records
// nothing about its window: the stop is no observation of the workspace.
//
// roadmap: F3.9-AC12
func TestStoppedRunRecordsNothingAboutAnOpenScanWindow(t *testing.T) {
	for name, cause := range map[string]run.CancelCause{
		"cancelled": {Reason: run.CancelInterrupt},
		"hung up":   {Reason: run.CancelInterrupt, Hangup: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			got := runUnscanned(t, ctx, "{mode: audit}", func(options *runtime.Options) {
				options.AcceptedValues = &keptValues{log: &failingLog{}}
				persist := options.Persist
				options.Persist = func(e events.Event) error {
					if e.Type == events.NodeFinished && e.NodeID == "z_broken" { // a_loop already waits for its retry
						cancel(cause)
					}
					return persist(e)
				}
			})
			if ctx.Err() == nil || len(nodeEvents(got.events, "a_loop", events.AttemptFinished)) != 1 {
				t.Fatal("the run was not stopped between two attempts of the loop")
			}
			if checks, violations := got.secretChecks(), violationsOf(got.events, "a_loop"); len(checks) != 0 || len(violations) != 0 {
				t.Errorf("checks = %+v, violations = %+v, want none", checks, violations)
			}
		})
	}
}

// secondAttemptIDs gives the second attempt of a run no usable ID: an error, or
// the first ID again, which a unit refuses.
type secondAttemptIDs struct {
	system.IDs
	err   error
	first events.AttemptID
}

func (s *secondAttemptIDs) NewAttemptID() (events.AttemptID, error) {
	if s.first != "" {
		return s.first, s.err
	}
	id, err := s.IDs.NewAttemptID()
	s.first = id
	return id, err
}

// A loop whose second attempt cannot begin fails as scheduler with the window of
// its first attempt open: the gap is recorded there too.
//
// roadmap: F3.9-AC12
func TestLoopWhoseNextAttemptCannotBeginRecordsItsOpenScanWindow(t *testing.T) {
	for name, idErr := range map[string]error{"no attempt ID": errors.New("no entropy"), "unit refuses the attempt": nil} {
		for policy, outcome := range unscannedModes {
			t.Run(name+" "+policy, func(t *testing.T) {
				def := workspaceGraph(t, policy, grantedNode("a_loop"))
				def.Nodes["a_loop"] = loopingShellNode(3)
				if idErr == nil {
					def.Units = []string{"a_loop"}
				}
				var sink []events.Event
				options := deliveryOptions(tokenResolver{}, &sink)
				options.IDs = &secondAttemptIDs{err: idErr}
				options.WorkspaceScanner = &fakeScanner{}
				options.Policy = runtime.PolicyOptions{Prober: fakeFacts{permissions.Facts{GitEvidence: true}}, WorkTrees: everyWorkTree{}, Paths: absoluteRoots{}}
				result, err := runtime.Run(context.Background(), def, nil, &recordingExecutor{greenAfter: 4}, options)
				if err != nil {
					t.Fatal(err)
				}
				got := scanRun{result: result, events: sink}
				requireUnscannedLoop(t, got, outcome)
				if node := got.nodeResult(t, "a_loop"); node.State != run.NodeFailed || node.Failure == nil || node.Failure.Kind != run.FailureScheduler {
					t.Errorf("loop = %s/%+v, want failed as scheduler", node.State, node.Failure)
				}
			})
		}
	}
}
