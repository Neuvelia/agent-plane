package events

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// F3.9d T3, ADR-0078 decision 3: approval_requested carries the optional,
// bounded blast_radius from schema 20 only.

func requestWithLevel(schema int, level *BlastRadius) Event {
	return runContextEvent(schema, ApprovalRequestedPayload{Prompt: "ship?", Context: []ApprovalContext{}, BlastRadius: level}, ApprovalRequested)
}

func scopeViolationLevel() *BlastRadius {
	return &BlastRadius{Level: BlastRadiusL3, Reasons: []BlastRadiusReason{{Code: BlastRadiusScopeViolation, NodeID: "work", Path: "outside.go"}}, OmittedReasons: 2}
}

// roadmap: F3.9d-AC3
func TestApprovalRequestedBlastRadiusRoundTripsAtSchema20(t *testing.T) {
	data, err := json.Marshal(requestWithLevel(SchemaBlastRadius, scopeViolationLevel()))
	if err != nil {
		t.Fatal(err)
	}
	want := `"blast_radius":{"level":"L3","reasons":[{"code":"scope_violation","node_id":"work","path":"outside.go"}],"omitted_reasons":2}`
	if !strings.Contains(string(data), want) {
		t.Fatalf("encoded approval_requested lacks blast_radius: %s", data)
	}
	var back Event
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	got := back.Payload.(ApprovalRequestedPayload).BlastRadius
	if got == nil || got.Level != BlastRadiusL3 || len(got.Reasons) != 1 || got.Reasons[0].Path != "outside.go" || got.OmittedReasons != 2 {
		t.Fatalf("decoded blast_radius = %+v", got)
	}
}

// roadmap: F3.9d-AC3
func TestOldApprovalStreamHasNoLevel(t *testing.T) {
	wire := `{"event_schema_version":19,"type":"approval_requested","timestamp":"2026-11-01T09:00:01Z","sequence":3,"run_id":"r","graph_id":"g","graph_version":"sha256-v0:x","node_id":"h","node_run_id":"nr","payload":{"prompt":"ship?","context":[]}}`
	var back Event
	if err := json.Unmarshal([]byte(wire), &back); err != nil {
		t.Fatalf("a schema-19 approval_requested must still decode: %v", err)
	}
	if level := back.Payload.(ApprovalRequestedPayload).BlastRadius; level != nil {
		t.Fatalf("blast_radius = %+v, want absent (not computed)", level)
	}
	current, err := json.Marshal(requestWithLevel(SchemaBlastRadius, scopeViolationLevel()))
	if err != nil {
		t.Fatal(err)
	}
	older := strings.Replace(string(current), fmt.Sprintf(`"event_schema_version":%d`, SchemaBlastRadius), fmt.Sprintf(`"event_schema_version":%d`, SchemaBlastRadius-1), 1)
	if json.Unmarshal([]byte(older), &back) == nil {
		t.Fatalf("blast_radius must not decode under schema %d", SchemaBlastRadius-1)
	}
	if _, err := json.Marshal(requestWithLevel(SchemaBlastRadius-1, scopeViolationLevel())); err == nil {
		t.Fatalf("blast_radius must not be written under schema %d", SchemaBlastRadius-1)
	}
}

func TestBlastRadiusRejectsValuesOutsideTheContract(t *testing.T) {
	tooMany := make([]BlastRadiusReason, MaxBlastRadiusReasons+1)
	for i := range tooMany {
		tooMany[i] = BlastRadiusReason{Code: BlastRadiusFactsMissing, NodeID: fmt.Sprintf("n%d", i)}
	}
	cases := map[string]BlastRadius{
		"unknown level":         {Level: "L4", Reasons: []BlastRadiusReason{}},
		"empty level":           {Reasons: []BlastRadiusReason{}},
		"null reasons":          {Level: BlastRadiusL1},
		"unknown code":          {Level: BlastRadiusL2, Reasons: []BlastRadiusReason{{Code: "model_says_safe", NodeID: "a"}}},
		"too many reasons":      {Level: BlastRadiusL2, Reasons: tooMany},
		"negative omitted":      {Level: BlastRadiusL2, Reasons: []BlastRadiusReason{}, OmittedReasons: -1},
		"missing node":          {Level: BlastRadiusL2, Reasons: []BlastRadiusReason{{Code: BlastRadiusFactsMissing}}},
		"path on another code":  {Level: BlastRadiusL2, Reasons: []BlastRadiusReason{{Code: BlastRadiusWritesInScope, NodeID: "a", Path: "src/a.go"}}},
		"path beyond the bound": {Level: BlastRadiusL3, Reasons: []BlastRadiusReason{{Code: BlastRadiusScopeViolation, NodeID: "a", Path: strings.Repeat("p", MaxApprovalContextValue+1)}}},
		"path not UTF-8":        {Level: BlastRadiusL3, Reasons: []BlastRadiusReason{{Code: BlastRadiusScopeViolation, NodeID: "a", Path: "\xff"}}},
	}
	for name, level := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := json.Marshal(requestWithLevel(SchemaBlastRadius, &level)); err == nil {
				t.Fatal("an invalid blast_radius was written")
			}
		})
	}
}

func TestBlastRadiusDecodeRejectsUnknownLevelAndFields(t *testing.T) {
	base := `{"event_schema_version":20,"type":"approval_requested","timestamp":"2026-11-01T09:00:01Z","sequence":3,"run_id":"r","graph_id":"g","graph_version":"sha256-v0:x","node_id":"h","node_run_id":"nr","payload":{"prompt":"ship?","context":[],"blast_radius":%s}}`
	for _, level := range []string{
		`{"level":"L0","reasons":[]}`,
		`{"level":"L1","reasons":[],"confidence":0.9}`,
		`{"level":"L2","reasons":[{"code":"facts_missing","node_id":"a","risk":"low"}]}`,
	} {
		var back Event
		if json.Unmarshal([]byte(fmt.Sprintf(base, level)), &back) == nil {
			t.Fatalf("decoded %s", level)
		}
	}
}

func TestApprovalRequestedCloneSharesNoBlastRadius(t *testing.T) {
	original := ApprovalRequestedPayload{Prompt: "p", Context: []ApprovalContext{{Name: "a", Value: "v"}}, BlastRadius: scopeViolationLevel()}
	cloned := ClonePayload(original).(ApprovalRequestedPayload)
	cloned.BlastRadius.Reasons[0].Path = "changed"
	cloned.Context[0].Value = "changed"
	if original.BlastRadius.Reasons[0].Path != "outside.go" || original.Context[0].Value != "v" {
		t.Fatal("a clone must not share the reasons or context with the original")
	}
	var absent *BlastRadius
	if absent.Clone() != nil {
		t.Fatal("an absent blast_radius must stay absent")
	}
}
