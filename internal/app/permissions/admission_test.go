package permissions

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

func admissionCodes(admission Admission) []string {
	codes := []string{}
	for _, fault := range admission.Faults {
		codes = append(codes, fault.Node+":"+fault.Code)
	}
	return codes
}

// Requirements 9 and 10 on the fixture: in enforce the Shell node's write and
// network requests are unenforceable without a built mechanism and its secret
// is denied; without the integration refusal the isolated Agent's write is
// unenforceable; nodes that request nothing draw nothing.
//
// roadmap: F3.9-AC1
func TestAdmitRefusesWhatEnforceCannotHonor(t *testing.T) {
	admission := Admit(build(t, reportGraph, Facts{GitEvidence: true}, Mechanisms{ShellLauncherChecks: true}))
	want := []string{
		"build:policy_unenforceable", "build:policy_unenforceable", "build:secret_policy_denied",
		"coder:policy_unenforceable", // paths.write, without the integration refusal
		"coder:policy_unenforceable", // network, until the Codex pin (T10)
		"free:policy_unenforceable",  // network off from the defaults
	}
	if got := admissionCodes(admission); !reflect.DeepEqual(got, want) {
		t.Fatalf("faults = %v, want %v", got, want)
	}
	if !reflect.DeepEqual(admission.Denied, map[string]bool{"build": true}) {
		t.Fatalf("denied = %v", admission.Denied)
	}
	for _, fault := range admission.Faults {
		if fault.Path == "" || fault.Suggestion == "" {
			t.Errorf("fault must name where and how to fix it: %+v", fault)
		}
	}
}

// Audit mode blocks nothing and admits every grant (requirement 11).
func TestAdmitInAuditAdmitsEverything(t *testing.T) {
	report, err := BuildForRunner(parse(t, reportGraph), graph.PolicyModeAudit, Machine{})
	if err != nil {
		t.Fatal(err)
	}
	report.Mode = "audit"
	if admission := Admit(report); len(admission.Faults) != 0 || len(admission.Denied) != 0 {
		t.Fatalf("audit refused: %+v", admission)
	}
}

// A runner mode is never lowered by the graph (requirement 4).
func TestBuildForRunnerTakesTheStrongerMode(t *testing.T) {
	document := "schema_version: 0\nid: m\ninputs: {}\npolicy: {mode: audit}\nnodes: {}\nedges: []\noutputs: {}\n"
	for runner, want := range map[graph.PolicyMode]string{"": "audit", graph.PolicyModeAudit: "audit", graph.PolicyModeEnforce: "enforce"} {
		report, err := BuildForRunner(parse(t, document), runner, Machine{})
		if err != nil || report.Mode != want {
			t.Errorf("runner %q: mode %q, err %v; want %q", runner, report.Mode, err, want)
		}
	}
}

// With the integration refusal built, an isolated Agent's write is
// contained and accepted in enforce; only its network is refused.
func TestAdmitAcceptsContainedAgentWritesOnceIntegrationChecksExist(t *testing.T) {
	admission := Admit(build(t, reportGraph, Facts{GitEvidence: true}, Mechanisms{ShellLauncherChecks: true, AgentWorktreeIntegrationChecks: true}))
	coder := []string{}
	for _, fault := range admission.Faults {
		if fault.Node == "coder" {
			coder = append(coder, fault.Path)
		}
	}
	if !reflect.DeepEqual(coder, []string{"nodes.coder.config.policy.network"}) {
		t.Fatalf("coder faults = %v, want only network", coder)
	}
}

// An Agent without isolation has nothing that could refuse its change, so
// enforce fails it and says to isolate it.
//
// roadmap: F3.9-AC1
func TestEnforceAgentPathsWriteRequiresIsolation(t *testing.T) {
	document := "schema_version: 0\nid: a\ninputs: {}\npolicy: {mode: enforce}\nnodes:\n  coder:\n    type: agent\n    config: {adapter: codex, workspace: /repo, task: t, policy: {paths: {write: [\"src/**\"]}}}\nedges: []\noutputs: {}\n"
	for _, git := range []bool{true, false} {
		report, err := BuildForRunner(parse(t, document), graph.PolicyModeEnforce, Machine{
			Facts: Facts{GitEvidence: git}, Mechanisms: Mechanisms{AgentWorktreeIntegrationChecks: true}, WorkTrees: map[string]bool{"coder": true},
		})
		if err != nil {
			t.Fatal(err)
		}
		faults := Admit(report).Faults
		if len(faults) != 1 || faults[0].Code != CodeUnenforceable || !strings.Contains(faults[0].Suggestion, "set isolation: worktree") {
			t.Errorf("git %t: faults = %+v", git, faults)
		}
	}
}

// Requirement 10 (#455 decision 1 = A): in enforce mode a node that holds a
// secret and works where no Git evidence can show what it changed is refused,
// and its secret denied. A Git work tree root or an isolated worktree is
// accepted, a node without a secret is not concerned, and audit mode admits all.
//
// roadmap: F3.9-AC12
func TestAdmitRefusesASecretWhoseWorkspaceCannotBeScanned(t *testing.T) {
	const document = "schema_version: 0\nid: s\ninputs: {}\nsecrets: {tok: {secret_ref: env/TOK}}\npolicy: {defaults: {network: on}}\nnodes:\n" +
		"  holder: {type: shell, config: {command: /bin/true, secret_env: {TOK: tok}}}\n" +
		"  plain: {type: shell, config: {command: /bin/true}}\nedges: []\noutputs: {}\n"
	refused := []string{"holder:policy_unenforceable", "holder:secret_policy_denied"}
	for name, tc := range map[string]struct {
		mode    graph.PolicyMode
		machine Machine
		want    []string
	}{
		"no work tree":          {graph.PolicyModeEnforce, Machine{Facts: Facts{GitEvidence: true}}, refused},
		"no git evidence":       {graph.PolicyModeEnforce, Machine{WorkTrees: map[string]bool{"holder": true}}, refused},
		"only the other's tree": {graph.PolicyModeEnforce, Machine{Facts: Facts{GitEvidence: true}, WorkTrees: map[string]bool{"plain": true}}, refused},
		"observable":            {graph.PolicyModeEnforce, Machine{Facts: Facts{GitEvidence: true}, WorkTrees: map[string]bool{"holder": true}}, []string{}},
		"audit":                 {graph.PolicyModeAudit, Machine{}, []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			report, err := BuildForRunner(parse(t, document), tc.mode, tc.machine)
			if err != nil {
				t.Fatal(err)
			}
			admission := Admit(report)
			if got := admissionCodes(admission); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("faults = %v, want %v", got, tc.want)
			}
			if len(tc.want) == 0 {
				return
			}
			fault := admission.Faults[0]
			if fault.Path != "nodes.holder.config.secret_env" || !strings.Contains(fault.Message, `"holder"`) || !strings.Contains(fault.Suggestion, "root of a Git work tree") || !strings.Contains(fault.Suggestion, "isolation: worktree") {
				t.Errorf("fault must name the node and the remedy: %+v", fault)
			}
		})
	}
}

// The report warns in both modes about the node whose secret nothing can be
// searched for, and not about a node that a resume keeps: it gets no secret.
//
// roadmap: F3.8-AC12
func TestReportWarnsAboutASecretThatCannotBeSearchedFor(t *testing.T) {
	const document = "schema_version: 0\nid: s\ninputs: {}\nsecrets: {tok: {secret_ref: env/TOK}}\nnodes:\n" +
		"  holder: {type: agent, config: {adapter: claude, workspace: /w, task: t, secret_env: {ANTHROPIC_API_KEY: tok}}}\n" +
		"  plain: {type: shell, config: {command: /bin/true}}\nedges: []\noutputs: {}\n"
	searchable := Machine{Facts: Facts{GitEvidence: true}, WorkTrees: map[string]bool{"holder": true}}
	for name, tc := range map[string]struct {
		mode    graph.PolicyMode
		machine Machine
		warned  bool
	}{
		"audit":      {graph.PolicyModeAudit, Machine{}, true},
		"enforce":    {graph.PolicyModeEnforce, Machine{}, true},
		"searchable": {graph.PolicyModeAudit, searchable, false},
		"kept":       {graph.PolicyModeAudit, Machine{Idle: []string{"holder"}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			report, err := BuildForRunner(parse(t, document), tc.mode, tc.machine)
			if err != nil {
				t.Fatal(err)
			}
			holder, plain := report.Nodes[0], report.Nodes[1]
			if warned := len(holder.Warnings) == 1 && holder.Warnings[0].Code == CodeSecretSearchUnobserved && strings.Contains(holder.Warnings[0].Message, "its workspace at the root") &&
				strings.Contains(holder.Warnings[0].Message, "A Git that does not answer in time gives the same warning"); warned != tc.warned {
				t.Errorf("warnings of the holder = %v, want warned %t", holder.Warnings, tc.warned)
			}
			if len(plain.Warnings) != 0 {
				t.Errorf("warnings of a node without a secret = %v", plain.Warnings)
			}
		})
	}
}

// An Agent's secret follows the same rules as a Shell step's; the report lists
// it by name and the remedy names the Agent's own directory key.
//
// roadmap: F3.8-AC5
func TestAdmitTreatsAnAgentSecretLikeAShellSecret(t *testing.T) {
	const document = "schema_version: 0\nid: s\ninputs: {}\nsecrets: {tok: {secret_ref: env/TOK}}\npolicy: {defaults: {network: on}}\nnodes:\n" +
		"  holder: {type: agent, config: {adapter: claude, workspace: /w, task: t, secret_env: {ANTHROPIC_API_KEY: tok}}}\nedges: []\noutputs: {}\n"
	report, err := BuildForRunner(parse(t, document), graph.PolicyModeEnforce, Machine{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(report.Nodes[0].Secrets, []string{"tok"}) {
		t.Fatalf("secrets = %v", report.Nodes[0].Secrets)
	}
	admission := Admit(report)
	if len(admission.Faults) == 0 || !admission.Denied["holder"] || !strings.Contains(admission.Faults[0].Suggestion, "with its workspace at the root") {
		t.Fatalf("admission = %+v", admission)
	}
}
