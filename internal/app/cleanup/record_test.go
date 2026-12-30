package cleanup

import (
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// roadmap: F3.1-AC4
func TestRecordHoldsEveryCommitAndPathTheLogRecords(t *testing.T) {
	record := RecordOf([]events.Event{
		{Type: events.RunStarted, Payload: events.RunStartedPayload{}},
		{NodeID: "a", NodeRunID: "n1", Payload: events.WorkspacePreparedPayload{SourceRoot: "/s", BaseSHA: "base", Path: "/w/one"}},
		{NodeID: "a", NodeRunID: "n1", Payload: events.WorkspaceIntegratedPayload{UnitCommit: "u1", IntegratedCommit: "i1"}},
		{NodeID: "a", NodeRunID: "n2", Payload: events.WorkspaceIntegratedPayload{UnitCommit: "u2", IntegratedCommit: "i2"}},
		{NodeID: "b", NodeRunID: "n3", Payload: events.WorkspaceConflictPayload{UnitCommit: "u3"}},
	})
	if record.SourceRoot != "/s" || record.BaseSHA != "base" || len(record.Paths) != 1 || record.NodeRuns["n1"].Path != "/w/one" {
		t.Errorf("record %+v", record)
	}
	if record.NodeRuns["n1"].Integrated != "u1" || record.NodeRuns["n3"].Integrated != "" || record.NodeRuns["n3"].NodeID != "b" {
		t.Errorf("node runs %+v", record.NodeRuns)
	}
	if !record.UnitCommits["a"]["u1"] || !record.UnitCommits["a"]["u2"] || !record.UnitCommits["b"]["u3"] ||
		!record.IntegratedCommits["i1"] || !record.IntegratedCommits["i2"] || !record.NodeIDs["a"] {
		t.Errorf("commits %+v %+v", record.UnitCommits, record.IntegratedCommits)
	}
}

// The conflict of a view names the unit of another node, which is not a commit
// of the unit ref of the node that reads the view.
//
// roadmap: F3.1b-AC9
func TestRecordDoesNotCountTheUnitOfAViewConflict(t *testing.T) {
	record := RecordOf([]events.Event{
		{NodeID: "n", NodeRunID: "nr", Payload: events.WorkspaceConflictPayload{UnitCommit: "upstream", Stage: events.WorkspaceStageView}},
	})
	if len(record.UnitCommits["n"]) != 0 {
		t.Errorf("unit commits %+v", record.UnitCommits)
	}
}
