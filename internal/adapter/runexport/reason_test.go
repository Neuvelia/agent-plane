package runexport_test

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/runexport"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// cancelledRun is a one-Shell-node run stopped by a run-scoped cancel with the
// given cause: cancel_requested, the node cancelled with the cause, and
// run_finished cancelled with the cause (F3.4 reasons table).
func cancelledRun(reason, source string) runexport.Input {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 1}})
	s.add(node("work", events.NodeStarted, events.NodeStartedPayload{}))
	s.add(events.Event{Type: events.CancelRequested, Payload: events.CancelRequestedPayload{Scope: events.CancelScopeRun, Reason: reason, Source: source}})
	s.add(node("work", events.ProcessTerminated, events.ProcessTerminatedPayload{Method: events.ProcessGraceful, GraceMS: 5000, ElapsedMS: 40}))
	s.add(node("work", events.NodeFinished, events.NodeFinishedPayload{Status: "cancelled", DurationMS: i64(3000), Reason: reason}))
	s.add(events.Event{Type: events.RunFinished, Payload: events.RunFinishedPayload{Status: "cancelled", DurationMS: 5000, Reason: reason}})
	return runexport.Input{Events: s.list, NodeTypes: map[string]string{"work": "shell"}}
}

func runTimeoutScenario() runexport.Input {
	return cancelledRun(events.ReasonRunTimeout, events.CancelSourceDeadline)
}

func userCancelScenario() runexport.Input {
	return cancelledRun(events.ReasonUserCancel, events.CancelSourceAPI)
}

// withRunReason replaces the reason of the run_finished event of in.
func withRunReason(in runexport.Input, reason string) runexport.Input {
	last := &in.Events[len(in.Events)-1]
	p := last.Payload.(events.RunFinishedPayload)
	p.Reason = reason
	last.Payload = p
	return in
}

// roadmap: F3.4-AC2
func TestBuildRunReasonIsTheRecordedTerminalCause(t *testing.T) {
	tests := []struct {
		name string
		in   runexport.Input
		want string
	}{
		{"run timeout", runTimeoutScenario(), "run_timeout"},
		{"user cancel", userCancelScenario(), "user_cancel"},
		{"interrupt", cancelledRun(events.ReasonInterrupt, events.CancelSourceSignal), "interrupt"},
		{"succeeded run records none", shellOnlyScenario(), ""},
		{"interrupted run has no run_finished", interruptedScenario(), ""},
		{"code outside the closed vocabulary", withRunReason(runTimeoutScenario(), "token=hunter2"), ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := mustBuild(t, tc.in).Reason; got != tc.want {
				t.Fatalf("Reason = %q, want %q", got, tc.want)
			}
		})
	}
}

// Logs older than schema 13 cannot carry a terminal reason; the schema 17
// fixture is a run cancelled by an interrupt.
//
// roadmap: F3.4-AC2
func TestBuildRunReasonFromStoredSchemaFixtures(t *testing.T) {
	for v := 1; v <= events.SchemaVersion; v++ {
		t.Run(fmt.Sprintf("v%d", v), func(t *testing.T) {
			in := readFixture(t, filepath.Join("..", "..", "store", "testdata", "schemas", fmt.Sprintf("v%d.jsonl", v)))
			want := ""
			if v == 17 {
				want = "interrupt"
			}
			if got := mustBuild(t, in).Reason; got != want {
				t.Fatalf("Reason = %q, want %q", got, want)
			}
		})
	}
}

// topLevel decodes a JSON export into its top-level members only.
func topLevel(t *testing.T, raw []byte) map[string]json.RawMessage {
	t.Helper()
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("export is not JSON: %v\n%s", err, raw)
	}
	return doc
}

// roadmap: F3.4-AC2
func TestJSONRunReasonIsAppendedAfterNodesAndOmittedWhenNone(t *testing.T) {
	out := render(t, jsonWriter, mustBuild(t, pinned(runTimeoutScenario())))
	if got := string(topLevel(t, out)["reason"]); got != `"run_timeout"` {
		t.Fatalf("reason = %s, want \"run_timeout\":\n%s", got, out)
	}
	if !strings.HasSuffix(string(out), "  ],\n  \"reason\": \"run_timeout\"\n}\n") {
		t.Fatalf("reason must be the last member, after nodes:\n%s", out)
	}
	for _, in := range []runexport.Input{shellOnlyScenario(), interruptedScenario(), withRunReason(runTimeoutScenario(), "free text")} {
		raw := render(t, jsonWriter, mustBuild(t, pinned(in)))
		if _, present := topLevel(t, raw)["reason"]; present {
			t.Fatalf("a run without a recorded reason must omit it:\n%s", raw)
		}
	}
}

// The CSV keeps its 12 columns: the run reason is a JSON-only member (F3.7-Q2).
//
// roadmap: F3.4-AC2
func TestCSVOfACancelledRunKeepsTwelveColumns(t *testing.T) {
	rows := readCSV(t, render(t, csvWriter, mustBuild(t, pinned(runTimeoutScenario()))))
	for i, r := range rows {
		if len(r) != 12 {
			t.Fatalf("row %d has %d columns: %q", i, len(r), r)
		}
	}
	if rows[1][4] != "cancelled" || rows[1][6] != "" {
		t.Fatalf("row = %q, want status cancelled and no reason_code", rows[1])
	}
}
