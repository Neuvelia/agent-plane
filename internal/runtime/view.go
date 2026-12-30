package runtime

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// Downstream views (F3.1b, ADR-0077): a node with workspace_view: integrated
// reads the run base plus the integrated units it depends on through edges. An
// isolated Agent starts its worktree there; a command Gate or a Shell without
// a loop runs in an ephemeral worktree there, whose writes are discarded.

// codeWorkspaceView marks a refused view and a view that could not be built.
const codeWorkspaceView = "E_WORKSPACE_VIEW"

// WorkspaceViews is the capability of a WorkspaceManager that graphs with
// workspace_view: integrated need. Error texts must be safe to show.
type WorkspaceViews interface {
	ViewRef(runID, nodeID string) (string, error)
	// BuildView merges units, in order, onto source.BaseSHA, each against its
	// own base, and creates ref at the result. The ref must not exist. On a
	// conflict it writes no ref.
	BuildView(ctx context.Context, source WorkspaceSource, ref string, units []ViewUnit) (WorkspaceView, error)
}

// ViewUnit is one integrated unit of a view.
type ViewUnit struct {
	Commit string
	// Base is the view commit the unit's worktree was created at; empty for
	// the base commit of the run.
	Base string
}

// WorkspaceView is a built view, or the conflict that stopped it.
type WorkspaceView struct {
	Commit   string
	Conflict *ViewConflict
}

// ViewConflict says which unit did not merge onto the view built so far.
type ViewConflict struct {
	Unit      int // index into the units
	TipCommit string
	Paths     []string
	Omitted   int
}

// viewNodes checks every config.workspace_view and returns, for each node with
// an integrated view, its upstream units. isolated is the set of nodes that
// work in their own worktree.
func viewNodes(d *graph.Definition, isolated map[string]bool) (map[string]map[string]bool, error) {
	views := map[string]map[string]bool{}
	for _, id := range sortedDefinitionIDs(d) {
		n := d.Nodes[id]
		if n.Loop != nil {
			if _, present := n.Loop.Gate.Config[graph.WorkspaceViewKey]; present {
				return nil, viewFailure(d, id, fmt.Sprintf("node %q: the Gate of a loop already checks the workspace of its producer and takes no workspace_view", id), "remove workspace_view from loop.gate.config")
			}
		}
		integrated, present, err := viewRequested(d, id, isolated)
		if err != nil {
			return nil, err
		}
		if !present || !integrated {
			continue
		}
		upstream := upstreamUnits(d, id, isolated)
		if len(upstream) == 0 {
			return nil, viewFailure(d, id, fmt.Sprintf("node %q: workspace_view: integrated needs an isolated node upstream, and no edge leads from one to this node", id), "remove workspace_view, or connect the node to the isolated node whose files it reads")
		}
		views[id] = upstream
	}
	return views, nil
}

// viewRequested reads config.workspace_view of one node: whether the key is
// present, and whether it asks for the integrated view.
func viewRequested(d *graph.Definition, id string, isolated map[string]bool) (integrated, present bool, err error) {
	n := d.Nodes[id]
	raw, present := n.Config[graph.WorkspaceViewKey]
	if !present {
		return false, false, nil
	}
	if raw != graph.WorkspaceViewSource && raw != graph.WorkspaceViewIntegrated {
		return false, true, viewFailure(d, id, fmt.Sprintf("node %q: workspace_view must be %q or %q, got %q", id, graph.WorkspaceViewSource, graph.WorkspaceViewIntegrated, fmt.Sprint(raw)), "set workspace_view to source or integrated, or remove it")
	}
	if reason := viewRefusal(n, isolated[id]); reason != "" {
		return false, true, viewFailure(d, id, fmt.Sprintf("node %q: %s", id, reason), "set workspace_view only on a loop Agent with isolation: worktree, a command Gate or a Shell without loop")
	}
	return raw == graph.WorkspaceViewIntegrated, true, nil
}

// viewRefusal says why the node may not have workspace_view; empty when it may.
func viewRefusal(n graph.NodeDefinition, isolated bool) string {
	switch n.Type {
	case nodeTypeAgent:
		if !isolated {
			return "workspace_view on an Agent requires isolation: worktree"
		}
	case nodeTypeGate:
		if n.Config["kind"] != "command" || n.Loop != nil {
			return "workspace_view on a Gate requires kind: command"
		}
	case nodeTypeShell:
		if n.Loop != nil {
			return "workspace_view is not supported on a Shell with a loop, a unit of F3.1c"
		}
	default:
		return fmt.Sprintf("workspace_view is not supported on a %s node", n.Type)
	}
	return ""
}

// upstreamUnits is the isolated nodes reachable backwards from id through
// edges, transitively and through nodes that are not isolated.
func upstreamUnits(d *graph.Definition, id string, isolated map[string]bool) map[string]bool {
	units := map[string]bool{}
	for ancestor := range graph.Ancestors(d, id) {
		if isolated[ancestor] {
			units[ancestor] = true
		}
	}
	return units
}

// placeViews resolves the cwd of every node with an ephemeral view, a view
// node that is not isolated, and adds its placement to the plan.
func placeViews(ctx context.Context, d *graph.Definition, plan *isolationPlan) error {
	if len(plan.views) == 0 {
		return nil
	}
	for _, id := range sortedDefinitionIDs(d) {
		if plan.views[id] == nil {
			continue
		}
		if _, ok := plan.manager.(WorkspaceViews); !ok {
			return viewFailure(d, id, fmt.Sprintf("node %q: the configured workspace manager cannot build views", id), "run with a workspace manager that builds views")
		}
		if plan.nodes[id] {
			continue
		}
		cwd, _ := d.Nodes[id].Config["cwd"].(string)
		if !filepath.IsAbs(cwd) {
			return viewFailure(d, id, fmt.Sprintf("node %q: workspace_view: integrated requires an absolute config.cwd inside the source repository", id), "set config.cwd to an absolute directory of the source repository")
		}
		relative, err := plan.directory(ctx, "config.cwd", cwd)
		if err != nil {
			return viewFailure(d, id, fmt.Sprintf("node %q: %v", id, err), directorySuggestion)
		}
		plan.placements[id] = nodePlacement{key: "cwd", producer: relative}
	}
	return nil
}

func viewFailure(d *graph.Definition, id, message, suggestion string) error {
	return &run.PreflightError{Diagnostics: graph.ValidationResult{Diagnostics: []graph.Diagnostic{{
		Severity: graph.SeverityError, Code: codeWorkspaceView, GraphID: d.ID,
		Location:   graph.DiagnosticLocation{NodeID: id, Path: "nodes." + id + ".config." + graph.WorkspaceViewKey},
		Message:    message,
		Suggestion: suggestion,
	}}}}
}

// viewsOf is the capability of the manager of the calls made for the node id.
func (p isolationPlan) viewsOf(id string) (WorkspaceViews, error) {
	if views, ok := p.managerFor(id).(WorkspaceViews); ok {
		return views, nil
	}
	return nil, errors.New("the workspace manager cannot build views")
}
