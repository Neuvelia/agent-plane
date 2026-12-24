package resume

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/run"
)

func TestUnreleasedListsTheLatestNodeRunWithoutARelease(t *testing.T) {
	ended := events.NodeFinishedPayload{Status: string(run.NodeFailed)}
	log := newLog().prepare("a", "a1").add("a", "a1", events.NodeFinished, ended).
		prepare("b", "b1").
		prepare("c", "c1").add("c", "c1", events.WorkspaceReleased, events.WorkspaceReleasedPayload{Action: events.WorkspaceRemoved, Reason: events.ReleasePolicyNever, Path: "/w"})
	want := []NodeWorktree{{NodeID: "a", NodeRunID: "a1", Path: "/w", Ended: true}, {NodeID: "b", NodeRunID: "b1", Path: "/w"}}
	if got := Unreleased(log.events); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestPlanSaysWhatARetryDeletesAndWhatStays(t *testing.T) {
	log := newLog().prepare("a", "a1").integrate("a", "a1", unitA, mergeA).
		add("a", "a1", events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeSucceeded), ValueRef: map[string]string{"out": hashOf("a")}}).prepare("b", "b1")
	facts := goodFacts()
	facts.Integration = IntegrationRef{Observed: true, Tip: mergeA, UnitTips: map[string]string{"a": unitB}}
	blocked := facts
	blocked.Integration = IntegrationRef{Observed: true, Tip: mergeA, BlockedUnits: map[string]string{"a": "locked"}}
	for _, w := range mustBuild(t, log, blocked, Selection{Retry: []string{"b"}}).Warnings {
		if w.Code == WarnUnitRefMoved {
			t.Fatalf("a ref that was not read: %q", w.Text)
		}
	}
	facts.Worktrees = map[string]string{"b": "/root/b"}
	facts.LeftWorktrees = []NodeWorktree{{NodeID: "a", Path: "/root/a", Ended: true}}

	refusal := mustRefuse(t, log, facts, Selection{}, CodeUncertainNodes)
	if !slices.Equal(refusal.Worktrees, []string{"/root/b"}) {
		t.Fatalf("worktrees %q", refusal.Worktrees)
	}
	if !strings.Contains(refusal.Detail, `--retry of node "b" deletes its worktree "/root/b" with all the work in it`) {
		t.Fatalf("detail %q", refusal.Detail)
	}
	plan := mustBuild(t, log, facts, Selection{Retry: []string{"b"}})
	var codes []WarningCode
	for _, w := range plan.Warnings {
		codes = append(codes, w.Code)
	}
	for _, want := range []WarningCode{WarnWorktreeLeft, WarnUnitRefMoved, WarnWorktreeDiscard} {
		if !slices.Contains(codes, want) {
			t.Errorf("no %s in %v", want, codes)
		}
	}
	facts.Worktrees = nil
	if refusal = mustRefuse(t, log, facts, Selection{}, CodeUncertainNodes); strings.Contains(refusal.Detail, "deletes") || refusal.Worktrees != nil {
		t.Fatalf("nothing is proven, yet: %q", refusal.Detail)
	}
}

func TestUnexplainedRefIsNamedWithWhatWasSeenAndExpected(t *testing.T) {
	log := newLog().prepare("a", "a1").integrate("a", "a1", unitA, mergeA).
		add("a", "a1", events.NodeFinished, events.NodeFinishedPayload{Status: string(run.NodeSucceeded), ValueRef: map[string]string{"out": hashOf("a")}})
	facts := goodFacts()
	facts.Integration = IntegrationRef{Observed: true, Ref: "refs/agentplane/run/integrated", Tip: mergeB}
	detail := mustRefuse(t, log, facts, Selection{}, CodeWorkspaceMissing).Detail
	for _, part := range []string{"refs/agentplane/run/integrated", "points to " + mergeB, "expected commit " + mergeA} {
		if !strings.Contains(detail, part) {
			t.Errorf("%q lacks %q", detail, part)
		}
	}
}
