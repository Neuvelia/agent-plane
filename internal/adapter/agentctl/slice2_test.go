package agentctl

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"agentplane/internal/domain/graph"
)

func imported(t *testing.T, nodes string) (*graph.Definition, Report) {
	t.Helper()
	definition, report := Import(source(nodes), Options{})
	if definition == nil {
		t.Fatalf("refused: %q", refusals(report))
	}
	return definition, report
}

func scriptOf(t *testing.T, definition *graph.Definition, id string) string {
	t.Helper()
	args, ok := definition.Nodes[id].Config["args"].([]any)
	if !ok {
		t.Fatalf("no script of %s", id)
	}
	return args[len(args)-1].(string)
}

func edgesOf(definition *graph.Definition) []string {
	out := make([]string, 0, len(definition.Edges))
	for _, e := range definition.Edges {
		out = append(out, string(e.From)+" > "+string(e.To))
	}
	return out
}

func TestForeachMakesOneNodePerItemWithTheItemInTheScript(t *testing.T) {
	definition, _ := imported(t, `  a:
    type: shell
    timeout_s: 9
    foreach: [x, "B.c", 0, "yes", "010", v1.2, "a@b,c%d:e+f/g"]
    run: echo {{ item }} "<{{item}}>" {{ inputs.k }}
`)
	want := map[string]string{"a_x": "x", "a_b-c": "B.c", "a_0": "0", "a_yes": "yes", "a_010": "010", "a_v1-2": "v1.2", "a_a-b-c-d-e-f-g": "a@b,c%d:e+f/g"}
	if len(definition.Nodes) != len(want) {
		t.Fatalf("nodes %v", definition.Nodes)
	}
	for id, item := range want {
		if got := scriptOf(t, definition, id); got != "echo "+item+` "<`+item+`>" "${AP_INPUT_K}"` {
			t.Errorf("%s: script %q", id, got)
		}
		if *definition.Nodes[id].TimeoutSeconds != 9 {
			t.Errorf("%s lost its timeout", id)
		}
	}
}

func TestDependsOnAForeachNodeWaitsForEveryItem(t *testing.T) {
	definition, _ := imported(t, "  a: {type: shell, run: x, foreach: [p, q]}\n  b: {type: shell, run: x, foreach: [r, s], depends_on: [a]}\n  c: {type: shell, run: x, depends_on: [b]}\n")
	want := []string{
		"a_p.outputs.exit_code > b_r.inputs.after_a_p",
		"a_q.outputs.exit_code > b_r.inputs.after_a_q",
		"a_p.outputs.exit_code > b_s.inputs.after_a_p",
		"a_q.outputs.exit_code > b_s.inputs.after_a_q",
		"b_r.outputs.exit_code > c.inputs.after_b_r",
		"b_s.outputs.exit_code > c.inputs.after_b_s",
	}
	if got := edgesOf(definition); !slices.Equal(got, want) {
		t.Fatalf("edges %q", got)
	}
}

func TestForeachRefusals(t *testing.T) {
	long := strings.Repeat("a", 65)
	cases := []struct{ foreach, reason string }{
		{"[]", "nonempty literal list"},
		{"x", "nonempty literal list"},
		{"null", "nonempty literal list"},
		{"{a: b}", "nonempty literal list"},
		{"\"{{ nodes.a.output.stdout }}\"", "dynamic foreach"},
		{"[\"{{ inputs.x }}\"]", "dynamic foreach"},
		{"[[a]]", "item #1 is a list or a mapping"},
		{"[a, {b: c}]", "item #2 is a list or a mapping"},
		{"[010]", "item #1 is a number that YAML readers write differently"},
		{"[0x1F]", "write differently"},
		{"[-1]", "write differently"},
		{"[1.0]", "not a string or a whole number"},
		{"[true]", "not a string or a whole number"},
		{"[null]", "not a string or a whole number"},
		{"[~]", "not a string or a whole number"},
		{"[2026-01-02]", "not a string or a whole number"},
		{"[yes]", "type differently"},
		{"[Off]", "type differently"},
		{"[1:30]", "type differently"},
		{"[1_000]", "write differently"},
		{"[\"\"]", "cannot be spliced"},
		{"[\"-n\"]", "cannot be spliced"},
		{"[done]", "reserved word"},
		{"[\"..\"]", "no ASCII letter or digit"},
		{"[\"" + long + "\"]", "longer than 64"},
		{"[\"" + long[:63] + "\"]", "node id longer than 64"},
		{"[a, a]", "give the same node id n_a"},
		{"[a.b, a-b]", "give the same node id n_a-b"},
		{"[A, a]", "give the same node id n_a"},
		{"[" + strings.Repeat("a, ", maxItems) + "a]", "more than 100 items"},
	}
	for _, c := range cases {
		wantRefused(t, source("  n: {type: shell, run: \"echo {{ item }}\", foreach: "+c.foreach+"}\n"), locationOf(c.reason), c.reason)
	}
}

// A collision is reported at both names, the others at the foreach.
func locationOf(reason string) string {
	if strings.HasPrefix(reason, "give the same") {
		return "n item #2"
	}
	return "n.foreach"
}

func TestForeachItemsDoNotCollideWithOtherNodes(t *testing.T) {
	wantRefused(t, source("  a: {type: shell, run: x, foreach: [b]}\n  a_b: {type: shell, run: x}\n"), "a_b", "a item #1 and a_b give the same node id a_b")
}

// An item is script text only where the shell can read it as nothing but
// itself; every other position is refused.
func TestItemPositions(t *testing.T) {
	accepted := []string{"{{ item }}", "echo \"{{ item }}\"", "(echo {{ item }})", "echo pre-{{ item }}.txt > out", "echo \"$HOME/{{ item }}\"", "{{ item }}=1", "echo {{ item }} > f"}
	refused := []string{
		"echo '{{ item }}'", "# {{ item }}", "echo `{{ item }}`", "echo $(echo {{ item }})", "echo ${x:-{{ item }}}",
		"(( {{ item }} ))", "cat <<E\n{{ item }}\nE", "echo \\{{ item }}", "echo ${{ item }}", "echo $a{{ item }}",
		"echo $ab_1{{ item }}", "echo {{ item }}>f", "echo {{ item }}<f", "echo {{ item }}\\\n>f", "echo $'{{ item }}'",
	}
	for _, script := range accepted {
		imported(t, "  n: {type: shell, foreach: [7], run: "+strconv.Quote(script)+"}\n")
	}
	for _, script := range refused {
		wantRefused(t, source("  n: {type: shell, foreach: [7], run: "+strconv.Quote(script)+"}\n"), "n.run", "cannot be spliced safely")
	}
}

// The other placeholders are judged on the script with the item in it.
func TestOtherPlaceholdersAreJudgedAfterTheSplice(t *testing.T) {
	wantRefused(t, source("  n: {type: shell, foreach: [se], run: \"echo $(ca{{ item }} x in x) echo {{ inputs.k }};; esac)\"}\n"), "n.run", "cannot be spliced safely")
	wantRefused(t, source("  n: {type: shell, foreach: [a], run: \"echo {{ item }} '{{ inputs.k }}'\"}\n"), "n.run", "single quotes")
}

func TestStdoutOfAForeachOrHumanNodeIsRefused(t *testing.T) {
	read := "  b: {type: shell, run: \"echo {{ nodes.a.output.stdout }}\", depends_on: [a]}\n"
	for nodes, reason := range map[string]string{
		"  a: {type: shell, run: x, foreach: [p]}\n":   "stdout of a foreach node",
		"  a: {type: shell, run: x, foreach: [1.5]}\n": "stdout of a foreach node",
		"  a: {type: human}\n":                         "stdout of a human node",
	} {
		wantRefused(t, source(nodes+read), "b.run", reason)
	}
}

func TestExpansionIsBounded(t *testing.T) {
	list := func(n int) string {
		items := make([]string, n)
		for i := range items {
			items[i] = "i" + strconv.Itoa(i)
		}
		return "[" + strings.Join(items, ", ") + "]"
	}
	var many strings.Builder
	for i := range 5 {
		many.WriteString("  n" + strconv.Itoa(i) + ": {type: shell, run: x, foreach: " + list(100) + "}\n")
	}
	imported(t, many.String())
	wantRefused(t, source(many.String()+"  z: {type: shell, run: x}\n"), "nodes", "more than 500 nodes")

	big := "  a: {type: shell, run: \"" + strings.Repeat("x", maxScriptBytes/100+1) + "\", foreach: " + list(100) + "}\n"
	wantRefused(t, source(big), "nodes", "bytes of script")

	fan := func(downstream int) string {
		return "  a: {type: shell, run: x, foreach: " + list(100) + "}\n  b: {type: shell, run: x, depends_on: [a], foreach: " + list(downstream) + "}\n"
	}
	if definition, _ := imported(t, fan(40)); len(definition.Edges) != maxEdges {
		t.Fatalf("%d edges", len(definition.Edges))
	}
	wantRefused(t, source(fan(40)+"  c: {type: shell, run: x, depends_on: [a]}\n"), "nodes", "more than 4000 edges")
}

func TestHumanNodeMapping(t *testing.T) {
	definition, report := imported(t, "  a: {type: shell, run: x}\n  h: {type: human, prompt: \"\\n Ship\\n\\tnow?\", blast_radius: 1, depends_on: [a]}\n  b: {type: shell, run: x, depends_on: [h]}\n")
	human := definition.Nodes["h"]
	if human.Type != "human" || human.Config["prompt"] != "Ship\n\tnow?" || len(human.Config) != 1 {
		t.Fatalf("node %#v", human)
	}
	want := []string{"h.outputs.decision > b.inputs.after_h", "a.outputs.exit_code > h.inputs.after_a"}
	if got := edgesOf(definition); !slices.Equal(got, want) {
		t.Fatalf("edges %q", got)
	}
	record := definition.Metadata["import"].(map[string]any)
	if radius := record["blast_radius"].(map[string]any); radius["h"] != 1 {
		t.Fatalf("metadata %#v", record)
	}
	if got := warningsWith(report, "nothing uses it yet"); !slices.Equal(got, []string{"h.blast_radius"}) {
		t.Fatalf("warnings %q", got)
	}
}

func TestHumanNodeRefusals(t *testing.T) {
	cases := []struct{ node, location, reason string }{
		{"run: x", "h.run", "not imported on a human node"},
		{"strict: true", "h.strict", "not imported on a human node"},
		{"cwd: /x", "h.cwd", "not imported on a human node"},
		{"network: false", "h.network", "not imported on a human node"},
		{"workdir: run", "h.workdir", "not imported on a human node"},
		{"timeout_s: 5", "h.timeout_s", "not imported on a human node"},
		{"when: \"a\"", "h.when", "conditional"},
		{"approvers: [x]", "h.approvers", "unknown node key"},
		{"foreach: [a]", "h.foreach", "foreach on a human node"},
		{"prompt: 5", "h.prompt", "nonempty string"},
		{"prompt: \" \"", "h.prompt", "nonempty string"},
		{"prompt: \"a\\eb\"", "h.prompt", "control characters"},
		{"prompt: \"a\\u2028b\"", "h.prompt", "control characters"},
		{"prompt: \"" + strings.Repeat("ż", 513) + "\"", "h.prompt", "longer than 1024 bytes"},
		{"prompt: \"ok {{ inputs.k }}\"", "h.prompt", "only in run"},
		{"prompt: \"secret://a\"", "h.prompt", "secret references"},
		{"blast_radius: 0", "h.blast_radius", "must be 1, 2, 3"},
		{"blast_radius: 4", "h.blast_radius", "must be 1, 2, 3"},
		{"blast_radius: 01", "h.blast_radius", "must be 1, 2, 3"},
		{"blast_radius: l1", "h.blast_radius", "must be 1, 2, 3"},
		{"blast_radius: high", "h.blast_radius", "must be 1, 2, 3"},
		{"blast_radius: [L1]", "h.blast_radius", "must be 1, 2, 3"},
	}
	for _, c := range cases {
		wantRefused(t, source("  h: {type: human, "+c.node+"}\n"), c.location, c.reason)
	}
	imported(t, "  h: {type: human, prompt: \""+strings.Repeat("ż", 512)+"\", blast_radius: \"L3\"}\n")
	wantRefused(t, source("  a: {type: shell, run: x, prompt: p}\n"), "a.prompt", "only on a human node")
	wantRefused(t, source("  a: {type: shell, run: x, blast_radius: L1}\n"), "a.blast_radius", "only on a human node")
}
