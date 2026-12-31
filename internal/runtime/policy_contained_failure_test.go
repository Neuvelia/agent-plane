package runtime_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// Failures and late changes of an Agent's paths.write (F3.9a T7): a seam over
// the per-attempt check reaches what a real adapter cannot time.

// deliveredSeam replaces what the per-attempt check sees.
type deliveredSeam struct {
	*gitWorkspaces
	delivered func(context.Context, runtime.Workspace) ([]string, error)
}

func (s deliveredSeam) Delivered(ctx context.Context, w runtime.Workspace) ([]string, error) {
	return s.delivered(ctx, w)
}

// A write that lands after the last check and before the snapshot is refused by
// Integrate. The values the node had already accepted are withdrawn: not in the
// result, not kept and not seen downstream.
//
// roadmap: F3.9-AC1
func TestIntegrateRefusalWithdrawsAcceptedOutputs(t *testing.T) {
	src := writtenRepo(t)
	d := isolatedLoop(src)
	writeOnly(d, "work", "src/**")
	a, _ := editAdapter(t, func(*testing.T, agent.AgentExecutionInput, int) bool { return true })
	workspaces := newGitWorkspaces(t)
	checks := 0
	late := deliveredSeam{gitWorkspaces: workspaces, delivered: func(ctx context.Context, w runtime.Workspace) ([]string, error) {
		seen, err := workspaces.Delivered(ctx, w)
		if checks++; checks == 2 { // the check that follows the green Gate
			isoWrite(t, w.Path(), "late.txt", "late\n")
		}
		return seen, err
	}}
	executor := compose(a)
	downstream := 0
	executor.downstream = func(map[string]graph.Value) { downstream++ }
	log := &failingLog{}
	kept := &keptValues{log: log}
	options := containedOptions(late, graph.PolicyModeEnforce)
	options.AcceptedValues, options.Persist = kept, log.persist
	options.RecordValues = true
	result := runContained(t, d, executor, options)
	requireContainedBlock(t, result, "work", "late.txt")
	if len(eventsOf(result, events.ReturnEnvelope)) != 1 || violationAttempt(result, "work") == "" {
		t.Fatal("the node must have been accepted before Integrate refused it")
	}
	if len(result.Isolation.Units) != 1 || result.Isolation.Units[0].Integrated {
		t.Fatalf("units = %+v, want one that was not integrated", result.Isolation.Units)
	}
	if downstream != 0 || len(kept.texts) != 0 {
		t.Fatalf("downstream ran %d times and %d values were kept, want neither", downstream, len(kept.texts))
	}
	for _, e := range eventsOf(result, events.ValueRecorded) {
		if e.NodeID == "work" {
			t.Fatalf("a withdrawn value was recorded: %+v", e)
		}
	}
	if refs := isoGit(t, src, "for-each-ref", "--format=%(refname)", "refs/tarmind"); strings.Contains(refs, "integrated") {
		t.Fatalf("the integration ref moved: %q", refs)
	}
}

func violationAttempt(result run.Result, id string) events.AttemptID {
	for _, e := range nodeEvents(result.Events, id, events.PolicyViolation) {
		return e.AttemptID
	}
	return ""
}

// A check that cannot read the worktree accepts nothing.
//
// roadmap: F3.9-AC1
func TestUnreadableChangesFailTheNode(t *testing.T) {
	d, a := oneWriter(t, writtenRepo(t), func(t *testing.T, dir string) { isoWrite(t, dir, "src/in.txt", "changed\n") })
	workspaces := newGitWorkspaces(t)
	unreadable := deliveredSeam{gitWorkspaces: workspaces, delivered: func(context.Context, runtime.Workspace) ([]string, error) {
		return nil, errors.New("git could not inspect the worktree contents")
	}}
	result := runContained(t, d, compose(a), containedOptions(unreadable, graph.PolicyModeEnforce))
	node, _ := nodeOf(result, "a")
	if node.Failure == nil || node.Failure.Kind != run.FailureExecutor {
		t.Fatalf("failure = %+v", node.Failure)
	}
	finished := eventsOf(result, events.NodeFinished)[0].Payload.(events.NodeFinishedPayload)
	if !slices.Contains(finished.DiagnosticCodes, "E_WORKSPACE_CHECK") {
		t.Fatalf("codes = %v", finished.DiagnosticCodes)
	}
	if len(eventsOf(result, events.WorkspaceIntegrated)) != 0 || len(eventsOf(result, events.ReturnEnvelope)) != 0 || len(a.calls) != 1 {
		t.Fatal("an unchecked attempt was accepted or retried")
	}
}

func TestCancellationDuringTheChangeCheckStaysCancellation(t *testing.T) {
	d, a := oneWriter(t, writtenRepo(t), func(*testing.T, string) {})
	ctx, cancel := context.WithCancel(context.Background())
	workspaces := newGitWorkspaces(t)
	cancelled := deliveredSeam{gitWorkspaces: workspaces, delivered: func(context.Context, runtime.Workspace) ([]string, error) {
		cancel()
		return nil, errors.New("git was stopped")
	}}
	result, err := runtime.Run(ctx, d, nil, compose(a), containedOptions(cancelled, graph.PolicyModeEnforce))
	if err != nil {
		t.Fatal(err)
	}
	node, _ := nodeOf(result, "a")
	if node.State != run.NodeCancelled || len(eventsOf(result, events.WorkspaceIntegrated)) != 0 {
		t.Fatalf("node = %+v", node)
	}
}

// An attempt that failed can have written out of scope too: the node ends
// policy_blocked, not as an ordinary failure.
func TestFailedAttemptIsStillHeldToPathsWrite(t *testing.T) {
	d, a := oneWriter(t, writtenRepo(t), func(*testing.T, string) {})
	a.produce = func(_ context.Context, in agent.AgentExecutionInput, _ int) (agent.AgentExecutionOutput, error) {
		isoWrite(t, in.Workspace, "stray.txt", "x\n")
		return agent.AgentExecutionOutput{}, errors.New("the adapter failed")
	}
	result := runContained(t, d, compose(a), containedOptions(newGitWorkspaces(t), graph.PolicyModeEnforce))
	requireContainedBlock(t, result, "a", "stray.txt")
}

// A check that fails after a green Gate accepts nothing either.
func TestUnreadableChangesAfterAGreenGatePublishNothing(t *testing.T) {
	d, a := oneWriter(t, writtenRepo(t), func(t *testing.T, dir string) { isoWrite(t, dir, "src/in.txt", "changed\n") })
	workspaces := newGitWorkspaces(t)
	calls := 0
	second := deliveredSeam{gitWorkspaces: workspaces, delivered: func(ctx context.Context, w runtime.Workspace) ([]string, error) {
		if calls++; calls == 2 {
			return nil, errors.New("git could not inspect the worktree contents")
		}
		return workspaces.Delivered(ctx, w)
	}}
	result := runContained(t, d, compose(a), containedOptions(second, graph.PolicyModeEnforce))
	finished := eventsOf(result, events.AttemptFinished)
	if result.State != run.RunFailed || len(finished) != 1 || finished[0].Payload.(events.AttemptFinishedPayload).Outcome != "execution_error" {
		t.Fatalf("state %s attempts %+v", result.State, finished)
	}
	if len(eventsOf(result, events.ReturnEnvelope)) != 0 || len(eventsOf(result, events.WorkspaceIntegrated)) != 0 {
		t.Fatal("an unchecked attempt was accepted")
	}
}

// Requirement 18: a path that spells a redacted value is redacted in the
// evidence of the attempt's check and of the refused integration.
//
// roadmap: F3.9-AC11
func TestContainedViolationEvidenceHoldsNoRedactedValue(t *testing.T) {
	const value = "s3cretvalue"
	for name, lateAt := range map[string]int{"attempt": 1, "integration": 2} {
		t.Run(name, func(t *testing.T) {
			d, a := oneWriter(t, writtenRepo(t), func(*testing.T, string) {})
			workspaces := newGitWorkspaces(t)
			calls := 0
			late := deliveredSeam{gitWorkspaces: workspaces, delivered: func(ctx context.Context, w runtime.Workspace) ([]string, error) {
				calls++
				if calls == lateAt && lateAt == 1 {
					isoWrite(t, w.Path(), value+".txt", "x\n")
				}
				seen, err := workspaces.Delivered(ctx, w)
				if calls == lateAt && lateAt == 2 {
					isoWrite(t, w.Path(), value+".txt", "x\n")
				}
				return seen, err
			}}
			options := containedOptions(late, graph.PolicyModeEnforce)
			options.LogRedactions = []string{value}
			result := runContained(t, d, compose(a), options)
			violations := violationsOf(result.Events, "a")
			if len(violations) != 1 || len(violations[0].Evidence) != 1 || strings.Contains(violations[0].Evidence[0], value) {
				t.Fatalf("violations = %+v", violations)
			}
		})
	}
}
