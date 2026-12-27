package runtime

import (
	"fmt"

	"agentplane/internal/domain/events"
)

// A scan window that could not be read (F3.9a follow-up, owner decision 1 = A
// on #448, ADR-0086). The F3.8 secret_in_workspace check stays green with
// reason secret_scan_unobserved, because no finding exists; the execution
// policy treats the same gap as a fact of its own. Requirement 10 (fail
// closed): in enforce mode a node whose window was opened for a secret grant or
// a detected paths.write and could not be read is blocked, because nothing
// shows that it kept its secret or its writes in bounds. In audit mode the gap
// is recorded and the node's outcome is unchanged.

// errScanUnobservedBlocked is the cause of a node run blocked because its
// window could not be read. Like a preflight refusal under requirement 10 it
// names what would make the node enforceable. The text is fixed: it holds no
// path, command or value.
var errScanUnobservedBlocked = fmt.Errorf("%w: its workspace could not be observed (scan_unobserved); "+
	"run the node with its cwd at the root of a Git work tree that has a commit, or with isolation: worktree, or in audit mode", errPolicyBlocked)

// cause is the error a block gives a node run whose process ran without one.
func (b policyBlock) cause() error {
	if b.violation.Reason == events.PolicyReasonScanUnobserved {
		return errScanUnobservedBlocked
	}
	return errPolicyBlocked
}

// observedPermissions names the policy_violation permissions a window is
// opened for, in the order their violations are recorded: secrets for a node
// holding a grant, paths_write for a node whose writes the run detects.
func (p scanPlan) observedPermissions() []string {
	var permissions []string
	if len(p.targets) > 0 {
		permissions = append(permissions, events.PolicyPermissionSecrets)
	}
	if p.writes {
		permissions = append(permissions, events.PolicyPermissionPathsWrite)
	}
	return permissions
}

// recordUnobservedScan records the gap for each permission the window was
// opened for. Enforce mode blocks the node with the first: enforce never
// detects paths.write (it is unenforceable there and the node never starts),
// so the block always names secrets. A node without a policy_evaluated record
// has no policy to violate, and a node whose launch was already blocked gets no
// second violation.
func (m *runMachine) recordUnobservedScan(work *completedNode, permissions []string) {
	evaluated, ok := m.policy[work.id]
	if !ok || work.blocked != nil {
		return
	}
	if evaluated.Mode == events.PolicyModeEnforce {
		violation := unobservedViolation(permissions[0], events.PolicyOutcomeBlocked)
		work.blocked = &policyBlock{violation: violation, check: executionPolicyCheck(violation)}
		m.emitPolicyBlock(work.id, "", *work.blocked)
		return
	}
	for _, permission := range permissions {
		violation := unobservedViolation(permission, events.PolicyOutcomeRecorded)
		m.appendEvent(events.Event{Type: events.PolicyViolation, NodeID: work.id, NodeRunID: m.nodes[work.id].NodeRunID, Payload: violation})
	}
}

// unobservedViolation carries no evidence: no path was observed. Why the window
// could not be read is on the secret_in_workspace Check Result of a granted
// node (its unavailable reference), never in free text here.
func unobservedViolation(permission, outcome string) events.PolicyViolationPayload {
	return events.PolicyViolationPayload{Permission: permission, Reason: events.PolicyReasonScanUnobserved, Outcome: outcome, Evidence: []string{}}
}
