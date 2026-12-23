package resume

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/run"
)

func TestRunPreconditionsAreRefusedInOrder(t *testing.T) {
	interrupted := newLog().start("a", "a1")
	finished := newLog().add("", "", events.RunFinished, events.RunFinishedPayload{Status: string(run.RunSucceeded)})
	facts := Facts{} // every other precondition fails too
	mustRefuse(t, finished, facts, Selection{}, CodeLocked)
	facts.LockAcquired = true
	mustRefuse(t, finished, facts, Selection{}, CodeTerminal)
	mustRefuse(t, interrupted, facts, Selection{}, CodeValuesMissing)
	facts.Manifest = true
	mustRefuse(t, interrupted, facts, Selection{}, CodeGraphChanged)
	facts.Definition, facts.GraphVersion = chainGraph(), testVersion
	mustRefuse(t, interrupted, facts, Selection{}, CodeValuesMissing)
	facts.GraphInputs, facts.ValueFiles = goodFacts().GraphInputs, goodFacts().ValueFiles
	mustRefuse(t, interrupted, facts, Selection{}, CodeWorkspaceMissing)
	facts.Workspace = true
	mustRefuse(t, interrupted, facts, Selection{}, CodeWorkspaceMissing)
	facts.Integration.Observed = true
	mustRefuse(t, interrupted, facts, Selection{}, CodeUncertainNodes)
}

func TestGraphChangedNamesBothHashes(t *testing.T) {
	facts := goodFacts()
	facts.GraphVersion = "sha256-v0:edited"
	refusal := mustRefuse(t, newLog(), facts, Selection{}, CodeGraphChanged)
	if refusal.RecordedGraph != testVersion || refusal.CurrentGraph != "sha256-v0:edited" || !strings.Contains(refusal.Error(), testVersion) || !strings.Contains(refusal.Error(), "sha256-v0:edited") {
		t.Fatalf("refusal = %+v", refusal)
	}
}

func TestInvalidDefinitionIsAnError(t *testing.T) {
	for name, definition := range map[string]*graph.Definition{"nil": nil, "empty": {}} {
		facts := goodFacts()
		facts.Definition = definition
		if _, err := Build(newLog().events, facts, Selection{}); err == nil {
			t.Fatalf("%s definition accepted", name)
		}
	}
}

func TestResumeNamesEveryMissingValueSorted(t *testing.T) {
	l := newLog().succeed("c", "c1").start("a", "a1").
		add("a", "a1", events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeSucceeded)}). // no value_ref
		succeed("b", "b1")
	facts := goodFacts()
	facts.GraphInputs = nil
	delete(facts.ValueFiles, hashOf("b"))
	facts.ValueFiles[hashOf("c")] = ValueFileMissing
	refusal := mustRefuse(t, l, facts, Selection{}, CodeValuesMissing)
	// a has no pending consumer, so its lost value is not needed.
	want := []AffectedValue{{Port: "goal"}, {NodeID: "b", Port: "out", SHA256: hashOf("b")}, {NodeID: "c", Port: "out", SHA256: hashOf("c")}}
	if !reflect.DeepEqual(refusal.Values, want) {
		t.Fatalf("values = %+v, want %+v", refusal.Values, want)
	}
	if !strings.Contains(refusal.Error(), "inputs.goal, b.outputs.out (sha256 "+hashOf("b")+"), c.outputs.out") {
		t.Fatalf("message = %q", refusal)
	}
}

func TestKeptNodeWithoutValueRefIsMissingItsValue(t *testing.T) {
	l := newLog().start("a", "a1").add("a", "a1", events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeSucceeded)})
	refusal := mustRefuse(t, l, goodFacts(), Selection{}, CodeValuesMissing)
	if want := []AffectedValue{{NodeID: "a", Port: "out"}}; !reflect.DeepEqual(refusal.Values, want) {
		t.Fatalf("values = %+v", refusal.Values)
	}
}

func TestCorruptValuesNameTheExpectedHashSorted(t *testing.T) {
	l := newLog().succeed("c", "c1").succeed("a", "a1").succeed("b", "b1")
	facts := goodFacts()
	facts.ValueFiles[hashOf("c")] = ValueFileCorrupt
	facts.ValueFiles[hashOf("b")] = ValueFileCorrupt
	facts.ValueFiles[hashOf("a")] = ValueFileCorrupt // not needed: b is kept
	refusal := mustRefuse(t, l, facts, Selection{}, CodeValueCorrupt)
	want := []AffectedValue{{NodeID: "b", Port: "out", SHA256: hashOf("b")}, {NodeID: "c", Port: "out", SHA256: hashOf("c")}}
	if !reflect.DeepEqual(refusal.Values, want) {
		t.Fatalf("values = %+v, want %+v", refusal.Values, want)
	}
}

func TestUncertainAndWaitingNodesNeedTheirInputs(t *testing.T) {
	cases := map[string]struct {
		log     *logBuilder
		missing string
	}{
		"uncertain": {newLog().succeed("a", "a1").start("b", "b1"), "a"},
		"waiting":   {newLog().succeed("a", "a1").succeed("b", "b1").succeed("c", "c1").succeed("d", "d1").start("review", "r1").ask("review", "r1"), "d"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			facts := goodFacts()
			delete(facts.ValueFiles, hashOf(c.missing))
			if refusal := mustRefuse(t, c.log, facts, Selection{}, CodeValuesMissing); refusal.Values[0].NodeID != c.missing {
				t.Fatalf("values = %+v", refusal.Values)
			}
		})
	}
}

func TestFinishOnlyResumeNeedsNoValuesOfUncertainNodes(t *testing.T) {
	l := newLog().succeed("a", "a1").start("b", "b1").cancelRun(events.ReasonUserCancel)
	facts := goodFacts()
	delete(facts.ValueFiles, hashOf("a")) // read only by the uncertain b
	if plan := mustBuild(t, l, facts, Selection{}); plan.Finish != run.CancelUserCancel {
		t.Fatalf("plan = %+v", plan)
	}
}

// F3.3-Q11 is open; this pins the fail-closed behaviour until it is decided.
func TestFinishOnlyResumeIsRefusedForMissingPendingValuesOrWorkspace(t *testing.T) {
	l := newLog().succeed("a", "a1").cancelRun(events.ReasonUserCancel)
	facts := goodFacts()
	delete(facts.ValueFiles, hashOf("a")) // read by the pending b
	refusal := mustRefuse(t, l, facts, Selection{}, CodeValuesMissing)
	if want := []AffectedValue{{NodeID: "a", Port: "out", SHA256: hashOf("a")}}; !reflect.DeepEqual(refusal.Values, want) {
		t.Fatalf("values = %+v, want %+v", refusal.Values, want)
	}
	facts = goodFacts()
	facts.Workspace = false
	mustRefuse(t, l, facts, Selection{}, CodeWorkspaceMissing)
}

func TestUnobservedIntegrationRefIsRefused(t *testing.T) {
	facts := goodFacts()
	facts.Integration = IntegrationRef{}
	mustRefuse(t, newLog().succeed("a", "a1"), facts, Selection{}, CodeWorkspaceMissing)
}

func TestGraphOutputOfAKeptNodeIsNeeded(t *testing.T) {
	l := newLog().succeed("a", "a1").succeed("b", "b1").succeed("c", "c1").succeed("d", "d1").succeed("review", "r1")
	facts := goodFacts()
	facts.ValueFiles = map[string]ValueFileState{hashOf("review"): ValueFileVerified}
	refusal := mustRefuse(t, l, facts, Selection{}, CodeValuesMissing)
	if len(refusal.Values) != 1 || refusal.Values[0].NodeID != "c" {
		t.Fatalf("values = %+v", refusal.Values)
	}
}

func TestOptionalGraphInputIsNeededOnlyWhenItWasSupplied(t *testing.T) {
	mustBuild(t, newLog(), goodFacts(), Selection{})
	facts := goodFacts()
	facts.GraphInputs["hint"] = hashOf("hint")
	refusal := mustRefuse(t, newLog(), facts, Selection{}, CodeValuesMissing)
	if want := []AffectedValue{{Port: "hint", SHA256: hashOf("hint")}}; !reflect.DeepEqual(refusal.Values, want) {
		t.Fatalf("values = %+v", refusal.Values)
	}
}

const (
	baseCommit = "0000000000000000000000000000000000000001"
	unitA      = "00000000000000000000000000000000000000a1"
	unitB      = "00000000000000000000000000000000000000b1"
	mergeA     = "00000000000000000000000000000000000000a2"
	mergeB     = "00000000000000000000000000000000000000b2"
)

func (l *logBuilder) prepare(node, nodeRun string) *logBuilder {
	return l.start(node, nodeRun).add(node, nodeRun, events.WorkspacePrepared, events.WorkspacePreparedPayload{BaseSHA: baseCommit, Mode: events.WorkspaceModeWorktree, Path: "/w", SourceRoot: "/s"})
}

func (l *logBuilder) integrate(node, nodeRun, unit, merge string) *logBuilder {
	return l.add(node, nodeRun, events.WorkspaceIntegrated, events.WorkspaceIntegratedPayload{UnitRef: "refs/agentplane/run/" + node, UnitCommit: unit, IntegratedRef: "refs/agentplane/run/integrated", IntegratedCommit: merge}).attempt("t1")
}

func TestIntegrationRefIsComparedWithTheKeptTip(t *testing.T) {
	noneKept := func() *logBuilder { return newLog().prepare("b", "b1") }
	oneKept := func() *logBuilder {
		return newLog().prepare("a", "a1").integrate("a", "a1", unitA, mergeA).
			add("a", "a1", events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeSucceeded), ValueRef: map[string]string{"out": hashOf("a")}}).prepare("b", "b1")
	}
	units := map[string]string{"a": unitA, "b": unitB}
	ahead := func(parents ...string) IntegrationRef {
		return IntegrationRef{Tip: mergeB, TipParents: parents, UnitTips: units}
	}
	cases := map[string]struct {
		log     *logBuilder
		ref     IntegrationRef
		reset   *IntegrationReset
		refused bool
	}{
		"none kept, no ref":                {log: noneKept()},
		"none kept, one unit ahead":        {log: noneKept(), ref: ahead(baseCommit, unitB), reset: &IntegrationReset{From: mergeB}},
		"none kept, unexplained parent":    {log: noneKept(), ref: ahead(unitA, unitB), refused: true},
		"at the kept tip":                  {log: oneKept(), ref: IntegrationRef{Tip: mergeA}},
		"kept tip lost":                    {log: oneKept(), refused: true},
		"one unit ahead":                   {log: oneKept(), ref: ahead(mergeA, unitB), reset: &IntegrationReset{From: mergeB, To: mergeA}},
		"one unit ahead, already recorded": {log: oneKept().integrate("b", "b1", unitB, mergeB), ref: ahead(mergeA, unitB), reset: &IntegrationReset{From: mergeB, To: mergeA}},
		"ahead by a kept unit":             {log: oneKept(), ref: ahead(mergeA, unitA), refused: true},
		"ahead by an unknown commit":       {log: oneKept(), ref: ahead(mergeA, baseCommit), refused: true},
		"ahead by a plain commit":          {log: oneKept(), ref: ahead(mergeA), refused: true},
		"ahead by an octopus merge":        {log: oneKept(), ref: ahead(mergeA, unitB, unitA), refused: true},
		"ref without isolated work":        {log: newLog().start("b", "b1"), ref: ahead("", unitB), refused: true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			facts := goodFacts()
			facts.Integration = c.ref
			facts.Integration.Observed = true
			selection := Selection{Retry: []string{"b"}}
			if c.refused {
				mustRefuse(t, c.log, facts, selection, CodeWorkspaceMissing)
				return
			}
			if plan := mustBuild(t, c.log, facts, selection); !reflect.DeepEqual(plan.ResetIntegration, c.reset) {
				t.Fatalf("reset = %+v, want %+v", plan.ResetIntegration, c.reset)
			}
		})
	}
}

func TestRefusalIsFoundThroughWrapping(t *testing.T) {
	_, err := Build(newLog().events, Facts{}, Selection{})
	var refusal *Refusal
	if !errors.As(errors.Join(errors.New("resume run"), err), &refusal) || refusal.Code != CodeLocked {
		t.Fatalf("err = %v", err)
	}
}
