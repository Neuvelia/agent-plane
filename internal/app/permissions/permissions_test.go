package permissions

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

const reportGraph = `schema_version: 0
id: report
inputs: {}
secrets:
  token: {secret_ref: env/TARMIND_REPORT_TOKEN}
policy:
  mode: enforce
  defaults: {network: off}
nodes:
  build:
    type: shell
    config:
      command: go
      secret_env: {TOKEN: token}
      policy: {paths: {write: ["bin/**"]}, commands: [go], shell: on}
  free:
    type: shell
    config: {command: ls}
  coder:
    type: agent
    config: {adapter: codex, workspace: /work/repo, task: t, isolation: worktree, policy: {paths: {write: ["src/**"]}}}
  review:
    type: human
    config: {prompt: ok}
edges: []
outputs: {}
`

func parse(t *testing.T, document string) *graph.Definition {
	t.Helper()
	definition, err := yamlgraph.Parse([]byte(document))
	if err != nil {
		t.Fatal(err)
	}
	return definition
}

// build decides the report with every Shell and Agent node writing in a Git
// work tree, as if the graph ran inside a repository.
func build(t *testing.T, document string, facts Facts, mechanisms Mechanisms) Report {
	t.Helper()
	definition := parse(t, document)
	report, err := Build(definition, Machine{Facts: facts, Mechanisms: mechanisms, WorkTrees: ObserveWorkTrees(context.Background(), definition, everyDirectory{})})
	if err != nil {
		t.Fatal(err)
	}
	return report
}

// everyDirectory is a WorkTreeProber that finds a Git work tree everywhere.
type everyDirectory struct{}

func (everyDirectory) WorkTreeRoot(context.Context, string) bool { return true }

func find(t *testing.T, report Report, node, permission string) Permission {
	t.Helper()
	for _, n := range report.Nodes {
		if n.ID != node {
			continue
		}
		for _, p := range n.Permissions {
			if p.Name == permission {
				return p
			}
		}
	}
	t.Fatalf("no %s on node %s", permission, node)
	return Permission{}
}

func TestPermissionsReportListsEveryNode(t *testing.T) {
	report := build(t, reportGraph, Facts{GitEvidence: true}, Mechanisms{})
	var ids []string
	for _, n := range report.Nodes {
		ids = append(ids, n.ID)
		if n.Permissions == nil || n.Secrets == nil {
			t.Errorf("node %s has a nil list; JSON would print null", n.ID)
		}
	}
	if got := strings.Join(ids, ","); got != "build,coder,free,review" {
		t.Fatalf("nodes = %s", got)
	}
	if got := report.Nodes[3].Permissions; len(got) != 0 {
		t.Errorf("human node lists permissions: %v", got)
	}
	if got := report.Nodes[0].Secrets; len(got) != 1 || got[0] != "token" {
		t.Errorf("build secrets = %v", got)
	}
	if p := find(t, report, "free", "network"); p.Request != RequestUnrestrictedDeclared && p.Request != RequestRestricted {
		t.Errorf("free inherits the default network: %+v", p)
	}
	if p := find(t, report, "free", "shell"); p.Request != RequestUnrestrictedNotDeclared {
		t.Errorf("undeclared shell = %+v", p)
	}
	if p := find(t, report, "build", "shell"); p.Request != RequestUnrestrictedDeclared {
		t.Errorf("shell: on = %+v", p)
	}
}

func TestEveryReportedStateIsInTheClosedVocabulary(t *testing.T) {
	for _, facts := range []Facts{{}, {Landlock: true, UserNamespaces: true, GitEvidence: true}} {
		for _, mechanisms := range []Mechanisms{{}, {ShellLauncherChecks: true, ShellWriteConfinement: true, ShellNetworkIsolation: true}} {
			for _, n := range build(t, reportGraph, facts, mechanisms).Nodes {
				for _, p := range n.Permissions {
					switch p.State {
					case events.PolicyStatePrevented, events.PolicyStateContained, events.PolicyStateDelegated,
						events.PolicyStateDetected, events.PolicyStateUnobserved, events.PolicyStateUnenforceable:
					default:
						t.Errorf("%s.%s state %q", n.ID, p.Name, p.State)
					}
				}
			}
		}
	}
}

// The Shell decision table, per mode: a request nothing prevents is
// unenforceable in enforce mode and, in audit mode, detected (writes in a Git
// work tree), or unobserved (other writes, network). Criterion A15 and #399
// make detection per node.
func TestShellDecisionTable(t *testing.T) {
	const audit, enforce = events.PolicyModeAudit, events.PolicyModeEnforce
	git := Facts{GitEvidence: true}
	cases := []struct {
		name       string
		mode       string
		workTree   bool
		facts      Facts
		mechanisms Mechanisms
		permission string
		want       string
	}{
		{"shell is unenforceable without the launcher check", audit, true, Facts{Landlock: true, UserNamespaces: true, GitEvidence: true}, Mechanisms{ShellWriteConfinement: true, ShellNetworkIsolation: true}, events.PolicyPermissionShell, events.PolicyStateUnenforceable},
		{"commands are unenforceable without the launcher check", enforce, true, Facts{Landlock: true, UserNamespaces: true, GitEvidence: true}, Mechanisms{ShellWriteConfinement: true, ShellNetworkIsolation: true}, events.PolicyPermissionCommands, events.PolicyStateUnenforceable},
		{"shell is prevented by the launcher everywhere", audit, false, Facts{}, Mechanisms{ShellLauncherChecks: true}, events.PolicyPermissionShell, events.PolicyStatePrevented},
		{"commands are prevented by the launcher everywhere", enforce, false, Facts{}, Mechanisms{ShellLauncherChecks: true}, events.PolicyPermissionCommands, events.PolicyStatePrevented},
		{"audit: writes in a Git work tree are detected", audit, true, Facts{GitEvidence: true, Landlock: true}, Mechanisms{}, events.PolicyPermissionPathsWrite, events.PolicyStateDetected},
		{"audit: writes outside a Git work tree are unobserved", audit, false, git, Mechanisms{}, events.PolicyPermissionPathsWrite, events.PolicyStateUnobserved},
		{"audit: writes are unobserved without Git evidence", audit, true, Facts{}, Mechanisms{}, events.PolicyPermissionPathsWrite, events.PolicyStateUnobserved},
		{"enforce: detected writes are unenforceable", enforce, true, git, Mechanisms{}, events.PolicyPermissionPathsWrite, events.PolicyStateUnenforceable},
		{"enforce: unobserved writes are unenforceable", enforce, false, Facts{}, Mechanisms{}, events.PolicyPermissionPathsWrite, events.PolicyStateUnenforceable},
		{"writes are prevented with Landlock and its helper", enforce, false, Facts{Landlock: true}, Mechanisms{ShellWriteConfinement: true}, events.PolicyPermissionPathsWrite, events.PolicyStatePrevented},
		{"writes the kernel cannot hold exactly are unenforceable", enforce, true, Facts{Landlock: true, GitEvidence: true}, Mechanisms{ShellWriteConfinement: true}, events.PolicyPermissionPathsWrite, events.PolicyStateUnenforceable},
		{"audit confines nothing and keeps detecting", audit, true, Facts{Landlock: true, GitEvidence: true}, Mechanisms{ShellWriteConfinement: true}, events.PolicyPermissionPathsWrite, events.PolicyStateDetected},
		{"a Landlock fact without the helper prevents nothing", audit, true, Facts{Landlock: true, GitEvidence: true}, Mechanisms{}, events.PolicyPermissionPathsWrite, events.PolicyStateDetected},
		{"the helper without Landlock falls back to detection", audit, true, git, Mechanisms{ShellWriteConfinement: true}, events.PolicyPermissionPathsWrite, events.PolicyStateDetected},
		{"audit: network is unobserved without a mechanism", audit, true, Facts{UserNamespaces: true}, Mechanisms{}, events.PolicyPermissionNetwork, events.PolicyStateUnobserved},
		{"enforce: network is unenforceable without a mechanism", enforce, true, Facts{UserNamespaces: true}, Mechanisms{}, events.PolicyPermissionNetwork, events.PolicyStateUnenforceable},
		{"network is prevented with namespaces and their helper", enforce, false, Facts{UserNamespaces: true}, Mechanisms{ShellNetworkIsolation: true}, events.PolicyPermissionNetwork, events.PolicyStatePrevented},
		{"enforce: network stays unenforceable where namespaces are restricted", enforce, false, Facts{}, Mechanisms{ShellNetworkIsolation: true}, events.PolicyPermissionNetwork, events.PolicyStateUnenforceable},
		{"audit: network is unobserved where namespaces are restricted", audit, false, Facts{}, Mechanisms{ShellNetworkIsolation: true}, events.PolicyPermissionNetwork, events.PolicyStateUnobserved},
		{"audit takes no network away", audit, false, Facts{UserNamespaces: true}, Mechanisms{ShellNetworkIsolation: true}, events.PolicyPermissionNetwork, events.PolicyStateUnobserved},
		{"enforce: a node with no network: off to apply", enforce, false, Facts{UserNamespaces: true}, Mechanisms{ShellNetworkIsolation: true}, events.PolicyPermissionNetwork, events.PolicyStateUnenforceable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			subj := subject{nodeType: "shell", mode: tc.mode, workTree: tc.workTree, confinable: !strings.Contains(tc.name, "cannot hold"), offline: !strings.Contains(tc.name, "no network: off"), facts: tc.facts, mechanism: tc.mechanisms}
			if got := subj.state(tc.permission); got != tc.want {
				t.Errorf("state = %s, want %s", got, tc.want)
			}
		})
	}
}

// The kernel holds exactly what a node requests only for directories of the
// node's own cwd, and only when no test_command Gate runs beside it (ADR-0094).
func TestConfinableWrites(t *testing.T) {
	loop := func(kind string) *graph.LoopDefinition {
		return &graph.LoopDefinition{Gate: graph.LoopGateDefinition{Config: graph.NodeConfig{"kind": kind}}}
	}
	cases := map[string]struct {
		rules []string
		node  graph.NodeDefinition
		want  bool
	}{
		"directories":          {[]string{"./", "src/"}, graph.NodeDefinition{}, true},
		"nothing allowed":      {nil, graph.NodeDefinition{}, true},
		"a single file":        {[]string{"src/", "notes.txt"}, graph.NodeDefinition{}, false},
		"isolated worktree":    {[]string{"src/"}, graph.NodeDefinition{Config: graph.NodeConfig{"isolation": "worktree"}}, false},
		"a read-only check":    {[]string{"src/"}, graph.NodeDefinition{Loop: loop("schema")}, true},
		"a test_command check": {[]string{"src/"}, graph.NodeDefinition{Loop: loop("test_command")}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := confinableWrites(tc.node, graph.PathSet{Declared: true, Rules: tc.rules}); got != tc.want {
				t.Errorf("confinable = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAgentDecisionTable(t *testing.T) {
	cases := []struct {
		name       string
		worktree   bool
		workTree   bool
		facts      Facts
		mechanisms Mechanisms
		permission string
		want       string
	}{
		{"isolated writes are contained with the integration refusal", true, true, Facts{}, Mechanisms{AgentWorktreeIntegrationChecks: true}, events.PolicyPermissionPathsWrite, events.PolicyStateContained},
		{"isolated writes are unenforceable before the integration refusal", true, true, Facts{GitEvidence: true}, Mechanisms{}, events.PolicyPermissionPathsWrite, events.PolicyStateUnenforceable},
		{"shared-workspace writes are detected", false, true, Facts{GitEvidence: true}, Mechanisms{AgentWorktreeIntegrationChecks: true}, events.PolicyPermissionPathsWrite, events.PolicyStateDetected},
		{"shared-workspace writes outside a Git work tree are unobserved", false, false, Facts{GitEvidence: true}, Mechanisms{}, events.PolicyPermissionPathsWrite, events.PolicyStateUnobserved},
		{"shared-workspace writes without Git are unobserved", false, true, Facts{}, Mechanisms{}, events.PolicyPermissionPathsWrite, events.PolicyStateUnobserved},
		{"shell is unenforceable", true, true, Facts{GitEvidence: true}, Mechanisms{AgentWorktreeIntegrationChecks: true}, events.PolicyPermissionShell, events.PolicyStateUnenforceable},
		{"commands are unenforceable", true, true, Facts{GitEvidence: true}, Mechanisms{AgentWorktreeIntegrationChecks: true}, events.PolicyPermissionCommands, events.PolicyStateUnenforceable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			subj := subject{nodeType: "agent", worktree: tc.worktree, workTree: tc.workTree, facts: tc.facts, mechanism: tc.mechanisms}
			if got := subj.state(tc.permission); got != tc.want {
				t.Errorf("state = %s, want %s", got, tc.want)
			}
		})
	}
}

// directories is a WorkTreeProber that finds a Git work tree only in the named
// directories, and records what it was asked.
type directories struct {
	roots map[string]bool
	asked *[]string
	mu    *sync.Mutex
}

func (d directories) WorkTreeRoot(_ context.Context, dir string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	*d.asked = append(*d.asked, dir)
	return d.roots[dir]
}

const workTreeGraph = `schema_version: 0
id: worktrees
inputs: {}
policy: {mode: audit}
nodes:
  inside:
    type: shell
    config: {command: ls, cwd: /repo, policy: {paths: {write: ["out/**"]}}}
  outside:
    type: shell
    config: {command: ls, cwd: /tmp/plain, policy: {paths: {write: ["out/**"]}}}
  isolated:
    type: shell
    config: {command: ls, cwd: /tmp/plain, isolation: worktree, policy: {paths: {write: ["out/**"]}}}
    loop:
      max_attempts: 1
      gate:
        inputs: {candidate: {type: string, required: true}}
        config: {check_id: c, kind: test_command, input: candidate, command: /bin/true, side_effects: none}
      bindings:
        - {from: candidate.outputs.stdout, to: gate.inputs.candidate}
    outputs: {stdout: {type: string, required: true}}
  coder:
    type: agent
    config: {adapter: codex, workspace: /tmp/plain, task: t, policy: {paths: {write: ["src/**"]}}}
  review:
    type: human
    config: {prompt: ok}
edges: []
outputs: {}
`

// Criterion A15 and #399: detected is decided per node from the directory it
// writes in (Shell cwd, Agent workspace), so one graph holds a node inside and
// a node outside a Git work tree. An isolated node writes in its own linked
// worktree and is not asked about; Gate and Human nodes are never asked.
func TestShellPathsWriteDetectionIsDecidedPerNode(t *testing.T) {
	definition := parse(t, workTreeGraph)
	var asked []string
	machine := Machine{Facts: Facts{GitEvidence: true}, WorkTrees: ObserveWorkTrees(context.Background(), definition, directories{roots: map[string]bool{"/repo": true}, asked: &asked, mu: &sync.Mutex{}})}
	report, err := Build(definition, machine)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"inside": events.PolicyStateDetected, "outside": events.PolicyStateUnobserved, "isolated": events.PolicyStateDetected, "coder": events.PolicyStateUnobserved}
	for node, state := range want {
		if p := find(t, report, node, events.PolicyPermissionPathsWrite); p.State != state || p.Applied {
			t.Errorf("%s paths_write = %+v, want %s and not applied", node, p, state)
		}
	}
	if len(asked) != 2 {
		t.Errorf("asked %v, want each distinct directory once", asked)
	}
	enforce, err := BuildForRunner(definition, graph.PolicyModeEnforce, machine)
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range []string{"inside", "outside", "isolated"} {
		if p := find(t, enforce, node, events.PolicyPermissionPathsWrite); p.State != events.PolicyStateUnenforceable || p.Applied {
			t.Errorf("enforce %s paths_write = %+v, want unenforceable", node, p)
		}
	}
	if faults := Admit(enforce).Faults; len(faults) != 4 {
		t.Errorf("enforce faults = %+v, want policy_unenforceable for the three Shell nodes and the Agent", faults)
	}
}

func TestAgentNetworkIsUnenforceableWithoutPin(t *testing.T) {
	everything := Facts{Landlock: true, UserNamespaces: true, GitEvidence: true}
	report := build(t, reportGraph, everything, Mechanisms{ShellWriteConfinement: true, ShellNetworkIsolation: true})
	p := find(t, report, "coder", "network")
	if p.State != events.PolicyStateUnenforceable || p.Applied {
		t.Fatalf("agent network = %+v, want unenforceable and not applied", p)
	}
}

type failingProber struct{}

func (failingProber) Probe(context.Context) (Facts, error) {
	return Facts{Landlock: true, UserNamespaces: true, GitEvidence: true}, errors.New("probe broke")
}

func TestFailingProbeIsUnenforceable(t *testing.T) {
	facts := ProbeFacts(context.Background(), failingProber{})
	if facts != (Facts{}) {
		t.Fatalf("a failing probe must yield no facts, got %+v", facts)
	}
	report := build(t, reportGraph, facts, Mechanisms{ShellWriteConfinement: true, ShellNetworkIsolation: true})
	if p := find(t, report, "build", "network"); p.State != events.PolicyStateUnenforceable {
		t.Errorf("network = %+v", p)
	}
	if p := find(t, report, "build", "paths_write"); p.State != events.PolicyStateUnenforceable || p.Applied {
		t.Errorf("paths_write = %+v, want unenforceable in enforce mode", p)
	}
	if ProbeFacts(context.Background(), nil) != (Facts{}) {
		t.Error("a nil prober must yield no facts")
	}
}

type skippingProber struct{ skipped bool }

func (p *skippingProber) Probe(context.Context) (Facts, error) {
	return Facts{UserNamespaces: !p.skipped}, nil
}

func (*skippingProber) WithoutNetwork() Prober { return &skippingProber{skipped: true} }

// The network is tried only for a graph where a Shell node asks for it, by its
// own policy or the graph's.
func TestNetworkIsProbedOnlyWhenAskedFor(t *testing.T) {
	shell := func(policy any) graph.NodeDefinition {
		node := graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{"command": "true"}}
		if policy != nil {
			node.Config["policy"] = policy
		}
		return node
	}
	off := map[string]any{"network": "off"}
	for name, tc := range map[string]struct {
		definition graph.Definition
		probed     bool
	}{
		"nothing asked": {graph.Definition{Nodes: map[string]graph.NodeDefinition{"a": shell(nil)}}, false},
		"network on":    {graph.Definition{Nodes: map[string]graph.NodeDefinition{"a": shell(map[string]any{"network": "on"})}}, false},
		"node off":      {graph.Definition{Nodes: map[string]graph.NodeDefinition{"a": shell(nil), "b": shell(off)}}, true},
		"graph off":     {graph.Definition{Policy: off, Nodes: map[string]graph.NodeDefinition{"a": shell(nil)}}, true},
		"unreadable":    {graph.Definition{Nodes: map[string]graph.NodeDefinition{"a": shell("off")}}, true},
	} {
		t.Run(name, func(t *testing.T) {
			if facts := ProbeFactsFor(context.Background(), &skippingProber{}, &tc.definition); facts.UserNamespaces != tc.probed {
				t.Errorf("probed = %v, want %v", facts.UserNamespaces, tc.probed)
			}
		})
	}
}

func TestAuditPermissionsAreNeverApplied(t *testing.T) {
	audit := strings.Replace(reportGraph, "mode: enforce", "mode: audit", 1)
	everything := Facts{Landlock: true, UserNamespaces: true, GitEvidence: true}
	report := build(t, audit, everything, Mechanisms{ShellLauncherChecks: true, ShellWriteConfinement: true, ShellNetworkIsolation: true, AgentWorktreeIntegrationChecks: true})
	if report.Mode != events.PolicyModeAudit {
		t.Fatalf("mode = %s", report.Mode)
	}
	prevented := 0
	for _, n := range report.Nodes {
		for _, p := range n.Permissions {
			if p.Applied {
				t.Errorf("%s.%s applied under audit", n.ID, p.Name)
			}
			if p.State == events.PolicyStatePrevented || p.State == events.PolicyStateContained {
				prevented++
			}
		}
	}
	if prevented == 0 {
		t.Fatal("fixture must offer enforceable states, or the test proves nothing")
	}
}

// Owner decisions D2=A of #376 and D2=A of #407: until T6 enables the launcher
// check (built in T5) together with policy_blocked, Shell `shell: off` and
// `commands` are unenforceable and never applied.
func TestShellLauncherRestrictionsAreNeverAppliedBeforeLauncherChecks(t *testing.T) {
	everything := Facts{Landlock: true, UserNamespaces: true, GitEvidence: true}
	shellOff := strings.Replace(reportGraph, "shell: on", "shell: off", 1)
	report := build(t, shellOff, everything, Mechanisms{ShellWriteConfinement: true, ShellNetworkIsolation: true})
	for _, name := range []string{events.PolicyPermissionShell, events.PolicyPermissionCommands} {
		p := find(t, report, "build", name)
		if p.Request != RequestRestricted {
			t.Fatalf("fixture must restrict %s: %+v", name, p)
		}
		if p.State != events.PolicyStateUnenforceable || p.Applied {
			t.Errorf("%s = %+v, want unenforceable and not applied", name, p)
		}
	}
}

func TestEnforceAppliesOnlyRequestedEnforceableStates(t *testing.T) {
	report := build(t, reportGraph, Facts{GitEvidence: true}, Mechanisms{ShellLauncherChecks: true, AgentWorktreeIntegrationChecks: true})
	if p := find(t, report, "build", "commands"); !p.Applied {
		t.Errorf("commands requested and prevented must be applied: %+v", p)
	}
	if p := find(t, report, "build", "shell"); p.Applied {
		t.Errorf("shell: on restricts nothing and is never applied: %+v", p)
	}
	if p := find(t, report, "build", "paths_write"); p.Applied {
		t.Errorf("a detected state is not applied: %+v", p)
	}
	if p := find(t, report, "coder", "paths_write"); !p.Applied {
		t.Errorf("contained write must be applied in enforce: %+v", p)
	}
}

// Owner decision 2026-12-22 on PR #401: a build that does not refuse an
// isolated Agent's out-of-scope change at integration reports its paths.write
// unenforceable and never applies it, even in enforce mode with every other
// mechanism built.
func TestAgentWorktreeWritesAreNeverAppliedBeforeIntegrationChecks(t *testing.T) {
	everything := Facts{Landlock: true, UserNamespaces: true, GitEvidence: true}
	report := build(t, reportGraph, everything, Mechanisms{ShellLauncherChecks: true, ShellWriteConfinement: true, ShellNetworkIsolation: true})
	if report.Mode != events.PolicyModeEnforce {
		t.Fatalf("fixture must be enforce, mode = %s", report.Mode)
	}
	p := find(t, report, "coder", events.PolicyPermissionPathsWrite)
	if p.Request != RequestRestricted {
		t.Fatalf("fixture must restrict coder writes: %+v", p)
	}
	if p.State != events.PolicyStateUnenforceable || p.Applied {
		t.Errorf("isolated agent paths_write = %+v, want unenforceable and not applied", p)
	}
}

// Network off is held only when nothing the node runs from the graph is left
// with the network: a test_command Gate would be (ADR-0096).
func TestIsolatableNetwork(t *testing.T) {
	loop := func(kind string) *graph.LoopDefinition {
		return &graph.LoopDefinition{Gate: graph.LoopGateDefinition{Config: graph.NodeConfig{"kind": kind}}}
	}
	cases := map[string]struct {
		node graph.NodeDefinition
		want bool
	}{
		"plain":                {graph.NodeDefinition{}, true},
		"isolated worktree":    {graph.NodeDefinition{Config: graph.NodeConfig{"isolation": "worktree"}}, true},
		"a read-only check":    {graph.NodeDefinition{Loop: loop("schema")}, true},
		"a test_command check": {graph.NodeDefinition{Loop: loop("test_command")}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := isolatable(tc.node); got != tc.want {
				t.Errorf("isolatable = %v, want %v", got, tc.want)
			}
		})
	}
}
