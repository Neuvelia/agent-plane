package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/agentctl"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

func importSource(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "source.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// importJSONRun imports source to a new output file with --json.
func importJSONRun(t *testing.T, source string, flags ...string) (int, importDocument, string) {
	t.Helper()
	output := filepath.Join(t.TempDir(), "graph.yaml")
	args := append([]string{"graph", "import", "--from", "agentctl-v1", source, "--output", output, "--json"}, flags...)
	code, stdout, stderr := cli(t, args...)
	var document importDocument
	decoder := json.NewDecoder(strings.NewReader(stdout))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		t.Fatalf("report %q (stderr %q): %v", stdout, stderr, err)
	}
	return code, document, output
}

// importCorpus covers the mapping rows; @CWD@ is absolute.
var importCorpus = map[string]string{
	"shell":                                 "version: 1\nname: Release Build\nnodes:\n  build: {type: shell, run: make build}\n",
	"strict, timeout, cwd and network true": "version: 1\nname: g\nnodes:\n  Build All: {type: shell, run: \"true\", strict: true, timeout_s: 30, cwd: @CWD@, network: true}\n",
	"stdout and input placeholders":         "version: 1\nname: g\nnodes:\n  a: {type: shell, run: echo one}\n  b:\n    type: shell\n    depends_on: [a]\n    run: |\n      echo {{ nodes.a.output.stdout }} \"and {{ inputs.Target }}\"\n",
	"ordering only":                         "version: 1\nname: g\nnodes:\n  a: {type: shell, run: \"true\"}\n  b: {type: shell, run: \"true\", depends_on: [a]}\n",
	"leading blank space":                   "version: 1\nname: g\nnodes:\n  a: {type: shell, run: \"\\n\\t echo x\\n\"}\n",
	"weakened":                              "version: 1\nname: g\nnodes:\n  a: {type: shell, run: \"true\", network: false, workdir: run}\n",
	"relative cwd":                          "version: 1\nname: g\nnodes:\n  a: {type: shell, run: \"true\", cwd: sub/dir}\n",
	"foreach and fan-in":                    "version: 1\nname: g\nnodes:\n  a: {type: shell, run: \"echo {{ item }}\", foreach: [x, z]}\n  b: {type: shell, run: \"true\", depends_on: [a]}\n",
	"human":                                 "version: 1\nname: g\nnodes:\n  a: {type: shell, run: \"true\"}\n  ok: {type: human, prompt: \"Ship it?\", blast_radius: L2, depends_on: [a]}\n  b: {type: shell, run: \"true\", depends_on: [ok]}\n  last: {type: human, blast_radius: 3, depends_on: [b]}\n",
}

func importFixture(t *testing.T, name string) string {
	t.Helper()
	cwd := strconv.Quote(t.TempDir())
	return importSource(t, strings.ReplaceAll(importCorpus[name], "@CWD@", cwd))
}

// roadmap: F0.1a-AC1
func TestImportedCorpusValidatesAndWarningsMatchTheReport(t *testing.T) {
	for name := range importCorpus {
		code, report, output := importJSONRun(t, importFixture(t, name), "--allow-weaker", "--workdir", t.TempDir())
		if code != exitOK || report.GraphPath != output || len(report.Unsupported) != 0 {
			t.Fatalf("%s: code %d report %#v", name, code, report)
		}
		definition, err := readDefinition(output)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var want, got []string
		for _, d := range validateGraph(definition).Diagnostics {
			want = append(want, d.Code+" "+d.Message)
			if d.Severity != "warning" {
				t.Errorf("%s: %s %s", name, d.Code, d.Message)
			}
		}
		for _, w := range report.Warnings {
			if w.Code != "" {
				got = append(got, w.Code+" "+w.Message)
			}
		}
		slices.Sort(want)
		slices.Sort(got)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: report warnings %q, validator %q", name, got, want)
		}
	}
}

// The unused after_X input is the price of an ordering-only dependency
// (ADR-0069, decision 3), so the report tells it from an unforeseen warning.
func TestImportMarksTheUnusedOrderingInputAsExpected(t *testing.T) {
	source := importFixture(t, "ordering only")
	code, report, _ := importJSONRun(t, source)
	var expected []string
	for _, w := range report.Warnings {
		if w.Expected {
			expected = append(expected, w.Code)
		}
	}
	if code != exitOK || !slices.Equal(expected, []string{"W_EDGE_INPUT_UNUSED"}) {
		t.Fatalf("code %d, expected warnings %q in %#v", code, expected, report.Warnings)
	}
	_, _, text := cli(t, "graph", "import", "--from", "agentctl-v1", source)
	if !strings.Contains(text, "warning (expected): W_EDGE_INPUT_UNUSED") || !strings.Contains(text, "warning: a shell node") {
		t.Fatalf("text report %q", text)
	}
}

func TestImportMapsNodeConfiguration(t *testing.T) {
	cwd := t.TempDir()
	source := importSource(t, strings.ReplaceAll(importCorpus["strict, timeout, cwd and network true"], "@CWD@", strconv.Quote(cwd)))
	code, _, output := importJSONRun(t, source)
	definition, err := readDefinition(output)
	if code != exitOK || err != nil {
		t.Fatalf("code %d: %v", code, err)
	}
	node := definition.Nodes["build-all"]
	want := []any{"-euo", "pipefail", "-c", "true"}
	if node.Config["command"] != "/bin/bash" || !reflect.DeepEqual(node.Config["args"], want) || node.Config["cwd"] != cwd || *node.TimeoutSeconds != 30 {
		t.Fatalf("node %#v", node)
	}
	record := definition.Metadata["import"].(graph.Metadata)
	if record["format"] != "agentctl-v1" || record["name"] != "g" || len(record["source_sha256"].(string)) != 64 || len(record) != 3 {
		t.Fatalf("metadata %#v", record)
	}
}

// roadmap: F0.1a-AC3
func TestImportRefusesEveryUnsupportedConstructWithItsFeature(t *testing.T) {
	cases := []struct{ node, location, feature string }{
		{"{type: shell, run: x, run_always: true}", "a.run_always", "no feature"},
		{"{type: shell, run: x, expect_status: OK}", "a.expect_status", "F1.4b"},
		{"{type: shell, run: x, foreach: [1.5]}", "a.foreach", "no feature"},
		{"{type: shell, run: x, foreach: \"{{ inputs.list }}\"}", "a.foreach", "FX.1"},
		{"{type: shell, run: \"echo {{ item }}\"}", "a.run", "no feature"},
		{"{type: human, prompt: ok, foreach: [p]}", "a.foreach", "no feature"},
		{"{type: human, blast_radius: high}", "a.blast_radius", "no feature"},
		{"{type: human, when: \"yes\"}", "a.when", "no feature"},
		{"{type: shell, run: x, cwd: sub/dir}", "a.cwd", "no feature"},
		{"{type: shell, run: \"echo '{{ item }}'\", foreach: [p]}", "a.run", "no feature"},
		{"{type: shell, run: \"echo {{ nodes.a.output.stdout }}\", foreach: [p]}", "a.run", "no feature"},
		{"{type: shell, run: \"echo {{ nodes.h.output.stdout }}\"}\n  h: {type: human}", "a.run", "no feature"},
		{"{type: agent}", "a.type", "F1.6b"},
		{"{type: remote}", "a.type", "no feature"},
		{"{type: shell, run: \"curl secret://token\"}", "a.run", "no import mapping"},
		{"{type: shell, run: \"echo {{ nodes.a.state }}\"}", "a.run", "no feature"},
		{"{type: shell, run: x, cwd: \"{{ inputs.dir }}\"}", "a.cwd", "no feature"},
		{"{type: shell, run: x, timeout_s: 86401}", "a.timeout_s", "no feature"},
	}
	var everything strings.Builder
	everything.WriteString("version: 1\nname: g\nnodes:\n")
	for i, c := range cases {
		code, report, output := importJSONRun(t, importSource(t, "version: 1\nname: g\nnodes:\n  a: "+c.node+"\n"), "--allow-weaker")
		if code != exitGraph || report.GraphPath != "" || !refusedAt(report.Unsupported, c.location, c.feature) {
			t.Errorf("%s: code %d report %#v", c.node, code, report.Unsupported)
		}
		if _, err := os.Stat(output); !os.IsNotExist(err) {
			t.Errorf("%s: output exists (%v)", c.node, err)
		}
		everything.WriteString("  n" + strconv.Itoa(i) + ": " + strings.ReplaceAll(c.node, "nodes.a.", "nodes.n"+strconv.Itoa(i)+".") + "\n")
	}
	_, report, _ := importJSONRun(t, importSource(t, everything.String()))
	for i, c := range cases {
		location := "n" + strconv.Itoa(i) + strings.TrimPrefix(c.location, "a")
		if !refusedAt(report.Unsupported, location, c.feature) {
			t.Errorf("one source with everything: %s is not listed", location)
		}
	}
}

func refusedAt(entries []agentctl.Unsupported, location, feature string) bool {
	return slices.ContainsFunc(entries, func(u agentctl.Unsupported) bool {
		return u.Location == location && u.Feature == feature && u.Reason != ""
	})
}

// roadmap: F0.1a-AC4
func TestImportWeakensOnlyWithAllowWeaker(t *testing.T) {
	source := importFixture(t, "weakened")
	want := []agentctl.Weakened{{Location: "a.network", Dropped: "network: false"}, {Location: "a.workdir", Dropped: "workdir: run"}}
	code, report, output := importJSONRun(t, source)
	if code != exitGraph || report.GraphPath != "" || !reflect.DeepEqual(report.Weakened, want) {
		t.Fatalf("without the flag: code %d report %#v", code, report)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("output exists (%v)", err)
	}
	code, _, errout := cli(t, "graph", "import", "--from", "agentctl-v1", source)
	if code != exitGraph || !strings.Contains(errout, "--allow-weaker") {
		t.Fatalf("text report: %d %q", code, errout)
	}
	code, report, output = importJSONRun(t, source, "--allow-weaker")
	definition, err := readDefinition(output)
	if code != exitOK || err != nil || !reflect.DeepEqual(report.Weakened, want) {
		t.Fatalf("with the flag: code %d report %#v (%v)", code, report, err)
	}
	record := definition.Metadata["import"].(graph.Metadata)
	if !reflect.DeepEqual(record["weakened"], []any{"a.network", "a.workdir"}) {
		t.Fatalf("metadata %#v", record)
	}
}

// roadmap: F0.1a-AC5
func TestImportIsDeterministic(t *testing.T) {
	first := "version: 1\nname: g\nnodes:\n  a: {type: shell, run: echo a}\n  b: {type: shell, run: echo b}\n  d: {type: shell, run: echo d}\n  c:\n    type: shell\n    depends_on: [d, b, a]\n    run: echo {{ inputs.y }} {{ inputs.x }} {{ nodes.a.output.stdout }}\n"
	reordered := "nodes:\n  c:\n    run: echo {{ inputs.y }} {{ inputs.x }} {{ nodes.a.output.stdout }}\n    depends_on: [a, b, d]\n    type: shell\n  d: {run: echo d, type: shell}\n  b: {run: echo b, type: shell}\n  a: {run: echo a, type: shell}\nname: g\nversion: 1\n"
	graphOf := func(content string) []byte {
		code, out, errout := cli(t, "graph", "import", "--from", "agentctl-v1", importSource(t, content))
		if code != exitOK {
			t.Fatalf("code %d: %s", code, errout)
		}
		return []byte(out)
	}
	one := graphOf(first)
	for range 20 {
		if !bytes.Equal(one, graphOf(first)) {
			t.Fatal("the same source gave other bytes")
		}
	}
	a, errA := yamlgraph.Parse(one)
	b, errB := yamlgraph.Parse(graphOf(reordered))
	if errA != nil || errB != nil {
		t.Fatal(errA, errB)
	}
	a.Metadata, b.Metadata = nil, nil
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("graphs differ:\n%#v\n%#v", a, b)
	}
}

func TestImportOutputModesAndExitCodes(t *testing.T) {
	source := importFixture(t, "shell")
	code, out, errout := cli(t, "graph", "import", "--from", "agentctl-v1", source)
	if _, err := yamlgraph.Parse([]byte(out)); code != exitOK || err != nil || !strings.Contains(errout, "translated: name") {
		t.Fatalf("stdout mode: %d %v %q", code, err, errout)
	}
	code, out, errout = cli(t, "graph", "import", "--from=agentctl-v1", "--json", source)
	var report importDocument
	if _, err := yamlgraph.Parse([]byte(out)); code != exitOK || err != nil || json.Unmarshal([]byte(errout), &report) != nil || report.GraphPath != "" {
		t.Fatalf("json without --output: %d %v %q", code, err, errout)
	}
	output := filepath.Join(t.TempDir(), "graph.yaml")
	if err := os.WriteFile(output, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errout = cli(t, "graph", "import", "--from", "agentctl-v1", source, "--output", output)
	if data, err := os.ReadFile(output); code != exitOK || out != "" || err != nil || !bytes.HasPrefix(data, []byte("schema_version")) {
		t.Fatalf("--output replaces like runs export: %d %q %q %v", code, out, errout, err)
	}
	for _, args := range [][]string{
		{source},
		{"--from", "other", source},
		{"--from", "agentctl-v1"},
		{"--from", "agentctl-v1", source, source},
		{"--from", "agentctl-v1", source, "--workdir", "x"},
		{"--from", "agentctl-v1", source, "--workdir", ""},
		{"--from", "agentctl-v1", source, "--output", source},
	} {
		if code, out, _ := cli(t, append([]string{"graph", "import"}, args...)...); code != exitUsage || out != "" {
			t.Errorf("%q: exit %d stdout %q", args, code, out)
		}
	}
	if code, _, _ := cli(t, "graph", "import", "--from", "agentctl-v1", filepath.Join(t.TempDir(), "missing")); code != exitGraph {
		t.Errorf("missing source: exit %d", code)
	}
	missingDir := filepath.Join(t.TempDir(), "no", "graph.yaml")
	if code, _, errout := cli(t, "graph", "import", "--from", "agentctl-v1", source, "--output", missingDir); code != exitInternal || !strings.Contains(errout, "write graph") {
		t.Errorf("unwritable output: %d %q", code, errout)
	}
}

// A redirected stdout is the graph file, so an error may use it only when
// --output names another file for the graph.
func TestImportJSONErrorsKeepStdoutForTheGraph(t *testing.T) {
	source := importFixture(t, "shell")
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	output := filepath.Join(t.TempDir(), "graph.yaml")
	unwritable := filepath.Join(t.TempDir(), "no", "graph.yaml")
	for _, c := range []struct {
		name, kind string
		args       []string
		code       int
		onStdout   bool
	}{
		{"missing source", "input", []string{missing}, exitGraph, false},
		{"missing source with --output", "input", []string{missing, "--output", output}, exitGraph, true},
		{"usage", "usage", []string{source, source}, exitUsage, false},
		{"usage with --output", "usage", []string{source, source, "--output", output}, exitUsage, true},
		{"unwritable --output", "internal", []string{source, "--output", unwritable}, exitInternal, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, stdout, stderr := cli(t, append([]string{"graph", "import", "--from", "agentctl-v1", "--json"}, c.args...)...)
			report, other := stderr, stdout
			if c.onStdout {
				report, other = stdout, stderr
			}
			requireImportError(t, report, c.kind)
			if code != c.code || other != "" {
				t.Fatalf("exit %d, want %d; the other stream holds %q", code, c.code, other)
			}
		})
	}
}

func TestImportJSONReportsAFailedGraphWriteOnStderr(t *testing.T) {
	var stderr bytes.Buffer
	args := []string{"--from", "agentctl-v1", "--json", importFixture(t, "shell")}
	if code := graphImportCommand(args, failingOutput{}, &stderr); code != exitInternal {
		t.Fatalf("exit %d", code)
	}
	requireImportError(t, stderr.String(), "internal")
}

func requireImportError(t *testing.T, report, kind string) {
	t.Helper()
	var document cliDocument
	if err := json.Unmarshal([]byte(report), &document); err != nil {
		t.Fatalf("report %q: %v", report, err)
	}
	if document.Command != graphImportName || document.Error == nil || document.Error.Kind != kind {
		t.Fatalf("report %q, want an error of kind %s", report, kind)
	}
}

func FuzzImportedScriptSurvivesSerialization(f *testing.F) {
	for _, seed := range []string{"echo a", "\techo", "\n\tx", "  x\ny", "a\r\nb", "a \n\n\n", "x\u0085y\u2028z", "\ufeffx", "\u2028\n0", "- a: b", "|", "true", "null"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, script string) {
		data := []byte("version: 1\nname: g\nnodes:\n  a:\n    type: shell\n    run: " + strconv.QuoteToASCII(script) + "\n")
		definition, report := agentctl.Import(data, agentctl.Options{})
		if definition == nil {
			return
		}
		if _, err := renderImport(definition, &report); err != nil {
			t.Fatalf("script %q: %v", script, err)
		}
	})
}
