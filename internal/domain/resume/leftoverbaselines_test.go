package resume

import (
	"reflect"
	"strings"
	"testing"

	"agentplane/internal/domain/events"
)

const laterHead = "2222222222222222222222222222222222222222"

// at sets the baseline of the last scope check.
func (l *logBuilder) at(head string) *logBuilder {
	last := len(l.events) - 1
	check := l.events[last].Payload.(events.GateCheckPayload)
	details := *check.ChangedFiles
	details.BaselineHead = head
	check.ChangedFiles = &details
	l.events[last].Payload = check
	return l
}

// omitted says that the last scope check did not list every path.
func (l *logBuilder) omitted() *logBuilder {
	last := len(l.events) - 1
	check := l.events[last].Payload.(events.GateCheckPayload)
	check.Evidence = append(check.Evidence, events.GateEvidence{Kind: "changed_files_scope", Source: "git", Omitted: 3})
	l.events[last].Payload = check
	return l
}

// The workspace cannot equal two baselines at once, so a path is compared with
// that of the newest abandoned node run that names it.
func TestRetryLeftoversNameAPathOnceForItsNewestNodeRun(t *testing.T) {
	l := newLog().start("a", "a1").scopeCheck("a", "a1", events.CheckRed, "both.go", "old.go").omitted().
		resumed().start("a", "a2").scopeCheck("a", "a2", events.CheckRed, "both.go").at(laterHead)
	newest := entry("a", "a2", "both.go")
	newest.BaselineHead = laterHead
	want := []RetryLeftover{entry("a", "a1", "old.go"), newest}
	if got := leftovers(t, l, chainGraph(), "a"); !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %+v, want %+v", got, want)
	}
}

func TestRetryLeftoversDropAnEntryWithNothingLeftToCheck(t *testing.T) {
	l := newLog().start("a", "a1").scopeCheck("a", "a1", events.CheckRed, "out.go").
		resumed().start("a", "a2").scopeCheck("a", "a2", events.CheckRed, "out.go").at(laterHead)
	got := leftovers(t, l, chainGraph(), "a")
	if len(got) != 1 || got[0].NodeRunID != "a2" {
		t.Fatalf("entries = %+v", got)
	}
}

// A node run that died before any check does not end the incomplete record of
// the one before it.
func TestRetryLeftoversStayWideAfterANodeRunWithoutACheck(t *testing.T) {
	l := newLog().start("a", "a1").scopeCheck("a", "a1", events.CheckRed, "out.go").omitted().
		resumed().start("a", "a2")
	got := leftovers(t, l, chainGraph(), "a")
	if len(got) != 1 || got[0].Complete || got[0].BaselineHead != baseHead {
		t.Fatalf("entries = %+v", got)
	}
}

func TestScopeRefusalNamesTheBaselineOfEveryPath(t *testing.T) {
	l := newLog().start("a", "a1").scopeCheck("a", "a1", events.CheckRed, "old.go").
		resumed().start("a", "a2").scopeCheck("a", "a2", events.CheckRed, "new.go").at(laterHead).omitted()
	facts := goodFacts()
	facts.Leftovers = map[string]LeftoverState{"a": {Observed: true, Paths: []string{"new.go", "old.go", "wide.go"}, Committed: []string{"old.go"}}}
	detail := mustRefuse(t, l, facts, Selection{Retry: []string{"a"}}, CodeScopeViolation).Detail
	for _, part := range []string{
		"baseline commit " + baseHead + `: "old.go"`, "baseline commit " + laterHead + `: "new.go", "wide.go"`,
		"--staged --worktree", "rm --cached", "-- <path>", "git show <commit>:<path>",
		`HEAD differs from the baseline commit too in "old.go"`,
		"may include one of your own", "ignored files that the record does not name are not checked",
	} {
		if !strings.Contains(detail, part) {
			t.Errorf("detail %q lacks %q", detail, part)
		}
	}
}

// A retry that goes on says what the comparison with a commit cannot show.
func TestPlanWarnsAfterARestoredScopeCheck(t *testing.T) {
	facts := goodFacts()
	facts.Leftovers = map[string]LeftoverState{"a": {Observed: true}}
	retry := Selection{Retry: []string{"a"}}
	warnings := mustBuild(t, interruptedOutOfScope(), facts, retry).Warnings
	if len(warnings) != 1 || warnings[0].Code != WarnLeftoversRestored || warnings[0].PIDs == nil {
		t.Fatalf("warnings = %+v", warnings)
	}
	for _, part := range []string{`node a: "out.go"`, "overwrote or deleted cannot be detected"} {
		if !strings.Contains(warnings[0].Text, part) {
			t.Errorf("text %q lacks %q", warnings[0].Text, part)
		}
	}
	facts.Leftovers["a"] = LeftoverState{Observed: true, Committed: []string{"out.go"}}
	warnings = mustBuild(t, interruptedOutOfScope().omitted(), facts, retry).Warnings
	if len(warnings) != 2 || warnings[1].Code != WarnLeftoversIncomplete || warnings[1].PIDs == nil {
		t.Fatalf("warnings = %+v", warnings)
	}
	if !strings.Contains(warnings[0].Text, `HEAD still differs from the baseline commit in "out.go"`) || !strings.Contains(warnings[1].Text, "ignored files") {
		t.Fatalf("warnings = %+v", warnings)
	}
}
