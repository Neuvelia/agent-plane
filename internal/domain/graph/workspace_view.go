package graph

import (
	"fmt"
	"slices"

	"github.com/Neuvelia/tarmind/internal/fields"
)

// config.workspace_view (F3.1b, ADR-0077) says which files a node reads: those
// of the source repository or worktree it has anyway, or the run base plus the
// integrated units it depends on. Run preflight decides which nodes may ask.
const (
	WorkspaceViewKey        = "workspace_view"
	WorkspaceViewSource     = "source"
	WorkspaceViewIntegrated = "integrated"
)

// WorkspaceViewField describes the key; id is that of the node type that lists
// it.
func WorkspaceViewField(id string) fields.Field {
	return fields.Field{ID: id, Key: WorkspaceViewKey, Kind: fields.Enum, Enum: []string{WorkspaceViewSource, WorkspaceViewIntegrated}, Default: WorkspaceViewSource}
}

// ValidateWorkspaceView rejects a value outside the field's vocabulary.
func ValidateWorkspaceView(config NodeConfig) error {
	raw, present := config[WorkspaceViewKey]
	if !present || raw == WorkspaceViewSource || raw == WorkspaceViewIntegrated {
		return nil
	}
	return fmt.Errorf("%s must be %q or %q", WorkspaceViewKey, WorkspaceViewSource, WorkspaceViewIntegrated)
}

// ViewNodes returns the IDs of the nodes that ask for a view of their upstream
// units, sorted.
func ViewNodes(d *Definition) []string {
	if d == nil {
		return nil
	}
	var ids []string
	for id, node := range d.Nodes {
		if node.Config[WorkspaceViewKey] == WorkspaceViewIntegrated {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}
