package runtime

import (
	"context"
	"errors"
	"fmt"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// An isolated Agent's paths.write in enforce mode (F3.9 requirements 15 and 16,
// F3.9a T7). The node works in its own worktree, which is no sandbox: the
// write happens, and a change outside the patterns is never integrated. The
// worker checks what integration would deliver after each attempt and after a
// Gate verdict, red included, so that a violation ends the node before anything
// is accepted and before a retry. Files the Gate writes count like any other.
// The workspace manager repeats the check inside Integrate, which is the
// authoritative one: it sees the snapshot and the merged result.

// codeWorkspaceCheck marks an isolated node whose changes could not be read for
// the check. Nothing of it is integrated.
const codeWorkspaceCheck = "E_WORKSPACE_CHECK"

// checkContained holds an attempt of a contained node to its paths.write. It
// runs on the worker. A cancelled run stays cancelled.
func (m *runMachine) checkContained(ctx context.Context, request nodeWork, work completedNode) completedNode {
	rules, ok := m.contained[request.id]
	if !ok || request.isolated.workspace == nil || !inspectable(work) {
		return work
	}
	if err := ctx.Err(); err != nil {
		work.err, work.unverified = errors.Join(err, work.err), true
		return work
	}
	delivered, err := m.isolation.manager.Delivered(ctx, request.isolated.workspace)
	switch {
	case err != nil && ctx.Err() != nil:
		work.err, work.unverified = errors.Join(ctx.Err(), work.err), true
	case err != nil:
		failure := fmt.Errorf("checking the changes of node %q against paths.write: %w", request.id, err)
		work.err = &isolationError{code: codeWorkspaceCheck, err: errors.Join(failure, work.err)}
		work.unverified, work.timedOut = true, false
	default:
		if stray := strayWrites(delivered, rules, unchanged); len(stray) > 0 {
			work.blocked = containedBlock(stray, pathRedactor(request.redactor))
		}
	}
	return work
}

// inspectable reports whether the worktree of a finished call can be read. A
// blocked node run already has its answer, an abandoned executor is still
// writing, and a worktree that failed as an isolation error is not one to read.
func inspectable(work completedNode) bool {
	var unusable *isolationError
	return work.blocked == nil && !work.shutdown && !errors.As(work.err, &unusable)
}

// containedBlock is the block of an out-of-scope change.
func containedBlock(paths []string, redact func(string) string) *policyBlock {
	violation := boundedViolation(events.PolicyViolationPayload{
		Permission: events.PolicyPermissionPathsWrite, Reason: events.PolicyReasonOutOfScopeWrite, Evidence: paths,
	}, events.PolicyOutcomeBlocked, redact)
	return &policyBlock{violation: violation, check: executionPolicyCheck(violation), observed: true}
}

// integrationUnit is the unit handed to Integrate, with the rules of a
// contained node.
func (m *runMachine) integrationUnit(id, commit string) IntegrationUnit {
	unit := IntegrationUnit{Commit: commit, Base: m.worktrees[id].base}
	if rules, ok := m.contained[id]; ok {
		unit.Rules = &rules
	}
	return unit
}

// refuseIntegration ends a node whose unit Integrate refused. Its values were
// already accepted, so they are withdrawn: neither the result nor a downstream
// node sees them. It returns false, the answer of integrateIsolated.
func (m *runMachine) refuseIntegration(id string, attempt events.AttemptID, integration WorkspaceIntegration) bool {
	block := containedBlock(integration.OutOfScope, pathRedactor(m.redaction))
	cause := block.cause()
	if integration.OutOfScopeByMerge {
		cause = errMergedScopeBlocked
	}
	m.emitPolicyBlock(id, attempt, *block)
	delete(m.outputs, id)
	m.units.revoke(id)
	node := m.nodes[id]
	node.Outputs, node.AcceptedAttemptID = nil, ""
	node.Failure = &run.Failure{NodeID: id, Kind: run.FailurePolicyBlocked, Err: cause}
	m.transitionNode(id, run.NodeFailed)
	return false
}
