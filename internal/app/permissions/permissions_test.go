package permissions

import (
	"context"
	"errors"
	"strings"
	"testing"

	"agentplane/internal/adapter/yamlgraph"
	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
)

const reportGraph = `schema_version: 0
id: report
inputs: {}
secrets:
  token: {secret_ref: env/AGENTPLANE_REPORT_TOKEN}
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

func build(t *testing.T, document string, facts Facts, mechanisms Mechanisms) Report {
	t.Helper()
	report, err := Build(parse(t, document), facts, mechanisms)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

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

func TestShellDecisionTable(t *testing.T) {
	cases := []struct {
		name       string
		facts      Facts
		mechanisms Mechanisms
		permission string
		want       string
	}{
		{"shell is unenforceable without the launcher check", Facts{Landlock: true, UserNamespaces: true, GitEvidence: true}, Mechanisms{ShellWriteConfinement: true, ShellNetworkIsolation: true}, events.PolicyPermissionShell, events.PolicyStateUnenforceable},
		{"commands are unenforceable without the launcher check", Facts{Landlock: true, UserNamespaces: true, GitEvidence: true}, Mechanisms{ShellWriteConfinement: true, ShellNetworkIsolation: true}, events.PolicyPermissionCommands, events.PolicyStateUnenforceable},
		{"shell is prevented by the launcher everywhere", Facts{}, Mechanisms{ShellLauncherChecks: true}, events.PolicyPermissionShell, events.PolicyStatePrevented},
		{"commands are prevented by the launcher everywhere", Facts{}, Mechanisms{ShellLauncherChecks: true}, events.PolicyPermissionCommands, events.PolicyStatePrevented},
		{"writes are detected where Git evidence works", Facts{GitEvidence: true, Landlock: true}, Mechanisms{}, events.PolicyPermissionPathsWrite, events.PolicyStateDetected},
		{"writes are unobserved without Git evidence", Facts{}, Mechanisms{}, events.PolicyPermissionPathsWrite, events.PolicyStateUnobserved},
		{"writes are prevented with Landlock and its helper", Facts{Landlock: true}, Mechanisms{ShellWriteConfinement: true}, events.PolicyPermissionPathsWrite, events.PolicyStatePrevented},
		{"a Landlock fact without the helper prevents nothing", Facts{Landlock: true, GitEvidence: true}, Mechanisms{}, events.PolicyPermissionPathsWrite, events.PolicyStateDetected},
		{"the helper without Landlock falls back to detection", Facts{GitEvidence: true}, Mechanisms{ShellWriteConfinement: true}, events.PolicyPermissionPathsWrite, events.PolicyStateDetected},
		{"network is unenforceable without a mechanism", Facts{UserNamespaces: true}, Mechanisms{}, events.PolicyPermissionNetwork, events.PolicyStateUnenforceable},
		{"network is prevented with namespaces and their helper", Facts{UserNamespaces: true}, Mechanisms{ShellNetworkIsolation: true}, events.PolicyPermissionNetwork, events.PolicyStatePrevented},
		{"network stays unenforceable where namespaces are restricted", Facts{}, Mechanisms{ShellNetworkIsolation: true}, events.PolicyPermissionNetwork, events.PolicyStateUnenforceable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := (subject{nodeType: "shell", facts: tc.facts, mechanism: tc.mechanisms}).state(tc.permission); got != tc.want {
				t.Errorf("state = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestAgentDecisionTable(t *testing.T) {
	cases := []struct {
		name       string
		worktree   bool
		facts      Facts
		mechanisms Mechanisms
		permission string
		want       string
	}{
		{"isolated writes are contained with the integration refusal", true, Facts{}, Mechanisms{AgentWorktreeIntegrationChecks: true}, events.PolicyPermissionPathsWrite, events.PolicyStateContained},
		{"isolated writes are unenforceable before the integration refusal", true, Facts{GitEvidence: true}, Mechanisms{}, events.PolicyPermissionPathsWrite, events.PolicyStateUnenforceable},
		{"shared-workspace writes are detected", false, Facts{GitEvidence: true}, Mechanisms{AgentWorktreeIntegrationChecks: true}, events.PolicyPermissionPathsWrite, events.PolicyStateDetected},
		{"shared-workspace writes without Git are unobserved", false, Facts{}, Mechanisms{}, events.PolicyPermissionPathsWrite, events.PolicyStateUnobserved},
		{"shell is unenforceable", true, Facts{GitEvidence: true}, Mechanisms{AgentWorktreeIntegrationChecks: true}, events.PolicyPermissionShell, events.PolicyStateUnenforceable},
		{"commands are unenforceable", true, Facts{GitEvidence: true}, Mechanisms{AgentWorktreeIntegrationChecks: true}, events.PolicyPermissionCommands, events.PolicyStateUnenforceable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := (subject{nodeType: "agent", worktree: tc.worktree, facts: tc.facts, mechanism: tc.mechanisms}).state(tc.permission); got != tc.want {
				t.Errorf("state = %s, want %s", got, tc.want)
			}
		})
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
	if p := find(t, report, "build", "paths_write"); p.State != events.PolicyStateUnobserved || p.Applied {
		t.Errorf("paths_write = %+v", p)
	}
	if ProbeFacts(context.Background(), nil) != (Facts{}) {
		t.Error("a nil prober must yield no facts")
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

// Owner decision 2026-12-22 on PR #401: until T7 refuses an isolated Agent's
// out-of-scope change at integration, its paths.write is unenforceable and
// never applied, even in enforce mode with every other mechanism built.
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
