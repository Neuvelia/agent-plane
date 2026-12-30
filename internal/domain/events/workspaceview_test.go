package events

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var viewSHA = strings.Repeat("a", 40)

func viewPrepared() WorkspacePreparedPayload {
	return WorkspacePreparedPayload{BaseSHA: viewSHA, Mode: WorkspaceModeWorktree, Path: "/w", SourceRoot: "/s",
		ViewCommit: viewSHA, ViewRef: "refs/tarmind/r/views/n-1", UpstreamUnits: []string{"a", "d"}}
}

func viewEvent(schema int, typ Type, payload Payload) Event {
	return Event{SchemaVersion: schema, Type: typ, Timestamp: time.Unix(1, 0).UTC(), Sequence: 1, RunID: "r", GraphID: "g", GraphVersion: "v", NodeID: "n", NodeRunID: "nr", Payload: payload}
}

func TestSchemaWorkspaceViewFollowsAttemptDuration(t *testing.T) {
	if SchemaWorkspaceView != SchemaAttemptDuration+1 || SchemaVersion < SchemaWorkspaceView {
		t.Fatalf("SchemaVersion = %d, SchemaWorkspaceView = %d", SchemaVersion, SchemaWorkspaceView)
	}
}

// roadmap: F3.1b-AC11
func TestViewFactsRoundTripAndRequireTheirSchema(t *testing.T) {
	conflict := WorkspaceConflictPayload{UnitRef: "refs/tarmind/r/units/a-1", UnitCommit: viewSHA, TipCommit: viewSHA, Paths: []string{"a.txt"}, Stage: WorkspaceStageView}
	released := WorkspaceReleasedPayload{Action: WorkspaceRemoved, Reason: ReleaseViewCompleted, Path: "/w", View: true}
	for typ, payload := range map[Type]Payload{WorkspacePrepared: viewPrepared(), WorkspaceConflict: conflict, WorkspaceReleased: released} {
		current := viewEvent(SchemaWorkspaceView, typ, payload)
		data, err := json.Marshal(current)
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		var decoded Event
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		if err := decoded.Validate(); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		if err := viewEvent(SchemaWorkspaceView-1, typ, payload).Validate(); err == nil || !strings.Contains(err.Error(), "requires schema 27") {
			t.Fatalf("%s in an older log: %v", typ, err)
		}
	}
}

func TestViewPayloadValidation(t *testing.T) {
	for name, change := range map[string]func(*WorkspacePreparedPayload){
		"commit":    func(p *WorkspacePreparedPayload) { p.ViewCommit = "x" },
		"ref":       func(p *WorkspacePreparedPayload) { p.ViewRef = "refs/heads/main" },
		"no units":  func(p *WorkspacePreparedPayload) { p.UpstreamUnits = nil },
		"duplicate": func(p *WorkspacePreparedPayload) { p.UpstreamUnits = []string{"a", "a"} },
		"too many": func(p *WorkspacePreparedPayload) {
			p.UpstreamUnits = make([]string, MaxViewUnits+1)
		},
	} {
		p := viewPrepared()
		change(&p)
		if p.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for name, p := range map[string]WorkspaceReleasedPayload{
		"view_completed without a view": {Action: WorkspaceRemoved, Reason: ReleaseViewCompleted, Path: "/w"},
		"view_completed retained":       {Action: WorkspaceRetained, Reason: ReleaseViewCompleted, Path: "/w", View: true},
	} {
		if p.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// An integration conflict still belongs to an attempt.
	integration := WorkspaceConflictPayload{UnitRef: "refs/tarmind/r/units/a-1", UnitCommit: viewSHA, TipCommit: viewSHA, Paths: []string{"a.txt"}}
	if viewEvent(SchemaVersion, WorkspaceConflict, integration).Validate() == nil {
		t.Error("an integration conflict without an attempt was accepted")
	}
}

func TestViewUnitsAreBoundedAndCloned(t *testing.T) {
	ids := make([]string, MaxViewUnits+3)
	if kept, omitted := BoundViewUnits(ids); len(kept) != MaxViewUnits || omitted != 3 {
		t.Fatalf("kept %d omitted %d", len(kept), omitted)
	}
	p := viewPrepared()
	cloned := ClonePayload(p).(WorkspacePreparedPayload)
	p.UpstreamUnits[0] = "changed"
	if cloned.UpstreamUnits[0] != "a" {
		t.Fatal("the clone shares its units")
	}
}

// A view is built before the first attempt of its node.
func TestViewConflictBelongsToNoAttempt(t *testing.T) {
	e := viewEvent(SchemaVersion, WorkspaceConflict, WorkspaceConflictPayload{UnitRef: "refs/tarmind/r/units/a-1", UnitCommit: viewSHA, TipCommit: viewSHA, Paths: []string{"a.txt"}, Stage: WorkspaceStageView})
	if err := e.Validate(); err != nil {
		t.Fatal(err)
	}
	e.AttemptID = "at"
	if e.Validate() == nil {
		t.Error("a view conflict with an attempt was accepted")
	}
}
