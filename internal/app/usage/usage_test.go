package usage

import (
	"reflect"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

func count(n int64) *int64 { return &n }

func used(in, out int64, cost, currency string) events.UsageRecordedPayload {
	return events.UsageRecordedPayload{InputTokens: count(in), OutputTokens: count(out), ProviderCost: cost, Currency: currency}
}

func event(node, run, attempt string, payload events.Payload) events.Event {
	return events.Event{NodeID: node, NodeRunID: events.NodeRunID(run), AttemptID: events.AttemptID(attempt), Payload: payload}
}

// attempt is the events of one attempt; a nil usage is a call that recorded
// none.
func attempt(node, run, id, adapter string, usage *events.UsageRecordedPayload) []events.Event {
	evs := []events.Event{event(node, run, id, events.AttemptStartedPayload{Number: 1, Adapter: adapter})}
	if usage != nil {
		evs = append(evs, event(node, run, id, *usage))
	}
	return evs
}

func join(groups ...[]events.Event) (all []events.Event) {
	for _, g := range groups {
		all = append(all, g...)
	}
	return all
}

var loop = map[string]Node{"work": {Loop: true}, "other": {Loop: true}}

// roadmap: F3.10a-AC3
func TestTotalsMarkWhatTheyLeaveOut(t *testing.T) {
	known, zero := used(10, 3, "0.5", "USD"), used(0, 0, "0", "USD")
	inputOnly := events.UsageRecordedPayload{InputTokens: count(7)}
	for _, test := range []struct {
		name    string
		evs     []events.Event
		in, out Tokens
	}{
		{"all known", join(attempt("work", "r", "a", "", &known), attempt("work", "r", "b", "", &zero)),
			Tokens{Known: true, Total: 10}, Tokens{Known: true, Total: 3}},
		{"a reported 0 is known", attempt("work", "r", "a", "", &zero), Tokens{Known: true}, Tokens{Known: true}},
		{"one call without usage", join(attempt("work", "r", "a", "", &known), attempt("work", "r", "b", "", nil)),
			Tokens{Known: true, Total: 10, Incomplete: true}, Tokens{Known: true, Total: 3, Incomplete: true}},
		{"one member unknown", attempt("work", "r", "a", "", &inputOnly), Tokens{Known: true, Total: 7}, Tokens{Incomplete: true}},
		{"nothing known", attempt("work", "r", "a", "", nil), Tokens{Incomplete: true}, Tokens{Incomplete: true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			report := Build(test.evs, loop)
			if report.InputTokens != test.in || report.OutputTokens != test.out {
				t.Errorf("run = %+v / %+v, want %+v / %+v", report.InputTokens, report.OutputTokens, test.in, test.out)
			}
			if node := report.Nodes[0]; node.InputTokens != test.in || node.OutputTokens != test.out {
				t.Errorf("node = %+v / %+v", node.InputTokens, node.OutputTokens)
			}
		})
	}
}

// roadmap: F3.10a-AC3
func TestCostsAreAddedOnlyWhenTheRecordProvesOneProviderAndCurrency(t *testing.T) {
	usd := func(cost string) *events.UsageRecordedPayload { u := used(1, 1, cost, "USD"); return &u }
	eur, unnamed := used(1, 1, "2", "EUR"), used(1, 1, "2", "")
	lower := used(1, 1, "0.2", "usd")
	for _, test := range []struct {
		name string
		evs  []events.Event
		want Cost
	}{
		{"exact decimals", join(attempt("work", "r", "a", "", usd("0.1")), attempt("work", "r", "b", "", &lower)),
			Cost{Total: "0.3", Currency: "USD"}},
		{"different fraction lengths", join(attempt("work", "r", "a", "", usd("0.0125")), attempt("work", "r", "b", "", usd("999999999")), attempt("work", "r", "c", "", usd("0.00000000000000000001"))),
			Cost{Total: "999999999.01250000000000000001", Currency: "USD"}},
		{"same tier adapter", join(attempt("work", "r", "a", "claude", usd("1")), attempt("work", "r", "b", "claude", usd("2"))),
			Cost{Total: "3", Currency: "USD"}},
		{"one call unknown", join(attempt("work", "r", "a", "", usd("1")), attempt("work", "r", "b", "", nil)),
			Cost{Total: "1", Currency: "USD", Incomplete: true}},
		{"single call without currency", attempt("work", "r", "a", "", &unnamed), Cost{Total: "2"}},
		{"nothing known", attempt("work", "r", "a", "", nil), Cost{Incomplete: true}},
		{"two currencies", join(attempt("work", "r", "a", "", usd("1")), attempt("work", "r", "b", "", &eur)), Cost{NotAdded: true}},
		{"a currency missing", join(attempt("work", "r", "a", "", usd("1")), attempt("work", "r", "b", "", &unnamed)), Cost{NotAdded: true}},
		{"two tier adapters", join(attempt("work", "r", "a", "claude", usd("1")), attempt("work", "r", "b", "codex", usd("2"))), Cost{NotAdded: true}},
		{"two node runs", join(attempt("work", "r1", "a", "", usd("1")), attempt("work", "r2", "b", "", usd("2"))), Cost{NotAdded: true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := Build(test.evs, loop).Nodes[0].Cost; got != test.want {
				t.Errorf("cost = %+v, want %+v", got, test.want)
			}
		})
	}
}

// roadmap: F3.10a-AC3
func TestWhatCountsAsACall(t *testing.T) {
	agents := map[string]Node{"once": {}, "work": {Loop: true}}
	started := func(node, run string) events.Event { return event(node, run, "", events.NodeStartedPayload{}) }
	evs := []events.Event{
		started("once", "r1"), // interrupted before it recorded anything
		started("once", "r2"),
		event("once", "r2", "", used(5, 6, "", "")),
		started("work", "w"),  // a loop that stopped before an attempt
		started("shell", "s"), // not an Agent node
		event("shell", "s", "x", events.AttemptStartedPayload{Number: 1}),
		event("shell", "s", "x", used(9, 9, "", "")),
	}
	report := Build(evs, agents)
	if len(report.Nodes) != 1 || report.Nodes[0].NodeID != "once" {
		t.Fatalf("nodes = %+v", report.Nodes)
	}
	calls := report.Nodes[0].Calls
	if len(calls) != 2 || !calls[0].Earlier || calls[1].Earlier {
		t.Fatalf("calls = %+v", calls)
	}
	if want := (Tokens{Known: true, Total: 5, Incomplete: true}); report.InputTokens != want {
		t.Errorf("input = %+v", report.InputTokens)
	}
	if got := Build([]events.Event{started("shell", "s")}, map[string]Node{}); got != nil {
		t.Errorf("a run of a graph without an Agent = %+v", got)
	}
}

// roadmap: F3.10a-AC3
func TestAgentNodesThatMadeNoCallLeaveTheRunUnknown(t *testing.T) {
	report := Build(nil, loop)
	if report == nil || len(report.Nodes) != 0 || report.GraphUnknown || report.InputTokens != (Tokens{}) {
		t.Errorf("report = %+v", report)
	}
}

// A resume can give a node a new run that stops before any attempt.
//
// roadmap: F3.10a-AC3
func TestANewerNodeRunWithoutAttemptsStillMakesEarlierCallsEarlier(t *testing.T) {
	recorded := used(1, 1, "1", "USD")
	evs := join(attempt("work", "r1", "a", "", &recorded), []events.Event{event("work", "r2", "", events.NodeStartedPayload{})})
	for name, agents := range map[string]map[string]Node{"graph": loop, "no graph": nil} {
		if calls := Build(evs, agents).Nodes[0].Calls; len(calls) != 1 || !calls[0].Earlier {
			t.Errorf("%s: calls = %+v", name, calls)
		}
	}
}

// roadmap: F3.10a-AC3
func TestWithoutTheGraphCostsOfTwoTierAdaptersAreNotAdded(t *testing.T) {
	one, two := used(1, 1, "1", "USD"), used(1, 1, "2", "USD")
	evs := join(attempt("work", "r", "a", "claude", &one), attempt("work", "r", "b", "codex", &two))
	node := Build(evs, nil).Nodes[0]
	if node.Cost != (Cost{NotAdded: true, Incomplete: true}) || node.Calls[1].Number != 1 {
		t.Errorf("node = %+v", node)
	}
}

// roadmap: F3.10a-AC3
func TestWithoutTheGraphAndWithoutUsageNothingIsKnown(t *testing.T) {
	report := Build(attempt("work", "r", "a", "", nil), nil)
	want := Tokens{Incomplete: true}
	if !report.GraphUnknown || len(report.Nodes) != 0 || report.InputTokens != want || report.OutputTokens != want {
		t.Errorf("report = %+v", report)
	}
}

// roadmap: F3.10a-AC3
func TestWithoutTheGraphEveryTotalIsIncomplete(t *testing.T) {
	recorded := used(4, 2, "1", "USD")
	evs := join(attempt("work", "r", "a", "", &recorded), attempt("maybe", "r2", "b", "", nil))
	report := Build(evs, nil)
	want := Tokens{Known: true, Total: 4, Incomplete: true}
	if !report.GraphUnknown || len(report.Nodes) != 1 || !reflect.DeepEqual(report.InputTokens, want) || !report.Nodes[0].Cost.Incomplete {
		t.Errorf("report = %+v", report)
	}
}
