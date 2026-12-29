package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// integratedUnit is a unit on the integration ref with the merge base it was
// integrated against, in acceptance order. Coordinator-owned.
type integratedUnit struct{ nodeID, commit, base string }

// builtView is the view of one node run.
type builtView struct {
	ref, commit string
	units       []string // upstream node IDs in merge order
}

// viewConflictError ends a node whose view did not merge: it needs
// intervention, like a unit that conflicts at integration.
type viewConflictError struct{}

func (viewConflictError) Error() string {
	return "the upstream units do not merge into one view; resolve it manually"
}
func (viewConflictError) DiagnosticCode() string { return "E_WORKSPACE_CONFLICT" }

// buildView merges the upstream units of the node, in the order they were
// accepted, and records the view. It runs on the coordinator before the node's
// worktree is created; the view of a node run never changes afterwards.
func (m *runMachine) buildView(ctx context.Context, id string) (builtView, error) {
	var units []integratedUnit
	for _, unit := range m.integrated {
		if m.isolation.views[id][unit.nodeID] {
			units = append(units, unit)
		}
	}
	fail := func(err error) (builtView, error) {
		return builtView{}, &isolationError{code: codeWorkspaceView, err: fmt.Errorf("building the view of node %q: %w", id, err)}
	}
	// A node is ready only after every upstream unit was integrated; anything
	// else would silently run it on other files.
	if len(units) != len(m.isolation.views[id]) {
		return fail(errors.New("not every upstream unit is integrated"))
	}
	manager, err := m.isolation.viewsOf(id)
	if err != nil {
		return fail(err)
	}
	ref, err := manager.ViewRef(string(m.result.RunID), id)
	if err != nil {
		return fail(err)
	}
	inputs := make([]ViewUnit, len(units))
	view := builtView{ref: ref}
	for i, unit := range units {
		inputs[i] = ViewUnit{Commit: unit.commit, Base: unit.base}
		view.units = append(view.units, unit.nodeID)
	}
	built, err := manager.BuildView(ctx, m.isolation.source, ref, inputs)
	if err != nil {
		return fail(err)
	}
	if built.Conflict != nil {
		if err := m.recordViewConflict(id, units, *built.Conflict); err != nil {
			return fail(err)
		}
		return builtView{}, viewConflictError{}
	}
	view.commit = built.Commit
	m.views[id] = view
	return view, nil
}

// recordViewConflict records which upstream unit did not merge. No attempt has
// started and no accepted value changes.
func (m *runMachine) recordViewConflict(id string, units []integratedUnit, conflict ViewConflict) error {
	if conflict.Unit < 0 || conflict.Unit >= len(units) {
		return errors.New("the conflict names no unit of the view")
	}
	unit := units[conflict.Unit]
	unitRef, err := m.isolation.manager.UnitRef(string(m.result.RunID), unit.nodeID)
	if err != nil {
		return err
	}
	paths, omitted := events.BoundWorkspacePaths(conflict.Paths)
	payload := events.WorkspaceConflictPayload{UnitRef: unitRef, UnitCommit: unit.commit, TipCommit: conflict.TipCommit, Paths: paths, Omitted: omitted + nonNegative(conflict.Omitted), Stage: events.WorkspaceStageView}
	if err := payload.Validate(); err != nil {
		return err
	}
	m.appendEvent(events.Event{Type: events.WorkspaceConflict, NodeID: id, NodeRunID: m.nodes[id].NodeRunID, Payload: payload})
	return nil
}

// describe adds the view to the workspace_prepared fact of its node.
func (v builtView) describe(prepared *events.WorkspacePreparedPayload) {
	if v.commit == "" {
		return
	}
	prepared.ViewRef, prepared.ViewCommit = v.ref, v.commit
	prepared.UpstreamUnits, prepared.UpstreamOmitted = events.BoundViewUnits(v.units)
}

// needsWorktree reports whether the node needs a worktree it does not have yet.
func (m *runMachine) needsWorktree(id string) bool {
	return (m.isolation.nodes[id] || m.isolation.views[id] != nil) && m.worktrees[id] == nil
}

// ephemeral reports whether the node only reads a view: its worktree is never
// integrated.
func (p isolationPlan) ephemeral(id string) bool { return p.views[id] != nil && !p.nodes[id] }

// viewResults lists the views of the run in node ID order.
func (m *runMachine) viewResults() []run.IsolatedView {
	var views []run.IsolatedView
	for _, id := range m.ids {
		if view, ok := m.views[id]; ok {
			views = append(views, run.IsolatedView{NodeID: id, Ref: view.ref, Commit: view.commit, Units: slices.Clone(view.units)})
		}
	}
	return views
}
