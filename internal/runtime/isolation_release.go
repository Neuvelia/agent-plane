package runtime

import (
	"context"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// releaseIsolated applies the retention policy to every isolated node run that
// has reached a terminal state and not been released yet, in sorted node order.
// It runs on the coordinator after workers have returned, so no agent process
// of a released node is alive. It uses a context detached from cancellation:
// a cancelled run must still clean up. Cleanup failure never changes status.
func (m *runMachine) releaseIsolated(ctx context.Context) {
	for _, id := range m.ids {
		w := m.worktrees[id]
		if w == nil || w.released {
			continue
		}
		switch m.nodes[id].State {
		case run.NodeSucceeded, run.NodeFailed, run.NodeCancelled:
		default:
			continue
		}
		w.released = true
		remove, reason := m.retention(id, w)
		released := events.WorkspaceReleasedPayload{Action: events.WorkspaceRetained, Reason: reason, Path: w.path, View: w.view}
		if remove {
			m.removeInto(ctx, w, &released)
		}
		w.retained, w.reason = released.Action == events.WorkspaceRetained, released.Reason
		m.appendEvent(events.Event{Type: events.WorkspaceReleased, NodeID: id, NodeRunID: m.nodes[id].NodeRunID, Payload: released})
	}
}

// isolationResult summarizes coordinator-owned state for the run result.
func (m *runMachine) isolationResult() *run.IsolationResult {
	if !m.isolation.active() && len(m.abandoned) == 0 {
		return nil
	}
	result := &run.IsolationResult{BaseSHA: m.isolation.source.BaseSHA, IntegratedRef: m.tipRef, IntegratedCommit: m.tipCommit, Views: m.viewResults()}
	for _, id := range m.ids {
		w := m.worktrees[id]
		if w == nil {
			continue
		}
		if w.unitCommit != "" {
			result.Units = append(result.Units, run.IsolatedUnit{NodeID: id, Ref: w.unitRef, Commit: w.unitCommit, Integrated: w.integrated})
		}
		if w.retained {
			result.Retained = append(result.Retained, run.RetainedWorkspace{NodeID: id, Path: w.path, Reason: w.reason, CleanupAdvice: w.advice})
		}
	}
	result.Retained = append(result.Retained, m.abandoned...)
	return result
}

// retention decides whether a terminal node run's worktree is removed and why.
func (m *runMachine) retention(id string, w *isolatedWorkspace) (remove bool, reason string) {
	node := m.nodes[id]
	// delivered says that nothing of the worktree is left to keep: its unit is
	// integrated, or it was only a view of a node that succeeded.
	delivered := node.State == run.NodeSucceeded && (w.integrated || w.view)
	why := releaseReason(node, w, delivered)
	switch m.isolation.policy {
	case RetainNever:
		if !delivered {
			why = events.ReleasePolicyNever
		}
		return true, why
	case RetainAlways:
		return false, events.ReleasePolicyAlways
	}
	return delivered, why
}

// releaseReason says how the node run of a worktree ended.
func releaseReason(node *run.NodeResult, w *isolatedWorkspace, delivered bool) string {
	switch {
	case delivered && w.view:
		return events.ReleaseViewCompleted
	case delivered:
		return events.ReleaseIntegrated
	case w.conflict:
		return events.ReleaseConflict
	case node.State == run.NodeCancelled:
		return events.ReleaseCancelled
	case node.Failure != nil && node.Failure.Kind == run.FailureNeedsIntervention:
		return events.ReleaseExhausted
	}
	return events.ReleaseError
}
