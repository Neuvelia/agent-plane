package agentctl

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// one is a node with a foreach of one item around script.
func one(item, script string) []byte {
	return source("  n: {type: shell, foreach: [" + strconv.Quote(item) + "], run: " + strconv.Quote(script) + "}\n")
}

// An item becomes script text only as literal text of one word.
func TestSplicePositions(t *testing.T) {
	accepted := []string{
		"{{ item }}", "{{ item }}=1", "echo \"{{ item }}\"", "(echo {{ item }})",
		"echo dir/{{ item }}.txt", "echo --name={{ item }}", "x={{ item }}", "echo \"$HOME/{{ item }}\"",
		"echo \"$HOME\"/{{ item }}", "echo \"${HOME}\"/{{ item }}", "echo '$('{{ item }}", "echo {{ item }}-{{item}}",
		"echo {{ item }} > f", "echo >{{ item }}", "echo a \\\n  {{ item }}", "echo \"a\\\n {{ item }}\"", "echo \"\\\\{{ item }}\"",
		"cat <{{ item }};{{ item }}|{{ item }}&{{ item }}",
	}
	refused := []string{
		"echo '{{ item }}'", "# {{ item }}", "echo a#{{ item }}", "echo `{{ item }}`", "echo $(echo {{ item }})",
		"echo ${x:-{{ item }}}", "(( {{ item }} ))", "cat <<E\n{{ item }}\nE", "echo $'{{ item }}'",
		"echo \\{{ item }}", "echo ${{ item }}", "echo $a{{ item }}", "echo {p,{{ item }}}", "echo ~{{ item }}",
		"echo host[{{ item }}]*", "echo {1{{ item }}}", "echo *{{ item }}", "echo ?{{ item }}", "echo {{ item }}*",
		"echo {{ item }}\\ x", "echo $x/{{ item }}", "echo $(x){{ item }}", "echo \"$(x)\"{{ item }}",
		"echo \"`x`\"{{ item }}", "echo \"\\\"\"{{ item }}", "echo {{ item }}\"$(x)\"", "echo {{ item }}{{ inputs.k }}",
		"echo {{ inputs.k }}{{ item }}", "echo {{ item }}'", "echo {{ item }}\r",
		"echo {{ item }}>f", "echo {{ item }}<f", "echo {{ item }}\\\n>f", "echo {{ item }}\\\n", "echo x\\\n{{ item }}",
		"echo \\\n{{ item }}", "echo >&{{ item }}", "echo >& {{ item }}", "echo >&\\\n {{ item }}", "cat <&{{ item }}",
		"echo >&\"{{ item }}\"", "echo >&\"a{{ item }}\"", "echo >&''{{ item }}",
		"a=1; echo \"$a{{ item }}\"", "a=1; echo \"$a\\\n{{ item }}\"", "a=1; echo \"$a\\\n\\\n{{ item }}\"",
		"echo \"$\\\na{{ item }}\"", "echo \"$a\\\nb{{ item }}\"", "echo \"${{ item }}\"", "echo \"$${{ item }}\"",
		"echo \"\\{{ item }}\"", "echo \"\\\\\\\n{{ item }}{{ item }}\\{{ item }}\"",
		"echo " + strings.Repeat("a", maxWord+9) + "{{ item }}", "echo {{ item }}" + strings.Repeat("a", maxWord+9),
	}
	for _, script := range accepted {
		if definition, report := Import(one("7", script), Options{}); definition == nil {
			t.Errorf("%q refused: %q", script, refusals(report))
		}
	}
	for _, script := range refused {
		wantRefused(t, one("7", script), "n.run", "cannot be spliced safely")
	}
}

func TestSpliceRefusesAWordThatBecomesReserved(t *testing.T) {
	for item, script := range map[string]string{
		"i": "if true; then :; f{{ item }}", "one": "d{{ item }}", "l": "e{{ item }}se", "n": "i{{ item }}", "oproc": "c{{ item }}",
	} {
		wantRefused(t, one(item, script), "n.run", "reserved word")
	}
	imported(t, "  n: {type: shell, foreach: [a], run: \"f{{ item }} \\\"fi\\\"{{ item }}\"}\n")
}

func TestEveryReservedWordIsRefusedAsAnItem(t *testing.T) {
	for _, word := range strings.Fields("case coproc do done elif else esac fi for function if in select then time until while") {
		if refusedText(word) == "" {
			t.Errorf("%q is accepted", word)
		}
	}
}

// The accepted bytes are listed, so a wider character set is noticed.
func TestItemCharacters(t *testing.T) {
	const first = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_./:@%,"
	const later = first + "+-"
	check := func(item string, want bool) {
		if got := refusedText(item) == ""; got != want {
			t.Errorf("item %q: accepted %v, want %v", item, got, want)
		}
	}
	for c := range utf8.RuneSelf {
		b := string(rune(c))
		check(b+"zz", strings.Contains(first, b))
		check("z"+b+"z", strings.Contains(later, b))
		check("zz"+b, strings.Contains(later, b))
	}
	for _, b := range []string{"é", "ż", "\u0085", "\u00a0", "\u2028", "１", "\x80"} {
		check(b+"zz", false)
		check("z"+b+"z", false)
		check("zz"+b, false)
	}
}

// The bound counts the script with the items in it.
func TestExpansionBoundCountsTheSplicedScript(t *testing.T) {
	items := make([]string, maxItems)
	for i := range items {
		items[i] = "i" + strconv.Itoa(i) + strings.Repeat("x", 50)
	}
	node := func(places int) []byte {
		return source("  a: {type: shell, foreach: [" + strings.Join(items, ", ") + "], run: \"" + strings.Repeat("{{item}} ", places) + "\"}\n")
	}
	if definition, report := Import(node(100), Options{}); definition == nil {
		t.Fatalf("refused: %q", refusals(report))
	}
	wantRefused(t, node(800), "nodes", "bytes of script")
}

// A refused id hides no other finding.
func TestARefusedIDStillHasItsScriptAndDependenciesJudged(t *testing.T) {
	long := strings.Repeat("a", 60)
	read := "run: \"echo '{{ item }}' {{ nodes.zz.output.stdout }}\", depends_on: [yy]"
	for _, nodes := range []string{
		"  n: {type: shell, foreach: [b, B], " + read + "}\n",
		"  n: {type: shell, foreach: [" + long + "-long], " + read + "}\n",
		"  n: {type: shell, foreach: [\"..\"], " + read + "}\n",
		"  n: {type: shell, foreach: [1.5], " + read + "}\n",
	} {
		_, report := Import(source(nodes), Options{})
		all := strings.Join(refusals(report), "\n")
		for _, want := range []string{"single quotes", "a node the source does not define", "depends_on names a node"} {
			if !strings.Contains(all, want) {
				t.Errorf("%s: missing %q in %s", nodes, want, all)
			}
		}
	}
	for _, name := range []string{"N", "--"} {
		_, report := Import(source("  n: {type: shell, run: x}\n  \""+name+"\": {type: shell, run: \"echo '{{ inputs.k }}'\"}\n"), Options{})
		if !strings.Contains(strings.Join(refusals(report), "\n"), "single quotes") {
			t.Errorf("node %q: %q", name, refusals(report))
		}
	}
}

func TestReportSaysWhatATimeoutAndARejectionReach(t *testing.T) {
	_, report := imported(t, "  a: {type: shell, run: x, foreach: [p, q], timeout_s: 2}\n  b: {type: shell, run: x, timeout_s: 2}\n  h: {type: human}\n")
	for text, want := range map[string][]string{
		"each item on its own": {"a.timeout_s"},
		"a rejection fails the run and skips every node that has not started": {"h.type"},
	} {
		if got := warningsWith(report, text); !slices.Equal(got, want) {
			t.Errorf("%q: warnings at %q, want %q", text, got, want)
		}
	}
	if len(report.Weakened) != 0 {
		t.Errorf("weakened %v", report.Weakened)
	}
}

func TestBlastRadiusIsKeyedByNodeID(t *testing.T) {
	definition, _ := imported(t, "  Ship It: {type: human, blast_radius: L2}\n")
	record := definition.Metadata["import"].(map[string]any)
	if radius := record["blast_radius"].(map[string]any); radius["ship-it"] != "L2" {
		t.Fatalf("metadata %#v", record)
	}
}
