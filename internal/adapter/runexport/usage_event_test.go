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
