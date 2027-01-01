package runexport_test

import (
	"reflect"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/runexport"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

func reported(p events.UsageRecordedPayload) events.Event {
	return attempt("ag", events.UsageRecorded, "a1", p)
}

const recordedOutput = `{"input_tokens":100,"output_tokens":200,"provider_cost":"9","currency":"EUR","model_name":"m"}`

// The event gives the numbers and the currency; a recorded output of the same
// attempt adds only the model name. A second event replaces the first. Without
// the event the recorded output is read as before.
//
// roadmap: F3.10a-AC1
func TestExportTakesUsageFromTheEventAndNeverCountsItTwice(t *testing.T) {
	event := reported(events.UsageRecordedPayload{InputTokens: i64(1), ProviderCost: "0.5", Currency: "USD"})
	output := usageEvent("ag", "a1", "usage", recordedOutput)
	cost, currency, model, euro := "0.5", "USD", "m", "EUR"
	nine := "9"
	fromEvent := runexport.Usage{InputTokens: i64(1), ProviderCost: &cost, Currency: &currency}
	both := fromEvent
	both.ModelName = &model
	for _, test := range []struct {
		name   string
		events []events.Event
		want   runexport.Usage
	}{
		{"event alone", []events.Event{event}, fromEvent},
		{"event then output", []events.Event{event, output}, both},
		{"output then event", []events.Event{output, event}, both},
		{"second event", []events.Event{reported(events.UsageRecordedPayload{OutputTokens: i64(70)}), event}, fromEvent},
		{"output alone", []events.Event{output}, runexport.Usage{InputTokens: i64(100), OutputTokens: i64(200), ProviderCost: &nine, Currency: &euro, ModelName: &model}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := mustBuild(t, acceptedAgentRun(test.events...)).Nodes[0].Attempts[0].Usage
			if got == nil || !reflect.DeepEqual(*got, test.want) {
				t.Fatalf("usage = %+v, want %+v", got, test.want)
			}
		})
	}
}

// A recorded output is held to the bounds of the event.
//
// roadmap: F3.10a-AC1
func TestExportBoundsARecordedOutputLikeTheEvent(t *testing.T) {
	output := usageEvent("ag", "a1", "usage", `{"input_tokens":1099511627777,"output_tokens":1099511627776,"provider_cost":"99999999999","model_name":"m"}`)
	got := mustBuild(t, acceptedAgentRun(output)).Nodes[0].Attempts[0].Usage
	model := "m"
	want := runexport.Usage{OutputTokens: i64(events.MaxUsageTokens), ModelName: &model}
	if got == nil || !reflect.DeepEqual(*got, want) {
		t.Fatalf("usage = %+v, want %+v", got, want)
	}
}

// A retried node gives one row per attempt, each with the usage of its own
// call: in a loop, outside one, and for a node run that recorded no start.
//
// roadmap: F3.10a-AC1
func TestExportOfAResumedRunKeepsTheUsageOfEveryNodeRun(t *testing.T) {
	used := func(n int64) events.UsageRecordedPayload { return events.UsageRecordedPayload{InputTokens: i64(n)} }
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 3}})
	s.add(node("loop", events.NodeStarted, events.NodeStartedPayload{}))
	s.add(attempt("loop", events.AttemptStarted, "a1", started(1)))
	s.add(attempt("loop", events.UsageRecorded, "a1", used(1)))
	s.add(node("single", events.NodeStarted, events.NodeStartedPayload{}))
	s.add(node("single", events.UsageRecorded, used(2)))
	s.add(node("unstarted", events.UsageRecorded, used(3)))
	s.add(resumed())
	s.add(inRun("retry-l", node("loop", events.NodeStarted, events.NodeStartedPayload{})))
	s.add(inRun("retry-l", attempt("loop", events.AttemptStarted, "b1", started(1))))
	s.add(inRun("retry-l", attempt("loop", events.UsageRecorded, "b1", used(4))))
	for i, id := range []string{"single", "unstarted"} {
		s.add(inRun("retry-"+id, node(id, events.NodeStarted, events.NodeStartedPayload{})))
		s.add(inRun("retry-"+id, node(id, events.UsageRecorded, used(int64(5+i)))))
	}
	finish(s, "failed", 9)
	run := mustBuild(t, runexport.Input{Events: s.list})
	for id, want := range map[string][]int64{"loop": {1, 4}, "single": {2, 5}, "unstarted": {3, 6}} {
		var got []int64
		for _, a := range nodeByID(t, run, id).Attempts {
			if a.Usage == nil || a.Usage.InputTokens == nil {
				t.Fatalf("%s: attempt without usage: %+v", id, a)
			}
			got = append(got, *a.Usage.InputTokens)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: usage per attempt = %v, want %v", id, got, want)
		}
	}
}
