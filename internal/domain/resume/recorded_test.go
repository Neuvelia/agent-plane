package resume

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

func TestCheckReturnsWhatTheLogHoldsAboutEachNode(t *testing.T) {
	l := newLog().succeed("a", "a1").start("d", "d1").wait(3*time.Second).add("d", "d1", events.AttemptStarted, events.AttemptStartedPayload{Number: 1, MaxAttempts: 3}).attempt("t1")
	plan := mustBuild(t, l, goodFacts(), Selection{Retry: []string{"d"}})
	recorded, err := Check(l.events, chainGraph(), plan, nil)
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
	recorded, err := Check(l.events, chainGraph(), plan, nil)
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
		"unrecorded outputs that the log does not show": func(p *Plan) []events.Event {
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
		if _, err := Check(log, chainGraph(), plan, nil); err == nil {
			t.Errorf("%s was accepted", name)
		} else if name == "no events" && !errors.Is(err, ErrInconsistentLog) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A plan that would run nodes although a graph output has no recorded value is
// not the one of the log.
func TestCheckRefusesAPlanThatIgnoresAnUnrecordedGraphOutput(t *testing.T) {
	l := lostC()
	good := mustBuild(t, l, goodFacts(), Selection{})
	ignoring := good
	ignoring.Finish = Finish{}
	other := good
	other.Finish = finishUnrecorded([]AffectedValue{{NodeID: "review", Port: "decision"}})
	for name, plan := range map[string]Plan{"executes": ignoring, "names another output": other} {
		if _, err := Check(l.events, chainGraph(), plan, nil); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestCheckHoldsThePlanToTheRunLimit(t *testing.T) {
	l := newLog().start("a", "a1").wait(3*time.Second).add("a", "a1", events.AttemptStarted, events.AttemptStartedPayload{Number: 1, MaxAttempts: 3}).attempt("t1")
	limit, short, other := time.Hour, time.Second, 2*time.Hour
	plan := func(limit *time.Duration) Plan {
		facts := goodFacts()
		facts.RunLimit = limit
		return mustBuild(t, l, facts, Selection{Retry: []string{"a"}})
	}
	for name, limit := range map[string]*time.Duration{"no limit": nil, "time left": &limit, "used up": &short} {
		if _, err := Check(l.events, chainGraph(), plan(limit), limit); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	invented := plan(&limit)
	invented.Finish, invented.Retried = finishCancelled(run.CancelRunTimeout), []string{}
	edited, later := plan(&limit), plan(&limit)
	*edited.Remaining += time.Minute
	later.Elapsed -= time.Second
	for name, refused := range map[string]struct {
		plan  Plan
		limit *time.Duration
	}{
		"another limit":            {plan(&limit), &other},
		"a missing limit":          {plan(nil), &limit},
		"an unexpected limit":      {plan(&limit), nil},
		"an edited remaining":      {edited, &limit},
		"an edited elapsed":        {later, &limit},
		"a timeout with time left": {invented, &limit},
	} {
		if _, err := Check(l.events, chainGraph(), refused.plan, refused.limit); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
