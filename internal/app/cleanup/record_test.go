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
