package events

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// F1.6b, ADR-0066 decision 7: attempt_started may name the tier, adapter, model
// and escalation reason of an attempt from SchemaAttemptTier only.

func attemptStartedWire(schema int, payload string) string {
	return fmt.Sprintf(`{"event_schema_version":%d,"type":"attempt_started","timestamp":"2026-11-01T09:00:01Z","sequence":3,"run_id":"r","graph_id":"g","graph_version":"sha256-v0:x","node_id":"n","node_run_id":"nr","attempt_id":"a","payload":%s}`, schema, payload)
}

func TestSchemaAttemptTierFollowsResume(t *testing.T) {
	if SchemaVersion < SchemaAttemptTier || SchemaAttemptTier != SchemaResume+1 {
		t.Fatalf("SchemaVersion = %d, SchemaAttemptTier = %d", SchemaVersion, SchemaAttemptTier)
	}
}

func TestAttemptTierRoundTripsAtItsSchema(t *testing.T) {
	wire := attemptStartedWire(SchemaAttemptTier, `{"number":3,"max_attempts":3,"tier":2,"adapter":"claude","model":"m","escalation_reason":"identical_evidence"}`)
	var e Event
	if err := json.Unmarshal([]byte(wire), &e); err != nil {
		t.Fatal(err)
	}
	want := AttemptStartedPayload{Number: 3, MaxAttempts: 3, Tier: 2, Adapter: "claude", Model: "m", EscalationReason: EscalationIdenticalEvidence}
	if !reflect.DeepEqual(e.Payload, want) {
		t.Fatalf("payload = %+v, want %+v", e.Payload, want)
	}
	encoded, err := json.Marshal(e)
	if err != nil || string(encoded) != wire {
		t.Fatalf("round trip = %s (%v), want %s", encoded, err, wire)
	}
}

func TestAttemptTierIsRejectedBelowItsSchema(t *testing.T) {
	wire := attemptStartedWire(SchemaAttemptTier-1, `{"number":1,"max_attempts":3,"tier":1,"adapter":"codex"}`)
	var e Event
	if err := json.Unmarshal([]byte(wire), &e); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("requires schema %d", SchemaAttemptTier)) {
		t.Fatalf("err = %v, want a schema error", err)
	}
}

func TestAttemptWithoutTierKeepsItsShape(t *testing.T) {
	for _, schema := range []int{6, SchemaAttemptTier - 1, SchemaAttemptTier} {
		wire := attemptStartedWire(schema, `{"number":1,"max_attempts":3}`)
		var e Event
		if err := json.Unmarshal([]byte(wire), &e); err != nil {
			t.Fatalf("schema %d: %v", schema, err)
		}
		if encoded, err := json.Marshal(e); err != nil || string(encoded) != wire {
			t.Fatalf("schema %d: %s (%v), want %s", schema, encoded, err, wire)
		}
	}
}

func TestAttemptTierRejectsInconsistentFields(t *testing.T) {
	for name, payload := range map[string]string{
		"adapter without tier":        `{"number":1,"max_attempts":3,"adapter":"codex"}`,
		"model without tier":          `{"number":1,"max_attempts":3,"model":"m"}`,
		"reason without tier":         `{"number":2,"max_attempts":3,"escalation_reason":"tier_exhausted"}`,
		"tier without adapter":        `{"number":1,"max_attempts":3,"tier":1}`,
		"negative tier":               `{"number":1,"max_attempts":3,"tier":-1,"adapter":"codex"}`,
		"tier beyond attempts so far": `{"number":1,"max_attempts":3,"tier":2,"adapter":"codex"}`,
		"reason on the first tier":    `{"number":2,"max_attempts":3,"tier":1,"adapter":"codex","escalation_reason":"tier_exhausted"}`,
		"unknown reason":              `{"number":2,"max_attempts":3,"tier":2,"adapter":"codex","escalation_reason":"felt_like_it"}`,
		"oversized adapter":           `{"number":1,"max_attempts":3,"tier":1,"adapter":"` + strings.Repeat("a", MaxAttemptTierText+1) + `"}`,
		"oversized model":             `{"number":1,"max_attempts":3,"tier":1,"adapter":"a","model":"` + strings.Repeat("m", MaxAttemptTierText+1) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			var e Event
			if json.Unmarshal([]byte(attemptStartedWire(SchemaAttemptTier, payload)), &e) == nil {
				t.Fatalf("accepted %s", payload)
			}
		})
	}
}
