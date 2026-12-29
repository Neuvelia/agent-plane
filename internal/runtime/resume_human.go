package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// Human nodes of a resume (F3.3 T5): a waiting node continues its node run, and
// the decisions given with the resume answer the nodes they name.

// restoreWaiting puts the waiting nodes back where the interruption left them:
// running under their node run, with the request they recorded. No event is
// appended for that. They count their duration like any unfinished node, from
// node_started to their last recorded event.
func (m *runMachine) restoreWaiting(r resumedRun) {
	m.asked = map[string]events.ApprovalRequestedPayload{}
	for _, id := range r.Plan.Waiting {
		recorded, node := r.recorded.Nodes[id], m.nodes[id]
		node.NodeRunID, node.State = recorded.NodeRunID, run.NodeRunning
		m.nodeStarted[id] = m.clock.Now().Add(-recorded.RanFor)
		m.asked[id] = *recorded.Request // waiting means the node asked
	}
	m.waiting = slices.Clone(r.Plan.Waiting)
}

// takeWaiting removes and returns at most limit waiting nodes, in ID order.
func (m *runMachine) takeWaiting(limit int) []string {
	taken := min(limit, len(m.waiting))
	batch := append(make([]string, 0, limit), m.waiting[:taken]...)
	m.waiting = m.waiting[taken:]
	return batch
}

// cancelWaiting ends the waiting nodes that no batch took when the run ends, as
// cancelled: each of them had started.
func (m *runMachine) cancelWaiting() {
	for _, id := range m.takeWaiting(len(m.waiting)) {
		m.transitionNode(id, run.NodeCancelled)
	}
}

// checkDecisions refuses a decision that no node of this resume would read: each
// names, once, a human node that waits, is pending or is retried.
func checkDecisions(definition *graph.Definition, plan resume.Plan) error {
	asked := slices.Concat(plan.Waiting, plan.Pending, plan.Retried)
	seen := map[string]bool{}
	for _, decision := range plan.Decisions {
		id := decision.NodeID
		if seen[id] || !slices.Contains(asked, id) || definition.Nodes[id].Type != nodeTypeHuman {
			return fmt.Errorf("resume: the decision for node %q would not be read", id)
		}
		seen[id] = true
	}
	return nil
}

// unanswered lists, sorted, the human nodes this resume asks without a planned
// decision: only those need Options.Decisions.
func (r resumedRun) unanswered() []string {
	var ids []string
	for _, id := range slices.Concat(r.Plan.Waiting, r.Plan.Pending, r.Plan.Retried) {
		planned := func(d resume.Decision) bool { return d.NodeID == id }
		if r.definition.Nodes[id].Type == nodeTypeHuman && !slices.ContainsFunc(r.Plan.Decisions, planned) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// decisions is Options.Decisions behind the decisions of the plan.
func (r resumedRun) decisions() DecisionProvider {
	given := make(map[string]bool, len(r.Plan.Decisions))
	for _, decision := range r.Plan.Decisions {
		given[decision.NodeID] = decision.Approve
	}
	return plannedDecisions{given: given, comment: r.DecisionComment, others: r.options.Decisions}
}

// plannedDecisions answers the nodes of given and asks others for any other one.
type plannedDecisions struct {
	given   map[string]bool // node ID -> approve
	comment string
	others  DecisionProvider // nil when given covers every node that asks
}

// Decide implements DecisionProvider.
func (p plannedDecisions) Decide(ctx context.Context, request run.ApprovalRequest) (run.Decision, error) {
	if approve, ok := p.given[request.NodeID]; ok {
		return run.Decision{Approve: approve, Comment: p.comment}, nil
	}
	if p.others == nil {
		return run.Decision{}, errors.New("no decision provider")
	}
	return p.others.Decide(ctx, request)
}
