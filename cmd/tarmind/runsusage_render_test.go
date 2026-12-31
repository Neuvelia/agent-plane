package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

// These F3.10a tests give the usage view of `runs show` hand-written logs that a
// run of the test adapter cannot produce.

const unreadableGraph = "not: [a graph"

// usageCallEvents is one attempt that recorded usage.
func usageCallEvents(node, run, attempt, currency string) []events.Event {
	in := int64(5)
	envelope := events.Event{NodeID: node, NodeRunID: events.NodeRunID(run), AttemptID: events.AttemptID(attempt)}
	started, recorded := envelope, envelope
	started.Payload = events.AttemptStartedPayload{Number: 1}
	recorded.Payload = events.UsageRecordedPayload{InputTokens: &in, ProviderCost: "1", Currency: currency}
	return []events.Event{started, recorded}
}

// shownRecord is the usage section of the text and the usage object of record.
func shownRecord(t *testing.T, record store.Record) (string, string) {
	t.Helper()
	report := storedUsage(record)
	var text bytes.Buffer
	if err := renderUsage(&text, report); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(usageDocument(report))
	if err != nil {
		t.Fatal(err)
	}
	return text.String(), string(raw)
}

// roadmap: F3.10a-AC3
func TestRunsShowMarksTheCallsBeforeAResume(t *testing.T) {
	t.Parallel()
	graph := strings.ReplaceAll(usageGraph, "WORKSPACE", quote(t.TempDir()))
	evs := append(usageCallEvents("work", "r1", "a", "USD"), usageCallEvents("work", "r2", "b", "EUR")...)

	text, raw := shownRecord(t, store.Record{Graph: []byte(graph), Events: evs})
	for _, want := range []string{"    attempt 1 (before a resume): input 5, output unknown, cost 1 USD\n", "    attempt 1: input 5, output unknown, cost 1 EUR\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("text misses %q:\n%s", want, text)
		}
	}
	calls := decodedUsage(t, raw).Nodes[0].Calls
	if len(calls) != 2 || !calls[0].BeforeResume || calls[1].BeforeResume || calls[0].Currency != "USD" || calls[1].Currency != "EUR" {
		t.Errorf("json calls = %s", raw)
	}
}

// roadmap: F3.10a-AC3
func TestRunsShowOfAnUnreadableGraphListsWhatWasRecorded(t *testing.T) {
	t.Parallel()
	text, raw := shownRecord(t, store.Record{Graph: []byte(unreadableGraph), Events: usageCallEvents("work", "r", "a", "USD")})
	if !strings.Contains(text, "  work: input 5 (incomplete), output unknown, cost 1 USD (incomplete)\n") {
		t.Errorf("text =\n%s", text)
	}
	doc := decodedUsage(t, raw)
	if !doc.GraphUnreadable || len(doc.Nodes) != 1 || !doc.InputTokens.Incomplete {
		t.Errorf("json = %s", raw)
	}
}

// roadmap: F3.10a-AC3
func TestRunsShowSaysThatAnUnreadableGraphLeavesUsageUnknown(t *testing.T) {
	t.Parallel()
	text, raw := shownRecord(t, store.Record{Graph: []byte(unreadableGraph)})
	if want := "usage unknown: the graph of this run cannot be read, so whether it had Agent calls is not known\n"; text != want {
		t.Errorf("text = %q", text)
	}
	if want := `{"graph_unreadable":true,"input_tokens":{"incomplete":true},"output_tokens":{"incomplete":true},"nodes":[]}`; raw != want {
		t.Errorf("json = %s", raw)
	}
}

// roadmap: F3.10a-AC3
func TestRunsShowOfAgentNodesThatMadeNoCallIsUnknown(t *testing.T) {
	t.Parallel()
	graph := strings.ReplaceAll(failingUsageGraph, "WORKSPACE", quote(t.TempDir()))
	text, _ := shownRecord(t, store.Record{Graph: []byte(graph)})
	if !strings.HasSuffix(text, "\n  run: input unknown, output unknown\n") {
		t.Errorf("text = %q", text)
	}
}

// A node ID of a log is not trusted: it reaches the terminal as text.
//
// roadmap: F3.10a-AC3
func TestRunsShowPrintsAHostileNodeIDAsText(t *testing.T) {
	t.Parallel()
	text, _ := shownRecord(t, store.Record{Graph: []byte(unreadableGraph), Events: usageCallEvents("a\x1b[2J", "r", "a", "USD")})
	if strings.ContainsRune(text, '\x1b') || !strings.Contains(text, `[2J": input 5`) {
		t.Errorf("text = %q", text)
	}
}
