package runtime

import (
	"context"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"sort"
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

// runBatchWorkers runs every node of batch once and returns the results sorted
// by node ID. Only workers run concurrently; the coordinator owns every state and
// output map.
func (m *runMachine) runBatchWorkers(ctx context.Context, executor Executor, batch []string, state *batchState, redactor *logRedactor) []completedNode {
	completed, started := m.startWorkers(ctx, executor, batch, state, redactor)
	return m.collectResults(completed, started)
}

// startWorkers starts a worker for each node of batch that can run and ends the
// nodes that cannot. It returns the channel of the results and how many of them
// will arrive. Buffering lets all workers return before result collection.
func (m *runMachine) startWorkers(ctx context.Context, executor Executor, batch []string, state *batchState, redactor *logRedactor) (<-chan completedNode, int) {
	completed := make(chan completedNode, len(batch))
	started := 0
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
		if !m.readyToWork(ctx, id) {
			continue
		}
		work := m.nextWork(ctx, executor, id, state, redactor)
		if work == nil {
			continue
		}
		go func() { completed <- work() }()
		started++
	}
	return completed, started
}

// collectResults waits for the results of all started workers.
func (m *runMachine) collectResults(completed <-chan completedNode, started int) []completedNode {
	results := make([]completedNode, 0, started)
	for range started {
		result := <-completed
		m.nodeEnded[result.id] = result.endedAt
		results = append(results, result)
	}
	sort.Slice(results, func(i, j int) bool { return results[i].id < results[j].id })
	return results
}

// readyToWork reports whether a started node may work: its start is in the log
// and its worktree, if it needs one, exists. Otherwise it ends the node.
func (m *runMachine) readyToWork(ctx context.Context, id string) bool {
	if m.logLost() {
		m.endUnlogged(ctx, id)
		return false
	}
	if !m.needsWorktree(id) {
		return true
	}
	if e := m.prepareIsolated(ctx, id); e != nil {
		m.endUnprepared(ctx, id, e)
		return false
	}
	if m.logLost() { // workspace_prepared is not in the log
		m.endUnlogged(ctx, id)
		return false
	}
	return true
}

// nextWork returns what the worker of a running node does next: the check
// baseline of its loop, its next attempt or its only execution. It is nil when
// the attempt could not begin. The coordinator reads all shared state here; the
// returned function runs on the worker.
func (m *runMachine) nextWork(ctx context.Context, executor Executor, id string, state *batchState, redactor *logRedactor) func() completedNode {
	loop := m.definition.Nodes[id].Loop
	if state.takeBaseline(id, loop) {
		request, resolved := m.workOf(id, state, redactor), m.resolved[id]
		nodeCtx := m.gitContext(ctx, request)
		return func() completedNode {
			return m.stamped(m.scanned(nodeCtx, request, func() completedNode { return m.runBaseline(nodeCtx, executor, request, resolved) }))
		}
	}
	if loop != nil && !m.beginAttempt(ctx, id, state, redactor) {
		return nil
	}
	request, resolved := m.workOf(id, state, redactor), m.resolved[id]
	nodeCtx := m.gitContext(ctx, request)
	aid, feedback, baseline, number, carried := state.attempts[id], state.feedbacks[id], state.baselines[id], state.numbers[id], state.diffs[id]
	if loop != nil {
		request.endsLoop = state.forecast(id, loop)
	}
	return func() completedNode {
		return m.stamped(m.scanned(nodeCtx, request, func() completedNode {
			return m.cycle(nodeCtx, executor, request, resolved, aid, number, feedback, baseline, carried)
		}))
	}
}

// beginAttempt opens the next attempt of a running loop node and records its
// start and input. It reports false when no worker may run the attempt: the node
// has ended, or a hangup suspended the run.
func (m *runMachine) beginAttempt(ctx context.Context, id string, state *batchState, redactor *logRedactor) bool {
	node, nodeRunID := m.definition.Nodes[id], m.nodes[id].NodeRunID
	aid, e := m.attemptIDs.NewAttemptID()
	if e != nil {
		m.endUnstartedAttempt(ctx, id, e)
		return false
	}
	if m.units[id] != nil {
		if e := m.units.begin(id, aid); e != nil {
			m.endUnstartedAttempt(ctx, id, e)
			return false
		}
	}
	state.attempts[id] = aid
	begin := events.Event{Type: events.AttemptStarted, NodeID: id, NodeRunID: nodeRunID, AttemptID: aid, Payload: state.startAttempt(id, node.Loop)}
	if !m.unlessSuspended(func() { state.started[id] = m.appendEvent(begin).Timestamp }) {
		return false
	}
	m.appendEvent(events.Event{Type: events.AttemptInput, NodeID: id, NodeRunID: nodeRunID, AttemptID: aid, Payload: attemptInput(node, m.resolved[id], state.feedbacks[id], redactor)})
	if m.logLost() {
		m.appendEvent(events.Event{Type: events.AttemptFinished, NodeID: id, NodeRunID: nodeRunID, AttemptID: aid, Payload: events.AttemptFinishedPayload{Outcome: attemptExecutionError, DurationMS: new(int64)}}) // no worker ran it
		m.endUnlogged(ctx, id)
		return false
	}
	return true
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
