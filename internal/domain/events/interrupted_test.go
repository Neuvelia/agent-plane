package events

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// ADR-0091: schema 25 adds run_interrupted.

func interruptedEvent(schema int, reason string) Event {
	return Event{SchemaVersion: schema, Type: RunInterrupted, Timestamp: time.Unix(1, 0).UTC(), Sequence: 5, RunID: "run", GraphID: "g", GraphVersion: "sha256-v0:x", Payload: RunInterruptedPayload{Reason: reason}}
}

// roadmap: F3.4-AC2
func TestRunInterruptedIsReadOnlyFromSchema25(t *testing.T) {
	if SchemaVersion < SchemaRunInterrupted || SchemaRunInterrupted != SchemaPolicySecrets+1 {
		t.Fatalf("SchemaVersion = %d, SchemaRunInterrupted = %d", SchemaVersion, SchemaRunInterrupted)
	}
	data, err := json.Marshal(interruptedEvent(SchemaRunInterrupted, InterruptedHangup))
	if err != nil || !strings.Contains(string(data), `"payload":{"reason":"hangup"}`) {
		t.Fatalf("encoded run_interrupted = %s, %v", data, err)
	}
	var back Event
	if err := json.Unmarshal(data, &back); err != nil || back.Payload != (RunInterruptedPayload{Reason: InterruptedHangup}) {
		t.Fatalf("decoded run_interrupted = %+v, %v", back.Payload, err)
	}
	older := strings.Replace(string(data), fmt.Sprintf(`"event_schema_version":%d`, SchemaRunInterrupted), fmt.Sprintf(`"event_schema_version":%d`, SchemaRunInterrupted-1), 1)
	if err := json.Unmarshal([]byte(older), &back); err == nil || !strings.Contains(err.Error(), "requires schema 25") {
		t.Fatalf("run_interrupted stamped below 25 decoded: %v", err)
	}
	if _, err := json.Marshal(interruptedEvent(SchemaRunInterrupted-1, InterruptedHangup)); err == nil {
		t.Fatal("run_interrupted was written under schema 24")
	}
}

// roadmap: F3.4-AC2
func TestRunInterruptedRejectsNodeCorrelation(t *testing.T) {
	for name, correlate := range map[string]func(*Event){
		"node":     func(e *Event) { e.NodeID = "a" },
		"node run": func(e *Event) { e.NodeID, e.NodeRunID = "a", "nr" },
		"attempt":  func(e *Event) { e.NodeID, e.NodeRunID, e.AttemptID = "a", "nr", "at" },
	} {
		event := interruptedEvent(SchemaRunInterrupted, InterruptedHangup)
		correlate(&event)
		if err := event.Validate(); err == nil || !strings.Contains(err.Error(), "node correlation") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestRunInterruptedReasonIsClosed(t *testing.T) {
	for _, reason := range []string{"", "interrupt", "crash", "Hangup"} {
		if err := interruptedEvent(SchemaRunInterrupted, reason).Validate(); err == nil {
			t.Errorf("reason %q was accepted", reason)
		}
	}
	valid := `{"event_schema_version":25,"type":"run_interrupted","timestamp":"2026-12-28T09:00:00Z","sequence":2,"run_id":"r","graph_id":"g","graph_version":"sha256-v0:x","payload":{"reason":"hangup"}}`
	var event Event
	if err := json.Unmarshal([]byte(valid), &event); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(strings.Replace(valid, `"hangup"`, `"hangup","pid":1`, 1)), &event); err == nil {
		t.Fatal("an unknown payload field was accepted")
	}
}
