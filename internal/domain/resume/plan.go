package resume

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

const nodeTypeHuman = "human"

// Plan is what a resume does. Every node of the graph is in exactly one of
// Kept, Pending, Uncertain, Waiting and Settled; Retried is a subset of
// Uncertain. Lists are sorted by node ID and never nil.
type Plan struct {
	// Finish says whether the resume only ends the run and starts no node, and
	// how: a node had failed, a run cancel was pending, the run limit is used up,
	// or a graph output reads a kept node without a recorded value. Retried and
	// Decisions are then empty and ResetIntegration is nil.
	Finish    Finish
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
	// Untouched is set only when Finish ends the run and the integration ref was
	// not seen at the kept tip; the caller reports it and leaves the ref alone.
	Untouched *UntouchedIntegration
	// Warnings name what the process record, the secrets and the leftovers of
	// retried nodes cannot rule out; the resume goes on, and the caller shows
	// them.
	Warnings []Warning
}

// SettledNode is a node that ended failed, skipped or cancelled.
type SettledNode struct {
	NodeID string
	State  run.NodeState
}

// Decision is an answer given at resume time to a human node that waits, or
// that will ask when it runs: a pending one or one in Retried.
type Decision struct {
	NodeID  string
	Approve bool
}

// Build plans the resume of the run recorded in log, which must be the run's
// complete event list as the store decoded it (see the package precondition). It
// returns a *Refusal when a precondition fails, a *SelectionError when a flag
// does not apply, and an error wrapping ErrInconsistentLog when the log cannot be trusted. The
// preconditions are checked in the order of F3.3 FR2: lock and terminal, live
// processes, manifest and graph, views (F3.1b), flags, values, workspace, nodes that the policy
// blocked, uncertain nodes, what abandoned node runs left outside their scope. A
// plan that only finishes the run skips the value, workspace, integration ref,
// policy-block, uncertain-node and leftover checks: it starts no node.
func Build(log []events.Event, facts Facts, selection Selection) (Plan, error) {
	warnings, err := checkRun(log, facts)
	if err != nil {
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
		classes[id] = node.class()
	}
	chosen, err := selectNodes(selection, classes, facts.Definition.Nodes)
	if err != nil {
		return Plan{}, err
	}
	plan := newPlan(h, classes)
	plan.Warnings = warnings
	plan.Warnings = append(plan.Warnings, recordedDecisionWarnings(h, classes)...)
	plan.Warnings = append(plan.Warnings, slices.Concat(leftWarnings(facts.LeftWorktrees), h.unitRefWarnings(classes, facts.Integration))...)
	plan.applyRunLimit(facts.RunLimit)
	if err := plan.applyUnrecordedOutputs(h, bindings); err != nil {
		return Plan{}, err
	}
	if plan.Finish.Ends() {
		plan.Untouched = untouchedIntegration(h, classes, facts.Integration)
		plan.Warnings = append(plan.Warnings, unrecordedWarnings(plan.Finish, facts.Definition.Outputs)...)
		return plan, nil
	}
	if err := checkValues(plan, h, bindings, facts); err != nil {
		return Plan{}, err
	}
	if plan.ResetIntegration, err = checkWorkspace(h, classes, facts); err != nil {
		return Plan{}, err
	}
	if err := checkPolicyBlocks(h, plan.Uncertain); err != nil {
		return Plan{}, err
	}
	if facts.Redacted || len(facts.Definition.Secrets) > 0 {
		plan.Warnings = append(plan.Warnings, secretsWarning())
	}
	decided := h.decided(plan.Uncertain)
	if plan, err = applySelection(plan, chosen, uncertainNotes{decided: decided, worktrees: facts.Worktrees}); err != nil {
		return Plan{}, err
	}
	leftovers, err := checkLeftovers(log, facts, plan.Retried)
	if err != nil {
		return Plan{}, err
	}
	plan.Warnings = append(plan.Warnings, leftovers...)
	plan.Warnings = append(plan.Warnings, decisionWarnings(plan.Retried, decided)...)
	plan.Warnings = append(plan.Warnings, discardWarnings(plan.Retried, facts.Worktrees)...)
	return plan, nil
}

// checkRun checks the preconditions that need no classification and returns
// the warnings about processes.
func checkRun(log []events.Event, facts Facts) ([]Warning, error) {
	if err := checkOpen(log, facts.LockAcquired); err != nil {
		return nil, err
	}
	warnings, err := checkProcesses(string(log[0].RunID), facts.Processes)
	if err != nil {
		return nil, err
	}
	if !facts.Manifest {
		return nil, &Refusal{Code: CodeValuesMissing, Detail: "the run has no launch manifest; only a run started with --resumable can be resumed"}
	}
	if recorded := log[0].GraphVersion; recorded == "" || recorded != facts.GraphVersion {
		return nil, refuseGraphChanged(recorded, facts.GraphVersion)
	}
	if nodes := graph.ViewNodes(facts.Definition); len(nodes) > 0 {
		return nil, refuseViews(nodes)
	}
	return warnings, nil
}

// checkOpen checks that the run can be written to and has not finished.
func checkOpen(log []events.Event, locked bool) error {
	if !locked {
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
	return nil
}

func newPlan(h *history, classes map[string]class) Plan {
	plan := Plan{Finish: h.finishOf(), Kept: []string{}, Pending: []string{}, Uncertain: []string{}, Retried: []string{}, Waiting: []string{}, Settled: []SettledNode{}, Decisions: []Decision{}, Elapsed: h.elapsed}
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
// into a finish. A failed node or a recorded cancel keeps its own finish.
func (p *Plan) applyRunLimit(limit *time.Duration) {
	if limit == nil {
		return
	}
	remaining := max(*limit, 0) - p.Elapsed
	p.Remaining = &remaining
	if remaining <= 0 && !p.Finish.Ends() {
		p.Finish = finishCancelled(run.CancelRunTimeout)
	}
}

// applySelection adds the operator's choices to a plan that starts nodes and
// refuses it while an uncertain node has no --retry.
func applySelection(plan Plan, chosen selected, notes uncertainNotes) (Plan, error) {
	undecided := []string{}
	for _, id := range plan.Uncertain {
		if chosen.retry[id] {
			plan.Retried = append(plan.Retried, id)
		} else {
			undecided = append(undecided, id)
		}
	}
	if len(undecided) > 0 {
		return Plan{}, refuseUncertain(undecided, notes)
	}
	for _, id := range slices.Sorted(maps.Keys(chosen.decisions)) {
		plan.Decisions = append(plan.Decisions, Decision{NodeID: id, Approve: chosen.decisions[id]})
	}
	return plan, nil
}
