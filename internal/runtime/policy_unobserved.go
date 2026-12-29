package runtime

import (
	"errors"
	"fmt"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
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

// The causes of a node run blocked for a change outside its paths.write. Both
// texts are fixed: they hold no path, command or value.
var (
	errOutOfScopeBlocked = fmt.Errorf("%w: a change outside paths.write (out_of_scope_write); "+
		"files the Gate writes count too, so Git must ignore them or paths.write must cover them", errPolicyBlocked)
	// errMergedScopeBlocked: the unit's own changes are inside the patterns.
	errMergedScopeBlocked = fmt.Errorf("%w: merging with another unit's rename would place its change "+
		"outside paths.write (out_of_scope_write)", errPolicyBlocked)
)

// cause is the error a block gives a node run whose process ran without one.
func (b policyBlock) cause() error {
	switch b.violation.Reason {
	case events.PolicyReasonScanUnobserved:
		return errScanUnobservedBlocked
	case events.PolicyReasonOutOfScopeWrite:
		return errOutOfScopeBlocked
	}
	return errPolicyBlocked
}

// blockedAttemptError is the error of a blocked node run whose attempt also
// failed on its own. The policy is what it reports: its text comes first and
// the diagnostic code of the attempt is not the node's. The attempt's error
// stays joined, so a cancellation is still a cancellation.
type blockedAttemptError struct{ cause, attempt error }

func (e blockedAttemptError) Error() string {
	return e.cause.Error() + "; the attempt itself failed: " + e.attempt.Error()
}

func (e blockedAttemptError) Unwrap() []error { return []error{e.cause, e.attempt} }

// DiagnosticCode hides the codes below it; a block has none of its own.
func (blockedAttemptError) DiagnosticCode() string { return "" }

// blockedResult applies a block to the result of the node run it blocks: its
// outputs are never accepted (requirement 16), and the block, not a timeout or
// a failure of the attempt, is why it ended.
func blockedResult(work completedNode) completedNode {
	switch {
	case work.blocked == nil:
		return work
	case work.err == nil:
		work.err, work.outputs = work.blocked.cause(), nil
	case work.blocked.observed && !errors.Is(work.err, errPolicyBlocked):
		work.err = blockedAttemptError{cause: work.blocked.cause(), attempt: work.err}
	}
	if work.blocked.observed {
		work.timedOut = false
	}
	return work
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
		work.blocked = &policyBlock{violation: violation, check: executionPolicyCheck(violation), observed: true}
		m.emitPolicyBlock(work.id, "", *work.blocked)
		return
	}
	m.emitUnobserved(work.id, permissions, events.PolicyOutcomeRecorded)
}

// recordUnscannedWindow records the gap of a window that was closed unread
// after the node had ended (#455 decision 2 = A). The node was not accepted and
// its outcome is settled, failed or cancelled, so enforce mode records the block
// without a red execution_policy check and without a change to that outcome. A
// node that the policy already blocked gets no second violation.
func (m *runMachine) recordUnscannedWindow(id string, permissions []string) {
	evaluated, ok := m.policy[id]
	if failure := m.nodes[id].Failure; !ok || failure != nil && failure.Kind == run.FailurePolicyBlocked {
		return
	}
	outcome := events.PolicyOutcomeRecorded
	if evaluated.Mode == events.PolicyModeEnforce {
		outcome = events.PolicyOutcomeBlocked
	}
	m.emitUnobserved(id, permissions, outcome)
}

func (m *runMachine) emitUnobserved(id string, permissions []string, outcome string) {
	for _, permission := range permissions {
		violation := unobservedViolation(permission, outcome)
		m.appendEvent(events.Event{Type: events.PolicyViolation, NodeID: id, NodeRunID: m.nodes[id].NodeRunID, Payload: violation})
	}
}

// unobservedViolation carries no evidence: no path was observed. Why the window
// could not be read is on the secret_in_workspace Check Result of a granted
// node (its unavailable reference), never in free text here.
func unobservedViolation(permission, outcome string) events.PolicyViolationPayload {
	return events.PolicyViolationPayload{Permission: permission, Reason: events.PolicyReasonScanUnobserved, Outcome: outcome, Evidence: []string{}}
}
