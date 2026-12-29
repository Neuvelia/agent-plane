package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/gate"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F1.4c, ADR-0067: the check baseline of a loop.

const baselineHint = "a check that runs a file the change adds must test for it first"

// baselined gives node a test_command Gate that runs script in cwd, reads the
// producer's own task input, and must be red before attempt 1.
func baselined(node graph.NodeDefinition, cwd, script string) graph.NodeDefinition {
	candidate := node.Loop.Bindings[0]
	node.Inputs = map[string]graph.PortDefinition{"task": {Type: graph.ValueTypeString, Required: true}}
	node.Loop.Gate = graph.LoopGateDefinition{
		Inputs: map[string]graph.PortDefinition{"task": {Type: graph.ValueTypeString, Required: true}, "candidate": {Type: graph.ValueTypeJSON}},
		Config: graph.NodeConfig{"check_id": "tests", "kind": "test_command", "input": "task", "command": "/bin/sh", "args": []string{"-c", script}, "cwd": cwd, "side_effects": "none"},
	}
	node.Loop.Bindings = []graph.LoopBinding{{From: "node.inputs.task", To: "gate.inputs.task"}, candidate}
	node.Loop.Baseline = &graph.LoopBaseline{Require: graph.BaselineRequireRed}
	return node
}

// feedTask binds the task input of every named node to one graph input.
func feedTask(d *graph.Definition, ids ...string) *graph.Definition {
	d.Inputs = map[string]graph.InputDefinition{"task": {Type: graph.ValueTypeString, Required: true}}
	for _, id := range ids {
		d.GraphInputBindings = append(d.GraphInputBindings, graph.GraphInputBindingDefinition{From: "inputs.task", To: graph.NodeInputReference(id + ".inputs.task")})
	}
	return d
}

func agentBaseline(cwd, script string, attempts int) *graph.Definition {
	d := loopDefinition(attempts)
	d.Nodes["work"] = baselined(d.Nodes["work"], cwd, script)
	delete(d.Nodes["work"].Config, "task") // the bound input is the task
	return feedTask(d, "work")
}

func runBaselined(t *testing.T, ctx context.Context, d *graph.Definition, e runtime.Executor, options runtime.Options) run.Result {
	t.Helper()
	requirePOSIXShell(t)
	result, err := runtime.Run(ctx, d, map[string]graph.Value{"task": graph.NewStringValue("fix it")}, e, options)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// writeDone makes the Agent create cwd/done from the given attempt on.
func writeDone(t *testing.T, cwd string, from int) *loopAdapter {
	a := newLoopAdapter()
	produce := a.produce
	a.produce = func(ctx context.Context, in agent.AgentExecutionInput, n int) (agent.AgentExecutionOutput, error) {
		if n >= from {
			isoWrite(t, cwd, "done", "x\n")
		}
		return produce(ctx, in, n)
	}
	return a
}

func onlyBaseline(t *testing.T, result run.Result) events.BaselineCheckPayload {
	t.Helper()
	found := eventsOf(result, events.BaselineCheck)
	if len(found) != 1 {
		t.Fatalf("%d baseline_check events, want one; failure %+v", len(found), result.Failure)
	}
	if found[0].AttemptID != "" || found[0].NodeRunID == "" {
		t.Fatalf("baseline_check identity: %+v", found[0])
	}
	return found[0].Payload.(events.BaselineCheckPayload)
}

// requireStopped proves that node id failed as kind before any producer start.
func requireStopped(t *testing.T, result run.Result, id string, kind run.FailureKind) {
	t.Helper()
	node := nodeResult(result, id)
	if result.State != run.RunFailed || node.State != run.NodeFailed || node.Failure == nil || node.Failure.Kind != kind || len(node.Outputs) != 0 {
		t.Fatalf("run %s, node %+v, failure %+v; want %s", result.State, node, node.Failure, kind)
	}
	if n := countEvents(result, events.AttemptStarted); n != 0 {
		t.Fatalf("%d attempts started, want none", n)
	}
}

// roadmap: F1.4c-AC1
func TestGreenBaselineFailsAgentLoopWithoutStartingTheProducer(t *testing.T) {
	a := newLoopAdapter()
	result := runBaselined(t, context.Background(), agentBaseline(t.TempDir(), "echo passed", 3), compose(a), loopOptions())
	requireStopped(t, result, "work", run.FailureBaselineGreen)
	if len(a.calls) != 0 {
		t.Fatalf("producer started %d times, want 0", len(a.calls))
	}
	p := onlyBaseline(t, result)
	if p.Classification != events.BaselineGreen || *p.ExitCode != 0 || p.Reason != "check already passes before any change" || string(p.Check.Evidence[0].Stdout) != "passed\n" {
		t.Fatalf("payload = %+v", p)
	}
	if countEvents(result, events.GateCheck) != 0 || nodeResult(result, "down").State != run.NodeSkipped {
		t.Fatal("a green baseline must not count as an attempt's check or release dependents")
	}
}

// roadmap: F1.4c-AC1
func TestGreenBaselineFailsShellLoopWithoutStartingTheProducer(t *testing.T) {
	dir := t.TempDir()
	node := isolatedShell(dir, `echo x >>started`+accept, 3)
	delete(node.Config, "isolation")
	d := feedTask(&graph.Definition{ID: "shell", Edges: []graph.EdgeDefinition{}, Outputs: map[string]graph.OutputDefinition{}, Nodes: map[string]graph.NodeDefinition{"a": baselined(node, dir, "exit 0")}}, "a")
	result := runBaselined(t, context.Background(), d, shellRunner{agents: compose(newLoopAdapter())}, loopOptions())
	requireStopped(t, result, "a", run.FailureBaselineGreen)
	if _, err := os.Stat(filepath.Join(dir, "started")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the Shell producer ran: %v", err)
	}
}

// roadmap: F1.4c-AC2
func TestBrokenBaselineStopsTheLoopWithAHint(t *testing.T) {
	present := t.TempDir()
	missing := filepath.Join(present, "missing")
	for _, tc := range []struct {
		name, cwd, command, script, reason string
		exit                               int // -1: the check never started
	}{
		{"exit 127", present, "/bin/sh", "echo first >&2; echo 'sh: x: not found' >&2; exit 127", "check exited 127: sh: x: not found; " + baselineHint, 127},
		{"exit 126 without stderr", present, "/bin/sh", "exit 126", "check exited 126; " + baselineHint, 126},
		{"missing executable", present, missing, "", "check could not start: its command is missing or cannot be executed; " + baselineHint, -1},
		{"missing cwd", missing, "/bin/sh", "exit 1", "check could not start: its working directory is missing or not a directory; " + baselineHint, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newLoopAdapter()
			d := agentBaseline(tc.cwd, tc.script, 3)
			d.Nodes["work"].Loop.Gate.Config["command"] = tc.command
			result := runBaselined(t, context.Background(), d, compose(a), loopOptions())
			requireStopped(t, result, "work", run.FailureCheckBroken)
			p := onlyBaseline(t, result)
			if len(a.calls) != 0 || p.Classification != events.BaselineCheckBroken || p.Reason != tc.reason {
				t.Fatalf("producer starts %d, payload %+v", len(a.calls), p)
			}
			if shown := result.Failure.Err.Error(); shown != tc.reason {
				t.Fatalf("failure text %q, want the reason without a path or OS error", shown)
			}
			if tc.exit < 0 && (p.Check != nil || p.ExitCode != nil) || tc.exit >= 0 && (p.Check == nil || *p.ExitCode != tc.exit) {
				t.Fatalf("payload %+v, want exit %d", p, tc.exit)
			}
		})
	}
}

// roadmap: F1.4c-AC3
func TestRedBaselineLetsEveryAttemptRun(t *testing.T) {
	for _, exit := range []int{1, 2} {
		t.Run(fmt.Sprintf("exit %d", exit), func(t *testing.T) {
			dir := t.TempDir()
			a := writeDone(t, dir, 3)
			result := runBaselined(t, context.Background(), agentBaseline(dir, fmt.Sprintf("test -f done || exit %d", exit), 3), compose(a), loopOptions())
			if result.State != run.RunSucceeded || len(a.calls) != 3 {
				t.Fatalf("state %s, producer starts %d; failure %+v", result.State, len(a.calls), result.Failure)
			}
			if p := onlyBaseline(t, result); p.Classification != events.BaselineRed || *p.ExitCode != exit || p.Reason != "" {
				t.Fatalf("payload = %+v", p)
			}
			requireStarts(t, result, []events.AttemptStartedPayload{{Number: 1, MaxAttempts: 3}, {Number: 2, MaxAttempts: 3}, {Number: 3, MaxAttempts: 3}})
			if indexOfEvent(result, events.BaselineCheck, "work") > indexOfEvent(result, events.AttemptStarted, "work") {
				t.Fatal("baseline_check follows attempt 1")
			}
			if a.calls[0].Feedback != nil {
				t.Fatal("the baseline became correction feedback for attempt 1")
			}
		})
	}
}

// roadmap: F1.4c-AC3
func TestRedBaselineDoesNotExtendTheBudget(t *testing.T) {
	a := newLoopAdapter()
	result := runBaselined(t, context.Background(), agentBaseline(t.TempDir(), "exit 1", 2), compose(a), loopOptions())
	if len(a.calls) != 2 || result.Failure == nil || result.Failure.Kind != run.FailureNeedsIntervention {
		t.Fatalf("producer starts %d, failure %+v", len(a.calls), result.Failure)
	}
	onlyBaseline(t, result)
}

// roadmap: F1.4c-AC5
func TestLoopWithoutBaselineRecordsNone(t *testing.T) {
	a := newLoopAdapter()
	d := agentBaseline(t.TempDir(), "exit 0", 2)
	d.Nodes["work"].Loop.Baseline = nil
	result := runBaselined(t, context.Background(), d, compose(a), loopOptions())
	if result.State != run.RunSucceeded || len(a.calls) != 1 || countEvents(result, events.BaselineCheck) != 0 {
		t.Fatalf("state %s, producer starts %d, baseline events %d", result.State, len(a.calls), countEvents(result, events.BaselineCheck))
	}
}

func TestRedBaselineKeepsTheTierLadder(t *testing.T) {
	dir, l := t.TempDir(), newLadder()
	l.strong.produce = writeDone(t, dir, 1).produce
	d := tieredLoopDefinition(1, 2)
	d.Nodes["work"] = baselined(d.Nodes["work"], dir, "test -f done")
	delete(d.Nodes["work"].Config, "task")
	result := runBaselined(t, context.Background(), feedTask(d, "work"), l.executor, loopOptions())
	if result.State != run.RunSucceeded || len(l.cheap.calls) != 1 || len(l.strong.calls) != 1 {
		t.Fatalf("state %s, cheap %d, strong %d", result.State, len(l.cheap.calls), len(l.strong.calls))
	}
	if first := attemptStarts(result)[0]; first.Tier != 1 || first.Number != 1 {
		t.Fatalf("attempt 1 = %+v", first)
	}
	onlyBaseline(t, result)
}

// gateWith runs embedded Gates through executor, and producers as e does.
func gateWith(e composition, executor gate.Executor) composition {
	base := e
	e.hook = func(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
		if n.Type == "gate" {
			return executor.ExecuteNodeObserved(ctx, id, n, in, o)
		}
		return base.ExecuteNodeObserved(ctx, id, n, in, o)
	}
	return e
}

// A timeout or a signal is no classification (spec FR5): nothing is known about
// the check. The terminal event still says what happened.
func TestBaselineWithoutAnExitStatusLeavesACodeInTheTrace(t *testing.T) {
	for _, tc := range []struct{ name, script, code string }{
		{"signal", "kill -KILL $$", events.CodeBaselineSignal},
		{"timeout", "exec sleep 600", events.CodeBaselineTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newLoopAdapter()
			executor := gate.Executor{}
			if tc.code == events.CodeBaselineTimeout {
				executor.TestBound = 50 * time.Millisecond
			}
			result := runBaselined(t, context.Background(), agentBaseline(t.TempDir(), tc.script, 3), gateWith(compose(a), executor), loopOptions())
			requireStopped(t, result, "work", run.FailureExecutor)
			if len(a.calls) != 0 || countEvents(result, events.BaselineCheck) != 0 {
				t.Fatalf("producer starts %d, baseline events %d", len(a.calls), countEvents(result, events.BaselineCheck))
			}
			finished := result.Events[indexOfEvent(result, events.NodeFinished, "work")].Payload.(events.NodeFinishedPayload)
			if !slices.Equal(finished.DiagnosticCodes, []string{tc.code}) {
				t.Fatalf("codes = %v, want %s", finished.DiagnosticCodes, tc.code)
			}
		})
	}
}

// The run deadline is not the check's own limit: the node is cancelled.
func TestRunDeadlineDuringTheBaselineCancelsTheNode(t *testing.T) {
	a := newLoopAdapter()
	d := agentBaseline(t.TempDir(), "exec sleep 600", 3)
	seconds := 1
	d.Limits = &graph.LimitsDefinition{RunTimeoutSeconds: &seconds}
	options := loopOptions()
	options.TimeLimits = runtime.TimeLimits{SecondUnit: 50 * time.Millisecond}
	result := runBaselined(t, context.Background(), d, compose(a), options)
	requireCancelledBaseline(t, result, a)
	if finished := eventsOf(result, events.RunFinished)[0].Payload.(events.RunFinishedPayload); finished.Reason != "run_timeout" {
		t.Fatalf("run reason = %q, want run_timeout", finished.Reason)
	}
}

func requireCancelledBaseline(t *testing.T, result run.Result, a *loopAdapter) {
	t.Helper()
	if node := nodeResult(result, "work"); result.State != run.RunCancelled || node.State != run.NodeCancelled || node.Failure != nil {
		t.Fatalf("run %s, node %+v", result.State, node)
	}
	if len(a.calls) != 0 || countEvents(result, events.BaselineCheck)+countEvents(result, events.AttemptStarted) != 0 {
		t.Fatal("a cancelled baseline started the producer or recorded a classification or an attempt")
	}
}

// A check that ignores TERM and INT is killed; it cannot outlive the run.
func TestCancellationKillsABaselineThatTrapsSignals(t *testing.T) {
	testenv.RequireExecutable(t, "/usr/bin/mkfifo")
	started := filepath.Join(t.TempDir(), "started")
	if out, err := exec.Command("/usr/bin/mkfifo", started).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v %s", err, out)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pid := make(chan string, 1)
	go func() {
		line, _ := os.ReadFile(started) // blocks until the check wrote its PID after the trap
		pid <- strings.TrimSpace(string(line))
		cancel()
	}()
	a := newLoopAdapter()
	script := fmt.Sprintf("trap '' TERM INT; echo $$ >'%s'; while :; do sleep 600; done", started)
	executor := gate.Executor{Termination: proctree.Policy{Grace: 50 * time.Millisecond}}
	result := runBaselined(t, ctx, agentBaseline(t.TempDir(), script, 3), gateWith(compose(a), executor), loopOptions())
	requireCancelledBaseline(t, result, a)
	leader := <-pid
	if err := exec.Command("/bin/sh", "-c", `kill -0 "$1"`, "sh", leader).Run(); leader == "" || err == nil {
		t.Fatalf("check process %q is still alive after the run", leader)
	}
}

func TestCancellationDuringTheBaselineCancelsTheNode(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := newLoopAdapter()
	e := compose(a)
	e.hook = func(ctx context.Context, _ string, n graph.NodeDefinition, _ map[string]graph.Value, _ runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
		if n.Type != "gate" {
			t.Errorf("%s ran, want only the baseline Gate", n.Type)
		}
		cancel()
		<-ctx.Done()
		return nil, nil, ctx.Err()
	}
	result := runBaselined(t, ctx, agentBaseline(t.TempDir(), "exit 1", 3), e, loopOptions())
	requireCancelledBaseline(t, result, a)
}

// roadmap: F1.4c-AC6
func TestBaselineEvidenceAndReasonAreBoundedAndRedacted(t *testing.T) {
	options := loopOptions()
	options.LogRedactions = []string{"CANARY"}
	long := `i=0; while [ $i -lt 400 ]; do printf 'xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx'; i=$((i+1)); done; `
	for name, script := range map[string]string{
		"secret in the last stderr line": `printf 'tool CANARY\033[31m missing\n' >&2; exit 127`,
		"oversized streams":              long + `( ` + long + ` ) >&2; echo CANARY >&2; exit 127`,
	} {
		t.Run(name, func(t *testing.T) {
			result := runBaselined(t, context.Background(), agentBaseline(t.TempDir(), script, 3), compose(newLoopAdapter()), options)
			p := onlyBaseline(t, result)
			evidence := p.Check.Evidence[0]
			if len(evidence.Stdout) > events.MaxGateStream || len(evidence.Stderr) > events.MaxGateStream || len(p.Reason) > events.MaxBaselineReason {
				t.Fatalf("unbounded: stdout %d, stderr %d, reason %d", len(evidence.Stdout), len(evidence.Stderr), len(p.Reason))
			}
			shown := p.Reason + p.Check.Reason + string(evidence.Stderr) + result.Failure.Err.Error()
			if strings.Contains(shown, "CANARY") || strings.ContainsRune(p.Reason, 0x1b) || !strings.Contains(p.Reason, baselineHint) {
				t.Fatalf("reason %q, stderr %q", p.Reason, evidence.Stderr)
			}
		})
	}
}

// A sibling that is accepted in a later round is neither rerun nor lost when
// another node's baseline stops it.
func TestBaselineStopLeavesAnAcceptedSiblingAlone(t *testing.T) {
	dir := t.TempDir()
	sibling := isolatedShell(dir, `echo x >>runs`+accept, 1)
	delete(sibling.Config, "isolation")
	stopped := isolatedShell(dir, `echo x >>stopped`+accept, 1)
	delete(stopped.Config, "isolation")
	d := feedTask(&graph.Definition{ID: "siblings", Edges: []graph.EdgeDefinition{}, Outputs: map[string]graph.OutputDefinition{}, Nodes: map[string]graph.NodeDefinition{"a": sibling, "b": baselined(stopped, dir, "exit 0")}}, "b")
	options := loopOptions()
	options.MaxConcurrency = 2
	result := runBaselined(t, context.Background(), d, shellRunner{agents: compose(newLoopAdapter())}, options)
	if node := nodeResult(result, "a"); node.State != run.NodeSucceeded || isoRead(t, dir, "runs") != "x\n" {
		t.Fatalf("sibling = %+v", node)
	}
	if node := nodeResult(result, "b"); node.Failure == nil || node.Failure.Kind != run.FailureBaselineGreen {
		t.Fatalf("stopped = %+v", node)
	}
}

// The baseline is a round of its own: a sibling's failure in that round ends the
// node before attempt 1, as it ends a retry.
func TestSiblingFailureInTheBaselineRoundPreventsAttemptOne(t *testing.T) {
	nodes := map[string]graph.NodeDefinition{}
	for id, script := range map[string]string{"a": "exit 0", "b": "exit 1"} {
		node := isolatedShell(t.TempDir(), "true"+accept, 1)
		delete(node.Config, "isolation")
		nodes[id] = baselined(node, t.TempDir(), script)
	}
	d := feedTask(&graph.Definition{ID: "round", Edges: []graph.EdgeDefinition{}, Outputs: map[string]graph.OutputDefinition{}, Nodes: nodes}, "a", "b")
	options := loopOptions()
	options.MaxConcurrency = 2
	result := runBaselined(t, context.Background(), d, shellRunner{agents: compose(newLoopAdapter())}, options)
	requireStopped(t, result, "a", run.FailureBaselineGreen)
	if node := nodeResult(result, "b"); node.State != run.NodeCancelled || countEvents(result, events.BaselineCheck) != 2 {
		t.Fatalf("b = %+v", node)
	}
}

func TestBaselineOpensOneSecretScanWindowForTheNodeRun(t *testing.T) {
	for script, wantAttempts := range map[string]int{"exit 1": 1, "exit 0": 0} {
		t.Run(script, func(t *testing.T) {
			d := singleGrantedShell()
			for id, node := range d.Nodes {
				loop := isolatedShell(t.TempDir(), "true"+accept, 1)
				loop.Config["secret_env"] = node.Config["secret_env"]
				delete(loop.Config, "isolation")
				d.Nodes[id] = baselined(loop, t.TempDir(), script)
				feedTask(d, id)
			}
			var sink []events.Event
			scanner := &fakeScanner{}
			options := deliveryOptions(tokenResolver{}, &sink)
			options.WorkspaceScanner = scanner
			result := runBaselined(t, context.Background(), d, shellRunner{agents: compose(newLoopAdapter())}, options)
			if begins, scans := scanner.counts(); begins != 1 || scans != 1 || countEvents(result, events.AttemptStarted) != wantAttempts {
				t.Fatalf("begins %d, scans %d, attempts %d, failure %+v", begins, scans, countEvents(result, events.AttemptStarted), result.Failure)
			}
		})
	}
}

// A workspace check that blocks the node wins over the baseline's own reason, as
// it does for an attempt (F3.9 requirement 16).
func TestSecretFoundAfterABaselineThatStopsBlocksTheNode(t *testing.T) {
	for _, script := range []string{"exit 0", "exit 127"} {
		t.Run(script, func(t *testing.T) {
			d := workspaceGraph(t, "{mode: enforce, defaults: {network: on}}", grantedNode("a"))
			loop := isolatedShell(t.TempDir(), "true"+accept, 1)
			loop.Config["secret_env"] = d.Nodes["a"].Config["secret_env"]
			delete(loop.Config, "isolation")
			d.Nodes["a"] = baselined(loop, t.TempDir(), script)
			var sink []events.Event
			options := deliveryOptions(tokenResolver{}, &sink)
			options.WorkspaceScanner = &fakeScanner{report: leakReport("leak.txt")}
			options.Policy = runtime.PolicyOptions{Prober: fakeFacts{permissions.Facts{GitEvidence: true}}, WorkTrees: everyWorkTree{}, Paths: absoluteRoots{}}
			result := runBaselined(t, context.Background(), feedTask(d, "a"), shellRunner{agents: compose(newLoopAdapter())}, options)
			requireBlocked(t, result, sink, "a", events.PolicyPermissionSecrets, events.PolicyReasonSecretInWorkspace)
			if checks, attempts := countEvents(result, events.BaselineCheck), countEvents(result, events.AttemptStarted); checks != 1 || attempts != 0 {
				t.Fatalf("baseline_check %d, attempts %d", checks, attempts)
			}
		})
	}
}
