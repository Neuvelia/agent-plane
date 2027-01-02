package runtime

import (
	"context"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// batchState belongs to the coordinator and survives retries of one batch.
type batchState struct {
	attempts  map[string]events.AttemptID
	numbers   map[string]int
	feedbacks map[string]*run.CorrectionFeedback
	baselines map[string]*gitstate.Baseline
	diffs     map[string]DiffSnapshot // previous attempt's after snapshot
	started   map[string]time.Time    // timestamp of the open attempt's attempt_started
	ladders   map[string]*tierLadder  // only nodes whose loop declares tiers
	baselined map[string]bool         // nodes whose check baseline has started
}

// startedRound is the running workers of one round. Each sends one result.
type startedRound struct {
	completed chan completedNode
	ids       []string
}

// startRound starts the workers of one round in the order of batch. A node that
// cannot start has reached its terminal state and has no worker.
//
//nolint:gocognit,gocyclo,funlen // legacy size, split in stage 3c of docs/audits/2026-11-16-clean-architecture-refactor-plan.md
func (m *runMachine) startRound(ctx context.Context, executor Executor, batch []string, state *batchState, redactor *logRedactor) startedRound {
	// Only workers run concurrently; the coordinator owns every state and
	// output map. Buffering lets a worker return while the coordinator is busy.
	completed := make(chan completedNode, len(batch))
	started := make([]string, 0, len(batch))
	for _, id := range batch {
		if ctx.Err() != nil {
			break
		}
		if m.nodes[id].State == run.NodeReady {
			proceed, stop := m.startReady(id)
			if stop {
				break // Run ends the run
			}
			if !proceed {
				continue
			}
		}
		if m.logLost() {
			m.endUnlogged(ctx, id)
			continue
		}
		if m.needsWorktree(id) {
			if e := m.prepareIsolated(ctx, id); e != nil {
				m.endUnprepared(ctx, id, e)
				continue
			}
			if m.logLost() { // workspace_prepared is not in the log
				m.endUnlogged(ctx, id)
				continue
			}
		}
		if state.takeBaseline(id, m.definition.Nodes[id].Loop) {
			request, resolved := m.workOf(id, state, redactor), m.resolved[id]
			nodeCtx := m.gitContext(ctx, request)
			go func() {
				completed <- m.stamped(m.scanned(nodeCtx, request, func() completedNode { return m.runBaseline(nodeCtx, executor, request, resolved) }))
			}()
			started = append(started, id)
			continue
		}
		if l := m.definition.Nodes[id].Loop; l != nil {
			aid, e := m.attemptIDs.NewAttemptID()
			if e != nil {
				m.endUnstartedAttempt(ctx, id, e)
				continue
			}
			if m.units[id] != nil {
				if e := m.units.begin(id, aid); e != nil {
					m.endUnstartedAttempt(ctx, id, e)
					continue
				}
			}
			state.attempts[id] = aid
			begin := events.Event{Type: events.AttemptStarted, NodeID: id, NodeRunID: m.nodes[id].NodeRunID, AttemptID: aid, Payload: state.startAttempt(id, l)}
			if !m.unlessSuspended(func() { state.started[id] = m.appendEvent(begin).Timestamp }) {
				continue
			}
			m.appendEvent(events.Event{Type: events.AttemptInput, NodeID: id, NodeRunID: m.nodes[id].NodeRunID, AttemptID: aid, Payload: attemptInput(m.definition.Nodes[id], m.resolved[id], state.feedbacks[id], redactor)})
			if m.logLost() {
				m.appendEvent(events.Event{Type: events.AttemptFinished, NodeID: id, NodeRunID: m.nodes[id].NodeRunID, AttemptID: aid, Payload: events.AttemptFinishedPayload{Outcome: "execution_error", DurationMS: new(int64)}}) // no worker ran it
				m.endUnlogged(ctx, id)
				continue
			}
		}
		request, resolved := m.workOf(id, state, redactor), m.resolved[id]
		nodeCtx := m.gitContext(ctx, request)
		aid, feedback, baseline, number, carried := state.attempts[id], state.feedbacks[id], state.baselines[id], state.numbers[id], state.diffs[id]
		if loop := m.definition.Nodes[id].Loop; loop != nil {
			request.endsLoop = state.forecast(id, loop)
		}
		go func(id string) {
			completed <- m.stamped(m.scanned(nodeCtx, request, func() completedNode {
				return m.cycle(nodeCtx, executor, request, resolved, aid, number, feedback, baseline, carried)
			}))
		}(id)
		started = append(started, id)
	}
	return startedRound{completed: completed, ids: started}
}

// endUnstartedAttempt fails a running node whose next attempt could not begin
// and closes the scan window that its baseline or earlier attempts left open.
func (m *runMachine) endUnstartedAttempt(ctx context.Context, id string, err error) {
	m.nodes[id].Failure = &run.Failure{NodeID: id, Kind: run.FailureScheduler, Err: err}
	m.transitionNode(id, run.NodeFailed)
	m.closeUnscannedWindow(ctx, id)
}

// ranFor is the duration_ms of an attempt: from its attempt_started until its
// worker returned. A wall clock that steps back gives zero, not a negative.
func ranFor(started, ended time.Time) *int64 {
	ms := max(ended.Sub(started).Milliseconds(), 0)
	return &ms
}

// stamped marks the moment the calling worker finished its node.
func (m *runMachine) stamped(work completedNode) completedNode {
	work.endedAt = m.clock.Now()
	return work
}

// workOf describes the node a worker runs next: the current tier's view of it,
// moved into its worktree when it is isolated.
func (m *runMachine) workOf(id string, state *batchState, redactor *logRedactor) nodeWork {
	node, isolated := state.attemptNode(id, m.definition.Nodes[id]), m.directoriesOf(id)
	if path := isolated.root(); path != "" {
		node = isolated.placement.apply(node, path)
	}
	return nodeWork{id: id, node: node, redactor: redactor, isolated: isolated}
}

// gitContext gives the Git calls made for an isolated node the line endings of
// its source (ADR-0082 section 1a); a node in the shared checkout gets none.
func (m *runMachine) gitContext(ctx context.Context, request nodeWork) context.Context {
	if request.isolated.root() == "" {
		return ctx
	}
	return gitstate.WithLineEndings(ctx, m.isolation.source.LineEndings)
}
