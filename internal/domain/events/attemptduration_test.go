package events

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// ADR-0093: attempt_finished may carry duration_ms from SchemaAttemptDuration
// only; zero is a fact and absent means not recorded.

func attemptFinishedWire(schema int, payload string) string {
	return fmt.Sprintf(`{"event_schema_version":%d,"type":"attempt_finished","timestamp":"2026-11-01T09:00:01Z","sequence":4,"run_id":"r","graph_id":"g","graph_version":"sha256-v0:x","node_id":"n","node_run_id":"nr","attempt_id":"a","payload":%s}`, schema, payload)
}

func TestSchemaAttemptDurationFollowsRunInterrupted(t *testing.T) {
	if SchemaVersion < SchemaAttemptDuration || SchemaAttemptDuration != SchemaRunInterrupted+1 {
		t.Fatalf("SchemaVersion = %d, SchemaAttemptDuration = %d", SchemaVersion, SchemaAttemptDuration)
	}
}

func TestAttemptDurationZeroAndAbsentStayDistinct(t *testing.T) {
	for payload, want := range map[string]string{
		`{"outcome":"execution_error"}`:                    "absent",
		`{"outcome":"execution_error","duration_ms":0}`:    "0",
		`{"outcome":"execution_error","duration_ms":1500}`: "1500",
	} {
		var e Event
		if err := json.Unmarshal([]byte(attemptFinishedWire(SchemaAttemptDuration, payload)), &e); err != nil {
			t.Fatalf("%s: %v", payload, err)
		}
		cloned := ClonePayload(e.Payload).(AttemptFinishedPayload)
		got := "absent"
		if d := cloned.DurationMS; d != nil {
			got = fmt.Sprint(*d)
			*e.Payload.(AttemptFinishedPayload).DurationMS = -1
			if fmt.Sprint(*d) != got {
				t.Errorf("%s: the clone shares the duration", payload)
			}
		}
		written, err := json.Marshal(cloned)
		if got != want || err != nil || strings.Contains(string(written), "duration_ms") != (want != "absent") {
			t.Errorf("%s: duration %s written %s, %v", payload, got, written, err)
		}
	}
}

func TestAttemptDurationRefused(t *testing.T) {
	cases := map[string]string{
		"negative":       attemptFinishedWire(SchemaAttemptDuration, `{"outcome":"cancelled","duration_ms":-1}`),
		"older schema":   attemptFinishedWire(SchemaAttemptDuration-1, `{"outcome":"cancelled","duration_ms":0}`),
		"not an integer": attemptFinishedWire(SchemaAttemptDuration, `{"outcome":"cancelled","duration_ms":1.5}`),
	}
	for name, wire := range cases {
		if err := json.Unmarshal([]byte(wire), &Event{}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	var old Event
	if err := json.Unmarshal([]byte(attemptFinishedWire(SchemaAttemptDuration-1, `{"outcome":"cancelled"}`)), &old); err != nil {
		t.Fatalf("an older log without the field: %v", err)
	}
}
