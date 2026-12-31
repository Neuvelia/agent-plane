package runtime

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// schedule is what running the unfinished nodes of a started run needs; Run and
// Resume share it.
type schedule struct {
	machine      *runMachine
	executor     Executor
	definition   *graph.Definition
	prepared     runPreparation
	dependencies map[string][]string
	// retried and runStart are what a resume searches for before its first node
	// (secret_left.go); a new run has neither.
	retried  []string
	runStart secrets.RunStart
}

// execute arms the run limit (zero means none) and the cancel fact, then runs
// the started run to its end. ctx is the run context.
func (s schedule) execute(ctx context.Context, limit runDeadline) run.Result {
	defer limit.arm(s.machine.cancelRun)()
	defer context.AfterFunc(ctx, s.machine.requestRunCancel)()
	// Before any node starts, so that none of this process is in what is found,
	// and inside the run limit.
	s.machine.searchLeft(ctx, s.retried, s.runStart)
	for !s.round(ctx) {
	}
	return s.machine.snapshot()
}

// round promotes the ready nodes and runs one batch with its retries. It
// reports whether it ended the run.
func (s schedule) round(ctx context.Context) bool {
	m := s.machine
	if m.endStopped(ctx) {
		return true
	}
	failures := m.promoteReady(ctx, s.prepared.plan, s.prepared.graphInputs, s.dependencies)
	if len(failures) > 0 {
		m.endFailed(ctx, failures[0])
		return true
	}
	if m.endStopped(ctx) {
		return true
	}
	batch := m.nextBatch(min(s.prepared.limit, len(m.ids)))
	if len(batch) == 0 {
		s.endIdle(ctx)
		return true
	}
	if m.logLost() {
		m.endFailed(ctx, &run.Failure{Kind: run.FailureScheduler, Err: errLogLost})
		return true
	}
	s.runBatch(ctx, batch)
	return s.endAfterBatch(ctx)
}

// endStopped ends the run as cancelled once the run context is done, or leaves
// it unfinished after a hangup of a resumable run.
func (m *runMachine) endStopped(ctx context.Context) bool {
	if ctx.Err() == nil {
		return false
	}
	if m.suspending() {
		m.endSuspended()
		return true
	}
	m.cancelUnstarted()
	m.finish(ctx, run.RunCancelled)
	return true
}

func (m *runMachine) endFailed(ctx context.Context, failure *run.Failure) {
	m.result.Failure = failure
	m.skipUnstarted()
	m.finish(ctx, run.RunFailed)
}

// endIdle ends a run that has nothing left to start.
func (s schedule) endIdle(ctx context.Context) {
	m := s.machine
	if !m.allSucceeded() {
		m.endFailed(ctx, &run.Failure{Kind: run.FailureScheduler, Err: errors.New("no runnable nodes remain in validated graph")})
		return
	}
	outputs, resolution := s.prepared.plan.ResolveGraphOutputs(m.outputs)
	if !resolution.Valid() {
		m.result.Failure = &run.Failure{Kind: run.FailureGraphOutput, Diagnostics: resolution.Diagnostics}
		m.finish(ctx, run.RunFailed)
		return
	}
	m.result.Outputs = sortedPortValues(outputs)
	m.finish(ctx, run.RunSucceeded)
}

func newBatchState() batchState {
	return batchState{
		attempts:  map[string]events.AttemptID{},
		numbers:   map[string]int{},
		feedbacks: map[string]*run.CorrectionFeedback{},
		baselines: map[string]*gitstate.Baseline{},
		diffs:     map[string]DiffSnapshot{},
		started:   map[string]time.Time{},
		ladders:   map[string]*tierLadder{},
		baselined: map[string]bool{},
	}
}

// runBatch runs batch and then the bounded retries of its nodes.
func (s schedule) runBatch(ctx context.Context, batch []string) {
	m := s.machine
	state := newBatchState()
	for len(batch) > 0 {
		results := m.runBatchWorkers(ctx, s.executor, batch, &state, s.prepared.redactionTemplate)
		retry := m.acceptBatchResults(ctx, s.definition, results, &state)
		m.releaseIsolated(ctx)
		if m.anyFailed() || ctx.Err() != nil {
			for _, id := range retry {
				m.stopNode(id)
				m.closeUnscannedWindow(ctx, id) // earlier attempts left it open for this retry
			}
			return
		}
		batch = retry
	}
}

func (m *runMachine) anyFailed() bool {
	for _, id := range m.ids {
		if m.nodes[id].State == run.NodeFailed {
			return true
		}
	}
	return false
}

// endAfterBatch cancels what the batch left running and ends the run after a
// failure or a cancellation. In a suspended run without a failed node, what is
// still running stays as it is.
func (s schedule) endAfterBatch(ctx context.Context) bool {
	m := s.machine
	m.takeFailure()
	if m.result.Failure == nil && ctx.Err() != nil && m.suspending() {
		m.endSuspended()
		return true
	}
	for _, id := range m.ids {
		if m.nodes[id].State == run.NodeRunning && !slices.Contains(m.waiting, id) {
			m.transitionNode(id, run.NodeCancelled)
		}
	}
	if m.result.Failure != nil {
		m.skipUnstarted()
		m.finish(ctx, run.RunFailed)
		return true
	}
	return m.endStopped(ctx)
}

// takeFailure makes the failure of the first failed node by ID the run's.
func (m *runMachine) takeFailure() {
	for _, id := range m.ids {
		if node := m.nodes[id]; node.State == run.NodeFailed {
			m.result.Failure = node.Failure
			return
		}
	}
}
