package runtime_test

import (
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// The policy.human_gate_at threshold and the approval level read network: on
// with one rule: a producer is refused at threshold L3 without a Human node
// exactly when the approval behind it is at L3.
//
// roadmap: F3.9d-AC9
func TestThresholdAndApprovalLevelAgreeOnNetwork(t *testing.T) {
	on, off := map[string]any{"network": "on"}, map[string]any{"network": "off"}
	cases := map[string]struct {
		node     string
		own      map[string]any
		defaults map[string]any
		want     bool
	}{
		"shell on":                 {node: "shell", own: on, want: true},
		"shell on from defaults":   {node: "shell", defaults: on, want: true},
		"shell off over default":   {node: "shell", own: off, defaults: on},
		"shell off":                {node: "shell", own: off},
		"shell absent":             {node: "shell", own: map[string]any{}},
		"agent on":                 {node: "agent", own: on, want: true},
		"agent on from defaults":   {node: "agent", defaults: on, want: true},
		"agent absent":             {node: "agent", own: map[string]any{}},
		"agent off, audit records": {node: "agent", own: off},
	}
	for name, tc := range cases {
		for _, mode := range []graph.PolicyMode{graph.PolicyModeAudit, graph.PolicyModeEnforce} {
			if mode == graph.PolicyModeEnforce && tc.node == "agent" && tc.own["network"] == "off" {
				continue // enforce mode refuses it before the run: no level to compare
			}
			t.Run(name+" "+string(mode), func(t *testing.T) {
				d := producerThenHuman(t.TempDir(), tc.own)
				maker := d.Nodes["make"]
				if tc.node == "agent" {
					maker.Type = "agent"
					maker.Config = graph.NodeConfig{"task": "do it", "policy": tc.own}
					d.Nodes["make"] = maker
				}
				d.Policy = graph.PolicyConfig{}
				if tc.defaults != nil {
					d.Policy["defaults"] = tc.defaults
				}
				level := approvalLevel(t, d, evidencedShell(nil), heldOptions(mode))
				declared := level.Level == events.BlastRadiusL3 &&
					slices.ContainsFunc(level.Reasons, func(r events.BlastRadiusReason) bool { return r.Code == events.BlastRadiusPermissionDeclared })
				refused := refusedAtL3(d)
				if declared != tc.want || refused != tc.want {
					t.Fatalf("approval L3 = %v, threshold refuses = %v, want %v; level %+v", declared, refused, tc.want, level)
				}
			})
		}
	}
}

// refusedAtL3 reports whether the producer of d, without its Human node, is
// refused at threshold L3.
func refusedAtL3(d *graph.Definition) bool {
	alone := *d
	alone.Nodes = map[string]graph.NodeDefinition{"make": d.Nodes["make"]}
	alone.Edges = []graph.EdgeDefinition{}
	alone.Policy = graph.PolicyConfig{"human_gate_at": "L3"}
	if defaults, ok := d.Policy["defaults"]; ok {
		alone.Policy["defaults"] = defaults
	}
	return slices.ContainsFunc(graph.Validate(&alone).Diagnostics, func(found graph.Diagnostic) bool {
		return found.Code == "E_POLICY_HUMAN_GATE_MISSING"
	})
}
