package resume

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/run"
)

const nodeTypeHuman = "human"

// Plan is what a resume does. Every node of the graph is in exactly one of
// Kept, Pending, Uncertain, Waiting and Settled; Retried is a subset of
// Uncertain. Lists are sorted by node ID and never nil.
type Plan struct {
	// Finish is set when the resume only ends the run as cancelled with this
	// reason and starts no node: a run cancel was pending, or the run limit is
	// used up. Retried and Decisions are then empty.
	Finish    run.CancelReason
	Kept      []string
	Pending   []string
	Uncertain []string
	Retried   []string
	Waiting   []string
	// Settled holds the nodes that ended without success. They stay as they are.
	Settled   []SettledNode
	Decisions []Decision
	// Elapsed is the time spent running so far, a lower bound: the time between
	// a segment's last event and its crash is unknown.
	Elapsed time.Duration
	// Remaining is the rest of the run limit; nil when the run has no limit.
	Remaining *time.Duration
	// ResetIntegration is set when an uncertain unit reached the integration
	// ref; it is applied after run_resumed and before any node starts.
	ResetIntegration *IntegrationReset
}

// SettledNode is a node that ended failed, skipped or cancelled.
type SettledNode struct {
	NodeID string
	State  run.NodeState
}

// Decision is an answer given at resume time to a waiting human node.
type Decision struct {
	NodeID  string
	Approve bool
}

// Build plans the resume of the run recorded in log, which must be the run's
// complete event list as the store decoded it (see the package precondition). It
// returns a *Refusal when a precondition fails, a *SelectionError when a flag
// does not apply, and an error wrapping ErrInconsistentLog when the log cannot be trusted. The
// preconditions are checked in the order of F3.3 FR2, uncertain nodes last.
func Build(log []events.Event, facts Facts, selection Selection) (Plan, error) {
	if err := checkRun(log, facts); err != nil {
		return Plan{}, err
	}
	bindings, compiled := graph.CompileBindings(facts.Definition)
	if !compiled.Valid() {
		return Plan{}, errors.New("resume: the graph definition is not valid")
	}
	h, err := readHistory(log, facts.Definition)
	if err != nil {
		return Plan{}, err
	}
	classes := make(map[string]class, len(h.nodes))
	for id, node := range h.nodes {
		classes[id] = node.class(facts.Definition.Nodes[id].Type)
	}
	chosen, err := selectNodes(selection, classes)
	if err != nil {
		return Plan{}, err
	}
	plan := newPlan(h, classes)
	plan.applyRunLimit(facts.RunLimit)
	if err := checkValues(plan, h, bindings, facts); err != nil {
		return Plan{}, err
	}
	if plan.ResetIntegration, err = checkWorkspace(h, classes, facts); err != nil {
		return Plan{}, err
	}
	if plan.Finish != "" {
		return plan, nil
	}
	return applySelection(plan, chosen)
}

// checkRun checks the preconditions that need no classification.
func checkRun(log []events.Event, facts Facts) error {
	if !facts.LockAcquired {
		return &Refusal{Code: CodeLocked, Detail: "the run is still running in another process"}
	}
	if len(log) == 0 {
		return fmt.Errorf("%w: no events", ErrInconsistentLog)
	}
	for _, e := range log {
		if e.Type == events.RunFinished {
			return &Refusal{Code: CodeTerminal, Detail: "the run has finished; only an interrupted run can be resumed"}
		}
	}
	if !facts.Manifest {
		return &Refusal{Code: CodeValuesMissing, Detail: "the run has no launch manifest; only a run started with --resumable can be resumed"}
	}
	if recorded := log[0].GraphVersion; recorded == "" || recorded != facts.GraphVersion {
		return refuseGraphChanged(recorded, facts.GraphVersion)
	}
	return nil
}

func newPlan(h *history, classes map[string]class) Plan {
	plan := Plan{Finish: h.cancel, Kept: []string{}, Pending: []string{}, Uncertain: []string{}, Retried: []string{}, Waiting: []string{}, Settled: []SettledNode{}, Decisions: []Decision{}, Elapsed: h.elapsed}
	ids := make([]string, 0, len(classes))
	for id := range classes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		switch classes[id] {
		case classKept:
			plan.Kept = append(plan.Kept, id)
		case classPending:
			plan.Pending = append(plan.Pending, id)
		case classUncertain:
			plan.Uncertain = append(plan.Uncertain, id)
		case classWaiting:
			plan.Waiting = append(plan.Waiting, id)
		case classSettled:
			plan.Settled = append(plan.Settled, SettledNode{NodeID: id, State: h.nodes[id].terminal})
		}
	}
	return plan
}

// applyRunLimit records what is left of the run limit and turns a used-up limit
// into a finish. A recorded cancel came first, so it keeps its reason.
func (p *Plan) applyRunLimit(limit *time.Duration) {
	if limit == nil {
		return
	}
	remaining := max(*limit, 0) - p.Elapsed
	p.Remaining = &remaining
	if remaining <= 0 && p.Finish == "" {
		p.Finish = run.CancelRunTimeout
	}
}

// applySelection adds the operator's choices to a plan that starts nodes and
// refuses it while an uncertain node has no --retry.
func applySelection(plan Plan, chosen selected) (Plan, error) {
	undecided := []string{}
	for _, id := range plan.Uncertain {
		if chosen.retry[id] {
			plan.Retried = append(plan.Retried, id)
		} else {
			undecided = append(undecided, id)
		}
	}
	if len(undecided) > 0 {
		return Plan{}, refuseUncertain(undecided)
	}
	for _, id := range plan.Waiting {
		if approve, decided := chosen.decisions[id]; decided {
			plan.Decisions = append(plan.Decisions, Decision{NodeID: id, Approve: approve})
		}
	}
	return plan, nil
}
