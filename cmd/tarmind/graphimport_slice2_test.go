package main

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/agentctl"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

var updateImportGolden = flag.Bool("update-import-golden", false, "rewrite testdata/agentctl/slice2.graph.yaml")

// goldenSource holds every slice 2 construct that needs no local path.
const goldenSource = `version: 1
name: Release
nodes:
  build:
    type: shell
    foreach: [linux, darwin-arm64, 2]
    strict: true
    run: |
      echo {{ item }} "for {{ item }}" {{ inputs.version }}
  approve:
    type: human
    prompt: |
      Publish the builds?
    blast_radius: L3
    depends_on: [build]
  publish:
    type: shell
    run: "true"
    depends_on: [approve, build]
`

// roadmap: F0.1a-AC5
func TestImportOfForeachAndHumanMatchesTheGoldenGraph(t *testing.T) {
	source := importSource(t, goldenSource)
	path := filepath.Join("testdata", "agentctl", "slice2.graph.yaml")
	var first string
	for range 2 {
		code, out, errout := cli(t, "graph", "import", "--from", "agentctl-v1", source)
		if code != exitOK {
			t.Fatalf("code %d: %s", code, errout)
		}
		if *updateImportGolden {
			if err := os.WriteFile(path, []byte(out), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		// A Windows checkout may rewrite the line endings of the golden file.
		if out != strings.ReplaceAll(string(want), "\r\n", "\n") || first != "" && out != first {
			t.Fatalf("graph differs from %s:\n%s", path, out)
		}
		first = out
	}
}

func TestImportReportsEveryExpansionAndTheHumanFields(t *testing.T) {
	code, report, output := importJSONRun(t, importSource(t, goldenSource))
	if code != exitOK {
		t.Fatalf("code %d: %#v", code, report.Unsupported)
	}
	var text strings.Builder
	for _, tr := range report.Translations {
		text.WriteString(tr.Location + "|" + tr.Source + "|" + tr.Target + "\n")
	}
	for _, want := range []string{
		"build.foreach|item #1|node build_linux\n",
		"build.foreach|item #2|node build_darwin-arm64\n",
		"build.foreach|item #3|node build_2\n",
		"approve.depends_on|depends_on build|edge build_2.outputs.exit_code to input after_build_2\n",
		"publish.depends_on|depends_on approve|edge approve.outputs.decision to input after_approve\n",
		"approve.blast_radius|blast_radius|metadata.import.blast_radius\n",
		"build.run|{{ item }}|",
	} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("translation missing: %q in\n%s", want, text.String())
		}
	}
	var warnings []string
	for _, w := range report.Warnings {
		warnings = append(warnings, w.Location+" "+w.Message)
	}
	for _, want := range []string{"approve.blast_radius blast_radius is only recorded", "build.foreach the nodes of one foreach do not depend"} {
		if !strings.Contains(strings.Join(warnings, "\n"), want) {
			t.Errorf("warning missing: %q in %q", want, warnings)
		}
	}
	definition, err := readDefinition(output)
	if err != nil {
		t.Fatal(err)
	}
	record := definition.Metadata["import"].(graph.Metadata)
	if radius := record["blast_radius"].(graph.Metadata); radius["approve"] != "L3" || len(radius) != 1 {
		t.Errorf("metadata %#v", record)
	}
}

func TestImportMarksOnlyTheUnusedDecisionAsExpected(t *testing.T) {
	_, report, _ := importJSONRun(t, importSource(t, "version: 1\nname: g\nnodes:\n  ok: {type: human}\n"))
	for _, w := range report.Warnings {
		if w.Code == "W_DECLARED_OUTPUT_UNUSED" && w.Expected {
			return
		}
	}
	t.Fatalf("warnings %#v", report.Warnings)
}

// The graph holds the joined directory, and the report names no path.
func TestImportResolvesARelativeCwdAgainstWorkdir(t *testing.T) {
	workdir := t.TempDir()
	source := importSource(t, "version: 1\nname: g\nnodes:\n  a: {type: shell, run: \"true\", cwd: ./sub//dir}\n")
	code, report, output := importJSONRun(t, source, "--workdir", workdir)
	definition, err := readDefinition(output)
	if code != exitOK || err != nil {
		t.Fatalf("code %d: %v %#v", code, err, report.Unsupported)
	}
	if got := definition.Nodes["a"].Config["cwd"]; got != filepath.Join(workdir, "sub", "dir") {
		t.Fatalf("cwd %v", got)
	}
	document, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(document), "a path of this machine") {
		t.Fatalf("report %s", document)
	}
	// JSON escapes the separators of a Windows path.
	escaped, err := json.Marshal(workdir)
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{strings.Trim(string(escaped), `"`), "sub"} {
		if strings.Contains(string(document), leaked) {
			t.Errorf("report names %q: %s", leaked, document)
		}
	}
}

func TestImportRefusesACwdItCannotResolveAsWritten(t *testing.T) {
	workdir := t.TempDir()
	for _, cwd := range []string{"../x", "a/../b", "~/x", "$HOME/x", `C:\x`, "C:x", `\x`} {
		source := importSource(t, "version: 1\nname: g\nnodes:\n  a: {type: shell, run: \"true\", cwd: "+strconv.Quote(cwd)+"}\n")
		code, report, _ := importJSONRun(t, source, "--workdir", workdir)
		// filepath.IsAbs accepts a rooted drive path on Windows.
		if filepath.IsAbs(cwd) {
			continue
		}
		if code != exitGraph || !refusedAt(report.Unsupported, "a.cwd", "no feature") {
			t.Errorf("cwd %q: code %d %#v", cwd, code, report.Unsupported)
		}
	}
}

func TestImportRefusesABadWorkdirAsUsage(t *testing.T) {
	source := importFixture(t, "shell")
	base := t.TempDir()
	for _, workdir := range []string{"", "rel", base + string(filepath.Separator) + "..", base + "\nx"} {
		code, out, errout := cli(t, "graph", "import", "--from", "agentctl-v1", source, "--workdir", workdir)
		if code != exitUsage || out != "" || !strings.Contains(errout, "--workdir must be") {
			t.Errorf("--workdir %q: %d %q", workdir, code, errout)
		}
	}
}

func TestImportSaysAnUnusedWorkdirDidNothing(t *testing.T) {
	code, _, errout := cli(t, "graph", "import", "--from", "agentctl-v1", importFixture(t, "shell"), "--workdir", t.TempDir())
	if code != exitOK || !strings.Contains(errout, "--workdir was not used") {
		t.Fatalf("code %d: %q", code, errout)
	}
}

// Items that would run a command if spliced give no graph at all, so there is
// nothing that could run them.
func TestImportNeverWritesAGraphForAHostileItem(t *testing.T) {
	for _, item := range []string{"$(touch pwned)", "'; touch pwned; '", "`touch pwned`", "a;touch pwned", "a\ntouch pwned", `a"b`, "x|y", "a&b", "*", "~", "a b", "-rf", "+x", "fi", "a=b", "{a,b}", "a[0]", "a>b", "#c"} {
		data := "version: 1\nname: g\nnodes:\n  a: {type: shell, run: \"echo {{ item }}\", foreach: [" + strconv.Quote(item) + "]}\n"
		code, report, output := importJSONRun(t, importSource(t, data))
		if code != exitGraph || !refusedAt(report.Unsupported, "a.foreach", "no feature") {
			t.Errorf("item %q: code %d %#v", item, code, report.Unsupported)
		}
		if _, err := os.Stat(output); !os.IsNotExist(err) {
			t.Errorf("item %q: output exists (%v)", item, err)
		}
		if strings.Contains(report.Unsupported[0].Reason, "touch") {
			t.Errorf("item %q is quoted in the report", item)
		}
	}
}

// Both branches of a foreach run and a third node waits for them: validate,
// then run.
func TestImportedForeachRunsEveryItemBeforeTheFanIn(t *testing.T) {
	testenv.SkipOnWindows(t, posixOnly)
	dir := t.TempDir()
	source := `version: 1
name: fan
nodes:
  make:
    type: shell
    foreach: [one, two.txt, 3]
    cwd: .
    run: |
      printf '%s' {{ item }} > out-{{ item }}
      printf '%s' "<{{ item }}>" >> out-{{ item }}
  join:
    type: shell
    depends_on: [make]
    cwd: .
    run: cat out-one out-two.txt out-3
`
	code, report, output := importJSONRun(t, importSource(t, source), "--workdir", dir)
	if code != exitOK {
		t.Fatalf("import %d: %#v", code, report.Unsupported)
	}
	if code, out, errout := cli(t, "graph", "validate", output); code != exitOK {
		t.Fatalf("validate %d: %s %s", code, out, errout)
	}
	store := t.TempDir()
	if code, out, errout := cli(t, "run", output, "--store-dir", store, "--keep-shell-logs"); code != exitOK {
		t.Fatalf("run %d: %s %s", code, out, errout)
	}
	runID, all := onlyRun(t, store)
	for _, event := range artifactsOf(all) {
		payload := event.Payload.(events.ArtifactRecordedPayload)
		if event.NodeID == "join" && string(payload.Stream) == "stdout" {
			if got := string(readArtifact(t, store, runID, payload)); got != "one<one>two.txt<two.txt>3<3>" {
				t.Fatalf("stdout %q", got)
			}
			return
		}
	}
	t.Fatal("join recorded no stdout")
}

func TestImportedHumanNodeGatesTheNodesBehindIt(t *testing.T) {
	testenv.SkipOnWindows(t, posixOnly)
	dir := t.TempDir()
	source := "version: 1\nname: g\nnodes:\n  build: {type: shell, run: \"true\"}\n" +
		"  ok: {type: human, prompt: \"Apply?\", blast_radius: 2, depends_on: [build]}\n" +
		"  apply: {type: shell, run: \"touch applied\", cwd: " + strconv.Quote(dir) + ", depends_on: [ok]}\n"
	code, report, output := importJSONRun(t, importSource(t, source))
	if code != exitOK {
		t.Fatalf("import %d: %#v", code, report.Unsupported)
	}
	if code, out, errout := cli(t, "graph", "validate", output); code != exitOK {
		t.Fatalf("validate %d: %s %s", code, out, errout)
	}
	applied := filepath.Join(dir, "applied")
	if code, out, errout := cli(t, "run", output, "--reject", "ok"); code != 4 {
		t.Fatalf("rejected run %d: %s %s", code, out, errout)
	}
	if _, err := os.Stat(applied); !os.IsNotExist(err) {
		t.Fatalf("apply ran after a rejection (%v)", err)
	}
	if code, out, errout := cli(t, "run", output, "--approve", "ok"); code != exitOK {
		t.Fatalf("approved run %d: %s %s", code, out, errout)
	}
	if _, err := os.Stat(applied); err != nil {
		t.Fatal(err)
	}
}

func FuzzImportedPromptSurvivesSerialization(f *testing.F) {
	for _, seed := range []string{"ok", "\n\t x", "a\nb\n", "a \n\n\n", "x\u0085y", "a\u2028b", "\ufeffx", "- a: b", "|", "true", "a\r\nb", "null", " #", "\tx\n  y"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, prompt string) {
		data := []byte("version: 1\nname: g\nnodes:\n  a:\n    type: human\n    prompt: " + strconv.QuoteToASCII(prompt) + "\n")
		definition, report := agentctl.Import(data, agentctl.Options{})
		if definition == nil {
			return
		}
		if _, err := renderImport(definition, &report); err != nil {
			t.Fatalf("prompt %q: %v", prompt, err)
		}
	})
}

// Only the unused decision of a human node is a warning the mapping causes.
func TestImportExpectsNoOtherUnusedOutput(t *testing.T) {
	definition := &graph.Definition{Nodes: map[string]graph.NodeDefinition{"h": {Type: "human"}, "s": {Type: "shell"}}}
	for id, want := range map[string]bool{"h": true, "s": false} {
		d := graph.Diagnostic{Code: "W_DECLARED_OUTPUT_UNUSED", Location: graph.DiagnosticLocation{NodeID: id}}
		if got := expectedWarning(d, definition); got != want {
			t.Errorf("node %s: expected %v", id, got)
		}
	}
}

func TestImportNoticesEveryTextTheSerializationChanged(t *testing.T) {
	build := func(key, value string) *graph.Definition {
		config := graph.NodeConfig{"args": []any{"-c", "x"}, key: value}
		return &graph.Definition{Nodes: map[string]graph.NodeDefinition{"a": {Config: config}}}
	}
	for _, key := range []string{"cwd", "prompt"} {
		if sameTexts(build(key, "one"), build(key, "two")) || !sameTexts(build(key, "one"), build(key, "one")) {
			t.Errorf("%s is not compared", key)
		}
	}
}
