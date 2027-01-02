package runexport_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/adapter/runexport"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

var t0 = time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)

// seq numbers events in order and stamps them one second apart from t0.
type seq struct{ list []events.Event }

func (s *seq) add(e events.Event) *seq {
	n := uint64(len(s.list) + 1)
	e.Sequence = n
	e.SchemaVersion = events.SchemaVersion
	e.RunID = "11111111-1111-4111-8111-111111111111"
	e.GraphID, e.GraphVersion = "g", "v"
	if e.Timestamp.IsZero() {
		e.Timestamp = t0.Add(time.Duration(n) * time.Second)
	}
	s.list = append(s.list, e)
	return s
}

func node(id string, typ events.Type, p events.Payload) events.Event {
	return events.Event{Type: typ, NodeID: id, NodeRunID: events.NodeRunID("nr-" + id), Payload: p}
}

func attempt(id string, at events.Type, att string, p events.Payload) events.Event {
	e := node(id, at, p)
	e.AttemptID = events.AttemptID(att)
	return e
}

func i64(n int64) *int64 { return &n }

func gate(id, att, verdict, reason string, ns int64) events.Event {
	return attempt(id, events.GateCheck, att, events.GateCheckPayload{
		Version: 1, CheckID: "c-" + verdict + att, Kind: events.CheckCommand,
		Verdict: events.CheckVerdict(verdict), Reason: reason, DurationNS: ns,
	})
}

func usageEvent(id, att, port, value string) events.Event {
	v := value
	return attempt(id, events.ValueRecorded, att, events.ValueRecordedPayload{
		AttemptID: events.AttemptID(att), Port: port, Type: "json", Value: &v,
	})
}

func finish(s *seq, status string, ms int64) *seq {
	return s.add(events.Event{Type: events.RunFinished, Payload: events.RunFinishedPayload{Status: status, DurationMS: ms}})
}

func mustBuild(t *testing.T, in runexport.Input) runexport.Run {
	t.Helper()
	run, err := runexport.Build(in)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return run
}

func nodeByID(t *testing.T, r runexport.Run, id string) runexport.Node {
	t.Helper()
	for _, n := range r.Nodes {
		if n.NodeID == id {
			return n
		}
	}
	t.Fatalf("node %q not in %+v", id, r.Nodes)
	return runexport.Node{}
}

// roadmap: F3.7-AC2
func TestBuildDerivesRunSummary(t *testing.T) {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{
		NodeCount: 1, RepoName: "api", RepoID: "0123456789abcdef", RepoBranch: "main", RepoCommit: "abc", RuntimeVersion: "1.2.3",
	}})
	s.add(node("n", events.NodeStarted, events.NodeStartedPayload{}))
	s.add(node("n", events.NodeFinished, events.NodeFinishedPayload{Status: "succeeded", DurationMS: i64(1500)}))
	finish(s, "succeeded", 4000)
	run := mustBuild(t, runexport.Input{Events: s.list, NodeTypes: map[string]string{"n": "shell"}})
	if run.RunID != "11111111-1111-4111-8111-111111111111" || run.GraphID != "g" || run.GraphVersion != "v" {
		t.Fatalf("identity = %+v", run)
	}
	if run.Status != "succeeded" || run.DurationMS == nil || *run.DurationMS != 4000 || run.FinishedAt == nil || run.StartedAt == nil {
		t.Fatalf("summary = %+v", run)
	}
	want := runexport.Repo{Name: "api", ID: "0123456789abcdef", Branch: "main", Commit: "abc"}
	if run.Repo != want || run.RuntimeVersion != "1.2.3" || run.EventSchema.Min != events.SchemaVersion || run.EventSchema.Max != events.SchemaVersion {
		t.Fatalf("provenance = %+v", run)
	}
	n := nodeByID(t, run, "n")
	if n.NodeType != "shell" || n.Status != "succeeded" || n.DurationMS == nil || *n.DurationMS != 1500 {
		t.Fatalf("node = %+v", n)
	}
}

// roadmap: F3.7-AC2
func TestBuildNodeWithoutAttemptEventsHasOneSyntheticAttempt(t *testing.T) {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 2}})
	s.add(node("a", events.NodeFinished, events.NodeFinishedPayload{Status: "failed", FailureKind: "exit_code", DiagnosticCodes: []string{"E1"}, DurationMS: i64(7)}))
	s.add(node("b", events.NodeTerminated, events.NodeTerminatedPayload{Status: "skipped", Reason: "upstream failed"}))
	finish(s, "failed", 9)
	run := mustBuild(t, runexport.Input{Events: s.list})
	a, b := nodeByID(t, run, "a"), nodeByID(t, run, "b")
	if a.NodeType != "" || a.FailureKind != "exit_code" || !reflect.DeepEqual(a.DiagnosticCodes, []string{"E1"}) {
		t.Fatalf("a = %+v", a)
	}
	if len(a.Attempts) != 1 || a.Attempts[0].Number != 1 || a.Attempts[0].Status != "failed" || *a.Attempts[0].DurationMS != 7 {
		t.Fatalf("a attempts = %+v", a.Attempts)
	}
	if len(b.Attempts) != 1 || b.Attempts[0].DurationMS != nil || b.Attempts[0].Status != "skipped" || b.DurationMS != nil {
		t.Fatalf("terminated node must have one attempt without duration: %+v", b)
	}
}

// loopRun is one loop node with a red then a green attempt and a standalone
// gate node plus a node-level secret-scan check on the agent node.
func loopRun() *seq {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 2}})
	s.add(node("loop", events.NodeStarted, events.NodeStartedPayload{}))
	s.add(attempt("loop", events.AttemptStarted, "a1", events.AttemptStartedPayload{Number: 1, MaxAttempts: 2}))
	s.add(gate("loop", "a1", "red", "tests failed", 2_500_000))
	s.add(attempt("loop", events.AttemptFinished, "a1", events.AttemptFinishedPayload{Outcome: "rejected", CheckID: "c-reda1"}))
	s.add(attempt("loop", events.AttemptStarted, "a2", events.AttemptStartedPayload{Number: 2, MaxAttempts: 2}))
	s.add(gate("loop", "a2", "green", "ok", 0))
	s.add(attempt("loop", events.AttemptFinished, "a2", events.AttemptFinishedPayload{Outcome: "accepted", CheckID: "c-greena2"}))
	s.add(gate("loop", "", "green", "no secrets", 1_000_000))
	s.add(node("loop", events.NodeFinished, events.NodeFinishedPayload{Status: "succeeded", DurationMS: i64(9000)}))
	return s
}

// roadmap: F3.7-AC2
func TestBuildAttemptsOutcomeDurationAndChecks(t *testing.T) {
	s := loopRun()
	finish(s, "succeeded", 10_000)
	run := mustBuild(t, runexport.Input{Events: s.list, NodeTypes: map[string]string{"loop": "agent"}})
	n := nodeByID(t, run, "loop")
	if len(n.Attempts) != 2 {
		t.Fatalf("attempts = %+v", n.Attempts)
	}
	a1, a2 := n.Attempts[0], n.Attempts[1]
	if a1.Number != 1 || a1.Status != "rejected" || a1.DurationMS == nil || *a1.DurationMS != 2000 {
		t.Fatalf("attempt 1 = %+v", a1)
	}
	if a1.CheckID != "c-reda1" || a2.CheckID != "c-greena2" {
		t.Fatalf("check ids = %q, %q", a1.CheckID, a2.CheckID)
	}
	if len(a1.Checks) != 1 || a1.Checks[0].Verdict != "red" || a1.Checks[0].Reason != "tests failed" || *a1.Checks[0].DurationMS != 2 {
		t.Fatalf("attempt 1 checks = %+v", a1.Checks)
	}
	if a2.Status != "accepted" || len(a2.Checks) != 2 {
		t.Fatalf("attempt 2 must hold its own and the node-level check: %+v", a2)
	}
	if a2.Checks[0].DurationMS != nil || a2.Checks[1].Reason != "no secrets" || *a2.Checks[1].DurationMS != 1 {
		t.Fatalf("attempt 2 checks = %+v", a2.Checks)
	}
}

// The recorded duration_ms wins over the timestamps, which end only when the
// batch did (ADR-0093); zero is a duration, not a missing one. A log without
// the field keeps the timestamp difference.
//
// roadmap: F3.7-AC2
func TestBuildAttemptDurationIsTheRecordedOne(t *testing.T) {
	cases := map[string]struct {
		recorded *int64
		want     int64
		csv      string
	}{
		"recorded":  {recorded: i64(7), want: 7, csv: ",7,"},
		"zero":      {recorded: i64(0), want: 0, csv: ",0,"},
		"older log": {recorded: nil, want: 2000, csv: ",2000,"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := loopRun()
			p := s.list[4].Payload.(events.AttemptFinishedPayload)
			p.DurationMS = c.recorded
			s.list[4].Payload = p
			finish(s, "succeeded", 10_000)
			run := mustBuild(t, runexport.Input{Events: s.list, NodeTypes: map[string]string{"loop": "agent"}})
			a := nodeByID(t, run, "loop").Attempts[0]
			if a.DurationMS == nil || *a.DurationMS != c.want {
				t.Fatalf("attempt 1 = %+v, want %d", a, c.want)
			}
			var out bytes.Buffer
			if err := runexport.WriteCSV(&out, run); err != nil {
				t.Fatal(err)
			}
			if row := strings.Split(out.String(), "\n")[1]; !strings.Contains(row, c.csv) {
				t.Errorf("CSV row %q lacks %q", row, c.csv)
			}
		})
	}
}

// roadmap: F3.7-AC2
func TestBuildStandaloneGateCheckAttachesToSyntheticAttempt(t *testing.T) {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 1}})
	s.add(gate("g1", "", "green", "predicate true", 0))
	s.add(node("g1", events.NodeFinished, events.NodeFinishedPayload{Status: "succeeded", DurationMS: i64(1)}))
	finish(s, "succeeded", 2)
	run := mustBuild(t, runexport.Input{Events: s.list, NodeTypes: map[string]string{"g1": "gate"}})
	a := nodeByID(t, run, "g1").Attempts
	if len(a) != 1 || len(a[0].Checks) != 1 || a[0].Checks[0].Verdict != "green" {
		t.Fatalf("attempts = %+v", a)
	}
}

// roadmap: F3.7-AC2
func TestBuildHumanDecisions(t *testing.T) {
	for _, tc := range []struct {
		name, decision, nodeStatus string
	}{
		{"approved", events.ApprovalApproved, "succeeded"},
		{"rejected", events.ApprovalRejected, "failed"},
		{"rejected with on_reject continue", events.ApprovalRejected, "succeeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &seq{}
			s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 1}})
			s.add(node("h", events.ApprovalRequested, events.ApprovalRequestedPayload{Prompt: "secret prompt", Context: []events.ApprovalContext{}}))
			s.add(node("h", events.ApprovalDecided, events.ApprovalDecidedPayload{Decision: tc.decision, Comment: "secret comment"}))
			s.add(node("h", events.NodeFinished, events.NodeFinishedPayload{Status: tc.nodeStatus, DurationMS: i64(3)}))
			finish(s, tc.nodeStatus, 4)
			run := mustBuild(t, runexport.Input{Events: s.list, NodeTypes: map[string]string{"h": "human"}})
			n := nodeByID(t, run, "h")
			if got := n.Attempts[0].HumanDecision; got != tc.decision || n.Status != tc.nodeStatus {
				t.Fatalf("decision = %q status = %q", got, n.Status)
			}
		})
	}
}

func usageRun(nodeType string, extra ...events.Event) runexport.Input {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 1}})
	s.add(node("ag", events.NodeStarted, events.NodeStartedPayload{}))
	s.add(attempt("ag", events.AttemptStarted, "a1", events.AttemptStartedPayload{Number: 1, MaxAttempts: 2}))
	for _, e := range extra {
		s.add(e)
	}
	s.add(attempt("ag", events.AttemptFinished, "a1", events.AttemptFinishedPayload{Outcome: "execution_error"}))
	s.add(node("ag", events.NodeFinished, events.NodeFinishedPayload{Status: "failed"}))
	finish(s, "failed", 5)
	return runexport.Input{Events: s.list, NodeTypes: map[string]string{"ag": nodeType}}
}

// roadmap: F3.7-AC2
func TestBuildUsageReportedZeroIsDistinctFromUnknown(t *testing.T) {
	reported := mustBuild(t, usageRun("agent", usageEvent("ag", "a1", "usage", `{"input_tokens":0,"output_tokens":12,"provider_cost":"0.0042","currency":"USD","model_name":"m"}`)))
	u := nodeByID(t, reported, "ag").Attempts[0].Usage
	if u == nil || u.InputTokens == nil || *u.InputTokens != 0 || *u.OutputTokens != 12 ||
		*u.ProviderCost != "0.0042" || *u.Currency != "USD" || *u.ModelName != "m" {
		t.Fatalf("usage = %+v", u)
	}
	partial := mustBuild(t, usageRun("agent", usageEvent("ag", "a1", "usage", `{"output_tokens":3}`)))
	u = nodeByID(t, partial, "ag").Attempts[0].Usage
	if u == nil || u.InputTokens != nil || u.Currency != nil || *u.OutputTokens != 3 {
		t.Fatalf("unknown members must stay nil: %+v", u)
	}
	none := mustBuild(t, usageRun("agent"))
	if nodeByID(t, none, "ag").Attempts[0].Usage != nil {
		t.Fatal("a run without usage must export unknown usage")
	}
}

// roadmap: F3.10-AC2
func TestBuildUsageSelectionExclusions(t *testing.T) {
	valid := `{"input_tokens":5}`
	for _, tc := range []struct {
		name     string
		nodeType string
		ev       events.Event
	}{
		{"wrong port", "agent", usageEvent("ag", "a1", "summary", valid)},
		{"inputs prefix", "agent", usageEvent("ag", "a1", "inputs.usage", valid)},
		{"non-agent node", "shell", usageEvent("ag", "a1", "usage", valid)},
		{"unknown node type", "", usageEvent("ag", "a1", "usage", valid)},
		{"selected input", "agent", func() events.Event {
			e := usageEvent("ag", "a1", "usage", valid)
			p := e.Payload.(events.ValueRecordedPayload)
			p.Select = "/usage"
			e.Payload = p
			return e
		}()},
		{"nil value", "agent", attempt("ag", events.ValueRecorded, "a1", events.ValueRecordedPayload{Port: "usage", Type: "json"})},
		{"truncated value", "agent", attempt("ag", events.ValueRecorded, "a1", func() events.ValueRecordedPayload {
			v := valid
			return events.ValueRecordedPayload{Port: "usage", Type: "json", Truncated: true, Value: &v}
		}())},
		{"not json", "agent", usageEvent("ag", "a1", "usage", `not json`)},
		{"json array", "agent", usageEvent("ag", "a1", "usage", `[1]`)},
		{"no whitelisted member", "agent", usageEvent("ag", "a1", "usage", `{"raw":"x"}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := mustBuild(t, usageRun(tc.nodeType, tc.ev))
			if u := nodeByID(t, run, "ag").Attempts[0].Usage; u != nil {
				t.Fatalf("usage = %+v, want unknown", u)
			}
		})
	}
}

// roadmap: F3.10-AC2
func TestBuildUsageMembersAreValidatedIndependently(t *testing.T) {
	long := string(bytes.Repeat([]byte("m"), 129))
	for _, tc := range []struct {
		name  string
		value string
		check func(*runexport.Usage) bool
	}{
		{"negative tokens", `{"input_tokens":-5,"output_tokens":1}`, func(u *runexport.Usage) bool { return u.InputTokens == nil && *u.OutputTokens == 1 }},
		{"fractional tokens", `{"input_tokens":1.5,"output_tokens":1}`, func(u *runexport.Usage) bool { return u.InputTokens == nil }},
		{"string tokens", `{"input_tokens":"7","output_tokens":1}`, func(u *runexport.Usage) bool { return u.InputTokens == nil }},
		{"exponent tokens", `{"input_tokens":1e3,"output_tokens":1}`, func(u *runexport.Usage) bool { return u.InputTokens == nil }},
		{"overflowing tokens", `{"input_tokens":9223372036854775808,"output_tokens":1}`, func(u *runexport.Usage) bool { return u.InputTokens == nil }},
		{"largest tokens", `{"input_tokens":1099511627776}`, func(u *runexport.Usage) bool { return *u.InputTokens == events.MaxUsageTokens }},
		{"huge tokens", `{"input_tokens":9223372036854775807,"output_tokens":1}`, func(u *runexport.Usage) bool { return u.InputTokens == nil }},
		{"negative cost", `{"provider_cost":"-1","output_tokens":1}`, func(u *runexport.Usage) bool { return u.ProviderCost == nil }},
		{"exponent cost", `{"provider_cost":"1e3","output_tokens":1}`, func(u *runexport.Usage) bool { return u.ProviderCost == nil }},
		{"numeric cost", `{"provider_cost":0.25}`, func(u *runexport.Usage) bool { return *u.ProviderCost == "0.25" }},
		{"formula currency", `{"currency":"=HYPERLINK(\"x\")","output_tokens":1}`, func(u *runexport.Usage) bool { return u.Currency == nil }},
		{"short currency", `{"currency":"US","output_tokens":1}`, func(u *runexport.Usage) bool { return u.Currency == nil }},
		{"long model name", `{"model_name":"` + long + `","output_tokens":1}`, func(u *runexport.Usage) bool { return u.ModelName == nil }},
		{"non-string model name", `{"model_name":5,"output_tokens":1}`, func(u *runexport.Usage) bool { return u.ModelName == nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := mustBuild(t, usageRun("agent", usageEvent("ag", "a1", "usage", tc.value)))
			u := nodeByID(t, run, "ag").Attempts[0].Usage
			if u == nil || !tc.check(u) {
				t.Fatalf("usage = %+v", u)
			}
		})
	}
}

// roadmap: F3.10-AC2
func TestBuildUsageAttachesByAttemptThenToLastAttempt(t *testing.T) {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 1}})
	s.add(attempt("ag", events.AttemptStarted, "a1", events.AttemptStartedPayload{Number: 1, MaxAttempts: 2}))
	s.add(attempt("ag", events.AttemptStarted, "a2", events.AttemptStartedPayload{Number: 2, MaxAttempts: 2}))
	s.add(usageEvent("ag", "a1", "usage", `{"output_tokens":1}`))
	s.add(usageEvent("ag", "", "usage", `{"output_tokens":2}`))
	s.add(node("ag", events.NodeFinished, events.NodeFinishedPayload{Status: "succeeded"}))
	finish(s, "succeeded", 1)
	n := nodeByID(t, mustBuild(t, runexport.Input{Events: s.list, NodeTypes: map[string]string{"ag": "agent"}}), "ag")
	if *n.Attempts[0].Usage.OutputTokens != 1 || *n.Attempts[1].Usage.OutputTokens != 2 {
		t.Fatalf("attempts = %+v", n.Attempts)
	}
}

// roadmap: F3.7-AC2
func TestBuildInterruptedRunHasNoFinishFacts(t *testing.T) {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 2}})
	s.add(node("a", events.NodeStarted, events.NodeStartedPayload{}))
	s.add(node("b", events.NodeReady, events.NodeReadyPayload{}))
	s.add(attempt("a", events.AttemptStarted, "a1", events.AttemptStartedPayload{Number: 1, MaxAttempts: 1}))
	s.add(usageEvent("c", "", "usage", `{"output_tokens":1}`))
	run := mustBuild(t, runexport.Input{Events: s.list, Status: "interrupted", Truncated: true})
	if c := nodeByID(t, run, "c"); c.Status != "pending" {
		t.Fatalf("node with only pre-ready facts = %q, want pending", c.Status)
	}
	if run.Status != "interrupted" || !run.Truncated || run.FinishedAt != nil || run.DurationMS != nil {
		t.Fatalf("run = %+v", run)
	}
	a, b := nodeByID(t, run, "a"), nodeByID(t, run, "b")
	if a.Status != "running" || a.Attempts[0].DurationMS != nil || a.Attempts[0].Status != "running" || b.Status != "ready" {
		t.Fatalf("a = %+v b = %+v", a, b)
	}
	if empty := mustBuild(t, runexport.Input{Events: s.list}); empty.Status != "interrupted" {
		t.Fatalf("default status = %q", empty.Status)
	}
}

func TestBuildRefusesRunningAndEmptyInput(t *testing.T) {
	s := (&seq{}).add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 1}})
	if _, err := runexport.Build(runexport.Input{Events: s.list, Status: "running"}); !errors.Is(err, runexport.ErrRunning) {
		t.Fatalf("running err = %v", err)
	}
	if _, err := runexport.Build(runexport.Input{}); !errors.Is(err, runexport.ErrNoEvents) {
		t.Fatalf("empty err = %v", err)
	}
}

// roadmap: F3.7-AC2
func TestBuildIgnoresUnknownEventTypes(t *testing.T) {
	s := loopRun()
	finish(s, "succeeded", 1)
	base := mustBuild(t, runexport.Input{Events: s.list, NodeTypes: map[string]string{"loop": "agent"}})
	withUnknown := append([]events.Event{}, s.list...)
	withUnknown = append(withUnknown[:3], append([]events.Event{{Type: "from_the_future", NodeID: "loop", Sequence: 99, SchemaVersion: events.SchemaVersion}}, withUnknown[3:]...)...)
	got := mustBuild(t, runexport.Input{Events: withUnknown, NodeTypes: map[string]string{"loop": "agent"}})
	if !reflect.DeepEqual(base, got) {
		t.Fatalf("unknown event changed the model:\n%+v\n%+v", base, got)
	}
}

// roadmap: F3.7-AC2
func TestBuildOrdersNodesByFirstEventAndAttemptsByNumber(t *testing.T) {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 2}})
	s.add(node("zeta", events.NodeStarted, events.NodeStartedPayload{}))
	s.add(node("alpha", events.NodeStarted, events.NodeStartedPayload{}))
	s.add(attempt("zeta", events.AttemptStarted, "z2", events.AttemptStartedPayload{Number: 2, MaxAttempts: 3}))
	s.add(attempt("zeta", events.AttemptStarted, "z1", events.AttemptStartedPayload{Number: 1, MaxAttempts: 3}))
	s.add(node("zeta", events.NodeFinished, events.NodeFinishedPayload{Status: "succeeded"}))
	s.add(node("alpha", events.NodeFinished, events.NodeFinishedPayload{Status: "succeeded"}))
	finish(s, "succeeded", 1)
	in := runexport.Input{Events: s.list}
	run := mustBuild(t, in)
	if run.Nodes[0].NodeID != "zeta" || run.Nodes[1].NodeID != "alpha" {
		t.Fatalf("nodes = %+v", run.Nodes)
	}
	if a := run.Nodes[0].Attempts; a[0].Number != 1 || a[1].Number != 2 {
		t.Fatalf("attempts = %+v", a)
	}
	if !reflect.DeepEqual(run, mustBuild(t, in)) {
		t.Fatal("Build is not deterministic")
	}
}

// roadmap: F3.7-AC2
func TestBuildAcceptsEverySchemaVersionFixture(t *testing.T) {
	for v := 1; v <= events.SchemaVersion; v++ {
		t.Run(fmt.Sprintf("v%d", v), func(t *testing.T) {
			in := readFixture(t, filepath.Join("..", "..", "store", "testdata", "schemas", fmt.Sprintf("v%d.jsonl", v)))
			run := mustBuild(t, in)
			if run.RunID == "" || run.Status == "" || len(run.Nodes) == 0 {
				t.Fatalf("run = %+v", run)
			}
			if run.EventSchema.Min != v || run.EventSchema.Max != v {
				t.Fatalf("schema = %+v, want %d", run.EventSchema, v)
			}
			if n := run.Nodes[0]; len(n.Attempts) == 0 {
				t.Fatalf("node without attempts: %+v", n)
			}
		})
	}
}

func readFixture(t *testing.T, path string) runexport.Input {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var in runexport.Input
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var e events.Event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("fixture %s: %v", path, err)
		}
		in.Events = append(in.Events, e)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return in
}

// roadmap: F3.7-AC2
func TestBuildLegacyGateCheckAndCancelledRun(t *testing.T) {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 1}})
	s.add(node("g1", events.GateCheck, events.LegacyGateCheckPayload{CheckID: "c", Kind: "command", Verdict: "red", Reason: "r"}))
	s.list[1].SchemaVersion = 4
	s.add(node("g1", events.NodeFinished, events.NodeFinishedPayload{Status: "cancelled"}))
	finish(s, "cancelled", 3)
	run := mustBuild(t, runexport.Input{Events: s.list})
	n := nodeByID(t, run, "g1")
	if run.Status != "cancelled" || n.Status != "cancelled" || run.EventSchema.Min != 4 {
		t.Fatalf("run = %+v", run)
	}
	c := n.Attempts[0].Checks
	if len(c) != 1 || c[0].Verdict != "red" || c[0].DurationMS != nil {
		t.Fatalf("checks = %+v", c)
	}
}

// roadmap: F3.7-AC2
func TestVerdictAndReasonCodeFollowTheNamedCheck(t *testing.T) {
	green := runexport.Check{CheckID: "g", Verdict: "green", Reason: "ok"}
	red := runexport.Check{CheckID: "r", Verdict: "red", Reason: "secret in workspace"}
	unsearched := runexport.Check{CheckID: "secret_in_workspace", Kind: "secret_in_workspace", Verdict: "green", Reason: "secret_scan_unobserved"}
	partly := runexport.Check{CheckID: "secret_in_workspace", Kind: "secret_in_workspace", Verdict: "green", Reason: "secret_scan_incomplete"}
	long := string(bytes.Repeat([]byte("é"), 200))
	for _, tc := range []struct {
		name            string
		node            runexport.Node
		attempt         runexport.Attempt
		verdict, reason string
	}{
		{"named green wins over a red node-level check", runexport.Node{Status: "succeeded"}, runexport.Attempt{CheckID: "g", Checks: []runexport.Check{green, red}}, "green", ""},
		{"named red gives its reason", runexport.Node{Status: "failed", FailureKind: "gate"}, runexport.Attempt{CheckID: "r", Checks: []runexport.Check{green, red}}, "red", "secret in workspace"},
		{"no named check, any red", runexport.Node{Status: "failed", FailureKind: "gate"}, runexport.Attempt{Checks: []runexport.Check{green, red}}, "red", "gate"},
		{"no named check, only green", runexport.Node{Status: "succeeded"}, runexport.Attempt{Checks: []runexport.Check{green}}, "green", ""},
		{"a succeeded step whose secret search was not done", runexport.Node{Status: "succeeded"}, runexport.Attempt{Checks: []runexport.Check{unsearched}}, "green", "secret_scan_unobserved"},
		{"a succeeded step whose secret search was done in part", runexport.Node{Status: "succeeded"}, runexport.Attempt{Checks: []runexport.Check{partly}}, "green", "secret_scan_incomplete"},
		{"a failed step whose secret search was not done keeps its failure kind", runexport.Node{Status: "failed", FailureKind: "exit_code"}, runexport.Attempt{Checks: []runexport.Check{unsearched}}, "green", "exit_code"},
		{"a red check beside it keeps the failure kind", runexport.Node{Status: "failed", FailureKind: "policy_blocked"}, runexport.Attempt{Checks: []runexport.Check{unsearched, red}}, "red", "policy_blocked"},
		{"a named check keeps its own reason rule", runexport.Node{Status: "succeeded"}, runexport.Attempt{CheckID: "g", Checks: []runexport.Check{green, unsearched}}, "green", ""},
		{"no checks", runexport.Node{Status: "failed", FailureKind: "exit_code"}, runexport.Attempt{}, "", "exit_code"},
		{"named check missing", runexport.Node{Status: "succeeded"}, runexport.Attempt{CheckID: "x", Checks: []runexport.Check{green}}, "green", ""},
		{"reason cut on a rune boundary", runexport.Node{Status: "failed"}, runexport.Attempt{CheckID: "r", Checks: []runexport.Check{{CheckID: "r", Verdict: "red", Reason: long}}}, "red", long[:256]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.attempt.Verdict(); got != tc.verdict {
				t.Fatalf("verdict = %q, want %q", got, tc.verdict)
			}
			got := tc.node.ReasonCode(tc.attempt)
			if got != tc.reason || len(got) > runexport.MaxReasonCodeBytes || !utf8.ValidString(got) {
				t.Fatalf("reason = %q, want %q", got, tc.reason)
			}
		})
	}
}
