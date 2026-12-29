package resume

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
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

// The workspace cannot equal two baselines at once, and a later one can already
// hold the forbidden change, so a path is compared with that of the oldest
// abandoned node run that covers it.
func TestRetryLeftoversNameAPathOnceForItsOldestNodeRun(t *testing.T) {
	l := newLog().start("a", "a1").scopeCheck("a", "a1", events.CheckRed, "both.go", "old.go").
		resumed().start("a", "a2").scopeCheck("a", "a2", events.CheckRed, "both.go", "new.go").at(laterHead)
	later := entry("a", "a2", "new.go")
	later.BaselineHead = laterHead
	want := []RetryLeftover{entry("a", "a1", "both.go", "old.go"), later}
	if got := leftovers(t, l, chainGraph(), "a"); !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %+v, want %+v", got, want)
	}
}

func TestRetryLeftoversDropAnEntryWithNothingLeftToCheck(t *testing.T) {
	l := newLog().start("a", "a1").scopeCheck("a", "a1", events.CheckRed, "out.go").
		resumed().start("a", "a2").scopeCheck("a", "a2", events.CheckRed, "out.go").at(laterHead)
	got := leftovers(t, l, chainGraph(), "a")
	if len(got) != 1 || got[0].NodeRunID != "a1" || got[0].BaselineHead != baseHead {
		t.Fatalf("entries = %+v", got)
	}
}

// An incomplete record covers every path outside the scope, so a later node run
// adds names to it (an ignored file is only found by name) and no entry.
func TestRetryLeftoversGiveAnIncompleteEntryThePathsOfLaterOnes(t *testing.T) {
	l := newLog().start("a", "a1").scopeCheck("a", "a1", events.CheckRed, "first.go").
		resumed().start("a", "a2").scopeCheck("a", "a2", events.CheckRed, "second.go").omitted().
		resumed().start("a", "a3").scopeCheck("a", "a3", events.CheckRed, "first.go", "ignored.env").at(laterHead).omitted()
	got := leftovers(t, l, chainGraph(), "a")
	if len(got) != 2 || !got[0].Complete || got[1].Complete || got[1].BaselineHead != baseHead ||
		!reflect.DeepEqual(got[1].Paths, []string{"ignored.env", "second.go"}) {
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

// Every recorded path can be redacted: the warning says that none can be named.
func TestRestoredWarningWithoutAPathSaysSo(t *testing.T) {
	l := newLog().start("a", "a1").scopeCheck("a", "a1", events.CheckRed).omitted()
	facts := goodFacts()
	facts.Leftovers = map[string]LeftoverState{"a": {Observed: true}}
	text := mustBuild(t, l, facts, Selection{Retry: []string{"a"}}).Warnings[0].Text
	if !strings.Contains(text, "(node a: no path could be named)") {
		t.Fatalf("text = %q", text)
	}
}
