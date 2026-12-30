package runtime_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/gate"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F3.9f, ADR-0068: a test_command Gate with confinement: required, seen from the
// runtime. The mechanism is a stand-in; the real one is proven in cmd/tarmind.

// confining is a runner that states that it confines checks.
type confining struct {
	composition
	missing   error
	localhost bool
	root      string // the resolved directory it answers with
	startErr  error  // a start of a check fails with it
	failFrom  int    // the first start that does, counted from 1; zero is every
	asked     []string
	asks      []runtime.CheckAsk
	roots     []string // of each start
	limits    []gate.Limits
}

func (c *confining) PreflightCheckConfinement(_ context.Context, ask runtime.CheckAsk) (runtime.CheckConfinement, error) {
	c.asked, c.asks = append(c.asked, ask.Cwd), append(c.asks, ask)
	root := c.root
	if root == "" {
		root = ask.Cwd
	}
	return runtime.CheckConfinement{Root: root, Localhost: c.localhost}, c.missing
}

func (c *confining) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	if n.Type == "gate" {
		return gate.Executor{Confiner: c}.ExecuteNodeObserved(ctx, id, n, in, o)
	}
	return c.composition.ExecuteNodeObserved(ctx, id, n, in, o)
}

func (c *confining) Confine(_ context.Context, _ *exec.Cmd, limits gate.Limits) (gate.ConfinedStart, error) {
	c.roots, c.limits = append(c.roots, limits.Cwd), append(c.limits, limits)
	if len(c.limits) < c.failFrom {
		return unrestricted{}, nil
	}
	return unrestricted{}, c.startErr
}

// unrestricted is a start that says the command ran confined.
type unrestricted struct{}

func (unrestricted) Await() (bool, error) { return true, nil }
func (unrestricted) Localhost() bool      { return true }
func (unrestricted) Close() error         { return nil }

func confinedCheck(d *graph.Definition, node string) *graph.Definition {
	d.Nodes[node].Loop.Gate.Config["confinement"] = graph.ConfinementRequired
	return d
}

func confinedAgent(t *testing.T, a *loopAdapter) (*graph.Definition, *confining, string) {
	t.Helper()
	requirePOSIXShell(t)
	cwd := t.TempDir()
	d := confinedCheck(agentBaseline(cwd, "test -f done", 3), "work")
	d.Nodes["work"].Loop.Baseline = nil
	return d, &confining{composition: compose(a), localhost: true}, cwd
}

func runConfined(d *graph.Definition, e runtime.Executor, options runtime.Options) (run.Result, error) {
	return runtime.Run(context.Background(), d, map[string]graph.Value{"task": graph.NewStringValue("fix it")}, e, options)
}

// noEvents makes options fail the test when anything of a run is stored.
func noEvents(t *testing.T) runtime.Options {
	t.Helper()
	options := loopOptions()
	options.Persist = func(e events.Event) error {
		t.Errorf("event %s was written", e.Type)
		return nil
	}
	return options
}

func requireUnavailable(t *testing.T, err error, wants ...string) {
	t.Helper()
	var preflight *run.PreflightError
	if !errors.As(err, &preflight) || len(preflight.Diagnostics.Diagnostics) != 1 {
		t.Fatalf("err = %v, want one preflight diagnostic", err)
	}
	d := preflight.Diagnostics.Diagnostics[0]
	if d.Code != "E_CONFINEMENT_UNAVAILABLE" || d.Location.NodeID != "work" || d.Location.Path != "nodes.work.loop.gate.config.confinement" || d.Suggestion == "" {
		t.Fatalf("diagnostic = %+v", d)
	}
	for _, want := range wants {
		if !strings.Contains(d.Message, want) {
			t.Errorf("message %q lacks %q", d.Message, want)
		}
	}
}

// roadmap: F3.9f-AC4
func TestCheckThatCannotBeHeldStopsTheRunBeforeItStarts(t *testing.T) {
	a := newLoopAdapter()
	d, executor, _ := confinedAgent(t, a)
	executor.missing = errors.New("writes cannot be limited: no Landlock")
	_, err := runConfined(d, executor, noEvents(t))
	requireUnavailable(t, err, `node "work"`, "no Landlock")
	if len(a.calls) != 0 || len(executor.roots) != 0 {
		t.Fatalf("producer started %d times, check %d", len(a.calls), len(executor.roots))
	}
}

// roadmap: F3.9f-AC4
func TestRunnerThatDoesNotConfineChecksStopsTheRun(t *testing.T) {
	a := newLoopAdapter()
	d, _, _ := confinedAgent(t, a)
	_, err := runConfined(d, compose(a), noEvents(t))
	requireUnavailable(t, err, "this runner cannot confine a check")
}

// roadmap: F3.9f-AC6
func TestGraphWithoutConfinementIsNotProbed(t *testing.T) {
	for name, value := range map[string]any{"absent": nil, "none": graph.ConfinementNone} {
		d, executor, cwd := confinedAgent(t, writeDone(t, t.TempDir(), 1))
		delete(d.Nodes["work"].Loop.Gate.Config, "confinement")
		if value != nil {
			d.Nodes["work"].Loop.Gate.Config["confinement"] = value
		}
		executor.composition = compose(writeDone(t, cwd, 1))
		executor.missing = errors.New("probed")
		result, err := runConfined(d, executor, loopOptions())
		if err != nil || result.State != run.RunSucceeded || len(executor.asked) != 0 || len(executor.roots) != 0 {
			t.Errorf("%s: err %v, state %s, probed %v, confined %v", name, err, result.State, executor.asked, executor.roots)
		}
	}
}

// Every attempt is held in the directory preflight resolved.
func TestEveryAttemptStartsInTheResolvedDirectory(t *testing.T) {
	d, executor, cwd := confinedAgent(t, newLoopAdapter())
	executor.composition = compose(writeDone(t, cwd, 2))
	executor.root = "/resolved"
	result, err := runConfined(d, executor, loopOptions())
	if err != nil || result.State != run.RunSucceeded {
		t.Fatalf("err %v, %+v", err, result.Failure)
	}
	if !slices.Equal(executor.asked, []string{cwd}) || !slices.Equal(executor.roots, []string{"/resolved", "/resolved"}) {
		t.Fatalf("asked %v, started in %v", executor.asked, executor.roots)
	}
}

// roadmap: F3.9f-AC9
func TestMissingLocalhostWarnsBeforeTheRunStarts(t *testing.T) {
	d, executor, cwd := confinedAgent(t, newLoopAdapter())
	executor.composition = compose(writeDone(t, cwd, 1))
	executor.localhost = false
	options := loopOptions()
	stored, atWarning := 0, -1
	var warnings []graph.Diagnostic
	options.Persist = func(events.Event) error { stored++; return nil }
	options.PreflightWarnings = func(w []graph.Diagnostic) error { atWarning, warnings = stored, w; return nil }
	result, err := runConfined(d, executor, options)
	if err != nil || result.State != run.RunSucceeded {
		t.Fatalf("err %v, %+v", err, result.Failure)
	}
	if atWarning != 0 || len(warnings) != 1 || warnings[0].Severity != graph.SeverityWarning || !strings.Contains(warnings[0].Message, "localhost: unavailable") {
		t.Fatalf("after %d events: %+v", atWarning, warnings)
	}
	options = noEvents(t)
	options.PreflightWarnings = func([]graph.Diagnostic) error { return errors.New("closed") }
	if _, err := runConfined(d, executor, options); err == nil || !strings.Contains(err.Error(), "show preflight warnings") {
		t.Fatalf("err = %v", err)
	}
}

// requireUnconfinedNode proves that the node failed with the fixed code, once.
func requireUnconfinedNode(t *testing.T, result run.Result) {
	t.Helper()
	node := nodeResult(result, "work")
	if result.State != run.RunFailed || node.Failure == nil || node.Failure.Kind != run.FailureExecutor {
		t.Fatalf("run %s, failure %+v", result.State, node.Failure)
	}
	codes := []string{}
	for _, e := range eventsOf(result, events.NodeFinished) {
		if p := e.Payload.(events.NodeFinishedPayload); e.NodeID == "work" {
			codes = p.DiagnosticCodes
		}
	}
	if !slices.Equal(codes, []string{runtime.CodeConfinementFailed}) {
		t.Fatalf("codes = %v", codes)
	}
	if countEvents(result, events.GateCheck) != 0 || countEvents(result, events.BaselineCheck) != 0 {
		t.Fatal("a check that did not run has no result")
	}
}

// roadmap: F3.9f-AC8
func TestUnconfinedStartEndsTheNodeWithoutASecondAttempt(t *testing.T) {
	a := newLoopAdapter()
	d, executor, _ := confinedAgent(t, a)
	executor.startErr = errors.New("the helper refused")
	result, err := runConfined(d, executor, loopOptions())
	if err != nil {
		t.Fatal(err)
	}
	requireUnconfinedNode(t, result)
	if len(a.calls) != 1 {
		t.Fatalf("%d attempts, want one", len(a.calls))
	}
}

// roadmap: F3.9f-AC8, F3.9f-AC10
func TestUnconfinedBaselineIsNoBrokenCheck(t *testing.T) {
	a := newLoopAdapter()
	cwd := t.TempDir()
	d, executor, _ := confinedAgent(t, a)
	d.Nodes["work"] = confinedCheck(agentBaseline(cwd, "exit 1", 3), "work").Nodes["work"]
	executor.startErr = errors.New("the helper refused")
	result, err := runConfined(d, executor, loopOptions())
	if err != nil {
		t.Fatal(err)
	}
	requireUnconfinedNode(t, result)
	if len(a.calls) != 0 {
		t.Fatalf("producer started %d times", len(a.calls))
	}
}

// The baseline is held in the directory of the check, the golden proof in its
// own worktree and never in the source.
//
// roadmap: F3.9f-AC10
func TestBaselineAndGoldenProofAreConfinedEachInItsDirectory(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	src, manager := isoRepo(t), newGitWorkspaces(t)
	d := confinedCheck(goldenAgent(src, "test -f done", goldenPatch(t, goldenDone)), "work")
	executor := &confining{composition: compose(writeDone(t, src, 1)), localhost: true}
	result, err := runConfined(d, executor, goldenOptions(manager))
	if err != nil || result.State != run.RunSucceeded {
		t.Fatalf("err %v, %+v", err, result.Failure)
	}
	if len(executor.roots) != 3 || executor.roots[0] != src || executor.roots[2] != src || !strings.HasPrefix(executor.roots[1], manager.root+string(os.PathSeparator)) {
		t.Fatalf("baseline, golden proof and attempt started in %v", executor.roots)
	}
}

// cancelling is a runner whose run is cancelled while preflight asks.
type cancelling struct {
	*confining
	cancel context.CancelFunc
}

func (c cancelling) PreflightCheckConfinement(context.Context, runtime.CheckAsk) (runtime.CheckConfinement, error) {
	c.cancel()
	return runtime.CheckConfinement{}, errors.New("the probe was ended")
}

// A cancel during the probe is the run's cancel, not a machine that cannot hold
// the check.
func TestCancelDuringTheProbeIsNoUnavailableProfile(t *testing.T) {
	a := newLoopAdapter()
	d, executor, _ := confinedAgent(t, a)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result, err := runtime.Run(ctx, d, map[string]graph.Value{"task": graph.NewStringValue("fix it")}, cancelling{executor, cancel}, loopOptions())
	if err != nil || result.State != run.RunCancelled || len(a.calls) != 0 {
		t.Fatalf("err %v, state %s, %d attempts", err, result.State, len(a.calls))
	}
}
