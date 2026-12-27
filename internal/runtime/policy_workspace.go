package runtime

import (
	"errors"
	"fmt"

	"agentplane/internal/app/permissions"
	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/scope"
)

// Workspace checks of the execution policy (F3.9 requirements 11, 16 and 18,
// F3.9a T6b). Both run over the F3.8 scan window of a node run: one Git
// observation before the first attempt and one after the last.
//
//   - A Shell node whose paths.write the run only detects (audit mode, state
//     detected: its cwd is a Git work tree root) gets a recorded
//     policy_violation listing the changed files outside its patterns
//     (criterion A15).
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

// writePlans returns the paths.write rules of every Shell node whose writes
// the run detects: requested, state detected and therefore not applied (audit
// mode; enforce mode reports such a node unenforceable and never starts it).
// Values come from the definition, never from the report, whose values may be
// scrubbed for display.
func writePlans(definition *graph.Definition, report permissions.Report) (map[string]scope.Rules, error) {
	plans := map[string]scope.Rules{}
	for _, node := range report.Nodes {
		if node.Type != nodeTypeShell || !detectsWrites(node.Permissions) {
			continue
		}
		effective, err := graph.NodePolicy(definition, node.ID)
		if err != nil {
			return nil, fmt.Errorf("read policy of node %q: %w", node.ID, err)
		}
		plans[node.ID] = effective.WritePaths.Rules
	}
	return plans, nil
}

func detectsWrites(reported []permissions.Permission) bool {
	for _, permission := range reported {
		if permission.Name == events.PolicyPermissionPathsWrite {
			return permission.Request == permissions.RequestRestricted && permission.State == events.PolicyStateDetected && !permission.Applied
		}
	}
	return false
}

// writeRulesFor returns the rules of the assigned Shell node invoked as itself;
// a loop's embedded Gate shares the node ID but not the type.
func (m *runMachine) writeRulesFor(id string, node graph.NodeDefinition) (scope.Rules, bool) {
	rules, ok := m.writes[id]
	if !ok || node.Type != nodeTypeShell || m.definition.Nodes[id].Type != nodeTypeShell {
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

// recordWorkspaceScans emits each finished node's scan results before anything
// else the coordinator derives from the result, so they precede
// workspace_integrated and node_finished: the secret_in_workspace Check
// Result, then the policy facts derived from it, from the changed files or
// from a window that could not be read. A
// block it decides is stored on results so that the node fails as
// policy_blocked.
func (m *runMachine) recordWorkspaceScans(results []completedNode) {
	for i := range results {
		scan := results[i].scan
		if scan == nil {
			continue
		}
		if scan.secret != nil {
			m.emitSecretScan(results[i].id, *scan.secret)
			m.recordSecretViolation(&results[i], *scan.secret)
		}
		if len(scan.strayWrites) > 0 {
			m.recordStrayWrites(results[i].id, scan.strayWrites)
		}
		if len(scan.unobserved) > 0 {
			m.recordUnobservedScan(&results[i], scan.unobserved)
		}
	}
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
	work.blocked = &policyBlock{violation: violation, check: executionPolicyCheck(violation)}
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
