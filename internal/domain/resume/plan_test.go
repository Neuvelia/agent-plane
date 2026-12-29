package resume

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

func TestPlanKeepsSucceededNodes(t *testing.T) {
	l := newLog().succeed("a", "a1").succeed("b", "b1").succeed("c", "c1").start("d", "d1")
	plan := mustBuild(t, l, goodFacts(), Selection{Retry: []string{"d"}})
	want := Plan{
		Kept: []string{"a", "b", "c"}, Pending: []string{"review"}, Uncertain: []string{"d"}, Retried: []string{"d"},
		Waiting: []string{}, Settled: []SettledNode{}, Decisions: []Decision{}, Elapsed: 7 * time.Second, Warnings: []Warning{},
	}
	if !reflect.DeepEqual(plan, want) {
		t.Fatalf("plan = %+v\nwant %+v", plan, want)
	}
}

func TestPlanRefusesUncertainNodesWithoutRetrySorted(t *testing.T) {
	l := newLog().start("c", "c1").start("a", "a1")
	refusal := mustRefuse(t, l, goodFacts(), Selection{}, CodeUncertainNodes)
	if !slices.Equal(refusal.Nodes, []string{"a", "c"}) {
		t.Fatalf("nodes = %v", refusal.Nodes)
	}
	refusal = mustRefuse(t, l, goodFacts(), Selection{Retry: []string{"a"}}, CodeUncertainNodes)
	if !slices.Equal(refusal.Nodes, []string{"c"}) {
		t.Fatalf("nodes = %v", refusal.Nodes)
	}
	plan := mustBuild(t, l, goodFacts(), Selection{Retry: []string{"c", "a"}})
	if !slices.Equal(plan.Retried, []string{"a", "c"}) {
		t.Fatalf("retried = %v", plan.Retried)
	}
}

func TestNodeWithoutTerminalEventIsUncertain(t *testing.T) {
	cases := map[string]*logBuilder{
		"attempt without node_started": newLog().add("a", "a1", events.AttemptStarted, events.AttemptStartedPayload{Number: 1, MaxAttempts: 3}).attempt("t1"),
		"human before its request":     newLog().start("review", "r1"),
		"human after its decision":     newLog().start("review", "r1").ask("review", "r1").add("review", "r1", events.ApprovalDecided, events.ApprovalDecidedPayload{Decision: events.ApprovalApproved}),
		"interrupted gate":             newLog().start("c", "c1"),
	}
	for name, l := range cases {
		t.Run(name, func(t *testing.T) {
			if refusal := mustRefuse(t, l, goodFacts(), Selection{}, CodeUncertainNodes); len(refusal.Nodes) != 1 {
				t.Fatalf("nodes = %v", refusal.Nodes)
			}
		})
	}
}

func TestReadyNodeIsPending(t *testing.T) {
	plan := mustBuild(t, newLog().add("a", "a1", events.NodeReady, events.NodeReadyPayload{}), goodFacts(), Selection{})
	if !slices.Contains(plan.Pending, "a") {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestNodeScopedCancelRequestStaysUncertain(t *testing.T) {
	l := newLog().start("a", "a1").add("a", "a1", events.CancelRequested, events.CancelRequestedPayload{Scope: events.CancelScopeNode, Reason: events.ReasonNodeTimeout, Source: events.CancelSourceDeadline})
	mustRefuse(t, l, goodFacts(), Selection{}, CodeUncertainNodes)
	plan := mustBuild(t, l, goodFacts(), Selection{Retry: []string{"a"}})
	if plan.Finish.Ends() || !slices.Equal(plan.Retried, []string{"a"}) {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestPendingRunCancelFinishesWithTheRecordedReason(t *testing.T) {
	l := newLog().start("a", "a1").start("review", "r1").ask("review", "r1").cancelRun(events.ReasonUserCancel).cancelRun(events.ReasonInterrupt)
	facts := goodFacts()
	expired := time.Duration(0)
	facts.RunLimit = &expired
	for name, selection := range map[string]Selection{"no flags": {}, "flags": {Retry: []string{"a"}, Approve: []string{"review"}}} {
		t.Run(name, func(t *testing.T) {
			plan := mustBuild(t, l, facts, selection)
			if plan.Finish != finishCancelled(run.CancelUserCancel) || len(plan.Retried) != 0 || len(plan.Decisions) != 0 || !slices.Equal(plan.Uncertain, []string{"a"}) {
				t.Fatalf("plan = %+v", plan)
			}
		})
	}
}

func TestPendingRunCancelWithoutManifestIsRefused(t *testing.T) {
	facts := goodFacts()
	facts.Manifest = false
	mustRefuse(t, newLog().cancelRun(events.ReasonUserCancel), facts, Selection{}, CodeValuesMissing)
}

func TestWaitingHumanTakesADecision(t *testing.T) {
	l := newLog().succeed("a", "a1").succeed("b", "b1").succeed("c", "c1").succeed("d", "d1").start("review", "r1").ask("review", "r1")
	cases := map[string]struct {
		selection Selection
		want      []Decision
	}{
		"undecided": {Selection{}, []Decision{}},
		"approve":   {Selection{Approve: []string{"review"}}, []Decision{{NodeID: "review", Approve: true}}},
		"reject":    {Selection{Reject: []string{"review"}}, []Decision{{NodeID: "review"}}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			plan := mustBuild(t, l, goodFacts(), c.selection)
			if !slices.Equal(plan.Waiting, []string{"review"}) || !reflect.DeepEqual(plan.Decisions, c.want) {
				t.Fatalf("plan = %+v", plan)
			}
		})
	}
}

func TestSettledNodesAreUnchanged(t *testing.T) {
	l := newLog().start("a", "a1").fail("a", "a1").
		add("b", "b1", events.NodeTerminated, events.NodeTerminatedPayload{Status: string(run.NodeSkipped)}).
		start("c", "c1").add("c", "c1", events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeCancelled), Reason: events.ReasonSiblingFailed})
	plan := mustBuild(t, l, goodFacts(), Selection{})
	want := []SettledNode{{"a", run.NodeFailed}, {"b", run.NodeSkipped}, {"c", run.NodeCancelled}}
	if !reflect.DeepEqual(plan.Settled, want) || !slices.Equal(plan.Pending, []string{"d", "review"}) {
		t.Fatalf("plan = %+v", plan)
	}
	var selection *SelectionError
	if _, err := Build(l.events, goodFacts(), Selection{Retry: []string{"a"}}); !errors.As(err, &selection) {
		t.Fatalf("retry of a failed node: %v", err)
	}
}

func TestClassificationFollowsTheLatestNodeRunAcrossResumes(t *testing.T) {
	l := newLog().start("a", "a1").resumed()
	mustRefuse(t, l, goodFacts(), Selection{}, CodeUncertainNodes) // crashed before the retry started
	l.start("a", "a2")
	mustRefuse(t, l, goodFacts(), Selection{}, CodeUncertainNodes)
	l.add("a", "a2", events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeSucceeded), ValueRef: map[string]string{"out": hashOf("a")}})
	if plan := mustBuild(t, l, goodFacts(), Selection{}); !slices.Equal(plan.Kept, []string{"a"}) {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestRetriedNodeSkippedBeforeItStartedIsSettled(t *testing.T) {
	l := newLog().start("a", "a1").resumed().add("a", "a2", events.NodeTerminated, events.NodeTerminatedPayload{Status: string(run.NodeSkipped)})
	if plan := mustBuild(t, l, goodFacts(), Selection{}); len(plan.Settled) != 1 || len(plan.Uncertain) != 0 {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestResumeRunDeadlineSumsSegments(t *testing.T) {
	// 10 s and 21 s of running; the hour between the segments does not count.
	l := newLog().wait(9*time.Second).succeed("a", "a1")
	l.events[2].Timestamp = testStart.Add(10 * time.Second)
	l.now = testStart.Add(time.Hour)
	l.resumed().wait(20*time.Second).start("b", "b1")
	cases := map[string]struct {
		limit     time.Duration
		remaining time.Duration
		finish    Finish
	}{
		"time left":      {40 * time.Second, 9 * time.Second, Finish{}},
		"exactly used":   {31 * time.Second, 0, finishCancelled(run.CancelRunTimeout)},
		"over":           {30 * time.Second, -time.Second, finishCancelled(run.CancelRunTimeout)},
		"negative limit": {-time.Hour, -31 * time.Second, finishCancelled(run.CancelRunTimeout)},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			facts := goodFacts()
			facts.RunLimit = &c.limit
			plan := mustBuild(t, l, facts, Selection{Retry: []string{"b"}})
			if plan.Elapsed != 31*time.Second || *plan.Remaining != c.remaining || plan.Finish != c.finish {
				t.Fatalf("elapsed %v remaining %v finish %+v", plan.Elapsed, *plan.Remaining, plan.Finish)
			}
		})
	}
	facts := goodFacts()
	facts.RunLimit = &[]time.Duration{time.Second}[0]
	if plan := mustBuild(t, l, facts, Selection{}); plan.Finish != finishCancelled(run.CancelRunTimeout) || len(plan.Retried) != 0 {
		t.Fatalf("an expired limit needs no --retry: %+v", plan)
	}
}

func TestSegmentEndingBeforeItStartedCountsAsZero(t *testing.T) {
	l := newLog().wait(8*time.Second).add("a", "a1", events.NodeReady, events.NodeReadyPayload{}).resumed().wait(-time.Hour).add("b", "b1", events.NodeReady, events.NodeReadyPayload{})
	if plan := mustBuild(t, l, goodFacts(), Selection{}); plan.Elapsed != 9*time.Second {
		t.Fatalf("elapsed = %v", plan.Elapsed)
	}
}

// A clock that stepped back gives elapsed time too small, never a limit larger
// than the recorded one.
func TestRemainingNeverExceedsTheLimit(t *testing.T) {
	limit := time.Hour
	l := newLog().wait(-100*365*24*time.Hour).add("a", "a1", events.NodeReady, events.NodeReadyPayload{}).resumed().wait(-time.Hour).add("b", "b1", events.NodeReady, events.NodeReadyPayload{})
	facts := goodFacts()
	facts.RunLimit = &limit
	if plan := mustBuild(t, l, facts, Selection{}); plan.Elapsed != 0 || *plan.Remaining != limit {
		t.Fatalf("elapsed %v remaining %v", plan.Elapsed, *plan.Remaining)
	}
}

func TestElapsedSaturatesOnHostileTimestamps(t *testing.T) {
	l := newLog().wait(280*365*24*time.Hour).resumed().wait(280*365*24*time.Hour).add("a", "a1", events.NodeReady, events.NodeReadyPayload{})
	facts := goodFacts()
	facts.RunLimit = &[]time.Duration{time.Hour}[0]
	if plan := mustBuild(t, l, facts, Selection{}); plan.Elapsed <= 0 || plan.Finish != finishCancelled(run.CancelRunTimeout) {
		t.Fatalf("elapsed = %v finish %+v", plan.Elapsed, plan.Finish)
	}
}

func TestPlanRejectsFlagsThatDoNotApply(t *testing.T) {
	l := newLog().succeed("a", "a1").start("b", "b1").start("review", "r1").ask("review", "r1")
	cases := map[string]struct {
		selection Selection
		flag      string
		node      string
	}{
		"retry kept":       {Selection{Retry: []string{"b", "a"}}, "--retry", "a"},
		"retry pending":    {Selection{Retry: []string{"d"}}, "--retry", "d"},
		"retry waiting":    {Selection{Retry: []string{"review"}}, "--retry", "review"},
		"retry twice":      {Selection{Retry: []string{"b", "b"}}, "--retry", "b"},
		"approve shell":    {Selection{Approve: []string{"b"}}, "--approve", "b"},
		"reject pending":   {Selection{Reject: []string{"c"}}, "--reject", "c"},
		"both decisions":   {Selection{Approve: []string{"review"}, Reject: []string{"review"}}, "--reject", "review"},
		"unknown is muted": {Selection{Retry: []string{"s3cret-text"}}, "--retry", ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Build(l.events, goodFacts(), c.selection)
			var selection *SelectionError
			if !errors.As(err, &selection) || selection.Flag != c.flag || selection.NodeID != c.node {
				t.Fatalf("err = %v", err)
			}
			if strings.Contains(err.Error(), "s3cret-text") {
				t.Fatalf("the error repeats unknown flag text: %v", err)
			}
		})
	}
}

func TestPlanIsDeterministicAndLeavesTheLogUnchanged(t *testing.T) {
	build := func() *logBuilder { return newLog().succeed("c", "c1").start("b", "b1").succeed("a", "a1") }
	l, pristine := build(), build()
	first := mustBuild(t, l, goodFacts(), Selection{Retry: []string{"b"}})
	for range 20 {
		if again := mustBuild(t, l, goodFacts(), Selection{Retry: []string{"b"}}); !reflect.DeepEqual(first, again) {
			t.Fatalf("plans differ:\n%+v\n%+v", first, again)
		}
	}
	if !reflect.DeepEqual(l.events, pristine.events) {
		t.Fatal("Build changed the log")
	}
}

func TestInconsistentLogIsNeverPlanned(t *testing.T) {
	otherGraph := newLog().start("a", "a1")
	otherGraph.events[1].GraphVersion = "sha256-v0:other"
	noStart := newLog().start("a", "a1")
	noStart.events = noStart.events[1:]
	finished := events.NodeFinishedPayload{Status: string(run.NodeSucceeded)}
	cases := map[string]*logBuilder{
		"empty":                    {},
		"no run_started":           noStart,
		"second run_started":       newLog().add("", "", events.RunStarted, events.RunStartedPayload{}),
		"mixed graph versions":     otherGraph,
		"unknown node":             newLog().start("ghost", "g1"),
		"finish without start":     newLog().add("a", "a1", events.NodeFinished, finished),
		"finish of another run":    newLog().start("a", "a1").add("a", "a2", events.NodeFinished, finished),
		"start after the end":      newLog().succeed("a", "a1").start("a", "a2"),
		"approval after the end":   newLog().succeed("review", "r1").ask("review", "r1"),
		"second end":               newLog().succeed("a", "a1").fail("a", "a1"),
		"terminated after the end": newLog().succeed("a", "a1").add("a", "a1", events.NodeTerminated, events.NodeTerminatedPayload{Status: string(run.NodeSkipped)}),
		"terminated as succeeded":  newLog().add("a", "a1", events.NodeTerminated, events.NodeTerminatedPayload{Status: string(run.NodeSucceeded)}),
		"unknown status":           newLog().start("a", "a1").add("a", "a1", events.NodeFinished, events.NodeFinishedPayload{Status: "done"}),
	}
	for name, l := range cases {
		t.Run(name, func(t *testing.T) {
			if plan, err := Build(l.events, goodFacts(), Selection{}); !errors.Is(err, ErrInconsistentLog) {
				t.Fatalf("Build = %+v, %v", plan, err)
			}
		})
	}
}

func TestBuildRefusesAHumanEndWithoutItsDecision(t *testing.T) {
	end := func(status run.NodeState, kind run.FailureKind, decision string) *logBuilder {
		l := newLog().start("review", "r1")
		if decision != "" {
			l.ask("review", "r1").add("review", "r1", events.ApprovalDecided, events.ApprovalDecidedPayload{Decision: decision})
		}
		return l.add("review", "r1", events.NodeFinished, events.NodeFinishedPayload{Status: string(status), FailureKind: string(kind)})
	}
	retried := newLog().start("review", "r1").ask("review", "r1").add("review", "r1", events.ApprovalDecided, events.ApprovalDecidedPayload{Decision: events.ApprovalApproved}).
		resumed().start("review", "r2").add("review", "r2", events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeSucceeded)})
	for name, c := range map[string]struct {
		log      *logBuilder
		onReject string
		refused  bool
	}{
		"succeeded undecided":             {end(run.NodeSucceeded, "", ""), "", true},
		"succeeded after a rejection":     {end(run.NodeSucceeded, "", events.ApprovalRejected), "", true},
		"rejected undecided":              {end(run.NodeFailed, run.FailureRejected, ""), "", true},
		"rejected after an approval":      {end(run.NodeFailed, run.FailureRejected, events.ApprovalApproved), "", true},
		"decision of a replaced node run": {retried, "", true},
		"continued after a rejection":     {end(run.NodeSucceeded, "", events.ApprovalRejected), graph.HumanRejectContinue, false},
		"rejected after a rejection":      {end(run.NodeFailed, run.FailureRejected, events.ApprovalRejected), "", false},
		"failed for another reason":       {end(run.NodeFailed, run.FailureExecutor, ""), "", false},
	} {
		t.Run(name, func(t *testing.T) {
			facts := goodFacts()
			if c.onReject != "" {
				facts.Definition.Nodes["review"].Config["on_reject"] = c.onReject
			}
			_, err := Build(c.log.events, facts, Selection{})
			if errors.Is(err, ErrInconsistentLog) != c.refused {
				t.Fatalf("Build: %v, want refused=%v", err, c.refused)
			}
		})
	}
}

// A live run and a resume append one request per node run of a human node, after
// node_started, and one decision for it. Anything else is not a log to build on.
func TestPlanRefusesImpossibleApprovalSequences(t *testing.T) {
	asked := func() *logBuilder { return newLog().start("review", "r1").ask("review", "r1") }
	decide := func(l *logBuilder) *logBuilder {
		return l.add("review", "r1", events.ApprovalDecided, events.ApprovalDecidedPayload{Decision: events.ApprovalApproved})
	}
	showing := func(name string) *logBuilder {
		items := []events.ApprovalContext{{Name: name, Value: "x"}}
		return newLog().start("review", "r1").add("review", "r1", events.ApprovalRequested, events.ApprovalRequestedPayload{Context: items})
	}
	cases := map[string]*logBuilder{
		"request without node_started":   newLog().ask("review", "r1"),
		"decision without node_started":  decide(newLog()),
		"decision without a request":     decide(newLog().start("review", "r1")),
		"second request":                 asked().ask("review", "r1"),
		"request after the decision":     decide(asked()).ask("review", "r1"),
		"second decision":                decide(decide(asked())),
		"request of a non-human node":    newLog().start("a", "a1").ask("a", "a1"),
		"context the node does not list": showing("d"),
	}
	for name, l := range cases {
		t.Run(name, func(t *testing.T) {
			if plan, err := Build(l.events, goodFacts(), Selection{}); !errors.Is(err, ErrInconsistentLog) {
				t.Fatalf("Build = %+v, %v; want an inconsistent log", plan, err)
			}
		})
	}
	facts := goodFacts()
	facts.Definition.Nodes["review"].Config["context_inputs"] = []any{"d"}
	mustBuild(t, showing("d"), facts, Selection{})
}

// F3.3 T5: a decision whose node has no recorded end is named before the retry
// asks again.
func TestPlanNamesTheRecordedDecisionOfARetriedHumanNode(t *testing.T) {
	l := newLog().start("review", "r1").ask("review", "r1").add("review", "r1", events.ApprovalDecided, events.ApprovalDecidedPayload{Decision: events.ApprovalRejected})
	const named = `node "review" was already decided (rejected)`
	// Also when an earlier retry was cut off before it asked.
	l.resumed().start("review", "r2")
	refusal := mustRefuse(t, l, goodFacts(), Selection{}, CodeUncertainNodes)
	if !strings.Contains(refusal.Detail, named) {
		t.Fatalf("detail = %q", refusal.Detail)
	}
	// roadmap: F3.3a-AC4
	if want := []UncertainStep{{NodeID: "review", Decision: string(events.ApprovalRejected)}}; !slices.Equal(refusal.Steps, want) {
		t.Fatalf("steps = %+v, want %+v", refusal.Steps, want)
	}
	plan := mustBuild(t, l, goodFacts(), Selection{Retry: []string{"review"}, Approve: []string{"review"}})
	i := slices.IndexFunc(plan.Warnings, func(w Warning) bool { return w.Code == WarnDecisionNotFinished })
	if i < 0 || !strings.Contains(plan.Warnings[i].Text, named) {
		t.Fatalf("warnings = %+v", plan.Warnings)
	}
}
