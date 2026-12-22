package permissions

import (
	"reflect"
	"testing"

	"agentplane/internal/domain/graph"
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
// is denied; the isolated Agent's write is unenforceable until T7 builds the
// integration refusal; nodes that request nothing draw nothing.
func TestAdmitRefusesWhatEnforceCannotHonor(t *testing.T) {
	admission := Admit(build(t, reportGraph, Facts{GitEvidence: true}, Mechanisms{ShellLauncherChecks: true}))
	want := []string{
		"build:policy_unenforceable", "build:policy_unenforceable", "build:secret_policy_denied",
		"coder:policy_unenforceable", // paths.write, until the integration refusal (T7)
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
	report, err := BuildForRunner(parse(t, reportGraph), graph.PolicyModeAudit, Facts{}, Mechanisms{})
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
		report, err := BuildForRunner(parse(t, document), runner, Facts{}, Mechanisms{})
		if err != nil || report.Mode != want {
			t.Errorf("runner %q: mode %q, err %v; want %q", runner, report.Mode, err, want)
		}
	}
}

// With the T7 integration refusal built, an isolated Agent's write is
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
