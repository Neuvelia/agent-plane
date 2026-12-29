package yamlgraph_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/scope"
)

const policyGraph = `schema_version: 0
id: g
policy:
  mode: enforce
  defaults:
    network: off
    commands: [go, make]
inputs: {}
nodes:
  build:
    type: shell
    config:
      command: go
      args: [build, ./...]
      policy:
        paths: {write: ["bin/**"]}
        commands: [go]
        shell: on
edges: []
outputs: {}
`

// The spec's own example (requirement 1) parses with unquoted on/off and
// yields the documented effective permissions.
func TestParsePolicyFromSpecExample(t *testing.T) {
	definition, err := yamlgraph.Parse([]byte(policyGraph))
	if err != nil {
		t.Fatal(err)
	}
	if result := graph.Validate(definition); result.HasErrors() {
		t.Fatalf("diagnostics: %#v", result.Diagnostics)
	}
	top, err := graph.ReadGraphPolicy(definition.Policy)
	if err != nil || top.Mode != graph.PolicyModeEnforce {
		t.Fatalf("graph policy: %+v %v", top, err)
	}
	got, err := graph.NodePolicy(definition, "build")
	if err != nil {
		t.Fatal(err)
	}
	want := graph.Permissions{
		WritePaths: graph.PathSet{Declared: true, Rules: scope.Rules{"bin/"}},
		Network:    graph.ToggleOff,
		Shell:      graph.ToggleOn,
		Commands:   graph.CommandSet{Declared: true, Names: []string{"go"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("effective = %+v, want %+v", got, want)
	}
}

func TestParsePolicyThatIsNotAMappingFailsWithoutEchoingIt(t *testing.T) {
	for _, block := range []string{"policy: sk_Live9f3Q\n", "policy: [sk_Live9f3Q]\n"} {
		_, err := yamlgraph.Parse([]byte("schema_version: 0\nid: g\n" + block + "inputs: {}\nnodes: {}\nedges: []\noutputs: {}\n"))
		if err == nil || !strings.Contains(err.Error(), "policy must be a mapping") {
			t.Fatalf("%q: err = %v", block, err)
		}
		if strings.Contains(err.Error(), "sk_Live9f3Q") {
			t.Fatalf("error echoes the value: %v", err)
		}
	}
}

func TestPolicyWideningInYAMLNamesNodeAndKey(t *testing.T) {
	text := strings.Replace(policyGraph, "        commands: [go]\n", "        commands: [go, curl]\n", 1)
	definition, err := yamlgraph.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	var errs []graph.Diagnostic
	for _, d := range graph.Validate(definition).Diagnostics {
		if d.Severity == graph.SeverityError {
			errs = append(errs, d)
		}
	}
	if len(errs) != 1 || errs[0].Code != "E_POLICY_WIDENS_DEFAULT" ||
		errs[0].Location.Path != "nodes.build.config.policy.commands" || strings.Contains(errs[0].Message, "curl") {
		t.Fatalf("errors: %#v", errs)
	}
}
