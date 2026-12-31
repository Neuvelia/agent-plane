package yamlgraph_test

import (
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"runtime"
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
		"custom tag is not echoed":  {"id: !SK-SECRET [a]", "line 2: id: expected text, found a value with a custom tag"},
		"value against its own tag": {"nodes: {a: {loop: {max_attempts: !!int SK-SECRET}}}", "line 2: nodes.a.loop.max_attempts: expected a whole number because of the explicit type tag, found text"},
		"list tagged as text":       {"nodes:\n  a: {config: {command: x}, inputs: {p: {type: string, required: !!str [a]}}}", "line 3: nodes.a.inputs.p.required: expected true or false, found text"},
		"empty text beside it":      {"nodes:\n  a: {config: {command: ''}, inputs: {p: {type: string, required: !!str [a]}}}", "line 3: expected true or false, found text"},
		"list tagged as a mapping":  {"nodes: !!map [a]", "line 2: nodes: expected a mapping, but the explicit type tag does not match the value"},
		"list tagged as the field":  {"id: !!str [a]", "line 2: id: expected text, but the explicit type tag does not match the value"},
		"list tagged as a number":   {"nodes: {a: {loop: {max_attempts: !!int [1]}}}", "line 2: nodes.a.loop.max_attempts: expected a whole number, but the explicit type tag does not match the value"},
		"unknown field by alias":    {"metadata: {x: &k colour}\nnodes:\n  a: {config: {colour: 1}, type: shell, *k : red}", `line 4: unknown field "colour"`},
		"unknown field in binary":   {"nodes:\n  a: {config: {Y29sb3Vy: 1}, !!binary Y29sb3Vy: red}", `line 3: nodes.a: unknown field "colour"`},
		"path through an alias key": {"metadata: {x: &k worker}\nnodes: {*k : 5}", "line 3: nodes.worker: expected a mapping, found a whole number"},
		"alias on the failing line": {"metadata: {x: &k [1]}\nnodes: {a: {type: [2], config: *k }}", "2 errors:\n  line 3: nodes.a.type: expected text, found a list\n  line 2: expected a mapping, found a list"},
		"list as a key":             {"nodes: {a: {config: {? [SK-SECRET] : 1}}}", "line 2: mapping key: expected text, found a list"},
		"list as a free key":        {"nodes: {a: {config: {x: {? [SK-SECRET] : 1}}}}", "line 2: mapping key: expected a single value, found a list or a mapping"},
		"two free keys":             {"metadata: {x: {? [a] : 1}, y: {? [b] : 1}}", "mapping key: expected a single value, found a list or a mapping"},
		"merge over a list key":     {"metadata: {x: {<<: {b: 1}, ? [b] : 1}}", "line 2: mapping key: expected a single value, found a list or a mapping"},
		"list key by alias":         {"metadata:\n  x: &x [a]\n  y: {? *x : 1}", "line 4: mapping key: expected a single value, found a list or a mapping"},
		"tolerated and alias key":   {"id: g\nsecrets:\n  s:\n    ? [a]\n    : 1\nmetadata:\n  x: &x [a]\n  y: {? *x : 1}", "mapping key: expected a single value, found a list or a mapping"},
		"list key in a merged map":  {"metadata:\n  x: {1: a, <<: {? [SK-SECRET] : 1}}", "line 3: mapping key: expected a single value, found a list or a mapping"},
		"repeated key":              {"metadata:\n  a: 1\n  a: 2", `line 4: mapping key "a" already defined at line 3`},
		"bad binary":                {"metadata: {x: !!binary '%%%'}", "a value marked as binary data is not valid base64"},
		"custom unmarshaler":        {"secrets: [SK-SECRET]", "line 2: secrets must be a mapping of secret names to {secret_ref: provider/name}"},
		"unknown field":             {"nodes:\n  a:\n    colour: red", `line 4: nodes.a: unknown field "colour"`},
		"unknown field at the top":  {"colour: red", `line 2: unknown field "colour"`},
		"field name holds the text": {`"x not found in type y": 1`, "line 2: unknown field <invalid identifier>"},
		"unknown field not a name":  {"nodes:\n  a:\n    SK-SECRET: red", "line 4: nodes.a: unknown field <invalid identifier>"},
		"repeated key not a name":   {"metadata:\n  SK-SECRET: 1\n  SK-SECRET: 2", "line 4: mapping key <invalid identifier> already defined at line 3"},
		"repeated key with quotes":  {"metadata:\n  'a\" already': 1\n  'a\" already': 2", "line 4: mapping key <invalid identifier> already defined at line 3"},
		"names and other text":      {"metadata: {a: 1, a: 2, SK-SECRET: 1, SK-SECRET: 2}\nid: [a]", "3 errors:\n  line 2: mapping key \"a\" already defined at line 2\n  line 2: mapping key <invalid identifier> already defined at line 2\n  line 3: id: expected text, found a list"},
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

// roadmap: F0.2-AC2
//
// The library names no line for an alias without an anchor and quotes its name.
func TestUnknownAliasIsLocatedAndNamedOnlyWhenItIsAName(t *testing.T) {
	const head = "schema_version: 0\n"
	for name, test := range map[string]struct{ text, want string }{
		"value":                  {head + "id: *worker\n", `line 2: unknown anchor "worker" referenced`},
		"not a name":             {head + "id: *SK-SECRET\n", "line 2: unknown anchor <invalid identifier> referenced"},
		"UTF-16":                 {"\xff\xfe" + strings.Join(strings.Split(head+"id: *worker\n", ""), "\x00") + "\x00", `line 2: unknown anchor "worker" referenced`},
		"byte order mark":        {"\ufeff" + head + "id: *worker\n", `line 2: unknown anchor "worker" referenced`},
		"explicit document":      {"---\n" + head + "id: *worker\n", `line 3: unknown anchor "worker" referenced`},
		"other unknown aliases":  {head + "id: *worker\nname: *SK-SECRET\nmetadata: {a: *other}\n", `line 2: unknown anchor "worker" referenced`},
		"syntax error after it":  {head + "id: *SK-SECRET\nname: [\n", "unknown anchor <invalid identifier> referenced"},
		"directive before it":    {"%YAML 1.1\n---\n" + head + "id: *SK-SECRET\n", "line 4: unknown anchor <invalid identifier> referenced"},
		"key":                    {head + "metadata:\n  *SK-SECRET : 1\n", "line 3: unknown anchor <invalid identifier> referenced"},
		"inside a flow":          {head + "metadata: {a: [1,\n  *SK-SECRET, 'x\n  y']}\n", "line 3: unknown anchor <invalid identifier> referenced"},
		"merge":                  {head + "nodes:\n  a:\n    <<: *SK-SECRET\n", "line 4: unknown anchor <invalid identifier> referenced"},
		"text that looks alike":  {head + "# *worker\nname: 'x\n  *worker'\nmetadata: {a: &worker2 1, b: *worker2}\nid: *worker\nx: *worker\n", `line 6: unknown anchor "worker" referenced`},
		"anchor after its alias": {head + "id: *worker\nname: &worker x\n", `line 2: unknown anchor "worker" referenced`},
		"second document":        {head + "---\nid: *SK-SECRET\n", "line 3: unknown anchor <invalid identifier> referenced"},
		"Windows line ends":      {"schema_version: 0\r\nid: *worker\r\n", `line 2: unknown anchor "worker" referenced`},
		"no line end":            {head + "id: *worker", `line 2: unknown anchor "worker" referenced`},
		"long name":              {head + "id: *" + strings.Repeat("a", 1000) + "\n", `line 2: unknown anchor "` + strings.Repeat("a", 200) + `..." referenced`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := yamlgraph.Parse([]byte(test.text))
			if err == nil || err.Error() != "parse graph definition: "+test.want {
				t.Fatalf("got  %v\nwant parse graph definition: %s", err, test.want)
			}
		})
	}
}

func TestAliasToItsOwnValueNamesNoAnchor(t *testing.T) {
	_, err := yamlgraph.Parse([]byte("schema_version: 0\nmetadata: &SK-SECRET {a: *SK-SECRET}\n"))
	if err == nil || strings.Contains(err.Error(), "SECRET") || !strings.Contains(err.Error(), "line 2:") {
		t.Fatalf("got %v", err)
	}
}

func TestFailingNodeIsTheOneTheLibraryRefused(t *testing.T) {
	for name, test := range map[string]struct {
		text   string
		column int
	}{
		"list tagged as text":     {"schema_version: 0\nnodes:\n  a: {config: {command: x}, inputs: {p: {type: string, required: !!str [a]}}}\n", 66},
		"empty text beside it":    {"schema_version: 0\nnodes:\n  a: {config: {command: ''}, inputs: {p: {type: string, required: !!str [a]}}}\n", 0},
		"unknown field in binary": {"schema_version: 0\nnodes:\n  a: {config: {Y29sb3Vy: 1}, !!binary Y29sb3Vy: red}\n", 30},
	} {
		_, err := yamlgraph.Parse([]byte(test.text))
		column := 0 // two nodes that read the same to the library stay unlocated
		if node := yamlgraph.FailingNode([]byte(test.text), err); node != nil {
			column = node.Column
		}
		if column != test.column {
			t.Errorf("%s: column %d, want %d (%v)", name, column, test.column, err)
		}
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
			if leaked := libraryWords.FindString(err.Error()); leaked != "" {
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

// Text that aliases or errors repeat must not be copied for each of them. The
// file with the error is compared with the same file without it, because the
// library itself decodes a binary key at every use.
func TestExplainingAnErrorCostsMemoryLinearInTheFile(t *testing.T) {
	const length, count = 50_000, 120 // a copy per use would be 6 MB; more uses reach the limit for alias text
	long := strings.Repeat("a", length)
	binary := "!!binary " + base64.StdEncoding.EncodeToString([]byte(long))
	uses := func(separator string) string { return strings.Repeat("{*k : 1}"+separator, count) }
	perLine := func(format string) string {
		var out strings.Builder
		for i := range count {
			fmt.Fprintf(&out, format, i)
		}
		return out.String()
	}
	for name, test := range map[string]struct{ text, bad, good string }{
		"alias keys":                    {"schema_version: 0\nmetadata:\n  k: &k " + long + "\n  l:\n  - " + strings.ReplaceAll(uses("\n"), "}\n", "}\n  - ") + "x\nid: %s\n", "[1]", "x"},
		"binary alias keys":             {"schema_version: 0\nmetadata:\n  k: &k " + binary + "\n  l:\n  - " + strings.ReplaceAll(uses("\n"), "}\n", "}\n  - ") + "x\nid: %s\n", "[1]", "x"},
		"alias keys on the line":        {"{schema_version: 0, metadata: {k: &k " + long + ", l: [" + uses(", ") + "]}, %s: x}\n", "colour", "id"},
		"binary alias keys on the line": {"{schema_version: 0, metadata: {k: &k " + binary + ", l: [" + uses(", ") + "]}, %s: x}\n", "colour", "id"},
		"many errors under a long id":   {"schema_version: 0\nnodes:\n  ? " + long + "\n  : inputs:\n" + perLine("      p%d: %%[1]s\n"), "5", "{type: string}"},
	} {
		t.Run(name, func(t *testing.T) {
			bad, good := []byte(fmt.Sprintf(test.text, test.bad)), []byte(fmt.Sprintf(test.text, test.good))
			if _, err := yamlgraph.Parse(good); err != nil {
				t.Fatal(err)
			}
			_, err := yamlgraph.Parse(bad)
			if err == nil {
				t.Fatal("the file parsed")
			}
			const limit = 4 << 20
			parse := func(data []byte) func() { return func() { _, _ = yamlgraph.Parse(data) } }
			if extra := allocated(parse(bad)) - allocated(parse(good)); extra > limit {
				t.Errorf("explaining an error of %d KB allocates %d KB more than reading the file", len(bad)>>10, extra>>10)
			}
			if used := allocated(func() { yamlgraph.FailingNode(bad, err) }); used > limit {
				t.Errorf("locating the error allocates %d KB", used>>10)
			}
			if len(err.Error()) > 1<<20 {
				t.Errorf("the message has %d KB", len(err.Error())>>10)
			}
		})
	}
}

func allocated(run func()) int64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	run()
	runtime.ReadMemStats(&after)
	return int64(after.TotalAlloc - before.TotalAlloc)
}

func TestLongNamesAreCutOrLeftOut(t *testing.T) {
	long := strings.Repeat("a", 1000)
	for text, want := range map[string]string{
		long + ": 1":               `line 2: unknown field "` + long[:200] + `..."`,
		"nodes: {" + long + ": 5}": "line 2: expected a mapping, found a whole number",
	} {
		if _, err := yamlgraph.Parse([]byte("schema_version: 0\n" + text + "\n")); err == nil || err.Error() != "parse graph definition: "+want {
			t.Errorf("got %v, want %s", err, want)
		}
	}
}
