package graph_test

import (
	"fmt"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/fields"
	"github.com/Neuvelia/tarmind/internal/fields/fieldstest"
)

// subFields returns the nested fields of the keyed group key in fs.
func subFields(t *testing.T, fs []fields.Field, key string) []fields.Field {
	t.Helper()
	for _, f := range fs {
		if f.Key == key && f.Kind == fields.Group {
			return f.Fields
		}
	}
	t.Fatalf("no group %q", key)
	return nil
}

// policyAt runs ReadNodePolicy on a mapping placed under path (outermost key
// first), so each nested level is proven against the validator that owns it.
func policyAt(path ...string) func(graph.NodeDefinition) error {
	return func(n graph.NodeDefinition) error {
		var value any = map[string]any(n.Config)
		for i := len(path) - 1; i >= 0; i-- {
			value = map[string]any{path[i]: value}
		}
		_, err := graph.ReadNodePolicy(value)
		return err
	}
}

func TestNodePolicyFieldsEqualTheValidator(t *testing.T) {
	policy := graph.NodePolicyField()
	if policy.Key != "policy" || policy.Kind != fields.Group {
		t.Fatalf("policy field = %+v", policy)
	}
	fieldstest.PinKeys(t, policy.Fields, "paths", "network", "shell", "commands")
	fieldstest.Run(t, fieldstest.Spec{
		Fields: policy.Fields,
		Base:   graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{}},
		Samples: map[string]any{
			"node.config.policy.paths":    map[string]any{"write": []any{"out/**"}},
			"node.config.policy.network":  "off",
			"node.config.policy.shell":    "on",
			"node.config.policy.commands": []any{"go", "/usr/bin/make"},
		},
		Validate: policyAt(),
	})
	paths := subFields(t, policy.Fields, "paths")
	fieldstest.PinKeys(t, paths, "write")
	fieldstest.Run(t, fieldstest.Spec{
		Fields:   paths,
		Base:     graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{}},
		Samples:  map[string]any{"node.config.policy.paths.write": []any{"out/**", "README.md"}},
		Validate: policyAt("paths"),
	})
}

func TestPolicyFieldsEqualTheValidator(t *testing.T) {
	top := graph.PolicyFields()
	fieldstest.PinKeys(t, top, "mode", "defaults", "human_gate_at")
	fieldstest.Run(t, fieldstest.Spec{
		Fields:  top,
		Base:    graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{}},
		Samples: map[string]any{"policy.mode": "enforce", "policy.defaults": map[string]any{"network": "off"}, "policy.human_gate_at": "L3"},
		Validate: func(n graph.NodeDefinition) error {
			_, err := graph.ReadGraphPolicy(graph.PolicyConfig(n.Config))
			return err
		},
	})
	defaults := subFields(t, top, "defaults")
	node := graph.NodePolicyField().Fields
	if len(defaults) != len(node) {
		t.Fatalf("defaults and node policy describe different keys: %d vs %d", len(defaults), len(node))
	}
	for i := range defaults {
		if defaults[i].Key != node[i].Key || defaults[i].Kind != node[i].Kind || fmt.Sprint(defaults[i].Enum) != fmt.Sprint(node[i].Enum) {
			t.Errorf("defaults.%s differs from the node policy field", defaults[i].Key)
		}
	}
}
