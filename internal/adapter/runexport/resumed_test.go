package runexport_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/runexport"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// inRun moves a node event to another node run of its node.
func inRun(run string, e events.Event) events.Event {
	e.NodeRunID = events.NodeRunID(run)
	return e
}

func resumed() events.Event {
	return events.Event{Type: events.RunResumed, Payload: events.RunResumedPayload{RuntimeVersion: "test"}}
}

func started(n int) events.AttemptStartedPayload {
	return events.AttemptStartedPayload{Number: n, MaxAttempts: 3}
}

// A finishing resume ends the open attempt in the new process. The time between
// the two processes lies between its two events, so it has no duration; an
// attempt that ended before the interruption keeps its own.
func TestBuildLeavesOutADurationThatSpansTwoProcesses(t *testing.T) {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 1}})
	s.add(node("n", events.NodeStarted, events.NodeStartedPayload{}))
	s.add(attempt("n", events.AttemptStarted, "a1", started(1)))
	s.add(attempt("n", events.AttemptFinished, "a1", events.AttemptFinishedPayload{Outcome: "rejected", CheckID: "c"}))
	s.add(attempt("n", events.AttemptStarted, "a2", started(2)))
	s.add(resumed())
	s.add(attempt("n", events.AttemptFinished, "a2", events.AttemptFinishedPayload{Outcome: "cancelled"}))
	s.add(node("n", events.NodeFinished, events.NodeFinishedPayload{Status: "cancelled", DurationMS: i64(3000)}))
	finish(s, "cancelled", 3000)
	n := nodeByID(t, mustBuild(t, runexport.Input{Events: s.list}), "n")
	if len(n.Attempts) != 2 || n.Attempts[0].DurationMS == nil || *n.Attempts[0].DurationMS != 1000 {
		t.Fatalf("attempts = %+v", n.Attempts)
	}
	if last := n.Attempts[1]; last.Status != "cancelled" || last.DurationMS != nil {
		t.Fatalf("attempt ended by the resume = %+v", last)
	}
}

// Checks and usage of a node run stay with its attempts, and the node's
// failure kind is not the reason of an abandoned attempt.
func TestBuildKeepsFactsWithTheNodeRunThatRecordedThem(t *testing.T) {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 1}})
	s.add(node("n", events.NodeStarted, events.NodeStartedPayload{}))
	s.add(attempt("n", events.AttemptStarted, "a1", started(1)))
	s.add(gate("n", "", "red", "secret found", 0))
	s.add(usageEvent("n", "", "usage", `{"input_tokens":7}`))
	s.add(resumed())
	s.add(inRun("retry", node("n", events.NodeStarted, events.NodeStartedPayload{})))
	s.add(inRun("retry", attempt("n", events.AttemptStarted, "b1", started(1))))
	s.add(inRun("retry", attempt("n", events.AttemptFinished, "b1", events.AttemptFinishedPayload{Outcome: "execution_error"})))
	s.add(inRun("retry", node("n", events.NodeFinished, events.NodeFinishedPayload{Status: "failed", FailureKind: "execution", DurationMS: i64(5)})))
	finish(s, "failed", 9)
	n := nodeByID(t, mustBuild(t, runexport.Input{Events: s.list, NodeTypes: map[string]string{"n": "agent"}}), "n")
	if len(n.Attempts) != 2 {
		t.Fatalf("attempts = %+v", n.Attempts)
	}
	old, retry := n.Attempts[0], n.Attempts[1]
	if old.Status != "cancelled" || len(old.Checks) != 1 || old.Usage == nil || n.ReasonCode(old) != "" {
		t.Fatalf("abandoned attempt = %+v, reason %q", old, n.ReasonCode(old))
	}
	if retry.Status != "execution_error" || len(retry.Checks) != 0 || retry.Usage != nil || n.ReasonCode(retry) != "execution" {
		t.Fatalf("retried attempt = %+v, reason %q", retry, n.ReasonCode(retry))
	}
}

// A node run without attempt events is one attempt of its own when it recorded
// a decision or a check, so neither moves to another run; a node that was
// retried without attempts still has the row of its current run.
func TestBuildKeepsADecisionOfAnAbandonedRunWithoutAttempts(t *testing.T) {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 1}})
	s.add(node("h", events.ApprovalRequested, events.ApprovalRequestedPayload{Prompt: "p", Context: []events.ApprovalContext{}}))
	s.add(node("h", events.ApprovalDecided, events.ApprovalDecidedPayload{Decision: events.ApprovalRejected}))
	s.add(resumed())
	s.add(inRun("retry", node("h", events.ApprovalRequested, events.ApprovalRequestedPayload{Prompt: "p", Context: []events.ApprovalContext{}})))
	s.add(inRun("retry", node("h", events.ApprovalDecided, events.ApprovalDecidedPayload{Decision: events.ApprovalApproved})))
	s.add(inRun("retry", node("h", events.NodeFinished, events.NodeFinishedPayload{Status: "succeeded", DurationMS: i64(4)})))
	finish(s, "succeeded", 9)
	n := nodeByID(t, mustBuild(t, runexport.Input{Events: s.list}), "h")
	want := []runexport.Attempt{
		{Number: 1, Status: "cancelled", HumanDecision: "rejected"},
		{Number: 1, Status: "succeeded", HumanDecision: "approved", DurationMS: i64(4)},
	}
	if len(n.Attempts) != 2 {
		t.Fatalf("attempts = %+v", n.Attempts)
	}
	for i, a := range n.Attempts {
		got := runexport.Attempt{Number: a.Number, Status: a.Status, HumanDecision: a.HumanDecision, DurationMS: a.DurationMS}
		if !reflect.DeepEqual(got, want[i]) {
			t.Fatalf("attempt %d = %+v, want %+v", i, got, want[i])
		}
	}
}

// rows renders the attempts of node n as "number status timed reason".
func rows(n runexport.Node) []string {
	out := make([]string, 0, len(n.Attempts))
	for _, a := range n.Attempts {
		out = append(out, fmt.Sprintf("%d %s timed=%t reason=%q", a.Number, a.Status, a.DurationMS != nil, n.ReasonCode(a)))
	}
	return out
}

// A node without a loop has no attempt events. A try that started and was then
// abandoned is still a row; one that never started is not.
func TestBuildListsAnAbandonedRunWithoutAttemptsOnlyWhenItStarted(t *testing.T) {
	failed := `1 failed timed=true reason="execution"`
	for name, tc := range map[string]struct {
		first events.Event
		want  []string
	}{
		"started":    {node("n", events.NodeStarted, events.NodeStartedPayload{}), []string{`1 cancelled timed=false reason=""`, failed}},
		"only ready": {node("n", events.NodeReady, events.NodeReadyPayload{}), []string{failed}},
	} {
		t.Run(name, func(t *testing.T) {
			s := &seq{}
			s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 1}})
			s.add(tc.first)
			s.add(resumed())
			s.add(inRun("retry", node("n", events.NodeStarted, events.NodeStartedPayload{})))
			s.add(inRun("retry", node("n", events.NodeFinished, events.NodeFinishedPayload{Status: "failed", FailureKind: "execution", DurationMS: i64(5)})))
			finish(s, "failed", 9)
			n := nodeByID(t, mustBuild(t, runexport.Input{Events: s.list}), "n")
			if got := rows(n); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("attempts = %q, want %q", got, tc.want)
			}
		})
	}
}

// The start of an abandoned node run does not make the node running when its
// retry was only ready as the second process died.
func TestBuildTakesTheObservedStatusFromTheCurrentNodeRun(t *testing.T) {
	s := &seq{}
	s.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 1}})
	s.add(node("n", events.NodeReady, events.NodeReadyPayload{}))
	s.add(node("n", events.NodeStarted, events.NodeStartedPayload{}))
	s.add(resumed())
	s.add(inRun("retry", node("n", events.NodeReady, events.NodeReadyPayload{})))
	n := nodeByID(t, mustBuild(t, runexport.Input{Events: s.list, Status: "interrupted"}), "n")
	want := []string{`1 cancelled timed=false reason=""`, `1 ready timed=false reason=""`}
	if got := rows(n); n.Status != "ready" || !reflect.DeepEqual(got, want) {
		t.Fatalf("status = %q, attempts = %q, want ready and %q", n.Status, got, want)
	}
}
