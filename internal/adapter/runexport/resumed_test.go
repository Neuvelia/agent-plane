package runexport_test

import (
	"reflect"
	"testing"

	"agentplane/internal/adapter/runexport"
	"agentplane/internal/domain/events"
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
