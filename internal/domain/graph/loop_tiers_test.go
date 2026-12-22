package graph

import (
	"reflect"
	"testing"
)

func tieredDefinition(maxAttempts int, tiers []LoopTier) *Definition {
	return &Definition{
		ID: "tiers", Inputs: map[string]InputDefinition{}, Edges: []EdgeDefinition{}, Outputs: map[string]OutputDefinition{},
		Nodes: map[string]NodeDefinition{"work": {
			Type:    "agent",
			Config:  NodeConfig{"allowed_paths": []any{"src"}},
			Outputs: map[string]PortDefinition{"raw_metadata": {Type: ValueTypeJSON, Required: true}},
			Loop: &LoopDefinition{
				MaxAttempts: maxAttempts,
				Tiers:       tiers,
				Gate:        LoopGateDefinition{Inputs: map[string]PortDefinition{"candidate": {Type: ValueTypeJSON, Required: true}}, Config: NodeConfig{"check_id": "q", "kind": "json_predicate"}},
				Bindings:    []LoopBinding{{From: "candidate.outputs.raw_metadata", To: "gate.inputs.candidate"}},
			},
		}},
	}
}

func errorsAt(result ValidationResult) map[string]string {
	found := map[string]string{}
	for _, d := range result.Diagnostics {
		if d.Severity == SeverityError {
			found[d.Location.Path] = d.Code
		}
	}
	return found
}

func TestLoopTiersValidation(t *testing.T) {
	const at = "nodes.work.loop.tiers"
	tests := map[string]struct {
		max   int
		tiers []LoopTier
		want  map[string]string
	}{
		"sum equals max_attempts":           {5, []LoopTier{{Adapter: "codex", Attempts: 3}, {Adapter: "claude", Attempts: 2}}, map[string]string{}},
		"sum equals the default budget":     {0, []LoopTier{{Adapter: "codex", Attempts: 2}, {Adapter: "claude", Attempts: 1}}, map[string]string{}},
		"empty tier config":                 {1, []LoopTier{{Adapter: "codex", Attempts: 1, Config: NodeConfig{}}}, map[string]string{}},
		"sum below max_attempts":            {4, []LoopTier{{Adapter: "codex", Attempts: 2}, {Adapter: "claude", Attempts: 1}}, map[string]string{at: "E_LOOP_TIERS_BUDGET"}},
		"sum above max_attempts":            {2, []LoopTier{{Adapter: "codex", Attempts: 2}, {Adapter: "claude", Attempts: 1}}, map[string]string{at: "E_LOOP_TIERS_BUDGET"}},
		"sum differs from the default":      {0, []LoopTier{{Adapter: "codex", Attempts: 4}}, map[string]string{at: "E_LOOP_TIERS_BUDGET"}},
		"empty list":                        {3, []LoopTier{}, map[string]string{at: "E_LOOP_INVALID"}},
		"zero attempts":                     {3, []LoopTier{{Adapter: "codex", Attempts: 3}, {Adapter: "claude"}}, map[string]string{at + "[1].attempts": "E_LOOP_INVALID"}},
		"eleven attempts":                   {3, []LoopTier{{Adapter: "codex", Attempts: 11}}, map[string]string{at + "[0].attempts": "E_LOOP_INVALID"}},
		"missing adapter":                   {3, []LoopTier{{Attempts: 3}}, map[string]string{at + "[0].adapter": "E_LOOP_INVALID"}},
		"tier config no adapter interprets": {3, []LoopTier{{Adapter: "codex", Attempts: 3, Config: NodeConfig{"environment_refs": []any{"KEY"}}}}, map[string]string{at + "[0].config": "E_LOOP_INVALID"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := errorsAt(Validate(tieredDefinition(tt.max, tt.tiers))); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("errors = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLoopTiersRejectASecondAdapterSourceAndAShellProducer(t *testing.T) {
	tiers := []LoopTier{{Adapter: "codex", Attempts: 3}}
	both := tieredDefinition(3, tiers)
	both.Nodes["work"].Config["adapter"] = "codex"
	shell := tieredDefinition(3, tiers)
	node := shell.Nodes["work"]
	node.Type = "shell"
	shell.Nodes["work"] = node
	for name, def := range map[string]*Definition{"config.adapter": both, "shell": shell} {
		if got := errorsAt(Validate(def)); got["nodes.work.loop.tiers"] != "E_LOOP_INVALID" {
			t.Errorf("%s: errors = %v", name, got)
		}
	}
}

func TestTierNodesNameEveryAdapterAndLeaveTheNodeUnchanged(t *testing.T) {
	node := tieredDefinition(3, []LoopTier{{Adapter: "codex", Attempts: 2}, {Adapter: "claude", Attempts: 1}}).Nodes["work"]
	views := node.TierNodes()
	if len(views) != 2 || views[0].Config["adapter"] != "codex" || views[1].Config["adapter"] != "claude" {
		t.Fatalf("views = %+v", views)
	}
	for _, view := range views {
		if view.Loop.Tiers != nil || view.Loop.Attempts() != 3 {
			t.Fatalf("a tier view must be an ordinary loop node: %+v", view.Loop)
		}
	}
	if _, changed := node.Config["adapter"]; changed || len(node.Loop.Tiers) != 2 {
		t.Fatal("TierNodes changed the node")
	}
}

func TestTierNodesOfANodeWithoutTiersIsTheNode(t *testing.T) {
	node := NodeDefinition{Type: "agent", Config: NodeConfig{"adapter": "codex"}}
	if got := node.TierNodes(); len(got) != 1 || !reflect.DeepEqual(got[0], node) {
		t.Fatalf("views = %+v", got)
	}
}
