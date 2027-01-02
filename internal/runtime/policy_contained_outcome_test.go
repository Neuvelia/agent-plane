package runtime_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// How a node run ends when its paths.write check meets a Gate verdict, a
// failure, a timeout or a cancellation (F3.9a T7).

func attemptOutcomes(result run.Result) []string {
	var outcomes []string
	for _, e := range eventsOf(result, events.AttemptFinished) {
		outcomes = append(outcomes, e.Payload.(events.AttemptFinishedPayload).Outcome)
	}
	return outcomes
}

func finishedNode(t *testing.T, result run.Result) events.NodeFinishedPayload {
	t.Helper()
	finished := eventsOf(result, events.NodeFinished)
	if len(finished) != 1 {
		t.Fatalf("%d node_finished, want one", len(finished))
	}
	return finished[0].Payload.(events.NodeFinishedPayload)
}

// reportingGate is a check that writes report.txt and passes once src/in.txt
// says changed.
const reportingGate = `echo r >report.txt; grep -q changed src/in.txt`

func gatedWriter(t *testing.T, script string, edit func(t *testing.T, dir string)) (*graph.Definition, *loopAdapter) {
	t.Helper()
	testenv.RequireExecutable(t, "/bin/sh")
	d, a := oneWriter(t, writtenRepo(t), edit)
	d.Nodes["a"] = withTestCommand(d.Nodes["a"], d.Nodes["a"].Config["workspace"].(string), script)
	return d, a
}

// What a red Gate wrote blocks the node; the block beats the retry.
//
// roadmap: F3.9-AC1
func TestFileWrittenByARedGateBlocksBeforeARetry(t *testing.T) {
	d, a := gatedWriter(t, reportingGate, func(*testing.T, string) {})
	result := runContained(t, d, compose(a), containedOptions(newGitWorkspaces(t), graph.PolicyModeEnforce))
	requireContainedBlock(t, result, "a", "report.txt")
	if len(a.calls) != 1 || !slices.Equal(attemptOutcomes(result), []string{"execution_error"}) {
		t.Fatalf("%d calls, outcomes %v", len(a.calls), attemptOutcomes(result))
	}
	if violationAttempt(result, "a") == "" {
		t.Fatal("the violation names no attempt")
	}
	node, _ := nodeOf(result, "a")
	if !strings.Contains(node.Failure.Err.Error(), "files the Gate writes count too") {
		t.Fatalf("failure text = %q", node.Failure.Err)
	}
}

// A check before attempt 1 that wrote out of bounds offers no attempt.
//
// roadmap: F3.9-AC1
func TestFileWrittenByARedBaselineBlocksTheNode(t *testing.T) {
	d, a := oneWriter(t, writtenRepo(t), func(*testing.T, string) {})
	workspace := d.Nodes["a"].Config["workspace"].(string)
	d.Nodes["a"] = baselined(d.Nodes["a"], workspace, reportingGate)
	delete(d.Nodes["a"].Config, "task") // the bound input is the task
	result := runBaselined(t, context.Background(), feedTask(d, "a"), compose(a), containedOptions(newGitWorkspaces(t), graph.PolicyModeEnforce))
	requireContainedBlock(t, result, "a", "report.txt")
	if len(a.calls) != 0 || len(eventsOf(result, events.AttemptStarted)) != 0 || violationAttempt(result, "a") != "" {
		t.Fatalf("%d calls after a blocked baseline", len(a.calls))
	}
}

func TestFailedAttemptReportsThePolicy(t *testing.T) {
	d, a := oneWriter(t, writtenRepo(t), func(*testing.T, string) {})
	failed := errors.New("the adapter failed")
	a.produce = func(_ context.Context, in agent.AgentExecutionInput, _ int) (agent.AgentExecutionOutput, error) {
		isoWrite(t, in.Workspace, "stray.txt", "x\n")
		return agent.AgentExecutionOutput{}, failed
	}
	result := runContained(t, d, compose(a), containedOptions(newGitWorkspaces(t), graph.PolicyModeEnforce))
	requirePolicyReported(t, result)
}

// requirePolicyReported checks that the text, the codes and the reason of a
// blocked attempt that also failed name the policy, in the result and the log.
func requirePolicyReported(t *testing.T, result run.Result) {
	t.Helper()
	requireContainedBlock(t, result, "a", "stray.txt")
	node, _ := nodeOf(result, "a")
	text := node.Failure.Err.Error()
	if !strings.HasPrefix(text, "the execution policy blocked this node run") || !strings.Contains(text, "the attempt itself failed") {
		t.Fatalf("failure text = %q", text)
	}
	finished := finishedNode(t, result)
	if len(finished.DiagnosticCodes) != 0 || finished.Reason != "" || node.Reason != "" || result.Reason != "" {
		t.Fatalf("codes %v, reasons %q %q %q", finished.DiagnosticCodes, finished.Reason, node.Reason, result.Reason)
	}
	if !slices.Equal(attemptOutcomes(result), []string{"execution_error"}) {
		t.Fatalf("outcomes = %v", attemptOutcomes(result))
	}
}

// timingOut runs a writer whose node deadline ends its first call.
func timingOut(t *testing.T, edit func(t *testing.T, dir string)) (*graph.Definition, *loopAdapter) {
	t.Helper()
	d, a := oneWriter(t, writtenRepo(t), edit)
	node := d.Nodes["a"]
	seconds := 1
	node.TimeoutSeconds = &seconds
	d.Nodes["a"] = node
	a.produce = func(ctx context.Context, in agent.AgentExecutionInput, _ int) (agent.AgentExecutionOutput, error) {
		edit(t, in.Workspace)
		<-ctx.Done()
		return agent.AgentExecutionOutput{}, ctx.Err()
	}
	return d, a
}

// A timed-out attempt with a stray file stays blocked: it is not retried.
//
// roadmap: F3.9-AC1
func TestTimedOutAttemptWithAStrayFileIsBlocked(t *testing.T) {
	d, a := timingOut(t, func(t *testing.T, dir string) { isoWrite(t, dir, "stray.txt", "x\n") })
	options := containedOptions(newGitWorkspaces(t), graph.PolicyModeEnforce)
	options.TimeLimits.SecondUnit = 50 * time.Millisecond
	result := runContained(t, d, compose(a), options)
	requirePolicyReported(t, result)
	if len(a.calls) != 1 {
		t.Fatalf("%d calls, want one", len(a.calls))
	}
}

func TestTimedOutAttemptThatCannotBeCheckedIsNotRetried(t *testing.T) {
	d, a := timingOut(t, func(*testing.T, string) {})
	workspaces := newGitWorkspaces(t)
	unreadable := deliveredSeam{gitWorkspaces: workspaces, delivered: func(context.Context, runtime.Workspace) ([]string, error) {
		return nil, errors.New("git could not inspect the worktree contents")
	}}
	options := containedOptions(unreadable, graph.PolicyModeEnforce)
	options.TimeLimits.SecondUnit = 50 * time.Millisecond
	result := runContained(t, d, compose(a), options)
	if len(a.calls) != 1 || !slices.Equal(attemptOutcomes(result), []string{"execution_error"}) {
		t.Fatalf("%d calls, outcomes %v", len(a.calls), attemptOutcomes(result))
	}
	node, _ := nodeOf(result, "a")
	if node.Failure == nil || node.Failure.Kind != run.FailureExecutor || finishedNode(t, result).Reason != "" {
		t.Fatalf("failure = %+v, want the unreadable check, not the timeout", node.Failure)
	}
}

// An abandoned executor is still writing, so its worktree is not read.
func TestAbandonedExecutorIsNotInspected(t *testing.T) {
	d, a := timingOut(t, func(*testing.T, string) {})
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	a.produce = func(context.Context, agent.AgentExecutionInput, int) (agent.AgentExecutionOutput, error) {
		<-release
		return agent.AgentExecutionOutput{}, nil
	}
	workspaces := newGitWorkspaces(t)
	unused := deliveredSeam{gitWorkspaces: workspaces, delivered: func(context.Context, runtime.Workspace) ([]string, error) {
		t.Error("the worktree of an abandoned executor was read")
		return nil, nil
	}}
	options := containedOptions(unused, graph.PolicyModeEnforce)
	options.TimeLimits.SecondUnit, options.TimeLimits.AbandonBound = 50*time.Millisecond, 50*time.Millisecond
	result := runContained(t, d, compose(a), options)
	node, _ := nodeOf(result, "a")
	if node.Failure == nil || node.Failure.Kind != run.FailureShutdown {
		t.Fatalf("failure = %+v", node.Failure)
	}
}

// Cancellation during the check that follows the Gate ends the attempt as
// cancelled, whatever the verdict was.
func TestCancellationDuringTheCheckAfterTheGateCancelsTheAttempt(t *testing.T) {
	for name, script := range map[string]string{"green": "true", "red": "false"} {
		t.Run(name, func(t *testing.T) {
			d, a := gatedWriter(t, script, func(t *testing.T, dir string) { isoWrite(t, dir, "src/in.txt", "changed\n") })
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			workspaces := newGitWorkspaces(t)
			calls := 0
			cancelled := deliveredSeam{gitWorkspaces: workspaces, delivered: func(ctx context.Context, w runtime.Workspace) ([]string, error) {
				if calls++; calls < 2 {
					return workspaces.Delivered(ctx, w)
				}
				cancel()
				return nil, errors.New("git was stopped")
			}}
			result, err := runtime.Run(ctx, d, nil, compose(a), containedOptions(cancelled, graph.PolicyModeEnforce))
			if err != nil {
				t.Fatal(err)
			}
			node, _ := nodeOf(result, "a")
			if node.State != run.NodeCancelled || !slices.Equal(attemptOutcomes(result), []string{"cancelled"}) || len(a.calls) != 1 {
				t.Fatalf("node %+v outcomes %v", node, attemptOutcomes(result))
			}
		})
	}
}

// A worktree that already failed as replaced is not read for paths.write.
func TestReplacedWorktreeKeepsItsOwnError(t *testing.T) {
	d, a := oneWriter(t, writtenRepo(t), func(t *testing.T, dir string) {
		isoWrite(t, dir, "stray.txt", "x\n")
		isoWrite(t, dir, ".git", "gitdir: elsewhere\n")
	})
	result := runContained(t, d, compose(a), containedOptions(newGitWorkspaces(t), graph.PolicyModeEnforce))
	if codes := finishedNode(t, result).DiagnosticCodes; !slices.Equal(codes, []string{"E_WORKSPACE_REPLACED"}) {
		t.Fatalf("codes = %v", codes)
	}
	if len(violationsOf(result.Events, "a")) != 0 || len(eventsOf(result, events.WorkspaceIntegrated)) != 0 {
		t.Fatal("a replaced worktree was inspected or integrated")
	}
}

// A nested repository cannot be delivered, so the node fails with that reason.
func TestNestedRepositoryFailsTheNodeWithItsReason(t *testing.T) {
	d, a := oneWriter(t, writtenRepo(t), func(t *testing.T, dir string) {
		nested := dir + "/src/nested"
		isoMkdir(t, dir, "src/nested")
		isoGit(t, nested, "init", "-q")
		isoWrite(t, nested, "n.txt", "n\n")
		isoGit(t, nested, "add", "n.txt")
		isoGit(t, nested, "commit", "-qm", "nested")
	})
	result := runContained(t, d, compose(a), containedOptions(newGitWorkspaces(t), graph.PolicyModeEnforce))
	node, _ := nodeOf(result, "a")
	if node.Failure == nil || !strings.Contains(node.Failure.Err.Error(), "nested Git repository") || len(eventsOf(result, events.WorkspaceIntegrated)) != 0 {
		t.Fatalf("failure = %+v", node.Failure)
	}
}

// A sibling's rename can move a unit's own, permitted change out of its rules.
//
// roadmap: F3.9-AC1
func TestIntegrateRefusalAfterASiblingRenameSaysSo(t *testing.T) {
	src := writtenRepo(t)
	d := unitGraph(src, []string{"a", "z"}, "a", "z")
	writeOnly(d, "z", "src/**")
	a, _ := editAdapter(t, func(t *testing.T, in agent.AgentExecutionInput, _ int) bool {
		if in.Task == "a" {
			isoMkdir(t, in.Workspace, "moved")
			isoRename(t, in.Workspace, "src/in.txt", "moved/in.txt")
			return true
		}
		isoWrite(t, in.Workspace, "src/in.txt", "changed\n")
		return true
	})
	result := runContained(t, d, compose(a), containedOptions(newGitWorkspaces(t), graph.PolicyModeEnforce))
	requireContainedBlock(t, result, "z", "moved/in.txt")
	node, _ := nodeOf(result, "z")
	if !strings.Contains(node.Failure.Err.Error(), "merging with another unit's rename") {
		t.Fatalf("failure text = %q", node.Failure.Err)
	}
}
