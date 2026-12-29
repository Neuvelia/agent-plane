package resume

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

func withProcesses(findings ...ProcessFinding) Facts {
	facts := goodFacts()
	facts.Processes = ProcessFacts{Record: ProcessRecordRead, Findings: findings}
	return facts
}

func found(kind ProcessFindingKind, pid int) ProcessFinding {
	return ProcessFinding{Kind: kind, PID: pid}
}

func interruptedLog() *logBuilder { return newLog().succeed("a", "a1") }

func TestLiveRunnersRefuseFirstAndAreAllNamed(t *testing.T) {
	refusal := mustRefuse(t, interruptedLog(), withProcesses(found(FindingStoppableOrphan, 5), found(FindingLiveRunner, 41), found(FindingLiveRunner, 12), found(FindingLiveRunner, 41)), Selection{}, CodeRunnerAlive)
	if !slices.Equal(refusal.PIDs, []int{12, 41}) || !strings.Contains(refusal.Detail, "pid 12, 41") {
		t.Fatalf("refusal = %+v", refusal)
	}
	for _, advice := range []string{"wait for it to end or stop it", "stopping that server"} {
		if !strings.Contains(refusal.Detail, advice) {
			t.Fatalf("detail lacks %q: %s", advice, refusal.Detail)
		}
	}
	if strings.Contains(refusal.Detail, "--terminate") {
		t.Fatalf("the command does not stop a runner: %s", refusal.Detail)
	}
}

func TestOrphanRefusalNamesTheCommandOnlyForWhatItStops(t *testing.T) {
	const command = "`tarmind runs orphans run --terminate`"
	for name, c := range map[string]struct {
		findings []ProcessFinding
		pids     []int
		want     []string
		command  bool
	}{
		"stoppable":     {[]ProcessFinding{found(FindingStoppableOrphan, 30), found(FindingStoppableOrphan, 20), found(FindingStoppableOrphan, 30)}, []int{20, 30}, []string{"Stop pid 20, 30 with " + command}, true},
		"not stoppable": {[]ProcessFinding{found(FindingOrphan, 9)}, []int{9}, []string{"does not stop pid 9", "stop it yourself"}, false},
		"both":          {[]ProcessFinding{found(FindingOrphan, 9), found(FindingStoppableOrphan, 20)}, []int{9, 20}, []string{"Stop pid 20 with " + command, "does not stop pid 9"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			refusal := mustRefuse(t, interruptedLog(), withProcesses(c.findings...), Selection{}, CodeOrphanAlive)
			if !slices.Equal(refusal.PIDs, c.pids) || strings.Contains(refusal.Detail, "--terminate`.") != c.command {
				t.Fatalf("refusal = %+v", refusal)
			}
			for _, want := range c.want {
				if !strings.Contains(refusal.Detail, want) {
					t.Fatalf("detail lacks %q: %s", want, refusal.Detail)
				}
			}
		})
	}
}

// F3.3-Q11 exempts a finishing resume from values, workspace and ref only.
func TestProcessRefusalsHoldForAResumeThatOnlyFinishes(t *testing.T) {
	for kind, code := range map[ProcessFindingKind]Code{FindingLiveRunner: CodeRunnerAlive, FindingStoppableOrphan: CodeOrphanAlive} {
		facts := withProcesses(found(kind, 7))
		mustRefuse(t, newLog().cancelRun(events.ReasonUserCancel), facts, Selection{}, code)
	}
	plan := mustBuild(t, newLog().cancelRun(events.ReasonUserCancel), withProcesses(found(FindingLeaderGone, 7)), Selection{})
	if plan.Finish != finishCancelled(run.CancelUserCancel) || len(plan.Warnings) != 1 {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestProcessRefusalsComeBeforeTheManifest(t *testing.T) {
	facts := withProcesses(found(FindingOrphan, 7))
	facts.Manifest, facts.GraphVersion = false, "other"
	mustRefuse(t, interruptedLog(), facts, Selection{}, CodeOrphanAlive)
}

func TestMissingProcessObservationIsNotNothingAlive(t *testing.T) {
	for name, processes := range map[string]ProcessFacts{
		"zero value":    {},
		"unknown state": {Record: ProcessRecordNotKept + 1},
		"findings only": {Findings: []ProcessFinding{found(FindingLeaderGone, 1)}},
	} {
		facts := goodFacts()
		facts.Processes = processes
		_, err := Build(interruptedLog().events, facts, Selection{})
		var refusal *Refusal
		if err == nil || errors.As(err, &refusal) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestPlanWarnsAboutEveryFindingInAFixedOrder(t *testing.T) {
	facts := withProcesses(found(FindingIncompleteRecord, 0), found(FindingUnverifiableProcess, 8), found(FindingUnidentified, 0), found(FindingLeaderGone, 6), found(FindingLeaderGone, 4), found(FindingUnverifiableRunner, 0))
	plan := mustBuild(t, interruptedLog(), facts, Selection{})
	codes := []WarningCode{}
	for _, w := range plan.Warnings {
		codes = append(codes, w.Code)
	}
	want := []WarningCode{WarnUnverifiableRunner, WarnLeaderGone, WarnUnidentified, WarnUnverifiableProcess, WarnRecordIncomplete}
	if !slices.Equal(codes, want) || !slices.Equal(plan.Warnings[1].PIDs, []int{4, 6}) || !strings.HasSuffix(plan.Warnings[1].Text, "(pid 4, 6)") {
		t.Fatalf("warnings = %+v", plan.Warnings)
	}
	if !strings.Contains(plan.Warnings[0].Text, "lost its log may still be alive") {
		t.Fatalf("the remaining risk is not named: %s", plan.Warnings[0].Text)
	}
}

func TestPlanWarnsWhenTheRecordSaysNothing(t *testing.T) {
	for state, want := range map[ProcessRecordState]WarningCode{
		ProcessRecordAbsent:     WarnNoRecord,
		ProcessRecordUnreadable: WarnRecordUnreadable,
		ProcessRecordNotKept:    WarnRecordNotKept,
	} {
		facts := goodFacts()
		facts.Processes = ProcessFacts{Record: state}
		plan := mustBuild(t, interruptedLog(), facts, Selection{})
		if len(plan.Warnings) != 1 || plan.Warnings[0].Code != want || !strings.Contains(plan.Warnings[0].Text, "cannot be seen") || plan.Warnings[0].PIDs == nil {
			t.Fatalf("%v: warnings = %+v", state, plan.Warnings)
		}
	}
}
