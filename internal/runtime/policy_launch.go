package runtime

import (
	"errors"
	"fmt"

	"agentplane/internal/app/permissions"
	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
)

// Launcher enforcement of a Shell node's shell and commands permissions (F3.9
// requirements 11, 12 and 16, F3.9a T6a). The executor checks; the runtime
// decides: an enforced refusal blocks the node (policy_blocked), a recorded
// one leaves the node's outcome unchanged (R6).

// LaunchRules are the launcher permissions of a Shell node run. The zero value
// restricts nothing.
type LaunchRules struct {
	Shell    graph.Toggle
	Commands graph.CommandSet
}

// restricts reports whether the rules can refuse a launch.
func (r LaunchRules) restricts() bool {
	return r.Shell == graph.ToggleOff || r.Commands.Declared
}

// LaunchRestrictions is what a Shell executor receives in
// ExecutionObservation.Launch. Enforce holds the rules the run applies
// (enforce mode, state prevented): a launch they refuse never starts, and the
// executor returns an error that implements LaunchViolation. Record holds the
// rules an audit run only records: the launch starts anyway, and Recorded
// receives each refusal Record would have made, before the process starts.
// Only a composition root whose Shell executor honors both sets
// permissions.Mechanisms.ShellLauncherChecks.
type LaunchRestrictions struct {
	Enforce  LaunchRules
	Record   LaunchRules
	Recorded func(LaunchViolation)
}

// LaunchEnforcer is an optional capability of an Executor: it states for which
// node types it hands ExecutionObservation.Launch to the launcher. An executor
// that does not declare it, or that is not an ObservedExecutor (only those
// receive ExecutionObservation), would start a node less confined than the
// report says, so an enforce-mode run with enforced launcher rules fails
// preflight with policy_unenforceable instead (fail closed).
type LaunchEnforcer interface {
	EnforcesLaunch(nodeType string) bool
}

// checkLaunchDelivery refuses an enforce-mode run whose executor cannot hand a
// node's enforced launcher rules to the launcher. Nodes are reported in ID
// order.
func checkLaunchDelivery(definition *graph.Definition, plans map[string]LaunchRestrictions, executor Executor) error {
	enforcer, declared := executor.(LaunchEnforcer)
	_, observed := executor.(ObservedExecutor)
	var faults []permissions.Fault
	for _, id := range sortedDefinitionIDs(definition) {
		plan, ok := plans[id]
		if !ok || !plan.Enforce.restricts() || declared && observed && enforcer.EnforcesLaunch(definition.Nodes[id].Type) {
			continue
		}
		faults = append(faults, permissions.Fault{
			Code: permissions.CodeUnenforceable, Node: id, Path: "nodes." + id + ".config.policy",
			Message:    fmt.Sprintf("node %q: this runner cannot hand shell and commands to the launcher", id),
			Suggestion: "run with an executor that enforces launcher rules, or in audit mode",
		})
	}
	if len(faults) > 0 {
		return policyFailure(definition.ID, faults)
	}
	return nil
}

// LaunchViolation is implemented by an executor's launch refusal (for Shell,
// *shell.LaunchRefusal). The payload names the permission, the reason and the
// evidence; its outcome is empty, because the runtime decides it.
type LaunchViolation interface {
	PolicyViolation() events.PolicyViolationPayload
}

// launchPlans derives the launcher rules of every Shell node from the
// effective policy: a restricted shell or commands permission that the
// launcher prevents is enforced when the run applies it and recorded
// otherwise (audit mode). Values come from the definition, never from the
// report, whose values may be scrubbed for display.
func launchPlans(definition *graph.Definition, report permissions.Report) (map[string]LaunchRestrictions, error) {
	plans := map[string]LaunchRestrictions{}
	for _, node := range report.Nodes {
		if node.Type != nodeTypeShell {
			continue
		}
		effective, err := graph.NodePolicy(definition, node.ID)
		if err != nil {
			return nil, fmt.Errorf("read policy of node %q: %w", node.ID, err)
		}
		if plan := nodeLaunchPlan(node.Permissions, effective); plan.Enforce.restricts() || plan.Record.restricts() {
			plans[node.ID] = plan
		}
	}
	return plans, nil
}

// nodeLaunchPlan sorts one node's prevented shell and commands requests into
// the rules it enforces (applied) and the rules it only records.
func nodeLaunchPlan(reported []permissions.Permission, effective graph.Permissions) LaunchRestrictions {
	var plan LaunchRestrictions
	for _, permission := range reported {
		if permission.Request != permissions.RequestRestricted || permission.State != events.PolicyStatePrevented {
			continue
		}
		rules := &plan.Record
		if permission.Applied {
			rules = &plan.Enforce
		}
		switch permission.Name {
		case events.PolicyPermissionShell:
			rules.Shell = effective.Shell
		case events.PolicyPermissionCommands:
			rules.Commands = effective.Commands
		}
	}
	return plan
}

// launchFor returns the launcher restrictions of one invocation. Only the
// assigned Shell node, invoked as itself, gets them: a loop's embedded Gate
// shares the node ID but not the type. record receives audit refusals.
func (m *runMachine) launchFor(id string, node graph.NodeDefinition, record func(LaunchViolation)) LaunchRestrictions {
	plan, ok := m.launch[id]
	if !ok || node.Type != nodeTypeShell || m.definition.Nodes[id].Type != nodeTypeShell {
		return LaunchRestrictions{}
	}
	plan.Recorded = record
	return plan
}

// policyBlock is a node run that its policy blocked: the violation and the
// red Check Result the coordinator records before the node's failure.
type policyBlock struct {
	violation events.PolicyViolationPayload
	check     events.GateCheckPayload
}

// blockedLaunch maps an enforced launch refusal to a policy block. An error
// is only a refusal when this node run had enforced rules, so no other
// executor error can be mistaken for one.
func (m *runMachine) blockedLaunch(id string, node graph.NodeDefinition, err error, template *logRedactor) *policyBlock {
	var refusal LaunchViolation
	if err == nil || !errors.As(err, &refusal) || !m.launchFor(id, node, nil).Enforce.restricts() {
		return nil
	}
	violation := boundedViolation(refusal.PolicyViolation(), events.PolicyOutcomeBlocked, pathRedactor(template))
	check := executionPolicyCheck(violation)
	if violation.Validate() != nil || check.Validate() != nil {
		return nil // outside the vocabulary: the node still fails, as an executor failure
	}
	return &policyBlock{violation: violation, check: check}
}

// recordLaunchViolation emits an audit-mode refusal as a recorded
// policy_violation; the node's outcome is unchanged (requirement 11).
func (m *runMachine) recordLaunchViolation(scope eventScope, refusal LaunchViolation, template *logRedactor) {
	violation := boundedViolation(refusal.PolicyViolation(), events.PolicyOutcomeRecorded, pathRedactor(template))
	if violation.Validate() != nil {
		return // outside the vocabulary: there is no fact to record
	}
	m.appendEvent(events.Event{Type: events.PolicyViolation, NodeID: scope.nodeID, NodeRunID: scope.nodeRunID, AttemptID: scope.attemptID, Payload: violation})
}

// eventScope is the correlation of the facts one invocation records.
type eventScope struct {
	nodeID    string
	nodeRunID events.NodeRunID
	attemptID events.AttemptID
}

// recordPolicyBlocks emits, for each blocked node run of the batch, its
// policy_violation (with the attempt, when the node loops) and then its red
// execution_policy Check Result, before anything else the coordinator derives
// from the result, so the trace reads policy_evaluated -> policy_violation ->
// gate_check -> node_finished (criterion A13).
func (m *runMachine) recordPolicyBlocks(results []completedNode) {
	for _, work := range results {
		if work.blocked != nil {
			m.emitPolicyBlock(work.id, work.attemptID, *work.blocked)
		}
	}
}

// emitPolicyBlock records a block: its policy_violation (with the attempt, when
// one is named) and then its node-run scoped red execution_policy Check Result.
func (m *runMachine) emitPolicyBlock(id string, attemptID events.AttemptID, block policyBlock) {
	nodeRunID := m.nodes[id].NodeRunID
	m.appendEvent(events.Event{Type: events.PolicyViolation, NodeID: id, NodeRunID: nodeRunID, AttemptID: attemptID, Payload: block.violation})
	m.appendEvent(events.Event{Type: events.GateCheck, NodeID: id, NodeRunID: nodeRunID, Payload: events.CloneGate(block.check)})
}
