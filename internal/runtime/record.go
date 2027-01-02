package runtime

import (
	"context"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// recordRound records each result of a started round when the coordinator
// receives it, so finished work is durable while siblings still run (ADR-0106).
// It returns after the last result, with the nodes eligible for another bounded
// attempt in node-ID order.
func (m *runMachine) recordRound(ctx context.Context, definition *graph.Definition, round startedRound, state *batchState) []string {
	var retry []string
	turns := m.integrationTurns(round.ids)
	for range round.ids {
		work := <-round.completed
		m.nodeEnded[work.id] = work.endedAt
		for _, next := range turns.release(work, m.wouldIntegrate(ctx, work)) {
			if m.recordResult(ctx, definition, next, state) {
				retry = append(retry, next.id)
			}
		}
	}
	slices.Sort(retry)
	return retry
}

// recordResult records the policy and scan facts of one result, accepts it, and
// closes the scan window of a node that gets no other attempt, with no fact of
// another node in between. A block that the facts decide is set on the same work
// that is then accepted. It reports whether the node gets another attempt.
func (m *runMachine) recordResult(ctx context.Context, definition *graph.Definition, work completedNode, state *batchState) bool {
	m.recordPolicyBlock(work)
	m.recordWorkspaceScan(&work)
	if m.acceptResult(ctx, definition, work, state) {
		return true
	}
	m.closeUnscannedWindow(ctx, work.id)
	return false
}

// integrationTurns keeps the integration order of a round that of its node IDs,
// whatever ends first: the order decides the commits and which of two
// conflicting units fails (ADR-0024 decision 3, ADR-0106 decision 2).
type integrationTurns struct {
	running []string        // isolated units whose worker has not returned
	held    []completedNode // results that wait for their turn, by node ID
}

func (m *runMachine) integrationTurns(started []string) *integrationTurns {
	turns := &integrationTurns{}
	for _, id := range started {
		if m.isolation.nodes[id] {
			turns.running = append(turns.running, id)
		}
	}
	return turns
}

// release takes one returned result and gives back those to record now. A
// result that integrates waits until every isolated unit with a lower node ID
// has returned; any other result gives up its turn. Nothing stays held after the
// last result of the round.
func (t *integrationTurns) release(work completedNode, integrates bool) []completedNode {
	t.running = slices.DeleteFunc(t.running, func(id string) bool { return id == work.id })
	var ready []completedNode
	if integrates {
		at, _ := slices.BinarySearchFunc(t.held, work.id, func(held completedNode, id string) int { return strings.Compare(held.id, id) })
		t.held = slices.Insert(t.held, at, work)
	} else {
		ready = append(ready, work)
	}
	for len(t.held) > 0 && !t.lowerRuns(t.held[0].id) {
		ready = append(ready, t.held[0])
		t.held = t.held[1:]
	}
	return ready
}

func (t *integrationTurns) lowerRuns(id string) bool {
	return slices.ContainsFunc(t.running, func(running string) bool { return running < id })
}

// wouldIntegrate reports whether acceptResult will try to integrate the unit of
// work. Once the run is stopped it integrates nothing (isolatedDirectories.check).
func (m *runMachine) wouldIntegrate(ctx context.Context, work completedNode) bool {
	return ctx.Err() == nil && m.isolation.nodes[work.id] && work.loopBaseline == nil && work.err == nil &&
		work.check != nil && !work.checkInvalid && work.check.Verdict == events.CheckGreen &&
		work.blocked == nil && !m.scanBlocks(work)
}
