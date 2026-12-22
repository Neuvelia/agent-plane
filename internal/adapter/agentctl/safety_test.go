package agentctl

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestScannerRefusesWhereShellsReadTheQuotesOtherwise(t *testing.T) {
	cases := map[string]quoting{
		// $" " may nest quotes inside $( ) and ${ }
		`echo $"$(basename "{{ x }}")"`: untracked,
		`echo $"${a:-"{{ x }}"}"`:       untracked,
		// a line continuation joins the two halves of a token
		"echo \"$\\\n(printf \"<%s>\" \"{{ x }}\")\"":          untracked,
		"cat <\\\n<EOF\n{{ x }}\nEOF":                          untracked,
		"echo \"$(case\\\n x in x) echo ' {{ x }} ';; esac)\"": untracked,
		"echo $\\\n{{ x }}":                                    untracked,
		"echo a\\\n# \"\necho {{ x }}":                         untracked,
		"cmd \\\n  --flag {{ x }}":                             unquoted,
		"cmd && \\\n  other \"{{ x }}\"":                       doubleQuoted,
		"echo \"a\\\nb {{ x }}\"":                              doubleQuoted,
		// dash has no $' ': \' ends the string there
		`printf '%s|' $'\' '{{ x }}'`: untracked,
		`echo $'\'' {{ x }}`:          untracked,
		`echo $'a\\' {{ x }}`:         unquoted,
		// # after (( )) starts a comment
		"(( 1 ))#it's\necho '{{ x }}'":      untracked,
		"(( 1 ))#it's\necho {{ x }}":        unquoted,
		"((true)#'\n)\necho '{{ x }}'":      untracked,
		"(( 1 #'\n))\necho '{{ x }}'":       untracked,
		"(( 1 #'\n))\necho {{ x }}":         untracked,
		`(( (1) > 0 )) && echo {{ x }}`:     unquoted,
		`(( ((1)) > 0 )) && echo "{{ x }}"`: doubleQuoted,
	}
	for script, want := range cases {
		found := scanPlaceholders(script)
		if len(found) != 1 || found[0].quoting != want {
			t.Errorf("%q: %+v, want quoting %d", script, found, want)
		}
	}
}

func TestReportDoesNotPromiseThatAValueCannotBeExecuted(t *testing.T) {
	_, report := Import(source("  a: {type: shell, run: x}\n  b: {type: shell, run: \"if [[ {{ nodes.a.output.stdout }} -gt 0 ]]; then echo {{ inputs.k }}; fi\", strict: true}\n  c: {type: shell, run: x}\n"))
	var again []string
	for _, w := range report.Warnings {
		if strings.Contains(w.Message, "evaluates its argument again") {
			again = append(again, w.Location)
			for _, construct := range []string{"eval", "sh -c", "-eq", "(( ))", "array subscript"} {
				if !strings.Contains(w.Message, construct) {
					t.Errorf("the warning does not name %s: %q", construct, w.Message)
				}
			}
		}
	}
	if !slices.Equal(again, []string{"b.run"}) {
		t.Errorf("warnings at %q, want one for b.run", again)
	}
	for _, entry := range report.Translations {
		if strings.Contains(entry.Target, "passed as data") {
			t.Errorf("overstated: %q", entry.Target)
		}
	}
}

func TestReportNamesEveryDecisionWithoutAPlaceholder(t *testing.T) {
	_, report := Import(source("  a: {type: shell, run: \"  x\"}\n  b: {type: shell, run: x, depends_on: [a]}\n  c: {type: shell, run: \"echo {{ nodes.a.output.stdout }}\"}\n"))
	for _, want := range []Translation{
		{Location: "a.run", Source: "leading blank space", Target: "removed"},
		{Location: "b.depends_on", Source: "depends_on a", Target: "edge a.outputs.exit_code to input after_a"},
	} {
		if !slices.Contains(report.Translations, want) {
			t.Errorf("translation missing: %+v in %+v", want, report.Translations)
		}
	}
	for _, want := range []Warning{
		{Message: emptyEnvironment},
		{Location: "c.run", Message: "the script reads a without depends_on; the edge adds the dependency"},
	} {
		if !slices.Contains(report.Warnings, want) {
			t.Errorf("warning missing: %+v in %+v", want, report.Warnings)
		}
	}
}

// A ring whose every node also depends on the first one has a back edge per
// node; the report must not grow with the square of the source.
func TestCycleReportIsBounded(t *testing.T) {
	const size = 2000
	var nodes strings.Builder
	for i := range size {
		fmt.Fprintf(&nodes, "  a%d: {type: shell, run: x, depends_on: [a%d", i, (i+1)%size)
		if i > 1 && i < size-1 {
			nodes.WriteString(", a0")
		}
		nodes.WriteString("]}\n")
	}
	definition, report := Import(source(nodes.String()))
	total := 0
	for _, u := range report.Unsupported {
		total += len(u.Reason)
	}
	if definition != nil || len(report.Unsupported) > 21 || total > 8000 {
		t.Fatalf("%d entries, %d bytes of reasons: %.900q", len(report.Unsupported), total, refusals(report))
	}
	if !slices.ContainsFunc(report.Unsupported, func(u Unsupported) bool { return strings.Contains(u.Reason, "and 1991 more") }) {
		t.Errorf("a long cycle is not shortened: %.300q", refusals(report))
	}
	if !slices.ContainsFunc(report.Unsupported, func(u Unsupported) bool { return strings.Contains(u.Reason, "more cycles") }) {
		t.Errorf("the report does not say that cycles were left out")
	}
}

func TestTrimmingDoesNotTurnAScriptIntoAnOption(t *testing.T) {
	for _, run := range []string{" -v; echo x", "\\n+x; echo x"} {
		wantRefused(t, source("  a: {type: shell, run: \""+run+"\"}\n"), "a.run", "read as an option")
	}
	if definition, report := Import(source("  a: {type: shell, run: \"-v; echo x\"}\n")); definition == nil {
		t.Errorf("an untrimmed script is refused: %q", refusals(report))
	}
}

func TestCustomTagsOnCollectionsAreRefused(t *testing.T) {
	wantRefused(t, source("  a: !weird {type: shell, run: x}\n"), "line 4", "custom YAML tag")
	wantRefused(t, source("  a: {type: shell, run: x}\n  b: {type: shell, run: x, depends_on: !weird [a]}\n"), "line 5", "custom YAML tag")
	wantRefused(t, []byte("!weird\nversion: 1\nname: g\nnodes:\n  a: {type: shell, run: x}\n"), "line 1", "custom YAML tag")
}

// yaml.v3 cannot write every string that starts with one of these, and the
// shell does not treat them as blank, so they cannot be trimmed away.
func TestLeadingUnicodeLineSeparatorIsRefused(t *testing.T) {
	for _, run := range []string{`\u2028\n0`, `\u2029\n\t`, ` \n\u2028echo x`} {
		wantRefused(t, source("  a: {type: shell, run: \""+run+"\"}\n"), "a.run", "Unicode line separator")
	}
	if definition, report := Import(source("  a: {type: shell, run: \"echo x\\u2028y\"}\n")); definition == nil {
		t.Errorf("a separator inside a script is refused: %q", refusals(report))
	}
}

// A filter or an index is another placeholder form, not part of a name
// (ADR-0069, decision 2).
func TestAFilterIsNotPartOfAName(t *testing.T) {
	for _, body := range []string{"inputs.k|upper", "inputs.k[0]", "inputs.=k", "nodes.a.output.stdout|upper"} {
		data := source("  a: {type: shell, run: x}\n  b: {type: shell, run: \"echo {{ " + body + " }}\", depends_on: [a]}\n")
		wantRefused(t, data, "b.run", "unsupported placeholder form")
	}
	data := source("  a: {type: shell, run: x}\n  b: {type: shell, run: \"echo {{ nodes.a|upper.output.stdout }}\", depends_on: [a]}\n")
	wantRefused(t, data, "b.run", "a node the source does not define")
	if definition, report := Import(source("  a: {type: shell, run: \"echo {{ inputs.A-b_c.2 }}\"}\n")); definition == nil {
		t.Errorf("a plain input name is refused: %q", refusals(report))
	}
}
