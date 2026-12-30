package agentctl

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

func source(nodes string) []byte { return []byte("version: 1\nname: g\nnodes:\n" + nodes) }

// refusals renders each unsupported entry as "location|reason|feature".
func refusals(report Report) []string {
	out := make([]string, 0, len(report.Unsupported))
	for _, u := range report.Unsupported {
		out = append(out, u.Location+"|"+u.Reason+"|"+u.Feature)
	}
	return out
}

func wantRefused(t *testing.T, data []byte, location, reason string) {
	t.Helper()
	definition, report := Import(data, Options{})
	found := slices.ContainsFunc(report.Unsupported, func(u Unsupported) bool {
		return u.Location == location && strings.Contains(u.Reason, reason)
	})
	if definition != nil || !found {
		t.Errorf("source %.120q: definition %v, refusals %q; want %s: %s", data, definition != nil, refusals(report), location, reason)
	}
}

func TestIdentifierSanitizer(t *testing.T) {
	for in, want := range map[string]string{"build": "build", "Build All": "build-all", "a.b": "a-b", "1st": "n-1st", "_x": "n-_x", "żx": "n--x", "a_b-c": "a_b-c"} {
		if got, ok := identifier(in, "n-"); !ok || got != want {
			t.Errorf("identifier(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "--", "żół", "   "} {
		if got, ok := identifier(in, "n-"); ok {
			t.Errorf("identifier(%q) = %q, want none", in, got)
		}
	}
}

func TestSourceStructureIsStrict(t *testing.T) {
	ok := "  a: {type: shell, run: x}\n"
	cases := []struct {
		data             []byte
		location, reason string
	}{
		{[]byte("\t: ["), "source", "not valid YAML"},
		{[]byte(""), "source", "not valid YAML"},
		{[]byte("- a\n"), "source", "must be a mapping"},
		{append(source(ok), []byte("---\na: 1\n")...), "source", "exactly one YAML document"},
		{[]byte(strings.Repeat("#", MaxSourceBytes+1)), "source", "larger than"},
		{append(source(ok), []byte("extra: 1\n")...), "extra", "unknown top-level key"},
		{[]byte("version: 2\nname: g\nnodes:\n" + ok), "version", "integer 1"},
		{[]byte("name: g\nnodes:\n" + ok), "version", "integer 1"},
		{[]byte("version: \"1\"\nname: g\nnodes:\n" + ok), "version", "integer 1"},
		{[]byte("version: 1\nnodes:\n" + ok), "name", "required"},
		{[]byte("version: 1\nname: \"---\"\nnodes:\n" + ok), "name", "no ASCII letter"},
		{[]byte("version: 1\nname: \"a\\nb\"\nnodes:\n" + ok), "name", "single line"},
		{[]byte("version: 1\nname: \"{{ inputs.x }}\"\nnodes:\n" + ok), "name", "only in run"},
		{[]byte("version: 1\nname: g\n"), "nodes", "nonempty mapping"},
		{[]byte("version: 1\nname: g\nnodes: {}\n"), "nodes", "nonempty mapping"},
		{source("  a: &x {type: shell, run: x}\n  b: *x\n"), "line 5", "aliases"},
		{source("  a: {type: shell, run: x, run: y}\n"), "line 4", "duplicate mapping key"},
		{append([]byte("%TAG !e! x:\n---\n"), source(ok)...), "source", "%TAG directives are not accepted"},
		{source("  a: 1\n"), "a", "must be a mapping"},
		{source("  a: {run: x}\n"), "a.type", "type must be"},
		{source("  a: {type: banana, run: x}\n"), "a.type", "type must be"},
		{source("  a: {type: shell}\n"), "a.run", "nonempty run"},
		{source("  a: {type: shell, run: \"  \\n\"}\n"), "a.run", "nonempty run"},
		{source("  a: {type: shell, run: 1}\n"), "a.run", "must be a string"},
		{source("  a: {type: shell, run: \"a\\0b\"}\n"), "a.run", "NUL"},
		{source("  a: {type: shell, run: x, banana: 1}\n"), "a.banana", "unknown node key"},
		{source("  a: {type: shell, run: x, strict: yes please}\n"), "a.strict", "boolean"},
		{source("  a: {type: shell, run: x, network: 0}\n"), "a.network", "boolean"},
		{source("  a: {type: shell, run: x, workdir: repo}\n"), "a.workdir", "only workdir: run"},
		{source("  a: {type: shell, run: x, depends_on: b}\n"), "a.depends_on", "list"},
		{source("  a: {type: shell, run: x, depends_on: [a1, a1]}\n"), "a.depends_on", "distinct"},
		{source("  a: {type: shell, run: x, depends_on: [nope]}\n"), "a.depends_on", "does not define"},
		{source("  a: {type: shell, run: \"{{ nodes.nope.output.stdout }}\"}\n"), "a.run", "does not define"},
		{source("  a: {type: shell, run: \"{{ nodes.a.output.json }}\"}\n"), "a.run", "unsupported placeholder"},
		{source("  a: {type: shell, run: \"{{\"}\n"), "a.run", "unsupported placeholder"},
		{source("  a: {type: shell, run: \"echo '{{ inputs.k }}'\"}\n"), "a.run", "single quotes"},
		{source("  a: {type: shell, run: \"{{ inputs.__ }}\"}\n"), "a.run", "no ASCII letter"},
		{source("  a: {type: shell, run: x}\n  A: {type: shell, run: x}\n"), "a", "same node id a"},
		{source("  a: {type: shell, run: x, depends_on: [a]}\n"), "nodes", "a depends on a"},
		{source("  a: {type: shell, run: x, depends_on: [b]}\n  b: {type: shell, run: \"echo {{ nodes.c.output.stdout }}\"}\n  c: {type: shell, run: x, depends_on: [a]}\n"), "nodes", "a depends on b depends on c depends on a"},
		{source("  a-b: {type: shell, run: x}\n  a_b: {type: shell, run: x}\n  c: {type: shell, run: \"{{ nodes.a-b.output.stdout }} {{ nodes.a_b.output.stdout }}\"}\n"), "c.run", "stdout of a-b and stdout of a_b give the same environment variable AP_FROM_A_B_STDOUT"},
		{source("  c: {type: shell, run: \"{{ inputs.a-b }} {{ inputs.a_b }}\"}\n"), "c.run", "AP_INPUT_A_B"},
		{source("  c: {type: shell, run: \"{{ inputs.a.b }}\"}\n  d: {type: shell, run: \"{{ inputs.a-b }}\"}\n"), "d.run", "same graph input a-b"},
	}
	for _, c := range cases {
		wantRefused(t, c.data, c.location, c.reason)
	}
}

func TestTimeoutBounds(t *testing.T) {
	for seconds, accepted := range map[int]bool{0: false, 1: true, 86400: true, 86401: false} {
		definition, report := Import(source("  a: {type: shell, run: x, timeout_s: "+strconv.Itoa(seconds)+"}\n"), Options{})
		if (definition != nil) != accepted {
			t.Errorf("timeout_s %d: accepted %v, want %v (%q)", seconds, definition != nil, accepted, refusals(report))
		}
	}
}

func TestMessagesDoNotEchoSourceValues(t *testing.T) {
	long := strings.Repeat("s3cr3t", 40)
	_, report := Import([]byte("version: 1\nname: g\n"+long+": 1\nnodes:\n  "+long+": {type: "+long+", run: \"{{ "+long+" }}\", "+long+": 1}\n"), Options{})
	for _, entry := range refusals(report) {
		if strings.Contains(entry, "s3cr3ts3cr3t") {
			t.Errorf("echoed source text: %q", entry)
		}
	}
	if len(report.Unsupported) == 0 {
		t.Fatal("nothing refused")
	}
}

func TestLineNumberCountsTrimmedBlankLines(t *testing.T) {
	wantRefused(t, source("  a: {type: shell, run: \"\\n\\necho '{{ inputs.k }}'\"}\n"), "a.run", "(script line 3)")
}

func TestRepeatedPlaceholdersGiveOneEdgeAndOneBinding(t *testing.T) {
	definition, report := Import(source("  a: {type: shell, run: x}\n  b: {type: shell, depends_on: [a], run: \"echo {{ nodes.a.output.stdout }} {{nodes.a.output.stdout}} {{ inputs.k }} {{ inputs.k }}\"}\n"), Options{})
	if definition == nil || len(definition.Edges) != 1 || len(definition.GraphInputBindings) != 1 || len(definition.Nodes["b"].Inputs) != 2 {
		t.Fatalf("definition %#v, refusals %q", definition, refusals(report))
	}
	want := `echo "${AP_FROM_A_STDOUT}" "${AP_FROM_A_STDOUT}" "${AP_INPUT_K}" "${AP_INPUT_K}"`
	if got := definition.Nodes["b"].Config["args"].([]any)[1]; got != want {
		t.Fatalf("script %q", got)
	}
}

// roadmap: F0.2-AC7
func TestANodeNameOverTheIDLimitIsRefused(t *testing.T) {
	node := func(name string) []byte { return source("  " + name + ":\n    type: shell\n    run: echo\n") }
	if definition, report := Import(node(strings.Repeat("a", graph.MaxNodeIDLength)), Options{}); definition == nil {
		t.Fatalf("a name at the limit: %q", refusals(report))
	}
	wantRefused(t, node(strings.Repeat("a", graph.MaxNodeIDLength+1)), "node#1", "longer than 128 characters")
}
