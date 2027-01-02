package runtime_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/hostprobe"
	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/gate"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F3.9f T4: a Shell node's enforced paths.write and network: off also hold its
// loop's test_command Gate, seen from the runtime. The mechanism is a stand-in;
// the real one is proven in cmd/tarmind.

// held runs Shell producers as launchRunner does and gives the Gate the
// stand-in confiner.
type held struct {
	launchRunner
	*confining
}

func (h held) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	if n.Type == "gate" {
		return gate.Executor{Confiner: h.confining, Launcher: testGateLauncher{}}.ExecuteNodeObserved(ctx, id, n, in, o)
	}
	return h.launchRunner.ExecuteNodeObserved(ctx, id, n, in, o)
}

func (h held) ExecuteNode(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value) (map[string]graph.Value, error) {
	values, _, err := h.ExecuteNodeObserved(ctx, id, n, in, runtime.ExecutionObservation{})
	return values, err
}

func (h held) ValidateNodeConfig(id string, n graph.NodeDefinition) error {
	return h.launchRunner.ValidateNodeConfig(id, n)
}

func (held) PreflightNode(context.Context, string, graph.NodeDefinition) error { return nil }

type machineFacts permissions.Facts

func (f machineFacts) Probe(context.Context) (permissions.Facts, error) {
	return permissions.Facts(f), nil
}

var capableMachine = machineFacts{Landlock: true, UserNamespaces: true}

var builtHolding = permissions.Mechanisms{ShellLauncherChecks: true, ShellWriteConfinement: true, ShellNetworkIsolation: true, ShellCheckConfinement: true}

func holdingOptions(mode graph.PolicyMode, sink *[]events.Event) runtime.Options {
	options := launchOptions(mode, sink)
	options.Policy.Prober, options.Policy.Mechanisms, options.Policy.Paths = capableMachine, builtHolding, hostprobe.Roots{}
	return options
}

// heldLoop is a Shell loop in a directory of its own, under policy, whose check
// appends one line to marker.
func heldLoop(t *testing.T, policy map[string]any) (d *graph.Definition, cwd, marker string) {
	t.Helper()
	requirePOSIXShell(t)
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	marker = filepath.Join(cwd, "checked")
	node := gateLoopNode("shell", marker, policy)
	node.Config["args"] = []string{"-c", "echo done"}
	node.Config["cwd"] = cwd
	return launchGraph(map[string]graph.NodeDefinition{"work": node}), cwd, marker
}

var bothHeld = map[string]any{"paths": map[string]any{"write": []string{"out/**"}}, "network": "off"}

func runHeld(t *testing.T, d *graph.Definition, c *confining, mode graph.PolicyMode) (run.Result, []events.Event, error) {
	t.Helper()
	var sink []events.Event
	result, err := runtime.Run(context.Background(), d, nil, held{confining: c}, holdingOptions(mode, &sink))
	return result, sink, err
}

// roadmap: F3.9f-AC7
func TestEnforcedPolicyHoldsTheCheckAndAuditHoldsNothing(t *testing.T) {
	d, cwd, marker := heldLoop(t, bothHeld)
	c := &confining{localhost: true}
	result, _, err := runHeld(t, d, c, graph.PolicyModeEnforce)
	if err != nil || result.State != run.RunSucceeded {
		t.Fatalf("err %v, %+v", err, result.Failure)
	}
	want := gate.Limits{Cwd: cwd, NoNetwork: true, Writes: &gate.WriteLimit{Root: cwd, Directories: []string{"out"}}}
	if len(c.limits) != 1 || c.limits[0].Cwd != want.Cwd || !c.limits[0].NoNetwork || c.limits[0].Credentials ||
		c.limits[0].Writes.Root != cwd || !slices.Equal(c.limits[0].Writes.Directories, []string{"out"}) {
		t.Fatalf("limits %+v, want %+v", c.limits, want)
	}
	if !slices.Equal(c.asks, []runtime.CheckAsk{{Cwd: cwd, NoNetwork: true}}) || starts(t, marker) != 1 {
		t.Fatalf("asked %+v, checked %d times", c.asks, starts(t, marker))
	}
	c = &confining{startErr: errors.New("asked")}
	result, _, err = runHeld(t, d, c, graph.PolicyModeAudit)
	if err != nil || result.State != run.RunSucceeded || len(c.asks) != 0 || len(c.limits) != 0 {
		t.Fatalf("audit: err %v, %+v, asked %v, confined %v", err, result.Failure, c.asks, c.limits)
	}
}

// requireRefusedStart proves that the check's start was refused: one violation of
// permission, policy_blocked, no verdict of the check and no second attempt.
func requireRefusedStart(t *testing.T, result run.Result, sink []events.Event, permission string) {
	t.Helper()
	node := nodeResult(result, "work")
	if node.Failure == nil || node.Failure.Kind != run.FailurePolicyBlocked {
		t.Fatalf("failure %+v, want policy_blocked", node.Failure)
	}
	violations := nodeEvents(sink, "work", events.PolicyViolation)
	if len(violations) != 1 {
		t.Fatalf("violations %+v", violations)
	}
	got := violations[0].Payload.(events.PolicyViolationPayload)
	if got.Permission != permission || got.Reason != events.PolicyReasonEnforcementUnavailable || got.Outcome != events.PolicyOutcomeBlocked {
		t.Fatalf("violation %+v", got)
	}
	checks := nodeEvents(sink, "work", events.GateCheck)
	if len(checks) != 1 || checks[0].Payload.(events.GateCheckPayload).CheckID != "execution_policy" {
		t.Fatalf("checks %+v, want the policy's alone", checks)
	}
	if len(nodeEvents(sink, "work", events.AttemptStarted)) > 1 {
		t.Fatal("a refused start is not retried")
	}
}

// roadmap: F3.9f-AC8
func TestCheckThatCannotBeHeldToThePolicyBlocksTheNode(t *testing.T) {
	for name, required := range map[string]bool{"policy": false, "policy and required": true} {
		t.Run(name, func(t *testing.T) {
			d, _, marker := heldLoop(t, bothHeld)
			if required {
				confinedCheck(d, "work")
			}
			result, sink, err := runHeld(t, d, &confining{startErr: errors.New("the helper refused")}, graph.PolicyModeEnforce)
			if err != nil {
				t.Fatal(err)
			}
			requireRefusedStart(t, result, sink, events.PolicyPermissionPathsWrite)
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("the check ran")
			}
		})
	}
}

// roadmap: F3.9f-AC8, F3.9f-AC10
func TestBaselineThatCannotBeHeldToThePolicyBlocksBeforeTheProducer(t *testing.T) {
	d, cwd, _ := heldLoop(t, map[string]any{"network": "off"})
	node := d.Nodes["work"]
	node.Config["args"] = []string{"-c", "touch produced"}
	node.Inputs = map[string]graph.PortDefinition{"task": {Type: graph.ValueTypeString, Required: true}}
	node.Loop.Gate.Inputs = map[string]graph.PortDefinition{"task": {Type: graph.ValueTypeString, Required: true}, "candidate": {Type: graph.ValueTypeString}}
	node.Loop.Gate.Config["input"] = "task"
	node.Loop.Bindings = []graph.LoopBinding{{From: "node.inputs.task", To: "gate.inputs.task"}, {From: "candidate.outputs.stdout", To: "gate.inputs.candidate"}}
	node.Loop.Baseline = &graph.LoopBaseline{Require: "red"}
	d.Nodes["work"] = node
	d = feedTask(d, "work")
	var sink []events.Event
	result, err := runtime.Run(context.Background(), d, map[string]graph.Value{"task": graph.NewStringValue("x")},
		held{confining: &confining{startErr: errors.New("the helper refused")}}, holdingOptions(graph.PolicyModeEnforce, &sink))
	if err != nil {
		t.Fatal(err)
	}
	requireRefusedStart(t, result, sink, events.PolicyPermissionNetwork)
	if failure := nodeResult(result, "work").Failure; !strings.Contains(failure.Err.Error(), "the helper refused") {
		t.Errorf("failure %v, want the cause of the refusal", failure.Err)
	}
	if _, err := os.Stat(filepath.Join(cwd, "produced")); err == nil || len(nodeEvents(sink, "work", events.BaselineCheck)) != 0 {
		t.Fatal("the producer ran, or a baseline was recorded")
	}
}

func requireUnenforceable(t *testing.T, err error, mention string) {
	t.Helper()
	var preflight *run.PreflightError
	if !errors.As(err, &preflight) || len(preflight.Diagnostics.Diagnostics) == 0 {
		t.Fatalf("err = %v, want a preflight error", err)
	}
	d := preflight.Diagnostics.Diagnostics[0]
	if d.Code != "policy_unenforceable" || d.Location.NodeID != "work" || !strings.Contains(d.Message, mention) {
		t.Fatalf("diagnostic = %+v, want %q", d, mention)
	}
}

// Each permission alone needs the build to hold the check: neither is admitted
// on the strength of the other.
//
// roadmap: F3.9f-AC7
func TestBuildThatDoesNotHoldTheCheckRefusesEachPermission(t *testing.T) {
	for name, policy := range map[string]map[string]any{
		"writes":  {"paths": map[string]any{"write": []string{"out/**"}}},
		"network": {"network": "off"},
	} {
		t.Run(name, func(t *testing.T) {
			d, _, marker := heldLoop(t, policy)
			var sink []events.Event
			options := holdingOptions(graph.PolicyModeEnforce, &sink)
			options.Policy.Mechanisms.ShellCheckConfinement = false
			_, err := runtime.Run(context.Background(), d, nil, held{confining: &confining{}}, options)
			requireUnenforceable(t, err, "cannot be enforced")
			if len(sink) != 0 || starts(t, marker) != 0 {
				t.Fatalf("something started: %d events", len(sink))
			}
		})
	}
}

// roadmap: F3.9f-AC7
func TestPolicyThatTheCheckCannotBeHeldToStartsNothing(t *testing.T) {
	d, cwd, marker := heldLoop(t, bothHeld)
	d.Nodes["work"].Config["args"] = []string{"-c", "touch produced"}
	noKernel := func(o *runtime.Options) { o.Policy.Prober = machineFacts{} }
	nothing := func(*runtime.Options) {}
	for name, c := range map[string]struct {
		executor runtime.Executor
		change   func(*runtime.Options)
		mention  string
	}{
		"a machine without the kernel's help": {held{confining: &confining{}}, noKernel, "cannot be enforced"},
		"a runner that does not confine":      {launchRunner{}, nothing, "cannot hold the test_command Gate to paths.write"},
		"a check that cannot be asked about":  {held{confining: &confining{missing: errors.New("no such place")}}, nothing, "cannot be held to the policy: no such place"},
	} {
		t.Run(name, func(t *testing.T) {
			var sink []events.Event
			options := holdingOptions(graph.PolicyModeEnforce, &sink)
			c.change(&options)
			_, err := runtime.Run(context.Background(), d, nil, c.executor, options)
			requireUnenforceable(t, err, c.mention)
			if _, err := os.Stat(filepath.Join(cwd, "produced")); err == nil || len(sink) != 0 || starts(t, marker) != 0 {
				t.Fatalf("something started: %d events", len(sink))
			}
		})
	}
}

// Only a check that loses its network is told about a missing localhost.
//
// roadmap: F3.9f-AC9
func TestMissingLocalhostOfAPolicyWarnsForTheNetworkOnly(t *testing.T) {
	for name, c := range map[string]struct {
		policy   map[string]any
		warnings int
	}{
		"network": {map[string]any{"network": "off"}, 1},
		"writes":  {map[string]any{"paths": map[string]any{"write": []string{"./"}}}, 0},
	} {
		d, _, _ := heldLoop(t, c.policy)
		var sink []events.Event
		var warnings []graph.Diagnostic
		options := holdingOptions(graph.PolicyModeEnforce, &sink)
		options.PreflightWarnings = func(w []graph.Diagnostic) error { warnings = w; return nil }
		result, err := runtime.Run(context.Background(), d, nil, held{confining: &confining{}}, options)
		if err != nil || result.State != run.RunSucceeded || len(warnings) != c.warnings {
			t.Fatalf("%s: err %v, %+v, warnings %+v", name, err, result.Failure, warnings)
		}
		if c.warnings == 1 && warnings[0].Location.Path != "nodes.work.config.policy.network" {
			t.Errorf("warning at %s", warnings[0].Location.Path)
		}
	}
}

// The golden proof runs in its own worktree, so the node's paths.write patterns
// start there, in the same place, and never in the source.
//
// roadmap: F3.9f-AC10
func TestGoldenProofHoldsTheCheckToItsOwnWorktree(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	for name, dirs := range map[string]struct{ node, check, between string }{
		"the check above the node": {"svc", ".", "svc"},
		"the check below the node": {".", "svc", ".."},
	} {
		t.Run(name, func(t *testing.T) {
			d, src, manager := goldenHeldLoop(t, dirs.node, dirs.check)
			c := &confining{localhost: true}
			var sink []events.Event
			options := holdingOptions(graph.PolicyModeEnforce, &sink)
			options.Workspaces = manager
			result, err := runtime.Run(context.Background(), d, map[string]graph.Value{"task": graph.NewStringValue("x")}, held{confining: c}, options)
			if err != nil || result.State != run.RunSucceeded || len(c.limits) != 3 {
				t.Fatalf("err %v, %+v, %d starts", err, result.Failure, len(c.limits))
			}
			source := filepath.Join(src, dirs.node)
			golden := c.limits[1]
			if c.limits[0].Writes.Root != source || c.limits[2].Writes.Root != source {
				t.Errorf("baseline and attempt write below %s and %s, want %s", c.limits[0].Writes.Root, c.limits[2].Writes.Root, source)
			}
			if !strings.HasPrefix(golden.Writes.Root, manager.root+string(os.PathSeparator)) || golden.Writes.Root != filepath.Join(golden.Cwd, dirs.between) {
				t.Errorf("golden proof in %s writes below %s", golden.Cwd, golden.Writes.Root)
			}
		})
	}
}

// goldenHeldLoop is a Shell loop under bothHeld with a golden proof, in a
// repository whose step and check work in the named directories.
func goldenHeldLoop(t *testing.T, nodeDir, checkDir string) (d *graph.Definition, src string, manager *gitWorkspaces) {
	t.Helper()
	src = isoRepo(t)
	if err := os.Mkdir(filepath.Join(src, "svc"), 0o700); err != nil {
		t.Fatal(err)
	}
	isoWrite(t, src, "svc/keep", "kept\n")
	isoGit(t, src, "add", ".")
	isoGit(t, src, "commit", "-qm", "svc")
	manager = newGitWorkspaces(t)
	node := gateLoopNode("shell", filepath.Join(src, "unused"), bothHeld)
	node.Config["cwd"] = filepath.Join(src, nodeDir)
	node.Config["args"] = []string{"-c", "echo done"}
	// The check turns green only with the file the patch and the step add.
	node.Loop.Gate.Config["args"] = []string{"-c", "test -f " + map[string]string{".": "done", "svc": "../done"}[checkDir]}
	node.Loop.Gate.Config["cwd"] = filepath.Join(src, checkDir)
	node.Config["args"] = []string{"-c", "echo done; touch " + filepath.Join(src, "done")}
	node.Inputs = map[string]graph.PortDefinition{"task": {Type: graph.ValueTypeString, Required: true}}
	node.Loop.Gate.Inputs["task"] = graph.PortDefinition{Type: graph.ValueTypeString, Required: true}
	node.Loop.Gate.Inputs["candidate"] = graph.PortDefinition{Type: graph.ValueTypeString}
	node.Loop.Gate.Config["input"] = "task"
	node.Loop.Bindings = []graph.LoopBinding{{From: "node.inputs.task", To: "gate.inputs.task"}, {From: "candidate.outputs.stdout", To: "gate.inputs.candidate"}}
	node.Loop.Baseline = &graph.LoopBaseline{Require: "red", GoldenPatch: goldenPatch(t, goldenDone)}
	d = feedTask(launchGraph(map[string]graph.NodeDefinition{"work": node}), "work")
	return d, src, manager
}

// A proof whose check cannot be held is the policy's block: the trace keeps the
// red baseline without a golden result, and the violation says why.
//
// roadmap: F3.9f-AC8, F3.9f-AC10
func TestGoldenProofThatCannotBeHeldBlocksTheNode(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	d, _, manager := goldenHeldLoop(t, ".", ".")
	c := &confining{localhost: true, startErr: errors.New("the helper refused"), failFrom: 2}
	var sink []events.Event
	options := holdingOptions(graph.PolicyModeEnforce, &sink)
	options.Workspaces = manager
	result, err := runtime.Run(context.Background(), d, map[string]graph.Value{"task": graph.NewStringValue("x")}, held{confining: c}, options)
	if err != nil {
		t.Fatal(err)
	}
	requireRefusedStart(t, result, sink, events.PolicyPermissionPathsWrite)
	facts := nodeEvents(sink, "work", events.BaselineCheck)
	if len(facts) != 1 {
		t.Fatalf("baselines %+v", facts)
	}
	if p := facts[0].Payload.(events.BaselineCheckPayload); p.Classification != events.BaselineRed || p.Golden != nil {
		t.Errorf("baseline %+v, want red without a golden result", p)
	}
	if failure := nodeResult(result, "work").Failure; !strings.Contains(failure.Err.Error(), "the helper refused") {
		t.Errorf("failure %v, want the cause of the refusal", failure.Err)
	}
}
