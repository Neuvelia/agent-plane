package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// A change of Git control files that the guard observed while the hangup stopped
// the agent is the node's own failure (ADR-0091 section 3).

// endedAgent is the error of an agent CLI that was stopped.
type endedAgent struct{ endedStop }

func (e endedAgent) Unwrap() error { return e.error }

// guardedStop is the error of a stopped agent CLI whose Git guard found a change.
func guardedStop() error {
	return endedAgent{endedStop{fmt.Errorf("agent: %w", &run.GitControlChange{})}}
}

// joinedStop is guardedStop beside everything else that the stop can report.
func joinedStop() error {
	return errors.Join(context.Canceled, errOfTheCLI, endedStop{errOfTheCLI}, guardedStop())
}

// requireFailedByFinding requires the run to have failed by the finding in id.
func requireFailedByFinding(t *testing.T, s suspendedRun, id string) {
	t.Helper()
	failure := s.result.Failure
	var changed *run.GitControlChange
	if s.result.State != run.RunFailed || failure == nil || failure.NodeID != id || !errors.As(failure.Err, &changed) {
		t.Fatalf("run %s, failure %+v: %v", s.result.State, failure, kinds(s.log.accepted))
	}
	if got := s.after(t); !slices.Contains(got, "node_finished "+id) || got[len(got)-1] != "run_finished" {
		t.Fatalf("after the hangup: %v", got)
	}
}

// roadmap: F3.4-AC2, F3.3-AC2
func TestGitControlChangeDuringTheHangupFailsTheNode(t *testing.T) {
	for name, err := range map[string]error{"alone": guardedStop(), "joined with the errors of the stop": joinedStop()} {
		t.Run(name, func(t *testing.T) {
			ctx, hangUp := hangupContext(t)
			s := runSuspended(t, ctx, oneNode(), &scripted{hook: stoppedWith(hangUp, err)}, nil)
			requireFailedByFinding(t, s, "work")
		})
	}
}

// The attempt is no cancelled one, and none follows it.
//
// roadmap: F3.4-AC2, F3.3-AC2
func TestGitControlChangeOfALoopAttemptDuringTheHangup(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	adapter := newLoopAdapter()
	adapter.produce = stoppedAgent(hangUp, joinedStop())
	s := runSuspended(t, ctx, loopDefinition(3), compose(adapter), nil)
	requireFailedByFinding(t, s, "work")
	requireFailedAttempt(t, s, "work")
}

// The check of an isolated agent's paths.write, which the hangup prevented, adds
// the error of the stop to the finding and must not hide it.
//
// roadmap: F3.4-AC2, F3.9-AC1
func TestGitControlChangeOfAContainedAgentDuringTheHangup(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	definition, adapter := oneWriter(t, writtenRepo(t), nil)
	adapter.produce = stoppedAgent(hangUp, guardedStop())
	options := containedOptions(newGitWorkspaces(t), graph.PolicyModeEnforce)
	s := runSuspended(t, ctx, definition, compose(adapter), func(o *runtime.Options) {
		options.Persist, options.AcceptedValues = o.Persist, o.AcceptedValues
		*o = options
	})
	requireFailedByFinding(t, s, "a")
	requireFailedAttempt(t, s, "a")
}

// A cancel that ends the run for good keeps its behaviour: the finding fails the
// node, unless its error also says that the call was cancelled.
//
// roadmap: F3.4-AC2
func TestGitControlChangeDuringAPlainCancelIsUnchanged(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want run.State
	}{
		"alone":                {guardedStop(), run.RunFailed},
		"joined with the stop": {joinedStop(), run.RunCancelled},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			interrupt := func() { cancel(run.CancelCause{Reason: run.CancelInterrupt}) }
			s := runSuspended(t, ctx, oneNode(), &scripted{hook: stoppedWith(interrupt, c.err)}, nil)
			if s.result.State != c.want || s.log.count(events.RunInterrupted, "") != 0 {
				t.Fatalf("run %s: %v", s.result.State, kinds(s.log.accepted))
			}
		})
	}
}

// stoppedAgent is a producer that the stop ends with err.
func stoppedAgent(stop func(), err error) producer {
	return func(ctx context.Context, _ agent.AgentExecutionInput, _ int) (agent.AgentExecutionOutput, error) {
		return agent.AgentExecutionOutput{}, stoppedWith(stop, err)(ctx, "")
	}
}

func requireFailedAttempt(t *testing.T, s suspendedRun, id string) {
	t.Helper()
	finished := nodeEvents(s.log.accepted, id, events.AttemptFinished)
	if len(finished) != 1 || finished[0].Payload.(events.AttemptFinishedPayload).Outcome != "execution_error" {
		t.Fatalf("attempts %+v", finished)
	}
}
