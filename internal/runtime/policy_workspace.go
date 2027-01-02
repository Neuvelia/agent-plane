package runtime

import (
	"errors"
	"fmt"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/scope"
)

// Workspace checks of the execution policy (F3.9 requirements 11, 16 and 18,
// F3.9a T6b). Both run over the F3.8 scan window of a node run: one Git
// observation before the first attempt and one after the last.
//
//   - A node whose paths.write audit mode observes (a Shell or shared-workspace
//     Agent node in a Git work tree root, an isolated Agent node) gets a
//     recorded policy_violation listing the changed files outside its patterns
//     (criteria A15 and A19).
//   - A red secret_in_workspace check is a policy_violation of permission
//     secrets: recorded in audit mode; in enforce mode it blocks the node as
//     policy_blocked with a red execution_policy Check Result (criterion A4).
//
// Attribution (owner decision 3 = A on #414): the window sees every change in
// the node's workspace, including a concurrent neighbour's. In a shared
// workspace every node in the window is attributed the change, so enforce mode
// blocks every grant holder that ran meanwhile (fail closed). A node with
// isolation: worktree has its own window over its worktree and is attributed
// exactly.

// errPolicyBlocked is the cause of a node run that a workspace check blocked
// after its process ran; the failure kind is policy_blocked.
var errPolicyBlocked = errors.New("the execution policy blocked this node run")

// workspaceScan is what one node run's scan window found: the
// secret_in_workspace Check Result of a node holding a grant, and the changed
// files outside the paths.write patterns of a node whose writes the run
// detects, already redacted. A window that could not be read leaves
// strayWrites empty and lists in unobserved the permissions it was opened for
// (policy_unobserved.go).
type workspaceScan struct {
	secret      *events.GateCheckPayload
	strayWrites []string
	unobserved  []string
}

// writePlans returns the paths.write rules of every node whose writes the run
// checks. Values come from the definition, never from the report, whose values
// may be scrubbed for display.
//
// recorded holds the nodes whose out-of-scope writes audit mode records over
// the scan window: a Shell node that detects them, and an Agent node that
// detects or (isolated) would contain them. refused holds the isolated Agent
// nodes of an enforce-mode run, whose out-of-scope change is never integrated
// (F3.9a T7). A node whose state is unobserved or unenforceable is in neither.
func writePlans(definition *graph.Definition, report permissions.Report) (recorded, refused map[string]scope.Rules, err error) {
	recorded, refused = map[string]scope.Rules{}, map[string]scope.Rules{}
	for _, node := range report.Nodes {
		plan := recorded
		switch permission, ok := restrictedWrites(node.Permissions); {
		case !ok:
			continue
		case permission.Applied && node.Type == nodeTypeAgent && permission.State == events.PolicyStateContained:
			plan = refused
		case permission.Applied || !observesWrites(node.Type, permission.State):
			continue
		}
		effective, err := graph.NodePolicy(definition, node.ID)
		if err != nil {
			return nil, nil, fmt.Errorf("read policy of node %q: %w", node.ID, err)
		}
		plan[node.ID] = effective.WritePaths.Rules
	}
	return recorded, refused, nil
}

// restrictedWrites is the node's paths.write, when the graph requests it.
func restrictedWrites(reported []permissions.Permission) (permissions.Permission, bool) {
	for _, permission := range reported {
		if permission.Name == events.PolicyPermissionPathsWrite {
			return permission, permission.Request == permissions.RequestRestricted
		}
	}
	return permissions.Permission{}, false
}

// observesWrites reports whether audit mode sees the writes of a node of this
// type in this state.
func observesWrites(nodeType, state string) bool {
	switch nodeType {
	case nodeTypeShell:
		return state == events.PolicyStateDetected
	case nodeTypeAgent:
		return state == events.PolicyStateDetected || state == events.PolicyStateContained
	}
	return false
}

// writeRulesFor returns the recorded rules of the assigned node invoked as
// itself; a loop's embedded Gate shares the node ID but not the type.
func (m *runMachine) writeRulesFor(id string, node graph.NodeDefinition) (scope.Rules, bool) {
	rules, ok := m.writes[id]
	if !ok || node.Type != m.definition.Nodes[id].Type {
		return nil, false
	}
	return rules, true
}

// strayWrites lists the changed paths that rules do not allow, each passed
// through redact, in the order of changed (sorted by the window).
func strayWrites(changed []string, rules scope.Rules, redact func(string) string) []string {
	stray := []string{}
	for _, path := range changed {
		if !rules.Allows(path) {
			stray = append(stray, redact(path))
		}
	}
	return stray
}

// recordWorkspaceScan emits the scan results of a finished node before anything
// else the coordinator derives from its result, so they precede
// workspace_integrated and node_finished: the secret_in_workspace Check
// Result, then the policy facts derived from it, from the changed files or
// from a window that could not be read. A block it decides is stored on work so
// that the node fails as policy_blocked.
func (m *runMachine) recordWorkspaceScan(work *completedNode) {
	scan := work.scan
	if scan == nil {
		return
	}
	if scan.secret != nil {
		m.emitSecretScan(work.id, *scan.secret)
		m.recordSecretViolation(work, *scan.secret)
	}
	if len(scan.strayWrites) > 0 {
		m.recordStrayWrites(work.id, scan.strayWrites)
	}
	if len(scan.unobserved) > 0 {
		m.recordUnobservedScan(work, scan.unobserved)
	}
}

// scanBlocks reports whether recordWorkspaceScan will block the node of work.
func (m *runMachine) scanBlocks(work completedNode) bool {
	if work.scan == nil || m.policy[work.id].Mode != events.PolicyModeEnforce {
		return false
	}
	secret := work.scan.secret
	return len(work.scan.unobserved) > 0 || secret != nil && secret.Verdict == events.CheckRed &&
		secretViolation(*secret, events.PolicyOutcomeBlocked).Validate() == nil
}

// recordSecretViolation turns a red secret_in_workspace check into a
// policy_violation of permission secrets (requirement 16). Audit mode records
// it; enforce mode blocks the node unless its launch was already blocked. A
// node without a policy_evaluated record has no policy to violate.
func (m *runMachine) recordSecretViolation(work *completedNode, check events.GateCheckPayload) {
	evaluated, ok := m.policy[work.id]
	if !ok || check.Verdict != events.CheckRed || work.blocked != nil {
		return
	}
	outcome := events.PolicyOutcomeRecorded
	if evaluated.Mode == events.PolicyModeEnforce {
		outcome = events.PolicyOutcomeBlocked
	}
	violation := secretViolation(check, outcome)
	if violation.Validate() != nil {
		return // outside the vocabulary: the red check stays the only fact
	}
	if outcome == events.PolicyOutcomeRecorded {
		m.appendEvent(events.Event{Type: events.PolicyViolation, NodeID: work.id, NodeRunID: m.nodes[work.id].NodeRunID, Payload: violation})
		return
	}
	work.blocked = &policyBlock{violation: violation, check: executionPolicyCheck(violation), observed: true}
	m.emitPolicyBlock(work.id, "", *work.blocked)
}

// secretViolation is the policy fact of a red secret_in_workspace check: the
// paths it names, already redacted, with the findings that did not fit its
// evidence counted as omitted. Secret names stay on the Check Result.
func secretViolation(check events.GateCheckPayload, outcome string) events.PolicyViolationPayload {
	violation := events.PolicyViolationPayload{Permission: events.PolicyPermissionSecrets, Reason: events.PolicyReasonSecretInWorkspace, Evidence: []string{}}
	for _, evidence := range check.Evidence {
		if evidence.Path != "" {
			violation.Evidence = append(violation.Evidence, evidence.Path)
		}
		violation.Omitted += evidence.Omitted
	}
	return boundedViolation(violation, outcome, unchanged)
}

// recordStrayWrites records the out-of-scope writes of a node whose writes the
// run detects (requirement 11, criterion A15). Only audit mode detects, so the
// outcome is always recorded and the node's outcome is unchanged.
func (m *runMachine) recordStrayWrites(id string, paths []string) {
	violation := boundedViolation(events.PolicyViolationPayload{
		Permission: events.PolicyPermissionPathsWrite, Reason: events.PolicyReasonOutOfScopeWrite, Evidence: paths,
	}, events.PolicyOutcomeRecorded, unchanged)
	if violation.Validate() != nil {
		return
	}
	m.appendEvent(events.Event{Type: events.PolicyViolation, NodeID: id, NodeRunID: m.nodes[id].NodeRunID, Payload: violation})
}

// unchanged is the redactor of evidence that was redacted when it was read.
func unchanged(text string) string { return text }
