package runtime_test

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// synthetic writes a log by hand, one second per event.
type synthetic struct {
	t       *testing.T
	graphID string
	version string
	log     []events.Event
}

func newSynthetic(t *testing.T, definition *graph.Definition) *synthetic {
	t.Helper()
	version, err := graph.SemanticVersion(definition, yamlgraph.Marshal)
	if err != nil {
		t.Fatal(err)
	}
	s := &synthetic{t: t, graphID: definition.ID, version: version}
	return s.add("", events.RunStarted, events.RunStartedPayload{NodeCount: len(definition.Nodes)})
}

func (s *synthetic) add(node string, kind events.Type, payload events.Payload) *synthetic {
	s.t.Helper()
	e := events.Event{
		SchemaVersion: events.SchemaVersion, Type: kind, Sequence: uint64(len(s.log) + 1), Timestamp: time.Date(2026, 12, 22, 10, 0, len(s.log), 0, time.UTC),
		RunID: "run", GraphID: s.graphID, GraphVersion: s.version, NodeID: node, Payload: payload,
	}
	if node != "" {
		e.NodeRunID = events.NodeRunID("run-of-" + node)
	}
	if kind == events.AttemptStarted || kind == events.GateCheck || kind == events.AttemptFinished {
		e.AttemptID = events.AttemptID("attempt-of-" + node)
	}
	if err := e.Validate(); err != nil {
		s.t.Fatalf("invalid synthetic event: %v", err)
	}
	s.log = append(s.log, e)
	return s
}

func (s *synthetic) succeed(node string) *synthetic {
	return s.add(node, events.NodeStarted, events.NodeStartedPayload{}).add(node, events.NodeFinished, events.NodeFinishedPayload{Status: "succeeded", ValueRef: map[string]string{"value": hashOf(node)}})
}

// finishGraph has independent nodes, one per state of a finishing resume. e and
// k are exposed.
func finishGraph() *graph.Definition {
	out := map[string]graph.PortDefinition{"value": {Type: graph.ValueTypeString}}
	node := graph.NodeDefinition{Type: "shell", Outputs: out}
	return &graph.Definition{
		ID: "finish", Inputs: map[string]graph.InputDefinition{}, Edges: []graph.EdgeDefinition{},
		Nodes: map[string]graph.NodeDefinition{
			"e": node, "f": node, "k": node, "p": node, "u": node,
			"h": {Type: "human", Config: graph.NodeConfig{"prompt": "ok?"}, Outputs: map[string]graph.PortDefinition{"decision": {Type: graph.ValueTypeString}}},
		},
		Outputs: map[string]graph.OutputDefinition{"first": {From: "e.outputs.value"}, "kept": {From: "k.outputs.value"}},
	}
}

// inFlight leaves e and k succeeded, h waiting, u uncertain with an open
// attempt and f and p not started.
func inFlight(t *testing.T) *synthetic {
	t.Helper()
	s := newSynthetic(t, finishGraph()).succeed("k").succeed("e")
	s.add("h", events.NodeStarted, events.NodeStartedPayload{})
	s.add("h", events.ApprovalRequested, events.ApprovalRequestedPayload{Context: []events.ApprovalContext{}})
	s.add("u", events.NodeStarted, events.NodeStartedPayload{})
	return s.add("u", events.AttemptStarted, events.AttemptStartedPayload{Number: 1, MaxAttempts: 3})
}

func failNode(s *synthetic, kind, reason string) *synthetic {
	s.add("f", events.NodeStarted, events.NodeStartedPayload{})
	return s.add("f", events.NodeFinished, events.NodeFinishedPayload{Status: "failed", FailureKind: kind, Reason: reason, DiagnosticCodes: []string{"E_BOOM"}})
}

func cancelRecorded(s *synthetic) *synthetic {
	return s.add("", events.CancelRequested, events.CancelRequestedPayload{Scope: events.CancelScopeRun, Reason: events.ReasonUserCancel, Source: events.CancelSourceAPI})
}

// finishResume plans and resumes a synthetic log with no readable value, no
// executor and no decision provider: a finishing resume needs none of them.
func finishResume(t *testing.T, definition *graph.Definition, log []events.Event, limit *time.Duration) (run.Result, *failingLog) {
	t.Helper()
	facts := resume.Facts{LockAcquired: true, Processes: noProcesses(), Manifest: true, Definition: definition, GraphVersion: log[0].GraphVersion, RunLimit: limit}
	plan, err := resume.Build(log, facts, resume.Selection{})
	if err != nil || !plan.Finish.Ends() {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	appended := &failingLog{}
	options := baseOptions(appended, &valueShelf{})
	if limit != nil {
		options.TimeLimits.RunTimeoutCap = *limit
	}
	result, err := runtime.Resume(context.Background(), definition, runtime.Resumption{Log: log, Plan: plan}, nil, options)
	if err != nil {
		t.Fatal(err)
	}
	return result, appended
}

func nodeStates(result run.Result) map[string]string {
	states := map[string]string{}
	for _, node := range result.Nodes {
		states[node.NodeID] = string(node.State) + " " + string(node.Reason) + node.SkipReason
	}
	return states
}

func TestFinishingResumeEndsEveryNodeAsItsCauseSays(t *testing.T) {
	used := time.Second
	cases := map[string]struct {
		log     *synthetic
		limit   *time.Duration
		state   run.State
		reason  run.CancelReason
		failure run.FailureKind
		events  []string
		states  map[string]string
	}{
		"a failed node": {
			log: failNode(inFlight(t), "executor", ""), state: run.RunFailed, failure: run.FailureExecutor,
			events: []string{"run_resumed", "node_finished h cancelled sibling_failed", "attempt_finished u cancelled", "node_finished u cancelled sibling_failed", "node_terminated p skipped", "run_finished failed executor  {Succeeded:2 Failed:1 Skipped:1 Cancelled:2}"},
			states: map[string]string{"e": "succeeded ", "f": "failed ", "h": "cancelled sibling_failed", "k": "succeeded ", "p": "skipped run_failed", "u": "cancelled sibling_failed"},
		},
		"a failed node after a recorded cancel": {
			log: failNode(cancelRecorded(inFlight(t)), "executor", ""), state: run.RunFailed, failure: run.FailureExecutor,
			events: []string{"run_resumed", "node_finished h cancelled user_cancel", "attempt_finished u cancelled", "node_finished u cancelled user_cancel", "node_terminated p skipped", "run_finished failed executor  {Succeeded:2 Failed:1 Skipped:1 Cancelled:2}"},
			states: map[string]string{"e": "succeeded ", "f": "failed ", "h": "cancelled user_cancel", "k": "succeeded ", "p": "skipped run_failed", "u": "cancelled user_cancel"},
		},
		"a node timeout": {
			log: failNode(inFlight(t), "timeout", events.ReasonNodeTimeout), state: run.RunFailed, failure: run.FailureTimeout, reason: run.CancelNodeTimeout,
			events: []string{"run_resumed", "node_finished h cancelled sibling_failed", "attempt_finished u cancelled", "node_finished u cancelled sibling_failed", "node_terminated p skipped", "run_finished failed timeout node_timeout {Succeeded:2 Failed:1 Skipped:1 Cancelled:2}"},
			states: map[string]string{"e": "succeeded ", "f": "failed node_timeout", "h": "cancelled sibling_failed", "k": "succeeded ", "p": "skipped run_failed", "u": "cancelled sibling_failed"},
		},
		"a recorded cancel": {
			log: cancelRecorded(inFlight(t)), state: run.RunCancelled, reason: run.CancelUserCancel,
			events: []string{"run_resumed", "node_finished h cancelled user_cancel", "attempt_finished u cancelled", "node_finished u cancelled user_cancel", "node_terminated f cancelled user_cancel", "node_terminated p cancelled user_cancel", "run_finished cancelled  user_cancel {Succeeded:2 Failed:0 Skipped:0 Cancelled:4}"},
			states: map[string]string{"e": "succeeded ", "f": "cancelled user_cancel", "h": "cancelled user_cancel", "k": "succeeded ", "p": "cancelled user_cancel", "u": "cancelled user_cancel"},
		},
		"a used-up run limit": {
			log: inFlight(t), limit: &used, state: run.RunCancelled, reason: run.CancelRunTimeout,
			events: []string{"run_resumed", "node_finished h cancelled run_timeout", "attempt_finished u cancelled", "node_finished u cancelled run_timeout", "node_terminated f cancelled run_timeout", "node_terminated p cancelled run_timeout", "run_finished cancelled  run_timeout {Succeeded:2 Failed:0 Skipped:0 Cancelled:4}"},
			states: map[string]string{"e": "succeeded ", "f": "cancelled run_timeout", "h": "cancelled run_timeout", "k": "succeeded ", "p": "cancelled run_timeout", "u": "cancelled run_timeout"},
		},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			result, appended := finishResume(t, finishGraph(), test.log.log, test.limit)
			if got := summary(appended.accepted); !slices.Equal(got, test.events) {
				t.Errorf("events:\n%q\nwant:\n%q", got, test.events)
			}
			if result.State != test.state || result.Reason != test.reason {
				t.Errorf("result = %s %s", result.State, result.Reason)
			}
			if (result.Failure == nil) != (test.failure == "") || (result.Failure != nil && (result.Failure.Kind != test.failure || result.Failure.NodeID != "f")) {
				t.Errorf("failure = %+v", result.Failure)
			}
			if got := nodeStates(result); !reflect.DeepEqual(got, test.states) {
				t.Errorf("states = %q", got)
			}
			// Unfinished nodes end under the node run that started them.
			for _, e := range appended.accepted {
				if (e.NodeID == "u" || e.NodeID == "h") && e.NodeRunID != events.NodeRunID("run-of-"+e.NodeID) {
					t.Errorf("%s of %s under node run %s", e.Type, e.NodeID, e.NodeRunID)
				}
			}
		})
	}
}

// The check an open attempt already recorded stays named on its end.
func TestFinishingResumeNamesTheCheckOfAnOpenAttempt(t *testing.T) {
	s := failNode(inFlight(t), "executor", "")
	s.add("u", events.GateCheck, events.GateCheckPayload{Version: 1, Scope: events.CheckScope{CheckedInputs: []string{"data"}}, CheckID: "quality", Kind: "json_predicate", Verdict: events.CheckGreen, Reason: "matched", Evidence: []events.GateEvidence{{Kind: "json_predicate", Source: "json_predicate"}}})
	_, appended := finishResume(t, finishGraph(), s.log, nil)
	if got := summary(appended.accepted); !slices.Contains(got, "attempt_finished u cancelled quality") {
		t.Fatalf("events = %q", got)
	}
	// The process that ran the attempt is gone: how long it ran is not known.
	for _, e := range appended.accepted {
		if p, ok := e.Payload.(events.AttemptFinishedPayload); ok && p.DurationMS != nil {
			t.Fatalf("duration_ms = %d, want absent", *p.DurationMS)
		}
	}
}

func TestFinishingResumeKeepsSettledNodes(t *testing.T) {
	s := failNode(inFlight(t), "executor", "")
	s.add("p", events.NodeTerminated, events.NodeTerminatedPayload{Status: "skipped"})
	result, appended := finishResume(t, finishGraph(), s.log, nil)
	if got := summary(appended.accepted); slices.ContainsFunc(appended.accepted, func(e events.Event) bool { return e.NodeID == "p" || e.NodeID == "f" }) {
		t.Fatalf("events = %q", got)
	}
	if nodeByID(t, result, "p").SkipReason != "run_failed" || result.Failure.Err == nil || result.Failure.Err.Error() != "failed before the run was interrupted: E_BOOM" {
		t.Fatalf("%+v %v", nodeByID(t, result, "p"), result.Failure.Err)
	}
}

func TestFinishingResumeFailsGraphOutputsThatHaveNoRecordedValue(t *testing.T) {
	definition := finishGraph()
	s := newSynthetic(t, definition)
	for _, id := range []string{"f", "p", "u", "e"} {
		s.succeed(id)
	}
	// h is a human node: it succeeds on the decision it recorded.
	s.add("h", events.NodeStarted, events.NodeStartedPayload{}).
		add("h", events.ApprovalRequested, events.ApprovalRequestedPayload{Context: []events.ApprovalContext{}}).
		add("h", events.ApprovalDecided, events.ApprovalDecidedPayload{Decision: events.ApprovalApproved}).
		add("h", events.NodeFinished, events.NodeFinishedPayload{Status: "succeeded", ValueRef: map[string]string{"value": hashOf("h")}})
	s.add("k", events.NodeStarted, events.NodeStartedPayload{}).add("k", events.NodeFinished, events.NodeFinishedPayload{Status: "succeeded"})
	result, appended := finishResume(t, definition, s.log, nil)
	want := []string{"run_resumed", "run_finished failed graph_output  {Succeeded:6 Failed:0 Skipped:0 Cancelled:0}"}
	if got := summary(appended.accepted); !slices.Equal(got, want) {
		t.Fatalf("events = %q", got)
	}
	f := result.Failure
	if result.State != run.RunFailed || f == nil || f.Kind != run.FailureGraphOutput || len(f.Diagnostics) != 1 {
		t.Fatalf("%+v", f)
	}
	if got := f.Diagnostics[0].Message; got != `graph output "kept" has no recorded value` {
		t.Errorf("message = %q", got)
	}
	if len(result.Outputs) != 0 {
		t.Errorf("outputs = %v", result.Outputs)
	}
}

// F3.3-Q13: unfinished nodes do not keep a run open whose graph output has no
// recorded value. None of them starts, and none was cancelled for a sibling. A
// resume cut at any point of that finish ends the run the same way.
//
// roadmap: F3.3-AC2
func TestFinishingResumeOfAnUnfinishedRunForAnUnrecordedOutput(t *testing.T) {
	s := newSynthetic(t, finishGraph()).succeed("e")
	s.add("k", events.NodeStarted, events.NodeStartedPayload{}).add("k", events.NodeFinished, events.NodeFinishedPayload{Status: "succeeded"})
	s.add("h", events.NodeStarted, events.NodeStartedPayload{}).add("h", events.ApprovalRequested, events.ApprovalRequestedPayload{Context: []events.ApprovalContext{}})
	s.add("u", events.NodeStarted, events.NodeStartedPayload{}).add("u", events.AttemptStarted, events.AttemptStartedPayload{Number: 1, MaxAttempts: 3})

	result, appended := finishResume(t, finishGraph(), s.log, nil)
	want := []string{"run_resumed", "node_finished h cancelled", "attempt_finished u cancelled", "node_finished u cancelled", "node_terminated f skipped", "node_terminated p skipped", "run_finished failed graph_output  {Succeeded:2 Failed:0 Skipped:2 Cancelled:2}"}
	if got := summary(appended.accepted); !slices.Equal(got, want) {
		t.Fatalf("events:\n%q\nwant:\n%q", got, want)
	}
	states := map[string]string{"e": "succeeded ", "f": "skipped run_failed", "h": "cancelled ", "k": "succeeded ", "p": "skipped run_failed", "u": "cancelled "}
	if got := nodeStates(result); !reflect.DeepEqual(got, states) {
		t.Errorf("states = %q", got)
	}
	if f := result.Failure; f == nil || f.Kind != run.FailureGraphOutput || len(f.Diagnostics) != 1 || f.Diagnostics[0].Message != `graph output "kept" has no recorded value` {
		t.Fatalf("failure = %+v", f)
	}
	for cut := 1; cut < len(appended.accepted); cut++ {
		again, second := finishResume(t, finishGraph(), slices.Concat(s.log, appended.accepted[:cut]), nil)
		last := second.accepted[len(second.accepted)-1]
		if again.State != run.RunFailed || again.Failure.Kind != run.FailureGraphOutput || last.Type != events.RunFinished {
			t.Fatalf("cut after %d events: %s %+v", cut, again.State, again.Failure)
		}
	}
}

// A handle of a finishing resume has nothing left to cancel.
func TestFinishingResumeIsNotCancellable(t *testing.T) {
	s := failNode(inFlight(t), "executor", "")
	facts := resume.Facts{LockAcquired: true, Processes: noProcesses(), Manifest: true, Definition: finishGraph(), GraphVersion: s.version}
	plan, err := resume.Build(s.log, facts, resume.Selection{})
	if err != nil {
		t.Fatal(err)
	}
	handle := runtime.NewCancelHandle()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	log := &failingLog{}
	options := baseOptions(log, &valueShelf{})
	options.CancelHandle = handle
	result, err := runtime.Resume(ctx, finishGraph(), runtime.Resumption{Log: s.log, Plan: plan}, nil, options)
	if err != nil || result.State != run.RunFailed || log.count(events.CancelRequested, "") != 0 {
		t.Fatalf("%s %v", result.State, err)
	}
	if outcome, err := handle.RequestUserCancel(); err != nil || outcome.Status != runtime.CancelRunEnded {
		t.Fatal(fmt.Sprint(outcome, err))
	}
}
