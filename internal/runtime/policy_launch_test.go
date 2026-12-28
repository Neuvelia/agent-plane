package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/gate"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/shell"
)

// launchRunner runs real Shell and Gate nodes and hands the run's launcher
// rules to the Shell launcher, as the CLI composition does (F3.9a T6a).
type launchRunner struct{}

func (e launchRunner) ExecuteNode(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value) (map[string]graph.Value, error) {
	values, _, err := e.ExecuteNodeObserved(ctx, id, n, in, runtime.ExecutionObservation{})
	return values, err
}

func (launchRunner) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	if n.Type == "gate" {
		return (gate.Executor{Launcher: testGateLauncher{}}).ExecuteNodeObserved(ctx, id, n, in, o)
	}
	request := shell.Request{NodeID: id, Node: n, Inputs: in, Observe: o.Log, Attempt: o.AttemptNumber, Secrets: o.SecretEnv,
		Launch: shell.LaunchPolicy{Shell: o.Launch.Enforce.Shell, Commands: o.Launch.Enforce.Commands},
		Audit:  shell.LaunchAudit{Shell: o.Launch.Record.Shell, Commands: o.Launch.Record.Commands},
	}
	if o.Launch.Recorded != nil {
		request.Audit.Record = func(refusal *shell.LaunchRefusal) { o.Launch.Recorded(refusal) }
	}
	values, err := (shell.Executor{}).Run(ctx, request)
	return values, nil, err
}

func (launchRunner) ValidateNodeConfig(id string, n graph.NodeDefinition) error {
	if n.Type == "gate" {
		return (gate.Executor{}).ValidateNodeConfig(id, n)
	}
	return (shell.Executor{}).ValidateNodeConfig(id, n)
}

func (launchRunner) EnforcesLaunch(nodeType string) bool {
	return nodeType == "shell" || nodeType == "gate"
}

// testGateLauncher checks a Gate's command as the CLI composition does.
type testGateLauncher struct{}

func (testGateLauncher) Launch(ctx context.Context, command, cwd string, r runtime.LaunchRestrictions) (string, error) {
	audit := shell.LaunchAudit{Shell: r.Record.Shell, Commands: r.Record.Commands}
	if r.Recorded != nil {
		audit.Record = func(refusal *shell.LaunchRefusal) { r.Recorded(refusal) }
	}
	return shell.ResolveLaunch(ctx, command, cwd, shell.LaunchPolicy{Shell: r.Enforce.Shell, Commands: r.Enforce.Commands}, audit)
}

func (launchRunner) PreflightNode(context.Context, string, graph.NodeDefinition) error { return nil }

// launchOptions runs in mode on a build with the launcher checks, collecting
// every persisted event.
func launchOptions(mode graph.PolicyMode, sink *[]events.Event) runtime.Options {
	var mu sync.Mutex
	return runtime.Options{
		GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, MaxConcurrency: 2,
		Policy: runtime.PolicyOptions{Mode: mode, Mechanisms: permissions.Mechanisms{ShellLauncherChecks: true}},
		Persist: func(e events.Event) error {
			mu.Lock()
			defer mu.Unlock()
			*sink = append(*sink, e)
			return nil
		},
	}
}

// markerNode is a Shell node that appends one line to marker each time its
// process starts, under the given config.policy.
func markerNode(marker string, policy map[string]any) graph.NodeDefinition {
	config := graph.NodeConfig{"command": "/bin/sh", "args": []string{"-c", `echo started >> "$0"`, marker}}
	if policy != nil {
		config["policy"] = policy
	}
	return graph.NodeDefinition{Type: "shell", Config: config}
}

func launchGraph(nodes map[string]graph.NodeDefinition) *graph.Definition {
	return &graph.Definition{SchemaVersion: graph.SchemaVersionV0, ID: "launch", Nodes: nodes, Edges: []graph.EdgeDefinition{},
		Inputs: map[string]graph.InputDefinition{}, Outputs: map[string]graph.OutputDefinition{}}
}

func requirePOSIXShell(t *testing.T) {
	t.Helper()
	if goruntime.GOOS == "windows" {
		t.Skip("the marker command is a POSIX shell")
	}
}

func runLaunch(t *testing.T, def *graph.Definition, executor runtime.Executor, mode graph.PolicyMode) (run.Result, []events.Event) {
	t.Helper()
	var sink []events.Event
	result, err := runtime.Run(context.Background(), def, nil, executor, launchOptions(mode, &sink))
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return result, sink
}

// starts counts the lines the marker command wrote.
func starts(t *testing.T, marker string) int {
	t.Helper()
	data, err := os.ReadFile(marker)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, b := range data {
		if b == '\n' {
			count++
		}
	}
	return count
}

func nodeEvents(all []events.Event, id string, kind events.Type) []events.Event {
	var out []events.Event
	for _, e := range all {
		if e.NodeID == id && e.Type == kind {
			out = append(out, e)
		}
	}
	return out
}

func requireBlocked(t *testing.T, result run.Result, all []events.Event, id, permission, reason string) {
	t.Helper()
	if result.State != run.RunFailed || result.Failure == nil || result.Failure.Kind != run.FailurePolicyBlocked {
		t.Fatalf("run = %s / %+v, want failed with policy_blocked", result.State, result.Failure)
	}
	violations := nodeEvents(all, id, events.PolicyViolation)
	if len(violations) != 1 {
		t.Fatalf("policy_violation events = %d, want 1", len(violations))
	}
	violation := violations[0].Payload.(events.PolicyViolationPayload)
	if violation.Permission != permission || violation.Reason != reason || violation.Outcome != events.PolicyOutcomeBlocked {
		t.Fatalf("violation = %+v, want %s/%s blocked", violation, permission, reason)
	}
	var red []events.CheckResult
	for _, e := range nodeEvents(all, id, events.GateCheck) {
		if check := e.Payload.(events.CheckResult); check.Kind == events.CheckExecutionPolicy {
			red = append(red, check)
		}
	}
	if len(red) != 1 || red[0].Verdict != events.CheckRed || red[0].Reason != reason {
		t.Fatalf("execution_policy checks = %+v, want one red with reason %s", red, reason)
	}
	finished := nodeEvents(all, id, events.NodeFinished)
	if len(finished) != 1 || finished[0].Payload.(events.NodeFinishedPayload).FailureKind != string(run.FailurePolicyBlocked) {
		t.Fatalf("node_finished = %+v, want failure_kind policy_blocked", finished)
	}
}

// roadmap: F3.9-AC4
func TestLaunchRefusalBlocksNodeWithRedCheck(t *testing.T) {
	requirePOSIXShell(t)
	for name, tc := range map[string]struct {
		policy     map[string]any
		permission string
		evidence   []string
	}{
		"shell off":             {map[string]any{"shell": "off"}, events.PolicyPermissionShell, []string{}},
		"command not allowlist": {map[string]any{"commands": []any{"/bin/true"}}, events.PolicyPermissionCommands, []string{"/bin/sh"}},
	} {
		t.Run(name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "started")
			result, all := runLaunch(t, launchGraph(map[string]graph.NodeDefinition{"build": markerNode(marker, tc.policy)}), launchRunner{}, graph.PolicyModeEnforce)
			if starts(t, marker) != 0 {
				t.Fatal("the refused process started")
			}
			requireBlocked(t, result, all, "build", tc.permission, events.PolicyReasonLaunchRefused)
			violation := nodeEvents(all, "build", events.PolicyViolation)[0].Payload.(events.PolicyViolationPayload)
			if fmt.Sprint(violation.Evidence) != fmt.Sprint(tc.evidence) {
				t.Fatalf("evidence = %q, want %q", violation.Evidence, tc.evidence)
			}
			if node := result.Nodes[0]; node.State != run.NodeFailed || len(node.Outputs) != 0 {
				t.Fatalf("node = %+v, want failed with no accepted output", node)
			}
		})
	}
}

// roadmap: F3.9-AC5
func TestPolicyBlockedNodeIsNotRetried(t *testing.T) {
	requirePOSIXShell(t)
	marker := filepath.Join(t.TempDir(), "started")
	node := markerNode(marker, map[string]any{"shell": "off"})
	node.Config["stdout_json"] = true
	node.Outputs = map[string]graph.PortDefinition{"json": {Type: graph.ValueTypeJSON, Required: true}}
	node.Loop = &graph.LoopDefinition{MaxAttempts: 3, Gate: graph.LoopGateDefinition{
		Inputs: map[string]graph.PortDefinition{"candidate": {Type: graph.ValueTypeJSON, Required: true}},
		Config: graph.NodeConfig{"check_id": "quality", "kind": "json_predicate", "input": "candidate", "field": []string{"ok"}, "operator": "eq", "expected": true},
	}, Bindings: []graph.LoopBinding{{From: "candidate.outputs.json", To: "gate.inputs.candidate"}}}
	result, all := runLaunch(t, launchGraph(map[string]graph.NodeDefinition{"build": node}), launchRunner{}, graph.PolicyModeEnforce)
	if got := len(nodeEvents(all, "build", events.AttemptStarted)); got != 1 || starts(t, marker) != 0 {
		t.Fatalf("attempts = %d, starts = %d, want one refused attempt and no process", got, starts(t, marker))
	}
	requireBlocked(t, result, all, "build", events.PolicyPermissionShell, events.PolicyReasonLaunchRefused)
	if violation := nodeEvents(all, "build", events.PolicyViolation)[0]; violation.AttemptID == "" {
		t.Fatal("the violation of a loop attempt carries no attempt ID")
	}
}

// roadmap: F3.9-AC5
func TestPolicyBlockedNodeLeavesAcceptedSiblings(t *testing.T) {
	requirePOSIXShell(t)
	dir := t.TempDir()
	blockedMarker, siblingMarker := filepath.Join(dir, "blocked"), filepath.Join(dir, "sibling")
	def := launchGraph(map[string]graph.NodeDefinition{
		"a_sibling": markerNode(siblingMarker, map[string]any{"commands": []any{"/bin/sh"}}),
		"b_blocked": markerNode(blockedMarker, map[string]any{"shell": "off"}),
	})
	result, all := runLaunch(t, def, launchRunner{}, graph.PolicyModeEnforce)
	requireBlocked(t, result, all, "b_blocked", events.PolicyPermissionShell, events.PolicyReasonLaunchRefused)
	if starts(t, siblingMarker) != 1 || len(nodeEvents(all, "a_sibling", events.NodeStarted)) != 1 {
		t.Fatalf("sibling started %d times, want exactly once", starts(t, siblingMarker))
	}
	if len(nodeEvents(all, "a_sibling", events.PolicyViolation)) != 0 {
		t.Fatal("the admitted sibling has a policy violation")
	}
	for _, node := range result.Nodes {
		if node.NodeID == "a_sibling" && node.State != run.NodeSucceeded {
			t.Fatalf("sibling = %s, want succeeded", node.State)
		}
	}
}

// refusingProducer is a loop Shell producer whose first attempt returns a
// rejected candidate and whose second is refused by the launcher, so the test
// can prove that a violation ends a correction loop with budget left
// (owner decision 2026-12-22 on #414, decision 2 = A).
type refusingProducer struct {
	launchRunner
	attempts atomic.Int32
}

func (p *refusingProducer) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	if n.Type == "gate" {
		return p.launchRunner.ExecuteNodeObserved(ctx, id, n, in, o)
	}
	if p.attempts.Add(1) > 1 && o.Launch.Enforce.Commands.Declared {
		return nil, nil, &shell.LaunchRefusal{Permission: events.PolicyPermissionCommands, Reason: events.PolicyReasonLaunchRefused, Path: "/opt/tool"}
	}
	value, err := graph.NewJSONValue(json.RawMessage(`{"ok":false}`))
	return map[string]graph.Value{"json": value}, nil, err
}

func (p *refusingProducer) ExecuteNode(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value) (map[string]graph.Value, error) {
	values, _, err := p.ExecuteNodeObserved(ctx, id, n, in, runtime.ExecutionObservation{})
	return values, err
}

// roadmap: F3.9-AC5
func TestPolicyViolationEndsCorrectionLoopAtOnce(t *testing.T) {
	node := graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{"command": "tool", "policy": map[string]any{"commands": []any{"tool"}}},
		Outputs: map[string]graph.PortDefinition{"json": {Type: graph.ValueTypeJSON, Required: true}},
		Loop: &graph.LoopDefinition{MaxAttempts: 4, Gate: graph.LoopGateDefinition{
			Inputs: map[string]graph.PortDefinition{"candidate": {Type: graph.ValueTypeJSON, Required: true}},
			Config: graph.NodeConfig{"check_id": "quality", "kind": "json_predicate", "input": "candidate", "field": []string{"ok"}, "operator": "eq", "expected": true},
		}, Bindings: []graph.LoopBinding{{From: "candidate.outputs.json", To: "gate.inputs.candidate"}}}}
	producer := &refusingProducer{}
	result, all := runLaunch(t, launchGraph(map[string]graph.NodeDefinition{"build": node}), producer, graph.PolicyModeEnforce)
	if got := producer.attempts.Load(); got != 2 || len(nodeEvents(all, "build", events.AttemptStarted)) != 2 {
		t.Fatalf("producer attempts = %d, want 2: a violation ends the loop with budget left", got)
	}
	requireBlocked(t, result, all, "build", events.PolicyPermissionCommands, events.PolicyReasonLaunchRefused)
	finished := nodeEvents(all, "build", events.AttemptFinished)
	if outcome := finished[len(finished)-1].Payload.(events.AttemptFinishedPayload).Outcome; outcome != "execution_error" {
		t.Fatalf("last attempt outcome = %s, want execution_error (no embedded Gate ran)", outcome)
	}
}

// unavailableExecutor stands in for a launcher whose mechanism disappeared
// between preflight and launch (spec A5): it refuses with
// enforcement_unavailable whenever the run enforces launcher rules.
type unavailableExecutor struct {
	launchRunner
	started atomic.Bool
}

func (e *unavailableExecutor) ExecuteNodeObserved(_ context.Context, _ string, _ graph.NodeDefinition, _ map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	if o.Launch.Enforce.Shell == graph.ToggleOff || o.Launch.Enforce.Commands.Declared {
		return nil, nil, &shell.LaunchRefusal{Permission: events.PolicyPermissionShell, Reason: events.PolicyReasonEnforcementUnavailable, Cause: errors.New("mechanism gone")}
	}
	e.started.Store(true)
	return map[string]graph.Value{}, nil, nil
}

func (e *unavailableExecutor) ExecuteNode(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value) (map[string]graph.Value, error) {
	values, _, err := e.ExecuteNodeObserved(ctx, id, n, in, runtime.ExecutionObservation{})
	return values, err
}

// roadmap: F3.9-AC8
func TestEnforcementUnavailableAtLaunchBlocksNode(t *testing.T) {
	executor := &unavailableExecutor{}
	def := launchGraph(map[string]graph.NodeDefinition{"build": markerNode(filepath.Join(t.TempDir(), "started"), map[string]any{"shell": "off"})})
	result, all := runLaunch(t, def, executor, graph.PolicyModeEnforce)
	if executor.started.Load() {
		t.Fatal("the node started without its enforcement")
	}
	requireBlocked(t, result, all, "build", events.PolicyPermissionShell, events.PolicyReasonEnforcementUnavailable)
}

// An executor error that is not a launch refusal of enforced rules is never
// mistaken for a policy block, even when it looks like one.
func TestRefusalWithoutEnforcedRulesIsAnExecutorFailure(t *testing.T) {
	def := launchGraph(map[string]graph.NodeDefinition{"build": markerNode(filepath.Join(t.TempDir(), "started"), map[string]any{"shell": "off"})})
	result, all := runLaunch(t, def, forgedRefusal{}, graph.PolicyModeAudit)
	if result.Failure == nil || result.Failure.Kind != run.FailureExecutor || len(nodeEvents(all, "build", events.PolicyViolation)) != 0 {
		t.Fatalf("failure = %+v, want an executor failure and no violation", result.Failure)
	}
}

// forgedRefusal returns a launch refusal although the run enforces nothing.
type forgedRefusal struct{ launchRunner }

func (forgedRefusal) ExecuteNodeObserved(context.Context, string, graph.NodeDefinition, map[string]graph.Value, runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	return nil, nil, &shell.LaunchRefusal{Permission: events.PolicyPermissionShell, Reason: events.PolicyReasonLaunchRefused}
}

func (f forgedRefusal) ExecuteNode(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value) (map[string]graph.Value, error) {
	values, _, err := f.ExecuteNodeObserved(ctx, id, n, in, runtime.ExecutionObservation{})
	return values, err
}

// roadmap: F3.9-AC6
func TestAuditViolationIsRecordedAndOutcomeUnchanged(t *testing.T) {
	requirePOSIXShell(t)
	marker := filepath.Join(t.TempDir(), "started")
	policy := map[string]any{"shell": "off", "commands": []any{"/bin/true"}}
	result, all := runLaunch(t, launchGraph(map[string]graph.NodeDefinition{"build": markerNode(marker, policy)}), launchRunner{}, graph.PolicyModeAudit)
	if result.State != run.RunSucceeded || starts(t, marker) != 1 {
		t.Fatalf("run = %s / %+v, starts = %d; audit must block nothing", result.State, result.Failure, starts(t, marker))
	}
	got := map[string]events.PolicyViolationPayload{}
	for _, e := range nodeEvents(all, "build", events.PolicyViolation) {
		violation := e.Payload.(events.PolicyViolationPayload)
		got[violation.Permission] = violation
	}
	if len(got) != 2 || got[events.PolicyPermissionShell].Outcome != events.PolicyOutcomeRecorded || got[events.PolicyPermissionCommands].Outcome != events.PolicyOutcomeRecorded {
		t.Fatalf("violations = %+v, want shell and commands recorded", got)
	}
	if fmt.Sprint(got[events.PolicyPermissionCommands].Evidence) != "[/bin/sh]" {
		t.Fatalf("commands evidence = %q, want the resolved path", got[events.PolicyPermissionCommands].Evidence)
	}
	for _, e := range nodeEvents(all, "build", events.GateCheck) {
		t.Fatalf("audit recorded a Check Result %+v; only enforce blocks with one", e.Payload)
	}
	for _, permission := range policyEvents(t, all)["build"].Permissions {
		if permission.Applied {
			t.Fatalf("permission %s is applied in audit mode", permission.Name)
		}
	}
}

// policyEvents maps each node to its policy_evaluated payload.
func policyEvents(t *testing.T, all []events.Event) map[string]events.PolicyEvaluatedPayload {
	t.Helper()
	out := map[string]events.PolicyEvaluatedPayload{}
	for _, e := range all {
		if e.Type == events.PolicyEvaluated {
			out[e.NodeID] = e.Payload.(events.PolicyEvaluatedPayload)
		}
	}
	return out
}

// roadmap: F3.9-AC7
func TestPolicyViolationStreamReconstructs(t *testing.T) {
	requirePOSIXShell(t)
	def := launchGraph(map[string]graph.NodeDefinition{"build": markerNode(filepath.Join(t.TempDir(), "started"), map[string]any{"commands": []any{"/bin/true"}})})
	_, all := runLaunch(t, def, launchRunner{}, graph.PolicyModeEnforce)
	var order []string
	for _, persisted := range all {
		data, err := json.Marshal(persisted)
		if err != nil {
			t.Fatal(err)
		}
		var decoded events.Event
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Fatalf("persisted %s does not decode: %v", persisted.Type, err)
		}
		order = append(order, reconstructed(decoded))
	}
	want := []string{"policy_evaluated:enforce", "policy_violation:commands/launch_refused/blocked", "gate_check:execution_policy/red", "node_finished:policy_blocked", "run_finished:policy_blocked"}
	if got := subsequence(order, want); got != len(want) {
		t.Fatalf("stream %v holds only %d of %v in order", order, got, want)
	}
}

// reconstructed names a decoded fact by what a reader needs to explain the
// failure, and nothing else.
func reconstructed(e events.Event) string {
	switch p := e.Payload.(type) {
	case events.PolicyEvaluatedPayload:
		return string(e.Type) + ":" + p.Mode
	case events.PolicyViolationPayload:
		return string(e.Type) + ":" + p.Permission + "/" + p.Reason + "/" + p.Outcome
	case events.CheckResult:
		return string(e.Type) + ":" + string(p.Kind) + "/" + string(p.Verdict)
	case events.NodeFinishedPayload:
		return string(e.Type) + ":" + p.FailureKind
	case events.RunFinishedPayload:
		return string(e.Type) + ":" + p.FailureKind
	}
	return string(e.Type)
}

// subsequence returns how many entries of want appear in got, in order.
func subsequence(got, want []string) int {
	matched := 0
	for _, entry := range got {
		if matched < len(want) && entry == want[matched] {
			matched++
		}
	}
	return matched
}

// An executor that does not declare LaunchEnforcer would start the node
// unconfined, so enforce mode fails preflight before any process starts.
func TestEnforceWithoutLaunchEnforcerFailsPreflight(t *testing.T) {
	requirePOSIXShell(t)
	marker := filepath.Join(t.TempDir(), "started")
	def := launchGraph(map[string]graph.NodeDefinition{"build": markerNode(marker, map[string]any{"shell": "off"})})
	var sink []events.Event
	_, err := runtime.Run(context.Background(), def, nil, shell.Executor{}, launchOptions(graph.PolicyModeEnforce, &sink))
	var preflight *run.PreflightError
	if !errors.As(err, &preflight) || preflight.Diagnostics.Diagnostics[0].Code != permissions.CodeUnenforceable {
		t.Fatalf("err = %v, want a policy_unenforceable preflight error", err)
	}
	if len(sink) != 0 || starts(t, marker) != 0 {
		t.Fatalf("events = %d, starts = %d, want neither", len(sink), starts(t, marker))
	}
}

// unobservedEnforcer declares LaunchEnforcer but is not an ObservedExecutor,
// so it never receives ExecutionObservation.Launch.
type unobservedEnforcer struct{ shell.Executor }

func (unobservedEnforcer) EnforcesLaunch(string) bool { return true }

// A declared LaunchEnforcer that cannot receive the rules (no
// ExecuteNodeObserved) is no enforcer: enforce mode fails preflight.
func TestEnforceWithUnobservedLaunchEnforcerFailsPreflight(t *testing.T) {
	requirePOSIXShell(t)
	marker := filepath.Join(t.TempDir(), "started")
	def := launchGraph(map[string]graph.NodeDefinition{"build": markerNode(marker, map[string]any{"shell": "off"})})
	var sink []events.Event
	_, err := runtime.Run(context.Background(), def, nil, unobservedEnforcer{}, launchOptions(graph.PolicyModeEnforce, &sink))
	var preflight *run.PreflightError
	if !errors.As(err, &preflight) || preflight.Diagnostics.Diagnostics[0].Code != permissions.CodeUnenforceable {
		t.Fatalf("err = %v, want a policy_unenforceable preflight error", err)
	}
	if len(sink) != 0 || starts(t, marker) != 0 {
		t.Fatalf("events = %d, starts = %d, want neither", len(sink), starts(t, marker))
	}
}
