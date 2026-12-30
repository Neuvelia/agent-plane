package events

import (
	"errors"
	"fmt"
	"unicode/utf8"
)

// Downstream views (F3.1b, ADR-0077): a node may read the run base plus the
// integrated units it depends on. The facts are optional additions to the
// workspace payloads.

// SchemaWorkspaceView is the first event schema (27) that carries them. A
// reader of schema 26 or older rejects a newer log as an unsupported schema
// (ADR-0027 decision 3).
const SchemaWorkspaceView = 27

const (
	// WorkspaceStageView marks a workspace_conflict found while building a
	// view: no attempt started and no unit was accepted at that point.
	WorkspaceStageView = "view"
	// ReleaseViewCompleted removes the ephemeral view of a succeeded node.
	ReleaseViewCompleted = "view_completed"
	// MaxViewUnits bounds the upstream units named by one fact; the rest are
	// counted.
	MaxViewUnits = 64
	// maxViewNodeID is the longest node ID a ref name is derived from.
	maxViewNodeID = 4096
)

// hasView reports whether the payload describes a view.
func (p WorkspacePreparedPayload) hasView() bool {
	return p.ViewCommit != "" || p.ViewRef != "" || p.UpstreamUnits != nil || p.UpstreamOmitted != 0
}

// validateView accepts a payload without view facts, or all of them.
func (p WorkspacePreparedPayload) validateView() error {
	if !p.hasView() {
		return nil
	}
	if !validWorkspaceSHA(p.ViewCommit) || !validWorkspaceRef(p.ViewRef) {
		return errors.New("a workspace view names its commit and its ref under refs/tarmind")
	}
	if len(p.UpstreamUnits) == 0 || len(p.UpstreamUnits) > MaxViewUnits {
		return fmt.Errorf("a workspace view names 1 to %d upstream units", MaxViewUnits)
	}
	return validateUnitIDs(p.UpstreamUnits)
}

// validateUnitIDs accepts distinct, bounded node IDs.
func validateUnitIDs(ids []string) error {
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || len(id) > maxViewNodeID || !utf8.ValidString(id) || seen[id] {
			return errors.New("upstream units are distinct node IDs")
		}
		seen[id] = true
	}
	return nil
}

// BoundViewUnits keeps the first MaxViewUnits IDs, in the order the view
// merged them, and counts the rest.
func BoundViewUnits(ids []string) (kept []string, omitted uint64) {
	if len(ids) <= MaxViewUnits {
		return append([]string{}, ids...), 0
	}
	return append([]string{}, ids[:MaxViewUnits]...), uint64(len(ids) - MaxViewUnits)
}

// validateWorkspaceViewSchema rejects view facts in an older log.
func validateWorkspaceViewSchema(e Event) error {
	if e.SchemaVersion == 0 || e.SchemaVersion >= SchemaWorkspaceView {
		return nil
	}
	view := false
	switch p := e.Payload.(type) {
	case WorkspacePreparedPayload:
		view = p.hasView()
	case WorkspaceConflictPayload:
		view = p.Stage != ""
	case WorkspaceReleasedPayload:
		view = p.View || p.Reason == ReleaseViewCompleted
	}
	if view {
		return fmt.Errorf("%s of a view requires schema %d", e.Type, SchemaWorkspaceView)
	}
	return nil
}
