package yamlgraph_test

import (
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"reflect"
	"strings"
	"testing"
)

func TestLoopBudgetParsing(t *testing.T) {
	for _, value := range []string{"null", "0", "-1", "11", "1.5", "\"2\""} {
		_, err := yamlgraph.Parse([]byte("schema_version: 0\nnodes:\n  work:\n    type: agent\n    loop:\n      max_attempts: " + value + "\n"))
		if err == nil {
			t.Errorf("accepted budget %s", value)
		}
	}
	for _, value := range []string{"", "max_attempts: 1", "max_attempts: 10"} {
		d, err := yamlgraph.Parse([]byte("schema_version: 0\nnodes:\n  work:\n    type: agent\n    loop: {" + value + "}\n"))
		if err != nil {
			t.Fatal(err)
		}
		if d.Nodes["work"].Loop.Attempts() < 1 {
			t.Fatal("missing budget")
		}
	}
	for _, field := range []string{"loop: {}", "type: gate", "outputs: {}", "unknown: true"} {
		_, err := yamlgraph.Parse([]byte("schema_version: 0\nnodes:\n  work:\n    type: agent\n    loop:\n      gate:\n        " + field + "\n"))
		if err == nil {
			t.Errorf("accepted embedded gate %s", field)
		}
	}
}
func TestLoopNilRoundTrip(t *testing.T) {
	d := &graph.Definition{SchemaVersion: 0, Nodes: map[string]graph.NodeDefinition{"work": {Type: "agent"}}}
	b, err := yamlgraph.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "loop") {
		t.Fatal(string(b))
	}
	d2, err := yamlgraph.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := yamlgraph.SemanticVersion(d)
	c, _ := yamlgraph.SemanticVersion(d2)
	if a != c {
		t.Fatal(a, c)
	}
}
func TestLoopValidationBindings(t *testing.T) {
	base := `schema_version: 0
id: loop
inputs: {}
nodes:
  work:
    type: agent
    config: {allowed_paths: []}
    outputs: {candidate: {type: json}}
    loop:
      gate:
        inputs: {value: {type: json, required: true}}
        config: {check_id: check, kind: json_predicate}
      bindings: [{from: candidate.outputs.candidate, to: gate.inputs.value}]
edges: []
outputs: {}
`
	for _, tt := range []struct{ name, old, new string }{
		{"valid", "none", "none"},
		{"no-candidate", "candidate.outputs.candidate", "node.inputs.candidate"},
		{"wrong-source", "candidate.outputs.candidate", "other.outputs.candidate"},
		{"unknown-port", "candidate.outputs.candidate", "candidate.outputs.unknown"},
		{"wrong-target", "gate.inputs.value", "work.inputs.value"},
		{"type-mismatch", "value: {type: json", "value: {type: string"},
		{"missing-required", "bindings: [{from: candidate.outputs.candidate, to: gate.inputs.value}]", "bindings: []"},
		{"duplicate", "bindings: [{from: candidate.outputs.candidate, to: gate.inputs.value}]", "bindings: [{from: candidate.outputs.candidate, to: gate.inputs.value}, {from: candidate.outputs.candidate, to: gate.inputs.value}]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d, err := yamlgraph.Parse([]byte(strings.Replace(base, tt.old, tt.new, 1)))
			if err != nil {
				t.Fatal(err)
			}
			if graph.Validate(d).Valid() != (tt.name == "valid") {
				t.Fatal(graph.Validate(d))
			}
		})
	}
}
func TestOpenMetadataUnchangedByLoopParsing(t *testing.T) {
	_, err := yamlgraph.Parse([]byte("schema_version: 0\nmetadata: {loop: null, max_attempts: 0}\nnodes: {}\n"))
	if err != nil {
		t.Fatal(err)
	}
}
func TestNilLoopPreservesFrozenSchemaZeroBytes(t *testing.T) {
	// Frozen pre-F1.6 schema-v0 encoding; omitted loop must add no bytes.
	d := &graph.Definition{SchemaVersion: 0, ID: "stable", Inputs: map[string]graph.InputDefinition{}, Nodes: map[string]graph.NodeDefinition{"work": {Type: "shell", Config: graph.NodeConfig{"command": "true"}}}, Edges: []graph.EdgeDefinition{}, Outputs: map[string]graph.OutputDefinition{}}
	b, err := yamlgraph.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	frozen := "schema_version: 0\nid: stable\ninputs: {}\nnodes:\n    work:\n        type: shell\n        config:\n            command: \"true\"\nedges: []\noutputs: {}\n"
	if string(b) != frozen {
		t.Fatalf("nil-loop encoding changed: %s", b)
	}
}
func TestLoopMergedBudgetPresence(t *testing.T) {
	for _, document := range []string{
		"schema_version: 0\nmetadata: &defaults {max_attempts: 0}\nnodes: {work: {type: agent, loop: {<<: *defaults}}}",
		"schema_version: 0\nmetadata: &defaults {max_attempts: null}\nnodes: {work: {type: agent, loop: {<<: *defaults}}}",
		"schema_version: 0\nmetadata: &nodes {work: {type: agent, loop: {max_attempts: 0}}}\nnodes: {<<: *nodes}",
	} {
		if _, err := yamlgraph.Parse([]byte(document)); err == nil {
			t.Fatal("merged invalid budget accepted")
		}
	}
}

func TestLoopProducerTypes(t *testing.T) {
	doc := func(typ, config string) *graph.Definition {
		d, err := yamlgraph.Parse([]byte("schema_version: 0\nid: l\ninputs: {}\nnodes:\n  work:\n    type: " + typ + "\n    config: " + config + "\n    outputs: {out: {type: json}}\n    loop:\n      gate:\n        inputs: {v: {type: json, required: true}}\n        config: {check_id: c, kind: json_predicate}\n      bindings: [{from: candidate.outputs.out, to: gate.inputs.v}]\nedges: []\noutputs: {}\n"))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	for _, tt := range []struct {
		name string
		d    *graph.Definition
		ok   bool
	}{
		{"agent with allowed_paths", doc("agent", "{allowed_paths: []}"), true},
		{"agent without allowed_paths", doc("agent", "{}"), false},
		{"shell without allowed_paths", doc("shell", "{}"), true},
		{"gate producer", doc("gate", "{}"), false},
		{"human producer", doc("human", "{}"), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := graph.Validate(tt.d).Valid(); got != tt.ok {
				t.Fatalf("valid=%v want %v: %v", got, tt.ok, graph.Validate(tt.d))
			}
		})
	}
}

func TestShellLoopRejectsChangedFilesScopeGate(t *testing.T) {
	d, err := yamlgraph.Parse([]byte("schema_version: 0\nid: l\ninputs: {}\nnodes:\n  work:\n    type: shell\n    outputs: {out: {type: json}}\n    loop:\n      gate:\n        inputs: {v: {type: json, required: true}}\n        config: {check_id: c, kind: changed_files_scope}\n      bindings: [{from: candidate.outputs.out, to: gate.inputs.v}]\nedges: []\noutputs: {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if graph.Validate(d).Valid() {
		t.Fatal("changed_files_scope gate must require an Agent producer")
	}
}

const tieredLoop = `schema_version: 0
id: tiers
inputs: {}
nodes:
  work:
    type: agent
    config: {allowed_paths: []}
    outputs: {candidate: {type: json}}
    loop:
      max_attempts: 3
      tiers:
        - {adapter: codex, attempts: 2}
        - {adapter: claude, attempts: 1}
      gate:
        inputs: {value: {type: json, required: true}}
        config: {check_id: check, kind: json_predicate}
      bindings: [{from: candidate.outputs.candidate, to: gate.inputs.value}]
edges: []
outputs: {}
`

func TestLoopTiersRoundTripAndAreSemantic(t *testing.T) {
	version := func(text string) string {
		t.Helper()
		d, err := yamlgraph.Parse([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		if !graph.Validate(d).Valid() {
			t.Fatal(graph.Validate(d))
		}
		encoded, err := yamlgraph.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		again, err := yamlgraph.Parse(encoded)
		if err != nil {
			t.Fatal(err)
		}
		want := []graph.LoopTier{{Adapter: d.Nodes["work"].Loop.Tiers[0].Adapter, Attempts: 2}, {Adapter: d.Nodes["work"].Loop.Tiers[1].Adapter, Attempts: 1}}
		if got := again.Nodes["work"].Loop.Tiers; !reflect.DeepEqual(got, want) {
			t.Fatalf("tiers = %+v, want %+v", got, want)
		}
		v, err := yamlgraph.SemanticVersion(again)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	swapped := strings.NewReplacer("codex", "claude", "claude", "codex").Replace(tieredLoop)
	if version(tieredLoop) == version(swapped) {
		t.Fatal("the order of the tiers must change the semantic version")
	}
}

func TestLoopTiersParsingRejectsMalformedLists(t *testing.T) {
	list := "\n        - {adapter: codex, attempts: 2}\n        - {adapter: claude, attempts: 1}"
	for name, replacement := range map[string]string{
		"null":                " null",
		"empty":               " []",
		"mapping":             " {adapter: codex, attempts: 3}",
		"null attempts":       " [{adapter: codex, attempts: null}]",
		"fractional attempts": " [{adapter: codex, attempts: 3.0}]",
		"quoted attempts":     ` [{adapter: codex, attempts: "3"}]`,
		"missing attempts":    " [{adapter: codex}]",
		"unknown key":         " [{adapter: codex, attempts: 3, model: m}]",
	} {
		t.Run(name, func(t *testing.T) {
			text := strings.Replace(tieredLoop, list, replacement, 1)
			if text == tieredLoop {
				t.Fatal("the replacement did not apply")
			}
			if _, err := yamlgraph.Parse([]byte(text)); err == nil {
				t.Fatalf("accepted tiers:%s", replacement)
			}
		})
	}
}

// F1.4c: the block is parsed strictly, so no spelling of it is dropped silently.
func TestLoopBaselineParsesStrictlyAndRoundTrips(t *testing.T) {
	parse := func(baseline string) (*graph.Definition, error) {
		return yamlgraph.Parse([]byte("schema_version: 0\nnodes:\n  work:\n    type: shell\n    loop:\n      baseline: " + baseline + "\n"))
	}
	for _, bad := range []string{"null", "red", "[]", "{require: red, extra: 1}", "{require: [red]}", "{require: red, golden_patch: null}", `{require: red, golden_patch: ""}`, "{require: red, golden_patch: 1}"} {
		if _, err := parse(bad); err == nil {
			t.Errorf("accepted baseline %s", bad)
		}
	}
	for text, want := range map[string]graph.LoopBaseline{
		"{require: red}":                        {Require: "red"},
		"{}":                                    {}, // graph.Validate reports the missing require
		"{require: red, golden_patch: /p.diff}": {Require: "red", GoldenPatch: "/p.diff"},
	} {
		d, err := parse(text)
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		encoded, err := yamlgraph.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		again, err := yamlgraph.Parse(encoded)
		if err != nil {
			t.Fatal(err)
		}
		if got := again.Nodes["work"].Loop.Baseline; got == nil || *got != want {
			t.Errorf("%s: round trip = %+v, want %+v", text, got, want)
		}
	}
}
