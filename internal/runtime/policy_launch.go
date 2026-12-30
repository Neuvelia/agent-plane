package runtime

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Launcher enforcement of a node's shell, commands and (F3.9b T8 and T9)
// paths.write and network permissions (F3.9 requirements 11 to 14 and 16, F3.9a
// T6a) on the commands the runner starts from
// the graph: a Shell node's own command and a loop's test_command Gate. The
// executor checks; the runtime decides: an enforced refusal blocks the node (policy_blocked), a recorded
// one leaves the node's outcome unchanged (R6).

// LaunchRules are the launcher permissions of one launch. The zero value
// restricts nothing.
type LaunchRules struct {
	Shell    graph.Toggle
	Commands graph.CommandSet
	// Writes holds a Shell command, and its node's test_command Gate, to the
	// paths.write directories. It is only ever enforced: audit mode reads the
	// written files afterwards instead.
	Writes graph.PathSet
	// WritesRoot is the node's scope root as preflight resolved it. The launcher
	// grants from it, so nothing that changes later can move the grant.
	WritesRoot string
	// Network, when off, starts those commands without a network. Like Writes it
	// is only ever enforced: audit mode sees no connection.
	Network graph.Toggle
}

// Confines reports whether the rules ask the kernel to hold the command: its
// writes or its network.
func (r LaunchRules) Confines() bool { return r.Writes.Declared || r.Network == graph.ToggleOff }

// restricts reports whether the rules can refuse a launch.
func (r LaunchRules) restricts() bool {
	return r.Shell == graph.ToggleOff || r.Commands.Declared || r.Confines()
}

// LaunchRestrictions is what a Shell or test_command Gate executor receives in
// ExecutionObservation.Launch. Enforce holds the rules the run applies
// (enforce mode, state prevented): a launch they refuse never starts, and the
// executor returns an error that implements LaunchViolation. Record holds the
// rules an audit run only records: the launch starts anyway, and Recorded
// receives each refusal Record would have made, before the process starts.
// Only a composition root whose Shell and Gate executors honor both sets
// permissions.Mechanisms.ShellLauncherChecks.
type LaunchRestrictions struct {
	Enforce  LaunchRules
	Record   LaunchRules
	Recorded func(LaunchViolation)
}

// Empty reports that these restrictions neither refuse nor record anything.
func (r LaunchRestrictions) Empty() bool { return !r.Enforce.restricts() && !r.Record.restricts() }

// hasCommandGate reports whether the node's loop Gate runs a graph command.
func hasCommandGate(node graph.NodeDefinition) bool {
	return node.Loop != nil && node.Loop.Gate.Config["kind"] == "test_command"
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
// node's enforced launcher rules to the launcher of its command or of its
// test_command Gate, or cannot confine that Gate. Nodes are reported in ID
// order.
func checkLaunchDelivery(definition *graph.Definition, plans map[string]LaunchRestrictions, executor Executor) error {
	var faults []permissions.Fault
	for _, id := range sortedDefinitionIDs(definition) {
		if plan, ok := plans[id]; !ok || !plan.Enforce.restricts() {
			continue
		}
		node := definition.Nodes[id]
		if !deliversLaunch(executor, node.Type) {
			faults = append(faults, undeliverable(id, "config.policy", fmt.Sprintf("node %q: this runner cannot hand its policy to the launcher", id)))
		} else if hasCommandGate(node) && !deliversLaunch(executor, nodeTypeGate) {
			faults = append(faults, undeliverable(id, "loop.gate", fmt.Sprintf("node %q: this runner cannot hold the test_command Gate to shell and commands", id)))
		} else if hasCommandGate(node) && plans[id].Enforce.Confines() && !confinesChecks(executor) {
			faults = append(faults, undeliverable(id, "loop.gate", fmt.Sprintf("node %q: this runner cannot hold the test_command Gate to paths.write and network", id)))
		}
	}
	if len(faults) > 0 {
		return policyFailure(definition.ID, faults)
	}
	return nil
}

func deliversLaunch(executor Executor, nodeType string) bool {
	enforcer, declared := executor.(LaunchEnforcer)
	_, observed := executor.(ObservedExecutor)
	return declared && observed && enforcer.EnforcesLaunch(nodeType)
}

// confinesChecks reports whether executor states that it confines Gates.
func confinesChecks(executor Executor) bool {
	_, confines := executor.(CheckConfiner)
	_, observed := executor.(ObservedExecutor)
	return confines && observed
}

func undeliverable(id, path, message string) permissions.Fault {
	return permissions.Fault{
		Code: permissions.CodeUnenforceable, Node: id, Path: "nodes." + id + "." + path,
		Message: message, Suggestion: "run with an executor that enforces launcher rules, or in audit mode",
	}
}

// LaunchViolation is implemented by an executor's launch refusal (for Shell,
// *shell.LaunchRefusal). The payload names the permission, the reason and the
// evidence; its outcome is empty, because the runtime decides it.
type LaunchViolation interface {
	PolicyViolation() events.PolicyViolationPayload
}

// launchPlans derives the launcher rules of every Shell node, and of every
// node with a test_command Gate, from the effective policy: a restricted shell
// or commands permission that the launcher prevents is enforced when the run
// applies it and recorded otherwise (audit mode). Values come from the
// definition, never from the report, whose values may be scrubbed for display.
func launchPlans(definition *graph.Definition, report permissions.Report, roots map[string]nodeScopeRoot) (map[string]LaunchRestrictions, error) {
	plans := map[string]LaunchRestrictions{}
	for _, node := range report.Nodes {
		shellNode := node.Type == nodeTypeShell
		if !shellNode && !hasCommandGate(definition.Nodes[node.ID]) {
			continue
		}
		effective, err := graph.NodePolicy(definition, node.ID)
		if err != nil {
			return nil, fmt.Errorf("read policy of node %q: %w", node.ID, err)
		}
		plan := nodeLaunchPlan(node.Permissions, effective)
		if !shellNode {
			plan = gateRecordPlan(node.Permissions, effective)
		}
		if plan.Enforce.Writes.Declared {
			plan.Enforce.WritesRoot = roots[node.ID].path
		}
		if !plan.Empty() {
			plans[node.ID] = plan
		}
	}
	return plans, nil
}

// gateRecordPlan is the plan of the test_command Gate of a node whose own
// shell and commands nothing can hold (an Agent): enforce mode has refused such
// a request at preflight, so what the Gate would be refused is only recorded.
func gateRecordPlan(reported []permissions.Permission, effective graph.Permissions) LaunchRestrictions {
	var plan LaunchRestrictions
	for _, permission := range reported {
		launcher := permission.Name == events.PolicyPermissionShell || permission.Name == events.PolicyPermissionCommands
		if permission.Request == permissions.RequestRestricted && launcher {
			plan.Record.add(permission.Name, effective)
		}
	}
	return plan
}

// add copies the effective value of a launcher permission into the rules.
func (r *LaunchRules) add(permission string, effective graph.Permissions) {
	switch permission {
	case events.PolicyPermissionShell:
		r.Shell = effective.Shell
	case events.PolicyPermissionCommands:
		r.Commands = effective.Commands
	case events.PolicyPermissionPathsWrite:
		r.Writes = effective.WritePaths
	case events.PolicyPermissionNetwork:
		r.Network = effective.Network
	}
}

// nodeLaunchPlan sorts one node's prevented shell, commands, paths.write and
// network requests into the rules it enforces (applied) and the rules it only records.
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
		rules.add(permission.Name, effective)
	}
	return plan
}

// launchFor returns the launcher restrictions of one invocation: the assigned
// Shell node invoked as itself, or a loop's test_command Gate, which shares the
// node ID but not the type. record receives audit refusals.
func (m *runMachine) launchFor(id string, node graph.NodeDefinition, record func(LaunchViolation)) LaunchRestrictions {
	plan, ok := m.launch[id]
	assigned := m.definition.Nodes[id]
	ownCommand := node.Type == nodeTypeShell && assigned.Type == nodeTypeShell
	gateCommand := node.Type == nodeTypeGate && hasCommandGate(assigned)
	if !ok || !ownCommand && !gateCommand {
		return LaunchRestrictions{}
	}
	plan.Recorded = record
	if plan.Enforce.Writes.Declared {
		plan.Enforce.WritesRoot = m.writesRootFor(id, node, plan.Enforce.WritesRoot)
	}
	return plan
}

// writesRootFor is where the paths.write patterns of one invocation start: the
// root preflight resolved, or the same place of the worktree the command runs
// in, never the source directory. A Gate that was moved without a proof that
// says where has no root, so that its command is not started.
func (m *runMachine) writesRootFor(id string, node graph.NodeDefinition, resolved string) string {
	cwd := configText(node.Config, "cwd")
	if m.isolation.ephemeral(id) { // the command runs in its view
		return cwd
	}
	loop := m.definition.Nodes[id].Loop
	if node.Type != nodeTypeGate || loop == nil || cwd == configText(loop.Gate.Config, "cwd") {
		return resolved
	}
	proof, ok := m.golden[id]
	if !ok || proof.writes == "" {
		return ""
	}
	return filepath.Join(cwd, proof.writes)
}

// policyBlock is a node run that its policy blocked: the violation and the
// red Check Result the coordinator records before the node's failure.
type policyBlock struct {
	violation events.PolicyViolationPayload
	check     events.GateCheckPayload
	// observed marks a block found by looking at what the process left, not by
	// refusing to launch it: it can sit beside a failure of its own.
	observed bool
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
