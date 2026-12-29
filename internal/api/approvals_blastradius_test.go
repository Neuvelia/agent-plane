package api

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// roadmap: F3.9d-AC3
func TestApprovalsListCarriesTheBlastRadiusWhenComputed(t *testing.T) {
	s, ts := newServer(t, nil)
	level := &events.BlastRadius{Level: events.BlastRadiusL3, Reasons: []events.BlastRadiusReason{{Code: events.BlastRadiusScopeViolation, NodeID: "work", Path: "outside.go"}}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		_, _ = s.Hub.Decide(ctx, run.ApprovalRequest{RunID: runID, NodeID: "with", NodeRunID: "nr-with", Prompt: "ship?", Context: []events.ApprovalContext{}, BlastRadius: level})
	}()
	go func() {
		_, _ = s.Hub.Decide(ctx, run.ApprovalRequest{RunID: runID, NodeID: "without", NodeRunID: "nr-without", Prompt: "ship?", Context: []events.ApprovalContext{}})
	}()
	waitPending(t, s.Hub, 2)
	level.Reasons[0].Path = "changed by the engine later"
	resp, body := do(t, ts, http.MethodGet, "/approvals", "", true)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /approvals: %d %s", resp.StatusCode, body)
	}
	var listed struct {
		Approvals []map[string]json.RawMessage `json:"approvals"`
	}
	if err := json.Unmarshal([]byte(body), &listed); err != nil || len(listed.Approvals) != 2 {
		t.Fatalf("approvals = %s (%v)", body, err)
	}
	for _, approval := range listed.Approvals {
		var nodeID string
		_ = json.Unmarshal(approval["node_id"], &nodeID)
		raw, present := approval["blast_radius"]
		switch nodeID {
		case "with":
			var got events.BlastRadius
			want := events.BlastRadius{Level: events.BlastRadiusL3, Reasons: []events.BlastRadiusReason{{Code: events.BlastRadiusScopeViolation, NodeID: "work", Path: "outside.go"}}}
			if err := json.Unmarshal(raw, &got); err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("blast_radius = %s (%v), want %+v", raw, err, want)
			}
		case "without":
			if present {
				t.Fatalf("a request without a computed level must omit blast_radius, got %s", raw)
			}
		default:
			t.Fatalf("unexpected approval %q", nodeID)
		}
	}
}
