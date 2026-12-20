package events

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// #209 slice B, ADR-0064 decision 4: run_started.max_concurrency is the
// effective per-run bound, written from schema 19 only.

func TestRunStartedMaxConcurrencyRoundTripsAtSchema19(t *testing.T) {
	e := runContextEvent(SchemaRunMaxConcurrency, RunStartedPayload{NodeCount: 3, MaxConcurrency: 2}, RunStarted)
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"max_concurrency":2`) {
		t.Fatalf("encoded run_started lacks max_concurrency: %s", data)
	}
	var back Event
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if got := back.Payload.(RunStartedPayload).MaxConcurrency; got != 2 {
		t.Fatalf("max_concurrency = %d, want 2", got)
	}
}

func TestRunStartedMaxConcurrencyIsRejectedBelowSchema19(t *testing.T) {
	e := runContextEvent(SchemaRunMaxConcurrency, RunStartedPayload{NodeCount: 1, MaxConcurrency: 1}, RunStarted)
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	older := strings.Replace(string(data), fmt.Sprintf(`"event_schema_version":%d`, SchemaRunMaxConcurrency), fmt.Sprintf(`"event_schema_version":%d`, SchemaRunMaxConcurrency-1), 1)
	var back Event
	if json.Unmarshal([]byte(older), &back) == nil {
		t.Fatalf("max_concurrency must not decode under schema %d", SchemaRunMaxConcurrency-1)
	}
	e.SchemaVersion = SchemaRunMaxConcurrency - 1
	if _, err := json.Marshal(e); err == nil {
		t.Fatalf("max_concurrency must not be written under schema %d", SchemaRunMaxConcurrency-1)
	}
}

func TestRunStartedMaxConcurrencyMustBeAtLeastOne(t *testing.T) {
	e := runContextEvent(SchemaRunMaxConcurrency, RunStartedPayload{NodeCount: 1, MaxConcurrency: -1}, RunStarted)
	if _, err := json.Marshal(e); err == nil || !strings.Contains(err.Error(), "at least 1") {
		t.Fatalf("negative max_concurrency: err = %v, want at least 1", err)
	}
	wire := `{"event_schema_version":19,"type":"run_started","timestamp":"2026-11-01T09:00:01Z","sequence":1,"run_id":"r","graph_id":"g","graph_version":"sha256-v0:x","payload":{"node_count":1,"max_concurrency":-2}}`
	var back Event
	if json.Unmarshal([]byte(wire), &back) == nil {
		t.Fatal("a negative max_concurrency must not decode")
	}
}

func TestRunStartedWithoutMaxConcurrencyDecodesOnSchema18(t *testing.T) {
	wire := `{"event_schema_version":18,"type":"run_started","timestamp":"2026-11-01T09:00:01Z","sequence":1,"run_id":"r","graph_id":"g","graph_version":"sha256-v0:x","payload":{"node_count":1}}`
	var back Event
	if err := json.Unmarshal([]byte(wire), &back); err != nil {
		t.Fatalf("a schema-18 run_started must still decode: %v", err)
	}
	if got := back.Payload.(RunStartedPayload).MaxConcurrency; got != 0 {
		t.Fatalf("max_concurrency = %d, want 0 (not recorded)", got)
	}
}

func TestSchemaNewerThanTheBuildIsUnsupported(t *testing.T) {
	newer := SchemaVersion + 1
	wire := fmt.Sprintf(`{"event_schema_version":%d,"type":"run_started","timestamp":"2026-11-01T09:00:01Z","sequence":1,"run_id":"r","graph_id":"g","graph_version":"sha256-v0:x","payload":{"node_count":1,"max_concurrency":1}}`, newer)
	var back Event
	err := json.Unmarshal([]byte(wire), &back)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("unsupported event schema version %d", newer)) {
		t.Fatalf("schema %d: err = %v, want unsupported", newer, err)
	}
}
