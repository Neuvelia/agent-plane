package yamlgraph_test

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
)

// roadmap: F0.2-AC2
//
// These messages also pin the wording of the YAML library: a changed wording
// loses the field name or the kind of value here.
func TestParseTypeErrorsSpeakToTheGraphAuthor(t *testing.T) {
	for name, test := range map[string]struct{ body, want string }{
		"list for a mapping":        {"nodes: [1]", "line 2: nodes: expected a mapping, found a list"},
		"scalar for a list":         {"edges: SK-SECRET-value", "line 2: edges: expected a list, found text"},
		"number for a mapping":      {"inputs: 5", "line 2: inputs: expected a mapping, found a whole number"},
		"date for a mapping":        {"outputs: 2020-01-01", "line 2: outputs: expected a mapping, found a date"},
		"nested field":              {"nodes:\n  a:\n    inputs:\n      p: {required: maybe}", "line 5: nodes.a.inputs.p.required: expected true or false, found text"},
		"named string type":         {"edges:\n  - from: a\n    to: [1]", "line 4: edges[0].to: expected text, found a list"},
		"number out of range":       {"nodes: {a: {loop: {max_attempts: 1e30}}}", "line 2: nodes.a.loop.max_attempts: expected a whole number, found a number that is out of range"},
		"custom tag is not echoed":  {"id: !SK-SECRET [a]", "line 2: expected text, found a value with a custom tag"},
		"value against its own tag": {"nodes: {a: {loop: {max_attempts: !!int SK-SECRET}}}", "line 2: nodes.a.loop.max_attempts: expected a whole number because of the explicit type tag, found text"},
		"list as a key":             {"nodes: {a: {config: {? [SK-SECRET] : 1}}}", "line 2: mapping key: expected text, found a list"},
		"list as a free key":        {"nodes: {a: {config: {x: {? [SK-SECRET] : 1}}}}", "line 2: mapping key: expected a single value, found a list or a mapping"},
		"two free keys":             {"metadata: {x: {? [a] : 1}, y: {? [b] : 1}}", "mapping key: expected a single value, found a list or a mapping"},
		"merge over a list key":     {"metadata: {x: {<<: {b: 1}, ? [b] : 1}}", "line 2: mapping key: expected a single value, found a list or a mapping"},
		"bad binary":                {"metadata: {x: !!binary '%%%'}", "a value marked as binary data is not valid base64"},
		"custom unmarshaler":        {"secrets: [SK-SECRET]", "line 2: secrets must be a mapping of secret names to {secret_ref: provider/name}"},
		"unknown field":             {"nodes:\n  a:\n    colour: red", `line 4: nodes.a: unknown field "colour"`},
		"unknown field at the top":  {"colour: red", `line 2: unknown field "colour"`},
		"field name holds the text": {`"x not found in type y": 1`, `line 2: unknown field "x not found in type y"`},
		"field set twice":           {"id: g\n!!binary aWQ=: h", `line 3: field "id" is set twice`},
		"key outside the grammar":   {"nodes: {SK-SECRET: 5}", "line 2: expected a mapping, found a whole number"},
		"two values fit the line":   {"nodes: {a: 5, b: 5}", "2 errors:\n  line 2: expected a mapping, found a whole number\n  line 2: expected a mapping, found a whole number"},
		"alias":                     {"id: &x [1]\nname: *x", "2 errors:\n  line 2: expected text, found a list\n  line 2: expected text, found a list"},
		"several errors":            {"id: [a]\nnodes: 5\ncolour: red", "3 errors:\n  line 2: id: expected text, found a list\n  line 3: nodes: expected a mapping, found a whole number\n  line 4: unknown field \"colour\""},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := yamlgraph.Parse([]byte("schema_version: 0\n" + test.body + "\n"))
			if err == nil || err.Error() != "parse graph definition: "+test.want {
				t.Fatalf("got  %v\nwant parse graph definition: %s", err, test.want)
			}
		})
	}
}

func TestParseExplainsADocumentOrVersionOfTheWrongKind(t *testing.T) {
	for text, want := range map[string]string{
		"- a\n":                                 "parse graph definition: line 1: expected a mapping, found a list",
		"hello\n":                               "parse graph definition: line 1: expected a mapping, found text",
		"schema_version: 9223372036854775808\n": "parse graph definition: graph schema_version must be an integer: line 1: schema_version: expected a whole number, found a number that is out of range",
	} {
		if _, err := yamlgraph.Parse([]byte(text)); err == nil || err.Error() != want {
			t.Errorf("%q: got %v, want %s", text, err, want)
		}
	}
}

func TestParseTypeErrorKeepsItsCauseAndLines(t *testing.T) {
	_, err := yamlgraph.Parse([]byte("schema_version: 0\nid: [a]\nnodes: 5\n"))
	var types *yaml.TypeError
	if !errors.As(err, &types) || len(types.Errors) != 2 {
		t.Fatalf("the library error is not reachable from %v", err)
	}
	if lines := yamlgraph.ErrorLines(err); strings.Join(lines, " ") != "2 3" {
		t.Errorf("lines %v, want 2 and 3", lines)
	}
}

const everyFieldGraph = `schema_version: 1
id: every-field
name: n
metadata: {k: v}
units: [a]
secrets: {s: {secret_ref: env/S}}
policy: {mode: audit}
limits: {run_timeout_seconds: 5}
inputs: {i: {type: string, required: true}}
nodes:
  a:
    type: agent
    timeout_seconds: 5
    config: {k: {l: v}}
    inputs: {p: {type: string, required: true}}
    outputs: {o: {type: string, required: true}}
    loop:
      max_attempts: 2
      tiers: [{adapter: codex, attempts: 1, config: {k: v}}]
      baseline: {require: red, golden_patch: p}
      gate: {inputs: {p: {type: string}}, config: {k: v}}
      bindings: [{from: a, to: b}]
edges: [{from: a.outputs.o, to: b.inputs.p, select: /x}]
graph_input_bindings: [{from: inputs.i, to: a.inputs.p, select: /x}]
outputs: {r: {from: a.outputs.o}}
`

var libraryWords = regexp.MustCompile(`!|unmarshal|yamlgraph|graph\.|yaml\.|interface|struct|map\[|\[\]|DTO|SK-SECRET`)

// Every value and key of a graph is replaced in turn by a value of each kind.
func TestNoParseErrorShowsAGoTypeATagOrTheValue(t *testing.T) {
	wrong := []string{
		"[SK-SECRET]", "{SK-SECRET: 1}", "SK-SECRET", "5", "1.5", "1e30", "true", "null", "2020-01-01", "''",
		"!!int SK-SECRET", "!!float SK-SECRET", "!!bool SK-SECRET", "!!null SK-SECRET", "!!timestamp SK-SECRET",
		"!!binary SK-SECRET", "!SK-SECRET [1]", "!SK-SECRET {a: 1}", "!SK-SECRET x", "!!set {a: 1}", "[[1], {a: 1}]",
	}
	refused := 0
	for i := 0; ; i++ {
		for _, text := range wrong {
			data, ok := graphWithNodeReplaced(t, i, text)
			if !ok {
				if refused == 0 {
					t.Fatal("no replacement was refused")
				}
				return
			}
			_, err := yamlgraph.Parse(data)
			if err == nil {
				continue
			}
			refused++
			// An unknown field is named: the author has to find it.
			message := strings.ReplaceAll(err.Error(), `unknown field "SK-SECRET"`, "")
			if leaked := libraryWords.FindString(message); leaked != "" {
				t.Errorf("%q in %q for\n%s", leaked, err, data)
			}
		}
	}
}

func graphWithNodeReplaced(t *testing.T, index int, text string) ([]byte, bool) {
	t.Helper()
	var document, value yaml.Node
	if err := yaml.Unmarshal([]byte(everyFieldGraph), &document); err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal([]byte(text), &value); err != nil {
		t.Fatal(err)
	}
	nodes := []*yaml.Node{document.Content[0]}
	for i := 0; i < len(nodes); i++ {
		nodes = append(nodes, nodes[i].Content...)
	}
	if index >= len(nodes) {
		return nil, false
	}
	*nodes[index] = *value.Content[0]
	data, err := yaml.Marshal(&document)
	if err != nil {
		t.Fatal(err)
	}
	return data, true
}
