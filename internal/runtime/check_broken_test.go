package runtime_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// F1.4b, ADR-0042 amendment 2026-12-30: exit 126 or 127 of a test_command
// check inside the loop is check_broken, not a correctable red verdict.

// checked gives node the test_command Gate of baselined, without a baseline.
func checked(node graph.NodeDefinition, cwd, script string) graph.NodeDefinition {
	node = baselined(node, cwd, script)
	node.Loop.Baseline = nil
	return node
}

func agentChecked(cwd, script string, attempts int) *graph.Definition {
	d := agentBaseline(cwd, script, attempts)
	d.Nodes["work"].Loop.Baseline = nil
	return d
}

// requireBroken proves that node id ended as check_broken after the attempts
// outcomes, with the red Check Result of the last one still in the trace.
func requireBroken(t *testing.T, result run.Result, id string, exit int, outcomes ...string) {
	t.Helper()
	node := nodeResult(result, id)
	if result.State != run.RunFailed || node.State != run.NodeFailed || node.Failure == nil || node.Failure.Kind != run.FailureCheckBroken || len(node.Outputs) != 0 {
		t.Fatalf("run %s, node %+v, failure %+v; want check_broken", result.State, node, node.Failure)
	}
	var got []string
	for _, e := range eventsOf(result, events.AttemptFinished) {
		if p := e.Payload.(events.AttemptFinishedPayload); e.NodeID == id {
			got = append(got, p.Outcome)
			if p.CheckID != "tests" {
				t.Fatalf("attempt_finished without its check: %+v", p)
			}
		}
	}
	if fmt.Sprint(got) != fmt.Sprint(outcomes) || countAttemptsOf(result, id) != len(outcomes) {
		t.Fatalf("attempt outcomes = %v, want %v", got, outcomes)
	}
	var last events.GateCheckPayload
	for _, e := range eventsOf(result, events.GateCheck) {
		if e.NodeID == id {
			last = e.Payload.(events.GateCheckPayload)
		}
	}
	if last.Verdict != events.CheckRed || len(last.Evidence) != 1 || *last.Evidence[0].ExitCode != exit {
		t.Fatalf("last check = %+v, want red exit %d", last, exit)
	}
	finished := result.Events[indexOfEvent(result, events.NodeFinished, id)].Payload.(events.NodeFinishedPayload)
	if finished.FailureKind != "check_broken" {
		t.Fatalf("node_finished = %+v", finished)
	}
}

func countAttemptsOf(result run.Result, id string) int {
	n := 0
	for _, e := range eventsOf(result, events.AttemptStarted) {
		if e.NodeID == id {
			n++
		}
	}
	return n
}

// roadmap: F1.4b-AC10
func TestCheckThatCannotRunEndsTheAgentLoopAtOnce(t *testing.T) {
	for _, tc := range []struct {
		script, reason string
		exit           int
	}{
		{"echo 'sh: x: not found' >&2; exit 127", "check exited 127: sh: x: not found; " + baselineHint, 127},
		{"exit 126", "check exited 126; " + baselineHint, 126},
	} {
		t.Run(fmt.Sprint(tc.exit), func(t *testing.T) {
			a := newLoopAdapter()
			result := runBaselined(t, context.Background(), agentChecked(t.TempDir(), tc.script, 3), compose(a), loopOptions())
			requireBroken(t, result, "work", tc.exit, "execution_error")
			if len(a.calls) != 1 || nodeResult(result, "down").State != run.NodeSkipped {
				t.Fatalf("producer starts %d, dependent %s", len(a.calls), nodeResult(result, "down").State)
			}
			if shown := result.Failure.Err.Error(); shown != tc.reason {
				t.Fatalf("failure text %q, want %q", shown, tc.reason)
			}
		})
	}
}

// roadmap: F1.4b-AC10
func TestCheckThatBreaksOnALaterAttemptEndsTheLoopThere(t *testing.T) {
	dir := t.TempDir()
	// Attempt 1 is red with exit 1 and corrected; attempt 2 breaks the check.
	script := "if test -f seen; then exit 127; fi; : >seen; exit 1"
	a := newLoopAdapter()
	result := runBaselined(t, context.Background(), agentChecked(dir, script, 3), compose(a), loopOptions())
	requireBroken(t, result, "work", 127, "rejected", "execution_error")
	if len(a.calls) != 2 || a.calls[1].Feedback == nil {
		t.Fatalf("producer starts %d; attempt 2 needs the feedback of the exit 1", len(a.calls))
	}
}

// A broken check on the last attempt of the budget is still check_broken.
// roadmap: F1.4b-AC10
func TestCheckThatCannotRunWinsOverAnExhaustedBudget(t *testing.T) {
	a := newLoopAdapter()
	result := runBaselined(t, context.Background(), agentChecked(t.TempDir(), "exit 127", 1), compose(a), loopOptions())
	requireBroken(t, result, "work", 127, "execution_error")
}

// roadmap: F1.4b-AC10
func TestExitOneStaysRedAndCorrectable(t *testing.T) {
	for _, exit := range []int{1, 2, 125, 128} {
		t.Run(fmt.Sprint(exit), func(t *testing.T) {
			a := newLoopAdapter()
			result := runBaselined(t, context.Background(), agentChecked(t.TempDir(), fmt.Sprintf("exit %d", exit), 2), compose(a), loopOptions())
			if len(a.calls) != 2 || result.Failure == nil || result.Failure.Kind != run.FailureNeedsIntervention {
				t.Fatalf("producer starts %d, failure %+v", len(a.calls), result.Failure)
			}
		})
	}
}

// roadmap: F1.4b-AC10
func TestCheckThatCannotRunEndsTheShellLoopAtOnce(t *testing.T) {
	dir := t.TempDir()
	node := isolatedShell(dir, `echo x >>started`+accept, 3)
	delete(node.Config, "isolation")
	d := feedTask(&graph.Definition{ID: "shell", Edges: []graph.EdgeDefinition{}, Outputs: map[string]graph.OutputDefinition{}, Nodes: map[string]graph.NodeDefinition{"a": checked(node, dir, "exit 127")}}, "a")
	result := runBaselined(t, context.Background(), d, shellRunner{agents: compose(newLoopAdapter())}, loopOptions())
	requireBroken(t, result, "a", 127, "execution_error")
	if started, err := os.ReadFile(filepath.Join(dir, "started")); err != nil || string(started) != "x\n" {
		t.Fatalf("the Shell producer ran %q (%v), want once", started, err)
	}
}

// roadmap: F1.4b-AC10
func TestCheckThatCannotRunDoesNotEscalateTheTier(t *testing.T) {
	l := newLadder()
	d := tieredLoopDefinition(2, 2)
	dir := t.TempDir()
	d.Nodes["work"] = checked(d.Nodes["work"], dir, "exit 127")
	delete(d.Nodes["work"].Config, "task")
	result := runBaselined(t, context.Background(), feedTask(d, "work"), l.executor, loopOptions())
	requireBroken(t, result, "work", 127, "execution_error")
	if len(l.cheap.calls) != 1 || len(l.strong.calls) != 0 {
		t.Fatalf("cheap %d, strong %d; want one cheap attempt only", len(l.cheap.calls), len(l.strong.calls))
	}
}

// The accepted sibling keeps its result and nothing of the broken node is
// integrated.
// roadmap: F1.4b-AC10
func TestIsolatedCheckThatCannotRunIntegratesOnlyTheSibling(t *testing.T) {
	src := isoRepo(t)
	before := sourceFingerprint(t, src)
	broken := checked(isolatedShell(src, "echo x >broken.txt"+accept, 3), src, "exit 127")
	fine := checked(isolatedShell(src, "echo y >fine.txt"+accept, 3), src, "exit 0")
	d := feedTask(shellUnits(map[string]graph.NodeDefinition{"a": broken, "b": fine}), "a", "b")
	result := runIsolatedBaseline(t, d)
	requireBroken(t, result, "a", 127, "execution_error")
	if state := nodeResult(result, "b").State; state != run.NodeSucceeded || countAttemptsOf(result, "b") != 1 {
		t.Fatalf("sibling %s, attempts %d", state, countAttemptsOf(result, "b"))
	}
	iso := result.Isolation
	if iso == nil || len(iso.Units) != 1 || iso.Units[0].NodeID != "b" || !iso.Units[0].Integrated {
		t.Fatalf("isolation = %+v", iso)
	}
	if changed := isoGit(t, src, "diff", "--name-only", iso.BaseSHA, iso.IntegratedRef); changed != "fine.txt" {
		t.Fatalf("integrated changes: %q", changed)
	}
	if after := sourceFingerprint(t, src); after != before {
		t.Fatalf("the source checkout changed:\n%s\n---\n%s", before, after)
	}
}
