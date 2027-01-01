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

// isolatedCrash is a run killed after a was integrated and recorded and after b
// was integrated but not recorded: a is kept, b is uncertain, the kept tip is
// mergeA and c, d and review have not started.
func isolatedCrash() *logBuilder {
	return newLog().prepare("a", "a1").integrate("a", "a1", unitA, mergeA).
		add("a", "a1", events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeSucceeded), ValueRef: map[string]string{"out": hashOf("a")}}).
		prepare("b", "b1").integrate("b", "b1", unitB, mergeB)
}

// finishCause makes the isolated crash one that resume only finishes.
type finishCause struct {
	log   func() *logBuilder
	limit *time.Duration
	want  Finish
}

func finishCauses() map[string]finishCause {
	used := time.Duration(0)
	return map[string]finishCause{
		"recorded cancel": {log: func() *logBuilder { return isolatedCrash().cancelRun(events.ReasonUserCancel) }, want: finishCancelled(run.CancelUserCancel)},
		"failed node":     {log: func() *logBuilder { return isolatedCrash().start("c", "c1").fail("c", "c1") }, want: finishFailed()},
		"used-up limit":   {log: isolatedCrash, limit: &used, want: finishCancelled(run.CancelRunTimeout)},
	}
}

// facts lets every precondition of a normal resume pass for isolatedCrash.
func (c finishCause) facts() Facts {
	facts := goodFacts()
	facts.RunLimit = c.limit
	facts.Integration = IntegrationRef{Observed: true, Tip: mergeA}
	return facts
}

func allValues(state ValueFileState) map[string]ValueFileState {
	files := goodFacts().ValueFiles
	for hash := range files {
		files[hash] = state
	}
	return files
}

func TestFinishingResumeChecksNoValuesWorkspaceOrRef(t *testing.T) {
	ahead := IntegrationRef{Observed: true, Tip: mergeB, TipParents: []string{mergeA, unitB}, UnitTips: map[string]string{"b": unitB}}
	cases := map[string]struct {
		change    func(*Facts)
		untouched *UntouchedIntegration
	}{
		"ref at the kept tip": {change: func(*Facts) {}},
		"missing values":      {change: func(f *Facts) { f.ValueFiles, f.GraphInputs = nil, nil }},
		"corrupt values":      {change: func(f *Facts) { f.ValueFiles = allValues(ValueFileCorrupt) }},
		"missing workspace":   {change: func(f *Facts) { f.Workspace = false }},
		"unobserved ref": {
			change:    func(f *Facts) { f.Integration = IntegrationRef{Tip: mergeB} },
			untouched: &UntouchedIntegration{KeptTip: mergeA},
		},
		"unexplained ref": {
			change:    func(f *Facts) { f.Integration.Tip = baseCommit },
			untouched: &UntouchedIntegration{Observed: true, Tip: baseCommit, KeptTip: mergeA},
		},
		"lost ref": {
			change:    func(f *Facts) { f.Integration.Tip = "" },
			untouched: &UntouchedIntegration{Observed: true, KeptTip: mergeA},
		},
		"ref a normal resume would reset": {
			change:    func(f *Facts) { f.Integration = ahead },
			untouched: &UntouchedIntegration{Observed: true, Tip: mergeB, KeptTip: mergeA},
		},
	}
	for causeName, cause := range finishCauses() {
		for name, c := range cases {
			t.Run(causeName+"/"+name, func(t *testing.T) {
				facts := cause.facts()
				c.change(&facts)
				plan := mustBuild(t, cause.log(), facts, Selection{})
				if plan.Finish != cause.want || plan.ResetIntegration != nil || !reflect.DeepEqual(plan.Untouched, c.untouched) {
					t.Fatalf("finish %+v reset %+v untouched %+v", plan.Finish, plan.ResetIntegration, plan.Untouched)
				}
			})
		}
	}
}

func TestFinishingResumeOfARunWithoutIsolationIgnoresAnUnreadRef(t *testing.T) {
	facts := goodFacts()
	facts.Workspace, facts.Integration = false, IntegrationRef{}
	plan := mustBuild(t, newLog().start("a", "a1").cancelRun(events.ReasonUserCancel), facts, Selection{})
	if !plan.Finish.Ends() || plan.Untouched != nil {
		t.Fatalf("plan = %+v untouched %+v", plan, plan.Untouched)
	}
}

func TestFinishingResumeReportsARefThatShouldNotExist(t *testing.T) {
	facts := goodFacts()
	facts.Integration = IntegrationRef{Observed: true, Tip: mergeB}
	plan := mustBuild(t, newLog().prepare("b", "b1").cancelRun(events.ReasonUserCancel), facts, Selection{})
	want := &UntouchedIntegration{Observed: true, Tip: mergeB}
	if !reflect.DeepEqual(plan.Untouched, want) {
		t.Fatalf("untouched = %+v, want %+v", plan.Untouched, want)
	}
}

func TestResumeThatRunsNodesReportsNoUntouchedRef(t *testing.T) {
	facts := goodFacts()
	facts.Integration = IntegrationRef{Observed: true, Tip: mergeB, TipParents: []string{mergeA, unitB}, UnitTips: map[string]string{"b": unitB}}
	plan := mustBuild(t, isolatedCrash(), facts, Selection{Retry: []string{"b"}})
	if plan.Finish.Ends() || plan.Untouched != nil || plan.ResetIntegration == nil {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestFinishAccessors(t *testing.T) {
	cases := map[string]struct {
		finish Finish
		ends   bool
		state  run.State
		reason run.CancelReason
	}{
		"none":      {},
		"failed":    {finish: finishFailed(), ends: true, state: run.RunFailed},
		"cancelled": {finish: finishCancelled(run.CancelInterrupt), ends: true, state: run.RunCancelled, reason: run.CancelInterrupt},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if c.finish.Ends() != c.ends || c.finish.State() != c.state || c.finish.CancelReason() != c.reason {
				t.Fatalf("finish = %+v", c.finish)
			}
		})
	}
}

func TestFinishingResumeKeepsTheOtherPreconditions(t *testing.T) {
	cases := map[string]struct {
		change func(*Facts)
		code   Code
	}{
		"locked":        {func(f *Facts) { f.LockAcquired = false }, CodeLocked},
		"no manifest":   {func(f *Facts) { f.Manifest = false }, CodeValuesMissing},
		"graph changed": {func(f *Facts) { f.GraphVersion = "sha256-v0:edited" }, CodeGraphChanged},
	}
	for causeName, cause := range finishCauses() {
		for name, c := range cases {
			t.Run(causeName+"/"+name, func(t *testing.T) {
				facts := cause.facts()
				c.change(&facts)
				mustRefuse(t, cause.log(), facts, Selection{}, c.code)
			})
		}
		t.Run(causeName+"/terminal", func(t *testing.T) {
			l := cause.log().add("", "", events.RunFinished, events.RunFinishedPayload{Status: string(run.RunFailed)})
			mustRefuse(t, l, cause.facts(), Selection{}, CodeTerminal)
		})
		t.Run(causeName+"/inconsistent log", func(t *testing.T) {
			l := cause.log().start("ghost", "g1")
			if _, err := Build(l.events, cause.facts(), Selection{}); !errors.Is(err, ErrInconsistentLog) {
				t.Fatalf("err = %v", err)
			}
		})
		t.Run(causeName+"/invalid flag", func(t *testing.T) {
			var selection *SelectionError
			if _, err := Build(cause.log().events, cause.facts(), Selection{Retry: []string{"a"}}); !errors.As(err, &selection) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestFailedNodeFinishesTheRunWithoutRetry(t *testing.T) {
	l := newLog().start("a", "a1").start("c", "c1").fail("c", "c1")
	for name, selection := range map[string]Selection{"no flags": {}, "retry given": {Retry: []string{"a"}}} {
		t.Run(name, func(t *testing.T) {
			plan := mustBuild(t, l, goodFacts(), selection)
			if plan.Finish != finishFailed() || len(plan.Retried) != 0 || !slices.Equal(plan.Uncertain, []string{"a"}) {
				t.Fatalf("plan = %+v", plan)
			}
		})
	}
}

func TestFailedNodeFinishesTheRunWithAWaitingNode(t *testing.T) {
	l := newLog().start("review", "r1").ask("review", "r1").start("c", "c1").fail("c", "c1")
	for name, selection := range map[string]Selection{"no flags": {}, "approve": {Approve: []string{"review"}}, "reject": {Reject: []string{"review"}}} {
		t.Run(name, func(t *testing.T) {
			plan := mustBuild(t, l, goodFacts(), selection)
			if plan.Finish != finishFailed() || len(plan.Decisions) != 0 || !slices.Equal(plan.Waiting, []string{"review"}) {
				t.Fatalf("plan = %+v", plan)
			}
		})
	}
}

// The live scheduler ends a run failed for a node that ended failed, whatever
// made it fail, and for no other terminal node state.
func TestOnlyAFailedNodeFinishesTheRunAsFailed(t *testing.T) {
	finished := func(node, nodeRun string, status run.NodeState, kind run.FailureKind) *logBuilder {
		return newLog().start(node, nodeRun).add(node, nodeRun, events.NodeFinished, events.NodeFinishedPayload{Status: string(status), FailureKind: string(kind)})
	}
	terminated := func(status run.NodeState, kind run.FailureKind) *logBuilder {
		return newLog().add("b", "b1", events.NodeTerminated, events.NodeTerminatedPayload{Status: string(status), FailureKind: string(kind)})
	}
	cases := map[string]struct {
		log  *logBuilder
		want Finish
	}{
		"failed before it started": {terminated(run.NodeFailed, run.FailureBinding), finishFailed()},
		"rejected human node": {newLog().start("review", "r1").ask("review", "r1").add("review", "r1", events.ApprovalDecided, events.ApprovalDecidedPayload{Decision: events.ApprovalRejected}).
			add("review", "r1", events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeFailed), FailureKind: string(run.FailureRejected)}), finishFailed()},
		"node timeout":        {finished("a", "a1", run.NodeFailed, run.FailureTimeout), finishFailed()},
		"needs intervention":  {finished("a", "a1", run.NodeFailed, run.FailureNeedsIntervention), finishFailed()},
		"approved human node": {newLog().succeed("review", "r1"), Finish{}},
		"cancelled node":      {finished("a", "a1", run.NodeCancelled, ""), Finish{}},
		"skipped node":        {terminated(run.NodeSkipped, ""), Finish{}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			facts := goodFacts()
			facts.ValueFiles[hashOf("review")] = ValueFileVerified
			if plan := mustBuild(t, c.log, facts, Selection{}); plan.Finish != c.want {
				t.Fatalf("finish = %+v, want %+v", plan.Finish, c.want)
			}
		})
	}
}

func TestFinishPrecedence(t *testing.T) {
	failed := func() *logBuilder { return newLog().start("c", "c1").fail("c", "c1") }
	used := time.Duration(0)
	cases := map[string]struct {
		log   *logBuilder
		limit *time.Duration
		want  Finish
	}{
		"failure over a cancel recorded after it":  {log: failed().cancelRun(events.ReasonUserCancel), want: finishFailed()},
		"failure over a cancel recorded before it": {log: newLog().start("c", "c1").cancelRun(events.ReasonInterrupt).fail("c", "c1"), want: finishFailed()},
		"failure over a recorded run timeout":      {log: failed().cancelRun(events.ReasonRunTimeout), limit: &used, want: finishFailed()},
		"failure over a used-up limit":             {log: failed(), limit: &used, want: finishFailed()},
		"cancel over a used-up limit":              {log: newLog().cancelRun(events.ReasonUserCancel), limit: &used, want: finishCancelled(run.CancelUserCancel)},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			facts := goodFacts()
			facts.RunLimit = c.limit
			if plan := mustBuild(t, c.log, facts, Selection{}); plan.Finish != c.want {
				t.Fatalf("finish = %+v, want %+v", plan.Finish, c.want)
			}
		})
	}
}

// succeededWithout is a log in which every node succeeded, as a live run records
// it before it resolves the graph outputs; the named nodes have no value_ref.
func succeededWithout(unrecorded ...string) *logBuilder {
	l := newLog()
	for _, id := range []string{"a", "b", "c", "d", "review"} {
		if !slices.Contains(unrecorded, id) {
			l.succeed(id, id+"1")
			continue
		}
		l.start(id, id+"1")
		if id == "review" {
			l.ask(id, id+"1").add(id, id+"1", events.ApprovalDecided, events.ApprovalDecidedPayload{Decision: events.ApprovalApproved})
		}
		l.add(id, id+"1", events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeSucceeded)})
	}
	return l
}

func TestUnrecordedGraphOutputFinishesTheRun(t *testing.T) {
	fromC, fromReview := AffectedValue{NodeID: "c", Port: "out"}, AffectedValue{NodeID: "review", Port: "decision"}
	cases := map[string]struct {
		log  *logBuilder
		want []AffectedValue
	}{
		"one output":      {succeededWithout("c"), []AffectedValue{fromC}},
		"several outputs": {succeededWithout("review", "c"), []AffectedValue{fromC, fromReview}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			facts := goodFacts()
			facts.Workspace, facts.ValueFiles = false, nil
			facts.Integration = IntegrationRef{Observed: true, Tip: mergeB}
			plan := mustBuild(t, c.log, facts, Selection{})
			if plan.Finish.State() != run.RunFailed || plan.Finish.CancelReason() != "" || !reflect.DeepEqual(plan.Finish.UnrecordedOutputs(), c.want) {
				t.Fatalf("finish = %+v outputs %+v", plan.Finish, plan.Finish.UnrecordedOutputs())
			}
			if plan.ResetIntegration != nil || plan.Untouched == nil {
				t.Fatalf("plan = %+v", plan)
			}
		})
	}
}

func TestRecordedGraphOutputWithABadFileIsStillRefused(t *testing.T) {
	cases := map[string]struct {
		state ValueFileState
		code  Code
	}{
		"missing": {ValueFileMissing, CodeValuesMissing},
		"corrupt": {ValueFileCorrupt, CodeValueCorrupt},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			facts := goodFacts()
			facts.ValueFiles = allValues(c.state)
			mustRefuse(t, succeededWithout(), facts, Selection{}, c.code)
		})
	}
}

// lostC is a log in which c succeeded and recorded no value for the graph output
// that reads it.
func lostC() *logBuilder {
	return newLog().start("c", "c1").add("c", "c1", events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeSucceeded)})
}

// F3.3-Q13: an accepted node does not run again, so unfinished nodes change
// nothing about an output that has no recorded value.
//
// roadmap: F3.3-AC2
func TestUnrecordedGraphOutputFinishesAnUnfinishedRun(t *testing.T) {
	waiting := newLog().succeed("a", "a1").succeed("b", "b1").
		start("c", "c1").add("c", "c1", events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeSucceeded)}).
		succeed("d", "d1").start("review", "r1").ask("review", "r1")
	cases := map[string]struct {
		log       *logBuilder
		selection Selection
	}{
		"pending node":                   {log: lostC()},
		"uncertain node":                 {log: lostC().start("a", "a1")},
		"uncertain node with --retry":    {log: lostC().start("a", "a1"), selection: Selection{Retry: []string{"a"}}},
		"waiting node":                   {log: waiting},
		"waiting node with --approve":    {log: waiting, selection: Selection{Approve: []string{"review"}}},
		"pending node with --reject":     {log: lostC(), selection: Selection{Reject: []string{"review"}}},
		"ended by an interrupted finish": {log: lostC().add("a", "a1", events.NodeTerminated, events.NodeTerminatedPayload{Status: string(run.NodeSkipped)})},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			facts := goodFacts()
			facts.Workspace, facts.ValueFiles = false, nil
			plan := mustBuild(t, c.log, facts, c.selection)
			want := []AffectedValue{{NodeID: "c", Port: "out"}}
			if plan.Finish.State() != run.RunFailed || !reflect.DeepEqual(plan.Finish.UnrecordedOutputs(), want) || len(plan.Retried)+len(plan.Decisions) != 0 {
				t.Fatalf("plan = %+v", plan)
			}
			warned := slices.IndexFunc(plan.Warnings, func(w Warning) bool { return w.Code == WarnOutputUnrecorded })
			if warned < 0 || !strings.Contains(plan.Warnings[warned].Text, `graph output "c" reads "c.outputs.out"`) {
				t.Fatalf("warnings = %+v", plan.Warnings)
			}
			if _, err := Check(c.log.events, facts.Definition, plan, nil); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A flag that does not apply stays a usage error on a run that is only finished.
func TestUnrecordedGraphOutputKeepsTheFlagRules(t *testing.T) {
	_, err := Build(lostC().events, goodFacts(), Selection{Retry: []string{"a"}})
	var selection *SelectionError
	if !errors.As(err, &selection) || selection.Flag != "--retry" {
		t.Fatalf("err = %v", err)
	}
}

// Only a value that was never recorded ends the run: a value that a pending node
// needs and no graph output reads, and a file that can be restored, refuse.
func TestOtherLostValuesOfAnUnfinishedRunStillRefuse(t *testing.T) {
	lostA := newLog().start("a", "a1").add("a", "a1", events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeSucceeded)})
	corrupt, gone := goodFacts(), goodFacts()
	corrupt.ValueFiles, gone.ValueFiles = allValues(ValueFileCorrupt), allValues(ValueFileMissing)
	changed := goodFacts()
	changed.GraphVersion = "other"
	cases := map[string]struct {
		log   *logBuilder
		facts Facts
		code  Code
	}{
		"no entry, read by a pending node only": {lostA, goodFacts(), CodeValuesMissing},
		"corrupt file":                          {newLog().succeed("c", "c1"), corrupt, CodeValueCorrupt},
		"missing file":                          {newLog().succeed("c", "c1"), gone, CodeValuesMissing},
		"changed graph":                         {lostC(), changed, CodeGraphChanged},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) { mustRefuse(t, c.log, c.facts, Selection{}, c.code) })
	}
}

func TestOtherFinishCausesComeBeforeUnrecordedGraphOutputs(t *testing.T) {
	used := time.Duration(0)
	cases := map[string]struct {
		log   *logBuilder
		limit *time.Duration
		want  Finish
	}{
		"failed node": {
			log:  newLog().start("c", "c1").add("c", "c1", events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeSucceeded)}).start("a", "a1").fail("a", "a1"),
			want: finishFailed(),
		},
		"recorded cancel": {log: succeededWithout("c").cancelRun(events.ReasonUserCancel), want: finishCancelled(run.CancelUserCancel)},
		"used-up limit":   {log: succeededWithout("c"), limit: &used, want: finishCancelled(run.CancelRunTimeout)},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			facts := goodFacts()
			facts.RunLimit = c.limit
			if plan := mustBuild(t, c.log, facts, Selection{}); plan.Finish != c.want {
				t.Fatalf("finish = %+v, want %+v", plan.Finish, c.want)
			}
		})
	}
}

func TestRunWithoutAnUnrecordedGraphOutputDoesNotFinish(t *testing.T) {
	noOutputs := goodFacts()
	noOutputs.Definition.Outputs = map[string]graph.OutputDefinition{}
	cases := map[string]struct {
		log   *logBuilder
		facts Facts
	}{
		"graph without outputs": {succeededWithout("c", "review"), noOutputs},
		"port no output reads":  {succeededWithout("a", "b", "d"), goodFacts()},
		"every output recorded": {succeededWithout(), goodFacts()},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if plan := mustBuild(t, c.log, c.facts, Selection{}); plan.Finish.Ends() {
				t.Fatalf("finish = %+v", plan.Finish)
			}
		})
	}
}

// F3.3-Q10: a human node that has yet to ask can be decided in advance, as in
// tarmind run: without a terminal nobody could answer it later.
func TestHumanNodeThatHasYetToAskTakesADecision(t *testing.T) {
	uncertain := func() *logBuilder { return newLog().start("review", "r1") }
	decided := uncertain().ask("review", "r1").add("review", "r1", events.ApprovalDecided, events.ApprovalDecidedPayload{Decision: events.ApprovalApproved})
	review := []string{"review"}
	cases := map[string]struct {
		log       *logBuilder
		selection Selection
		want      []Decision
	}{
		"approve pending":       {newLog(), Selection{Approve: review}, []Decision{{NodeID: "review", Approve: true}}},
		"reject pending":        {newLog(), Selection{Reject: review}, []Decision{{NodeID: "review"}}},
		"approve retried":       {uncertain(), Selection{Retry: review, Approve: review}, []Decision{{NodeID: "review", Approve: true}}},
		"reject retried":        {uncertain(), Selection{Retry: review, Reject: review}, []Decision{{NodeID: "review"}}},
		"other answer on retry": {decided, Selection{Retry: review, Reject: review}, []Decision{{NodeID: "review"}}},
		"pending, finishing":    {newLog().cancelRun(events.ReasonUserCancel), Selection{Approve: review}, []Decision{}},
		"retried, finishing":    {uncertain().cancelRun(events.ReasonUserCancel), Selection{Retry: review, Approve: review}, []Decision{}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if plan := mustBuild(t, c.log, goodFacts(), c.selection); !reflect.DeepEqual(plan.Decisions, c.want) {
				t.Fatalf("decisions = %+v, want %+v", plan.Decisions, c.want)
			}
		})
	}
}

func TestDecisionsAreSortedByNode(t *testing.T) {
	facts := goodFacts()
	audit := facts.Definition.Nodes["review"]
	audit.Inputs = nil
	facts.Definition.Nodes["audit"] = audit
	want := []Decision{{NodeID: "audit"}, {NodeID: "review", Approve: true}}
	for range 20 { // map order differs between runs
		plan := mustBuild(t, newLog(), facts, Selection{Approve: []string{"review"}, Reject: []string{"audit"}})
		if !reflect.DeepEqual(plan.Decisions, want) {
			t.Fatalf("decisions = %+v", plan.Decisions)
		}
	}
}

func TestANodeRejectedTwiceIsAUsageError(t *testing.T) {
	_, err := Build(newLog().events, goodFacts(), Selection{Reject: []string{"review", "review"}})
	var selection *SelectionError
	if !errors.As(err, &selection) || selection.Flag != "--reject" || selection.Position != 2 || selection.NodeID != "review" {
		t.Fatalf("err = %v", err)
	}
}

func TestDecisionForANodeThatWillNotAskIsAUsageError(t *testing.T) {
	uncertain := newLog().start("review", "r1")
	cases := map[string]struct {
		log       *logBuilder
		selection Selection
		node      string
		problem   string
	}{
		"succeeded":               {newLog().succeed("review", "r1"), Selection{Approve: []string{"review"}}, "review", "already ended"},
		"uncertain without retry": {uncertain, Selection{Approve: []string{"review"}}, "review", "--retry"},
		"ended":                   {newLog().start("review", "r1").fail("review", "r1"), Selection{Approve: []string{"review"}}, "review", "already ended"},
		"pending shell":           {newLog(), Selection{Approve: []string{"b"}}, "b", "not a human node"},
		"retried shell":           {newLog().start("b", "b1"), Selection{Retry: []string{"b"}, Approve: []string{"b"}}, "b", "not a human node"},
		"approved twice":          {newLog(), Selection{Approve: []string{"review", "review"}}, "review", "more than one"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Build(c.log.events, goodFacts(), c.selection)
			var selection *SelectionError
			if !errors.As(err, &selection) || selection.Flag != "--approve" || selection.NodeID != c.node || !strings.Contains(selection.Problem, c.problem) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}
