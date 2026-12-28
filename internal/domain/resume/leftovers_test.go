package resume

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

const baseHead = "1111111111111111111111111111111111111111"

// scopeCheck appends a changed_files_scope result naming paths.
func (l *logBuilder) scopeCheck(node, nodeRun string, verdict events.CheckVerdict, paths ...string) *logBuilder {
	evidence := []events.GateEvidence{}
	for _, path := range paths {
		evidence = append(evidence, events.GateEvidence{Kind: "changed_files_scope", Source: "git", Path: path})
	}
	if len(evidence) == 0 {
		evidence = append(evidence, events.GateEvidence{Kind: "changed_files_scope", Source: "git"})
	}
	reason, mode := "changed_files_within_scope", "deny"
	if len(paths) > 0 {
		reason = events.ReasonOutsideScope
	}
	if len(paths) > 0 && verdict == events.CheckGreen {
		mode = "warn"
	}
	return l.add(node, nodeRun, events.GateCheck, events.GateCheckPayload{
		Version: 1, CheckID: "scope", Kind: events.CheckChangedFilesScope, Verdict: verdict, Reason: reason,
		Scope: events.CheckScope{CheckedInputs: []string{"candidate"}}, Evidence: evidence,
		ChangedFiles: &events.ChangedFilesScopeDetails{Mode: mode, AllowedPaths: []string{"src/"}, BaselineHead: baseHead},
	})
}

func leftovers(t *testing.T, l *logBuilder, definition *graph.Definition, retry ...string) []RetryLeftover {
	t.Helper()
	mustBeValid(t, l)
	entries, err := RetryLeftovers(l.events, definition, retry)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func entry(node string, nodeRun events.NodeRunID, paths ...string) RetryLeftover {
	return RetryLeftover{NodeID: node, NodeRunID: nodeRun, BaselineHead: baseHead, Paths: paths, AllowedPaths: []string{"src/"}, Complete: true}
}

func TestRetryLeftoversTakeTheLastRedCheckOfEveryAbandonedNodeRun(t *testing.T) {
	l := newLog().start("b", "b1").scopeCheck("b", "b1", events.CheckRed, "old.go").
		resumed().start("b", "b2").scopeCheck("b", "b2", events.CheckRed, "first.go").scopeCheck("b", "b2", events.CheckRed, "z.go", "a.go").
		start("a", "a1").scopeCheck("a", "a1", events.CheckRed, "other.go")
	want := []RetryLeftover{entry("b", "b1", "old.go"), entry("b", "b2", "a.go", "z.go")}
	if got := leftovers(t, l, chainGraph(), "b", "nowhere"); !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %+v, want %+v", got, want)
	}
}

func TestRetryLeftoversNeedNothingFor(t *testing.T) {
	red := func() *logBuilder { return newLog().start("a", "a1").scopeCheck("a", "a1", events.CheckRed, "out.go") }
	isolated := chainGraph()
	isolated.Nodes["a"] = graph.NodeDefinition{Type: "agent", Config: graph.NodeConfig{"isolation": "worktree"}}
	for name, got := range map[string][]RetryLeftover{
		"a red check a later attempt turned green": leftovers(t, red().scopeCheck("a", "a1", events.CheckGreen), chainGraph(), "a"),
		"a warn-mode finding":                      leftovers(t, newLog().start("a", "a1").scopeCheck("a", "a1", events.CheckGreen, "out.go"), chainGraph(), "a"),
		"a node that is not retried":               leftovers(t, red(), chainGraph()),
		"an isolated node":                         leftovers(t, red(), isolated, "a"),
		"a run that only finishes after a failure": leftovers(t, red().start("c", "c1").fail("c", "c1"), chainGraph(), "a"),
		"a run that only finishes after a cancel":  leftovers(t, red().cancelRun(events.ReasonUserCancel), chainGraph(), "a"),
	} {
		if len(got) != 0 {
			t.Errorf("%s: entries = %+v", name, got)
		}
	}
}

func TestRetryLeftoversMarkAnIncompleteRecord(t *testing.T) {
	omitted := newLog().start("a", "a1").scopeCheck("a", "a1", events.CheckRed, "out.go")
	check := omitted.events[len(omitted.events)-1].Payload.(events.GateCheckPayload)
	check.Evidence = append(check.Evidence, events.GateEvidence{Kind: "changed_files_scope", Source: "git", Omitted: 3})
	omitted.events[len(omitted.events)-1].Payload = check
	scopeRedacted := newLog().start("a", "a1").scopeCheck("a", "a1", events.CheckRed, "out.go")
	redacted := scopeRedacted.events[len(scopeRedacted.events)-1].Payload.(events.GateCheckPayload)
	redacted.ChangedFiles.ScopeRedacted = true
	pathRedacted := newLog().start("a", "a1").scopeCheck("a", "a1", events.CheckRed, "key-***.txt", "out.go")
	for name, l := range map[string]*logBuilder{"omitted paths": omitted, "a redacted scope": scopeRedacted, "a redacted path": pathRedacted} {
		got := leftovers(t, l, chainGraph(), "a")
		if len(got) != 1 || got[0].Complete || !reflect.DeepEqual(got[0].Paths, []string{"out.go"}) {
			t.Errorf("%s: entries = %+v", name, got)
		}
	}
}

func interruptedOutOfScope() *logBuilder {
	return newLog().start("a", "a1").scopeCheck("a", "a1", events.CheckRed, "out.go")
}

func TestPlanRefusesARetryWhileLeftoversDiffer(t *testing.T) {
	facts := goodFacts()
	facts.Leftovers = map[string]LeftoverState{"a": {Observed: true, Paths: []string{"z\n.go", "out.go", "out.go"}}}
	refusal := mustRefuse(t, interruptedOutOfScope(), facts, Selection{Retry: []string{"a"}}, CodeScopeViolation)
	if want := []LeftoverPath{{NodeID: "a", Path: "out.go"}, {NodeID: "a", Path: "z\n.go"}}; !reflect.DeepEqual(refusal.Paths, want) {
		t.Fatalf("paths = %+v", refusal.Paths)
	}
	for _, part := range []string{"node a, baseline commit " + baseHead + `: "out.go", "z\n.go"`, "interrupted node run", "outside the allowed paths", baseHead, "repeat the command"} {
		if !strings.Contains(refusal.Detail, part) {
			t.Errorf("detail %q lacks %q", refusal.Detail, part)
		}
	}
	facts.Leftovers["a"] = LeftoverState{Observed: true}
	mustBuild(t, interruptedOutOfScope(), facts, Selection{Retry: []string{"a"}})
}

func TestPlanNeverTakesAMissingObservationForClean(t *testing.T) {
	for name, states := range map[string]map[string]LeftoverState{"none": nil, "not observed": {"a": {}}} {
		facts := goodFacts()
		facts.Leftovers = states
		_, err := Build(interruptedOutOfScope().events, facts, Selection{Retry: []string{"a"}})
		if !errors.Is(err, ErrLeftoversNotObserved) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestPlanChecksLeftoversAfterUncertainNodesAndNotWhenItOnlyFinishes(t *testing.T) {
	mustRefuse(t, interruptedOutOfScope(), goodFacts(), Selection{}, CodeUncertainNodes)
	failed := interruptedOutOfScope().start("c", "c1").fail("c", "c1")
	if plan := mustBuild(t, failed, goodFacts(), Selection{Retry: []string{"a"}}); !plan.Finish.Ends() {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestPlanWarnsThatSecretsAreNotCompared(t *testing.T) {
	redacting := goodFacts()
	redacting.Redacted = true
	declaring := goodFacts()
	declaring.Definition.Secrets = map[string]graph.SecretDefinition{"token": {SecretRef: "env/TOKEN_FOR_TEST"}}
	declaring.Processes.Findings = []ProcessFinding{{Kind: FindingLeaderGone, PID: 4}}
	for name, facts := range map[string]Facts{"redact-env names": redacting, "graph secrets": declaring} {
		warnings := mustBuild(t, newLog(), facts, Selection{}).Warnings
		if len(warnings) == 0 || warnings[len(warnings)-1].Code != WarnSecretsNotCompared || warnings[len(warnings)-1].PIDs == nil {
			t.Fatalf("%s: warnings = %+v", name, warnings)
		}
		if strings.Contains(warnings[len(warnings)-1].Text, "token") {
			t.Fatalf("%s: the text names a secret", name)
		}
	}
	if got := mustBuild(t, newLog(), declaring, Selection{}).Warnings; got[0].Code != WarnLeaderGone || len(got) != 2 {
		t.Fatalf("warnings = %+v", got)
	}
	if got := mustBuild(t, newLog(), goodFacts(), Selection{}).Warnings; len(got) != 0 {
		t.Fatalf("warnings without secrets = %+v", got)
	}
	if got := mustBuild(t, newLog().cancelRun(events.ReasonUserCancel), redacting, Selection{}).Warnings; len(got) != 0 {
		t.Fatalf("warnings of a finishing plan = %+v", got)
	}
}
