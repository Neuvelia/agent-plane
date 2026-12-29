package resume

import (
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// Warnings about the worktrees of an isolated run (F3.3 FR6). Paths are quoted:
// the command masks what a text of the planner quotes.
const (
	// WarnWorktreeDiscard precedes the deletion of a retried node's worktree.
	WarnWorktreeDiscard WarningCode = "worktree_discard"
	// WarnWorktreeLeft names a worktree that no process released.
	WarnWorktreeLeft WarningCode = "worktree_left"
	// WarnUnitRefMoved names a kept unit whose ref no longer holds its commit.
	WarnUnitRefMoved WarningCode = "unit_ref_moved"
)

// NodeWorktree is the worktree of one node run as the log records it.
type NodeWorktree struct {
	NodeID    string
	NodeRunID events.NodeRunID
	// Path is untrusted text.
	Path string
	// Ended says that the node run has a recorded end.
	Ended bool
}

// Unreleased lists, by node ID, the worktree of the latest node run of every
// node for which the log records no release.
func Unreleased(log []events.Event) []NodeWorktree {
	latest := map[string]NodeWorktree{}
	for _, e := range log {
		switch p := e.Payload.(type) {
		case events.WorkspacePreparedPayload:
			latest[e.NodeID] = NodeWorktree{NodeID: e.NodeID, NodeRunID: e.NodeRunID, Path: p.Path}
		case events.WorkspaceReleasedPayload:
			if latest[e.NodeID].NodeRunID == e.NodeRunID {
				delete(latest, e.NodeID)
			}
		case events.NodeFinishedPayload, events.NodeTerminatedPayload:
			if w, ok := latest[e.NodeID]; ok && w.NodeRunID == e.NodeRunID {
				w.Ended = true
				latest[e.NodeID] = w
			}
		}
	}
	found := make([]NodeWorktree, 0, len(latest))
	for _, id := range slices.Sorted(maps.Keys(latest)) {
		found = append(found, latest[id])
	}
	return found
}

func worktreeWarning(code WarningCode, format string, args ...any) Warning {
	return Warning{Code: code, PIDs: []int{}, Text: fmt.Sprintf(format, args...)}
}

// leftWarnings names what no process released; it is not removed.
func leftWarnings(left []NodeWorktree) []Warning {
	var warnings []Warning
	for _, w := range left {
		warnings = append(warnings, worktreeWarning(WarnWorktreeLeft, "node %s: the worktree %s of an earlier process was not released; it stays on disk", w.NodeID, strconv.Quote(w.Path)))
	}
	return warnings
}

// discardWarnings says, before it happens, what --retry deletes.
func discardWarnings(retried []string, worktrees map[string]string) []Warning {
	var warnings []Warning
	for _, id := range retried {
		if path := worktrees[id]; path != "" {
			warnings = append(warnings, worktreeWarning(WarnWorktreeDiscard, "node %s: its worktree %s is deleted, with all the work in it", id, strconv.Quote(path)))
		}
	}
	return warnings
}

// unitRefWarnings compares the unit refs of kept nodes with the recorded commits.
func (h *history) unitRefWarnings(classes map[string]class, ref IntegrationRef) []Warning {
	var warnings []Warning
	for _, unit := range h.isolation(classes).Kept {
		// A ref that was not read, being locked or symbolic, says nothing.
		if ref.Observed && ref.BlockedUnits[unit.NodeID] == "" && ref.UnitTips[unit.NodeID] != unit.UnitCommit {
			warnings = append(warnings, worktreeWarning(WarnUnitRefMoved, "node %s: its unit ref no longer points to the recorded commit %s; the result names the recorded one", unit.NodeID, unit.UnitCommit))
		}
	}
	return warnings
}
