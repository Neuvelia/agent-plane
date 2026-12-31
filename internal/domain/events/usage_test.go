package events

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func usageEvent(p UsageRecordedPayload) Event {
	return Event{SchemaVersion: SchemaUsageRecorded, Type: UsageRecorded, Timestamp: time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
		Sequence: 1, RunID: "r", GraphID: "g", GraphVersion: "v", NodeID: "n", NodeRunID: "nr", Payload: p}
}

// A reported 0 survives the round trip, an unknown member stays absent, and a
// log stamped below 29 cannot hold the event.
//
// roadmap: F3.10a-AC1
func TestUsageRecordedRoundTripsAndRequiresItsSchema(t *testing.T) {
	want := UsageRecordedPayload{InputTokens: new(int64(0)), ProviderCost: "0.5", Currency: "USD"}
	encoded, err := json.Marshal(usageEvent(want))
	if err != nil || strings.Contains(string(encoded), "output_tokens") {
		t.Fatalf("%s %v", encoded, err)
	}
	var decoded Event
	if err := json.Unmarshal(encoded, &decoded); err != nil || !reflect.DeepEqual(decoded.Payload, want) {
		t.Fatalf("%+v %v", decoded.Payload, err)
	}
	older := strings.Replace(string(encoded), `"event_schema_version":29`, `"event_schema_version":28`, 1)
	if err := json.Unmarshal([]byte(older), &decoded); err == nil || !strings.Contains(err.Error(), "requires schema 29") {
		t.Fatalf("schema 28: %v", err)
	}
}

// roadmap: F3.10a-AC1
func TestUsageRecordedRefusesValuesOutsideItsBounds(t *testing.T) {
	ok := new(int64(1))
	for name, p := range map[string]UsageRecordedPayload{
		"nothing":               {},
		"currency alone":        {Currency: "USD"},
		"negative tokens":       {InputTokens: new(int64(-1))},
		"huge tokens":           {OutputTokens: new(int64(MaxUsageTokens + 1))},
		"cost not a number":     {ProviderCost: "NaN"},
		"cost with an exponent": {ProviderCost: "1e3"}, // Bounded writes it out before the event
		"huge cost":             {ProviderCost: "1000000001"},
		"long cost":             {ProviderCost: "0." + strings.Repeat("1", MaxUsageCostBytes)},
		"text as currency":      {ProviderCost: "1", Currency: "not a code"},
		"currency without cost": {InputTokens: ok, Currency: "USD"},
	} {
		if err := usageEvent(p).Validate(); err == nil {
			t.Errorf("%s: accepted %+v", name, p)
		}
	}
	for name, edit := range map[string]func(*Event){
		"no node":     func(e *Event) { e.NodeID = "" },
		"no node run": func(e *Event) { e.NodeRunID = "" },
	} {
		e := usageEvent(UsageRecordedPayload{InputTokens: ok})
		edit(&e)
		if err := e.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := json.Unmarshal([]byte(`{"event_schema_version":29,"type":"usage_recorded","timestamp":"2026-12-31T00:00:00Z","sequence":1,"run_id":"r","graph_id":"g","graph_version":"v","node_id":"n","node_run_id":"nr","payload":{"input_tokens":1,"model_name":"text"}}`), new(Event)); err == nil {
		t.Error("a member the schema does not have was accepted")
	}
}

// A retained event does not share its counts with the writer.
func TestUsageRecordedIsCloned(t *testing.T) {
	count := int64(1)
	cloned := ClonePayload(UsageRecordedPayload{InputTokens: &count}).(UsageRecordedPayload)
	count = 2
	if *cloned.InputTokens != 1 {
		t.Fatal("clone shares the count")
	}
}

// A cost with an exponent becomes the same value as a plain decimal; one whose
// plain form is out of bounds is unknown.
//
// roadmap: F3.10a-AC1
func TestBoundedWritesACostWithAnExponentAsAPlainDecimal(t *testing.T) {
	for reported, want := range map[string]string{
		"9.5e-05": "0.000095", "1.2E-6": "0.0000012", "5e-7": "0.0000005",
		"1e3": "1000", "1.25e+1": "12.5", "12.50e-1": "1.25", "100e-2": "1",
		"007e-1": "0.7", "0.00e5": "0", "0e5": "0", "0e999999999999999999999": "0",
		"9.499999999999999e-05": "0.00009499999999999999", "1e9": "1000000000",
		"0.00000050":    "0.00000050", // no exponent: kept as spelled
		"1.000000001e9": "", "1e10": "", "1e-31": "", "1e999999999": "", "1e-999999999": "",
		"1e999999999999999999999": "", "-1e3": "", "+1e3": "", "1e": "", "e5": "", "1.e5": "", ".5e1": "",
		"1e1.5": "", "1e" + strings.Repeat("0", MaxUsageCostBytes) + "1": "",
	} {
		got := UsageRecordedPayload{ProviderCost: reported, Currency: "USD"}.Bounded()
		if got.ProviderCost != want || (got.Currency == "") != (want == "") {
			t.Errorf("%q: got %+v, want cost %q", reported, got, want)
		}
	}
}
