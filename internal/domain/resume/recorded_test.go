package resume

import (
	"errors"
	"slices"
	"testing"
	"time"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/run"
)

func TestCheckReturnsWhatTheLogHoldsAboutEachNode(t *testing.T) {
	l := newLog().succeed("a", "a1").start("d", "d1").wait(3*time.Second).add("d", "d1", events.AttemptStarted, events.AttemptStartedPayload{Number: 1, MaxAttempts: 3}).attempt("t1")
	plan := mustBuild(t, l, goodFacts(), Selection{Retry: []string{"d"}})
	recorded, err := Check(l.events, chainGraph(), plan)
	if err != nil {
		t.Fatal(err)
	}
	if a := recorded.Nodes["a"]; a.NodeRunID != "a1" || a.State != run.NodeSucceeded {
		t.Errorf("a = %+v", a)
	}
	if d := recorded.Nodes["d"]; d.NodeRunID != "d1" || d.State != "" || d.OpenAttempt != "t1" || d.RanFor != 4*time.Second {
		t.Errorf("d = %+v", d)
	}
	if recorded.Nodes["b"].NodeRunID != "" || len(recorded.Nodes) != 5 {
		t.Errorf("nodes = %+v", recorded.Nodes)
	}
}

// The events of a node run abandoned by --retry do not describe the new one.
func TestCheckForgetsTheAbandonedNodeRunOfARetriedNode(t *testing.T) {
	l := newLog().start("a", "a1").add("a", "a1", events.AttemptStarted, events.AttemptStartedPayload{Number: 1, MaxAttempts: 3}).attempt("t1").resumed().start("a", "a2")
	plan := mustBuild(t, l, goodFacts(), Selection{Retry: []string{"a"}})
	recorded, err := Check(l.events, chainGraph(), plan)
	if a := recorded.Nodes["a"]; err != nil || a.NodeRunID != "a2" || a.OpenAttempt != "" {
		t.Fatalf("a = %+v, %v", a, err)
	}
}

func TestCheckRefusesAPlanThatIsNotTheOneOfTheLog(t *testing.T) {
	l := newLog().succeed("a", "a1").start("b", "b1")
	good := mustBuild(t, l, goodFacts(), Selection{Retry: []string{"b"}})
	failed := newLog().succeed("a", "a1").start("b", "b1").fail("b", "b1")
	cases := map[string]func(p *Plan) []events.Event{
		"a kept node as pending": func(p *Plan) []events.Event {
			p.Kept, p.Pending = []string{}, slices.Concat([]string{"a"}, p.Pending)
			return l.events
		},
		"an uncertain node not retried": func(p *Plan) []events.Event { p.Retried = []string{}; return l.events },
		"a failed node ignored":         func(*Plan) []events.Event { return failed.events },
		"an invented failure":           func(p *Plan) []events.Event { p.Finish, p.Retried = finishFailed(), []string{}; return l.events },
		"an invented cancel": func(p *Plan) []events.Event {
			p.Finish, p.Retried = finishCancelled(run.CancelUserCancel), []string{}
			return l.events
		},
		"unrecorded outputs before every node is kept": func(p *Plan) []events.Event {
			p.Finish, p.Retried = finishUnrecorded([]AffectedValue{{NodeID: "c", Port: "out"}}), []string{}
			return l.events
		},
		"a finished run": func(*Plan) []events.Event {
			return append(slices.Clone(l.events), events.Event{Type: events.RunFinished, RunID: "run", Sequence: 9, GraphVersion: testVersion})
		},
		"no events": func(*Plan) []events.Event { return nil },
	}
	for name, change := range cases {
		plan := good
		log := change(&plan)
		if _, err := Check(log, chainGraph(), plan); err == nil {
			t.Errorf("%s was accepted", name)
		} else if name == "no events" && !errors.Is(err, ErrInconsistentLog) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
