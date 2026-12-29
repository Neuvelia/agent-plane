package runtime_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// Errors that a node reports while the hangup stops it. They say nothing about
// the node (ADR-0091 decisions 1 and 4).

var errOfTheCLI = errors.New("the agent CLI reported an error of its own")

// endedStop is the error of a call whose process tree was ended.
type endedStop struct{ error }

func (endedStop) ProcessTermination() *proctree.Outcome {
	return &proctree.Outcome{Method: proctree.MethodGraceful}
}

// stoppedWith waits for the stop and returns err instead of the context error.
func stoppedWith(stop func(), err error) func(context.Context, string) error {
	return func(ctx context.Context, _ string) error {
		stop()
		<-ctx.Done()
		return err
	}
}

// roadmap: F3.4-AC1, F3.4-AC2, F3.3-AC2
func TestOwnErrorDuringTheHangupLeavesTheNodeUncertain(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	s := runSuspended(t, ctx, oneNode(), &scripted{hook: stoppedWith(hangUp, endedStop{errOfTheCLI})}, nil)
	s.assertSuspended(t, "process_terminated work")
	if got := s.uncertain(t, oneNode()); !slices.Equal(got, []string{"work"}) {
		t.Fatalf("uncertain %v", got)
	}
}

// The same error in a run that is cancelled for good keeps failing its node.
//
// roadmap: F3.4-AC2
func TestOwnErrorDuringAPlainCancelStillFailsTheNode(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	interrupt := func() { cancel(run.CancelCause{Reason: run.CancelInterrupt}) }
	s := runSuspended(t, ctx, oneNode(), &scripted{hook: stoppedWith(interrupt, errOfTheCLI)}, nil)
	if s.result.State != run.RunFailed || s.log.count(events.NodeFinished, "work") != 1 {
		t.Fatalf("run %s: %v", s.result.State, kinds(s.log.accepted))
	}
}

// roadmap: F3.4-AC2, F3.3-AC2
func TestOwnErrorOfALoopAttemptDuringTheHangup(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	adapter := newLoopAdapter()
	adapter.produce = func(ctx context.Context, _ agent.AgentExecutionInput, _ int) (agent.AgentExecutionOutput, error) {
		return agent.AgentExecutionOutput{}, stoppedWith(hangUp, errOfTheCLI)(ctx, "")
	}
	s := runSuspended(t, ctx, loopDefinition(3), compose(adapter), nil)
	assertCancelledAttempt(t, s)
}

// gateStoppedWith is a loop whose embedded Gate returns its own error during the
// hangup, without a check.
type gateStoppedWith struct {
	composition
	hangUp func()
}

func (g gateStoppedWith) ExecuteNodeObserved(ctx context.Context, id string, node graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	if node.Type == "gate" {
		return nil, nil, stoppedWith(g.hangUp, errOfTheCLI)(ctx, id)
	}
	return g.composition.ExecuteNodeObserved(ctx, id, node, in, o)
}

// roadmap: F3.4-AC2, F3.3-AC2
func TestOwnErrorOfAnEmbeddedGateDuringTheHangup(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	s := runSuspended(t, ctx, loopDefinition(3), gateStoppedWith{compose(newLoopAdapter()), hangUp}, nil)
	assertCancelledAttempt(t, s)
}

// assertCancelledAttempt requires a suspended run whose log ends with the
// cancelled first attempt of work.
func assertCancelledAttempt(t *testing.T, s suspendedRun) {
	t.Helper()
	if s.result.State != run.RunInterrupted || s.log.count(events.AttemptStarted, "work") != 1 || s.log.count(events.NodeFinished, "work") != 0 {
		t.Fatalf("run %s (%+v): %v", s.result.State, s.result.Failure, kinds(s.log.accepted))
	}
	finished := nodeEvents(s.log.accepted, "work", events.AttemptFinished)
	if len(finished) != 1 || finished[0].Payload.(events.AttemptFinishedPayload).Outcome != "cancelled" {
		t.Fatalf("attempts %+v", finished)
	}
}
