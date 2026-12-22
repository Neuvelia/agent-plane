package events

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// F3.3 T2, ADR-0070: schema 21 adds run_resumed, node_finished.value_ref and
// the terminal reason uncertain_side_effect.

var testValueHash = strings.Repeat("ab", 32)

func resumedPayload() RunResumedPayload {
	return RunResumedPayload{
		RuntimeVersion: "v1.2.3", Kept: []string{"a"}, Pending: []string{"c"},
		Uncertain: []string{"b"}, Retried: []string{}, Waiting: []string{},
	}
}

func resumedEvent(schema int, p RunResumedPayload) Event {
	return Event{SchemaVersion: schema, Type: RunResumed, Timestamp: time.Unix(1, 0).UTC(), Sequence: 5, RunID: "run", GraphID: "g", GraphVersion: "sha256-v0:x", Payload: p}
}

func finishedEvent(schema int, p NodeFinishedPayload) Event {
	return Event{SchemaVersion: schema, Type: NodeFinished, Timestamp: time.Unix(1, 0).UTC(), Sequence: 3, RunID: "run", GraphID: "g", GraphVersion: "sha256-v0:x", NodeID: "a", NodeRunID: "nr", Payload: p}
}

func TestSchemaResumeIsCurrent(t *testing.T) {
	if SchemaVersion != SchemaResume || SchemaResume != SchemaBlastRadius+1 {
		t.Fatalf("SchemaVersion = %d, SchemaResume = %d", SchemaVersion, SchemaResume)
	}
}

func TestRunResumedRoundTripsAtSchema21(t *testing.T) {
	data, err := json.Marshal(resumedEvent(SchemaResume, resumedPayload()))
	if err != nil {
		t.Fatal(err)
	}
	want := `"payload":{"runtime_version":"v1.2.3","kept":["a"],"pending":["c"],"uncertain":["b"],"retried":[],"waiting":[]}`
	if !strings.Contains(string(data), want) {
		t.Fatalf("encoded run_resumed = %s", data)
	}
	var back Event
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	got := back.Payload.(RunResumedPayload)
	if got.RuntimeVersion != "v1.2.3" || got.Kept[0] != "a" || got.Uncertain[0] != "b" || got.Retried == nil || len(got.Waiting) != 0 {
		t.Fatalf("decoded run_resumed = %+v", got)
	}
}

func TestRunResumedRequiresSchema21(t *testing.T) {
	if _, err := json.Marshal(resumedEvent(SchemaResume-1, resumedPayload())); err == nil {
		t.Fatal("run_resumed was written under schema 20")
	}
	data, err := json.Marshal(resumedEvent(SchemaResume, resumedPayload()))
	if err != nil {
		t.Fatal(err)
	}
	older := strings.Replace(string(data), fmt.Sprintf(`"event_schema_version":%d`, SchemaResume), fmt.Sprintf(`"event_schema_version":%d`, SchemaResume-1), 1)
	var back Event
	if json.Unmarshal([]byte(older), &back) == nil {
		t.Fatal("run_resumed decoded under schema 20")
	}
}

func TestRunResumedRejectsValuesOutsideTheContract(t *testing.T) {
	mutate := func(f func(*RunResumedPayload)) RunResumedPayload {
		p := resumedPayload()
		f(&p)
		return p
	}
	cases := map[string]RunResumedPayload{
		"no version":               mutate(func(p *RunResumedPayload) { p.RuntimeVersion = "" }),
		"long version":             mutate(func(p *RunResumedPayload) { p.RuntimeVersion = strings.Repeat("v", MaxRuntimeVersion+1) }),
		"newline":                  mutate(func(p *RunResumedPayload) { p.RuntimeVersion = "v1\nv2" }),
		"null kept":                mutate(func(p *RunResumedPayload) { p.Kept = nil }),
		"null waiting":             mutate(func(p *RunResumedPayload) { p.Waiting = nil }),
		"empty node ID":            mutate(func(p *RunResumedPayload) { p.Pending = []string{" "} }),
		"node ID with space":       mutate(func(p *RunResumedPayload) { p.Pending = []string{"build app"} }),
		"node ID with newline":     mutate(func(p *RunResumedPayload) { p.Uncertain = []string{"b\n"} }),
		"node ID is a path":        mutate(func(p *RunResumedPayload) { p.Waiting = []string{"/home/user/secret.txt"} }),
		"duplicate node":           mutate(func(p *RunResumedPayload) { p.Uncertain = []string{"b", "b"} }),
		"not UTF-8":                mutate(func(p *RunResumedPayload) { p.Retried = []string{"\xff"} }),
		"kept and pending overlap": mutate(func(p *RunResumedPayload) { p.Pending = []string{"a"} }),
		"retried not uncertain":    mutate(func(p *RunResumedPayload) { p.Retried = []string{"a"} }),
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := json.Marshal(resumedEvent(SchemaResume, p)); err == nil {
				t.Fatal("an invalid run_resumed was written")
			}
		})
	}
	withNode := resumedEvent(SchemaResume, resumedPayload())
	withNode.NodeID, withNode.NodeRunID = "a", "nr"
	if _, err := json.Marshal(withNode); err == nil {
		t.Fatal("run_resumed must not carry node correlation")
	}
}

func TestRunResumedDecodeRejectsUnknownFields(t *testing.T) {
	line := `{"event_schema_version":21,"type":"run_resumed","timestamp":"2026-11-01T09:00:01Z","sequence":5,"run_id":"r","graph_id":"g","graph_version":"sha256-v0:x","payload":{"runtime_version":"v1","kept":[],"pending":[],"uncertain":[],"retried":[],"waiting":[],"value":"secret"}}`
	var back Event
	if json.Unmarshal([]byte(line), &back) == nil {
		t.Fatal("run_resumed decoded with an unknown field")
	}
}

func TestRunResumedCloneSharesNoSlice(t *testing.T) {
	original := resumedPayload()
	cloned := ClonePayload(original).(RunResumedPayload)
	cloned.Kept[0], cloned.Uncertain[0] = "changed", "changed"
	if original.Kept[0] != "a" || original.Uncertain[0] != "b" {
		t.Fatal("a clone must not share node lists with the original")
	}
}

func TestValueRefRoundTripsAndCarriesNoValue(t *testing.T) {
	p := NodeFinishedPayload{Status: "succeeded", ValueRef: map[string]string{"out": testValueHash}}
	data, err := json.Marshal(finishedEvent(SchemaResume, p))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"value_ref":{"out":"`+testValueHash+`"}`) {
		t.Fatalf("encoded node_finished = %s", data)
	}
	var back Event
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	got := back.Payload.(NodeFinishedPayload).ValueRef
	if got["out"] != testValueHash || len(got) != 1 {
		t.Fatalf("decoded value_ref = %v", got)
	}
	cloned := ClonePayload(back.Payload).(NodeFinishedPayload)
	cloned.ValueRef["out"] = "changed"
	if got["out"] != testValueHash {
		t.Fatal("a clone must not share value_ref with the original")
	}
}

func TestValueRefIsAbsentByDefaultAndRejectedBelowSchema21(t *testing.T) {
	data, err := json.Marshal(finishedEvent(SchemaResume, NodeFinishedPayload{Status: "succeeded"}))
	if err != nil || strings.Contains(string(data), "value_ref") {
		t.Fatalf("an ordinary node_finished must not carry value_ref: %s %v", data, err)
	}
	p := NodeFinishedPayload{Status: "succeeded", ValueRef: map[string]string{"out": testValueHash}}
	if _, err := json.Marshal(finishedEvent(SchemaResume-1, p)); err == nil {
		t.Fatal("value_ref was written under schema 20")
	}
	old := `{"event_schema_version":20,"type":"node_finished","timestamp":"2026-11-01T09:00:03Z","sequence":3,"run_id":"r","graph_id":"g","graph_version":"sha256-v0:x","node_id":"a","node_run_id":"nr","payload":{"status":"succeeded"}}`
	var back Event
	if err := json.Unmarshal([]byte(old), &back); err != nil || back.Payload.(NodeFinishedPayload).ValueRef != nil {
		t.Fatalf("a schema-20 node_finished must decode without value_ref: %v", err)
	}
	withRef := strings.Replace(old, `"succeeded"}`, `"succeeded","value_ref":{"out":"`+testValueHash+`"}}`, 1)
	if json.Unmarshal([]byte(withRef), &back) == nil {
		t.Fatal("value_ref decoded under schema 20")
	}
}

func TestValueRefRejectsValuesOutsideTheContract(t *testing.T) {
	cases := map[string]NodeFinishedPayload{
		"empty map":      {Status: "succeeded", ValueRef: map[string]string{}},
		"short hash":     {Status: "succeeded", ValueRef: map[string]string{"out": "abc"}},
		"upper hash":     {Status: "succeeded", ValueRef: map[string]string{"out": strings.ToUpper(testValueHash)}},
		"not hex":        {Status: "succeeded", ValueRef: map[string]string{"out": strings.Repeat("z", 64)}},
		"bad port":       {Status: "succeeded", ValueRef: map[string]string{"Out.x": testValueHash}},
		"graph input":    {Status: "succeeded", ValueRef: map[string]string{"inputs.x": testValueHash}},
		"failed node":    {Status: "failed", FailureKind: "execution_error", ValueRef: map[string]string{"out": testValueHash}},
		"cancelled node": {Status: "cancelled", ValueRef: map[string]string{"out": testValueHash}},
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := json.Marshal(finishedEvent(SchemaResume, p)); err == nil {
				t.Fatal("an invalid value_ref was written")
			}
		})
	}
}

func TestUncertainSideEffectReason(t *testing.T) {
	uncertain := NodeFinishedPayload{Status: "failed", FailureKind: "needs_intervention", Reason: ReasonUncertainSideEffect}
	data, err := json.Marshal(finishedEvent(SchemaResume, uncertain))
	if err != nil {
		t.Fatal(err)
	}
	var back Event
	if err := json.Unmarshal(data, &back); err != nil || back.Payload.(NodeFinishedPayload).Reason != ReasonUncertainSideEffect {
		t.Fatalf("round trip: %v %+v", err, back.Payload)
	}
	run := Event{SchemaVersion: SchemaResume, Type: RunFinished, Timestamp: time.Unix(1, 0).UTC(), Sequence: 9, RunID: "run", GraphID: "g", GraphVersion: "sha256-v0:x",
		Payload: RunFinishedPayload{Status: "failed", FailureKind: "needs_intervention", Reason: ReasonUncertainSideEffect}}
	if _, err := json.Marshal(run); err != nil {
		t.Fatalf("run_finished with uncertain_side_effect: %v", err)
	}
	if _, err := json.Marshal(finishedEvent(SchemaResume-1, uncertain)); err == nil {
		t.Fatal("uncertain_side_effect was written under schema 20")
	}
	terminated := Event{SchemaVersion: SchemaResume, Type: NodeTerminated, Timestamp: time.Unix(1, 0).UTC(), Sequence: 3, RunID: "run", GraphID: "g", GraphVersion: "sha256-v0:x", NodeID: "a", NodeRunID: "nr",
		Payload: NodeTerminatedPayload{Status: "failed", FailureKind: "needs_intervention", Reason: ReasonUncertainSideEffect}}
	if _, err := json.Marshal(terminated); err == nil {
		t.Fatal("uncertain_side_effect was accepted on node_terminated")
	}
	older := strings.Replace(string(data), `"event_schema_version":21`, `"event_schema_version":20`, 1)
	if json.Unmarshal([]byte(older), &back) == nil {
		t.Fatal("uncertain_side_effect decoded under schema 20")
	}
	for name, p := range map[string]NodeFinishedPayload{
		"other failure": {Status: "failed", FailureKind: "execution_error", Reason: ReasonUncertainSideEffect},
		"cancelled":     {Status: "cancelled", Reason: ReasonUncertainSideEffect},
		"succeeded":     {Status: "succeeded", Reason: ReasonUncertainSideEffect},
	} {
		if _, err := json.Marshal(finishedEvent(SchemaResume, p)); err == nil {
			t.Fatalf("%s: uncertain_side_effect was accepted", name)
		}
	}
}

func TestUncertainSideEffectIsNotACancelCause(t *testing.T) {
	if ValidReason(ReasonUncertainSideEffect) {
		t.Fatal("uncertain_side_effect must stay out of the cancel-cause vocabulary")
	}
	cancel := cancelEvent(SchemaResume, CancelRequested, false, CancelRequestedPayload{Scope: CancelScopeRun, Reason: ReasonUncertainSideEffect, Source: CancelSourceSignal})
	if _, err := json.Marshal(cancel); err == nil {
		t.Fatal("cancel_requested accepted uncertain_side_effect")
	}
}

// F3.3 acceptance criterion 6 (no value content in run_resumed or acceptance
// events): the encoded payloads have only the contract's keys, and the decoder
// rejects any field that could carry a value.
func TestResumeEventsCarryNoValueContent(t *testing.T) {
	resumed, err := json.Marshal(resumedPayload())
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(resumed, &keys); err != nil || len(keys) != 6 {
		t.Fatalf("run_resumed payload keys = %v (%v), want the six contract keys", keys, err)
	}
	const wire = `{"event_schema_version":21,"type":%q,"timestamp":"2026-11-01T09:00:03Z","sequence":3,"run_id":"r","graph_id":"g","graph_version":"sha256-v0:x","payload":%s}`
	bases := map[Type]string{
		NodeFinished: `{"status":"succeeded","%s":"SENTINEL"}`,
		RunResumed:   `{"runtime_version":"v1","kept":[],"pending":[],"uncertain":[],"retried":[],"waiting":[],"%s":"SENTINEL"}`,
	}
	for typ, base := range bases {
		for _, field := range []string{"value", "values", "output", "outputs", "content"} {
			var back Event
			if json.Unmarshal([]byte(fmt.Sprintf(wire, typ, fmt.Sprintf(base, field))), &back) == nil {
				t.Fatalf("%s decoded a %q field", typ, field)
			}
		}
	}
}
