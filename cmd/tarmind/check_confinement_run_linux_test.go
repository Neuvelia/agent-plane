package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// F3.9f from the command line: loops whose check is confined.

type confinedJSON struct {
	Status      string         `json:"status"`
	Events      []events.Event `json:"events"`
	Diagnostics []struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"diagnostics"`
}

// goLoopFixture is a Go module whose test fails at the base commit, a fake
// Codex that first writes a wrong value and then the right one, a golden patch
// and a graph of two units: a is corrected by a confined `go test`, b reads a's
// files through its view.
type goLoopFixture struct {
	source, graphPath, codex, root string
	// cli is built before HOME is replaced: the build needs the module cache.
	cli string
}

func newGoLoopFixture(t *testing.T) goLoopFixture {
	t.Helper()
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("needs the go tool")
	}
	cli := buildGoldenBinary(t)
	t.Setenv("HOME", canonicalDir(t))
	t.Setenv("GOTOOLCHAIN", "local")
	source, marks := canonicalDir(t), t.TempDir()
	// The test also tries to write into the source checkout: from a worktree
	// that must fail, in the baseline, the golden proof and every attempt.
	leak := filepath.Join(source, "leak")
	writeText(t, filepath.Join(source, "go.mod"), "module example.invalid/m\n\ngo 1.22\n")
	writeText(t, filepath.Join(source, "value.go"), "package m\n\nfunc Value() int { return 0 }\n")
	writeText(t, filepath.Join(source, "value_test.go"), fmt.Sprintf(`package m

import (
	"os"
	"testing"
)

func TestValue(t *testing.T) {
	if os.WriteFile(%q, []byte("x"), 0o600) == nil {
		t.Fatal("wrote into the source checkout")
	}
	if Value() != 2 {
		t.Fatalf("value is %%d", Value())
	}
}
`, leak))
	isolationGit(t, source, "init", "-q")
	isolationGit(t, source, "add", ".")
	isolationGit(t, source, "commit", "-qm", "base")

	writeText(t, filepath.Join(source, "value.go"), "package m\n\nfunc Value() int { return 2 }\n")
	patch := filepath.Join(t.TempDir(), "golden.diff")
	writeText(t, patch, isolationGit(t, source, "diff")+"\n")
	isolationGit(t, source, "checkout", "-q", "value.go")

	binary := filepath.Join(t.TempDir(), "codex")
	mark := strconv.Quote(filepath.Join(marks, "tried"))
	writeText(t, binary, `#!/bin/sh
case "$*" in
 *--version*) echo 'codex-cli 0.163.0-alpha.10.2';exit;;
 *--help*) echo '--no-daemon --ask-for-approval --sandbox --ignore-user-config --ephemeral --json --color --cd --output-schema --output-last-message';exit;;
esac
while [ $# -gt 0 ];do case "$1" in --cd) shift;work=$1;; --output-last-message) shift;result=$1;; esac;shift;done
cd "$work" || exit 1
prompt=$(cat)
case "$prompt" in
 *UNIT_B*) printf b >b.txt;;
 *) value=1; if [ -e `+mark+` ]; then value=2; fi; : >`+mark+`
    printf 'package m\n\nfunc Value() int { return %s }\n' "$value" >value.go;;
esac
printf '{"summary":"done","artifacts":[]}' >"$result"
`)
	if err := os.Chmod(binary, 0o700); err != nil {
		t.Fatal(err)
	}
	f := goLoopFixture{source: source, cli: cli, codex: binary, root: filepath.Join(canonicalDir(t), "worktrees"), graphPath: filepath.Join(t.TempDir(), "graph.yaml")}
	writeText(t, f.graphPath, f.graph(goTool, patch))
	return f
}

func (f goLoopFixture) graph(goTool, patch string) string {
	// The baseline of unit a runs before its producer, so its check reads a
	// graph input; the check of unit b reads its candidate.
	unit := func(id, view, command, inputs, gateInput, more string) string {
		return fmt.Sprintf(`  %[1]s:
    type: agent
    config: {adapter: codex, workspace: %[2]q, task: UNIT_%[3]s, allowed_paths: ["./"], isolation: worktree%[4]s}
    inputs: {%[6]s}
    outputs: {summary: {type: string, required: true}}
    loop:
      max_attempts: 2
      gate:
        inputs: {%[7]s: {type: string, required: true}%[9]s}
        config: {check_id: check-%[1]s, kind: test_command, input: %[7]s, %[5]s, cwd: %[2]q, env_allowlist: [PATH, HOME, GOTOOLCHAIN], side_effects: workspace_writes, confinement: required}
%[8]s`, id, f.source, strings.ToUpper(id), view, command, inputs, gateInput, more, map[string]string{"seed": ", candidate: {type: string}"}[gateInput])
	}
	goTest := fmt.Sprintf(`command: %q, args: [test, ./...]`, goTool)
	seesA := `command: /bin/sh, args: ["-c", "grep -q 'return 2' value.go"]`
	baseline := "      baseline: {require: red, golden_patch: " + strconv.Quote(patch) + "}\n" +
		"      bindings:\n        - {from: node.inputs.seed, to: gate.inputs.seed}\n        - {from: candidate.outputs.summary, to: gate.inputs.candidate}\n"
	candidate := "      bindings:\n        - {from: candidate.outputs.summary, to: gate.inputs.candidate}\n"
	return "schema_version: 0\nid: confined-go\nunits: [a, b]\ninputs: {seed: {type: string, required: true}}\nnodes:\n" +
		unit("a", "", goTest, "seed: {type: string, required: true}", "seed", baseline) +
		unit("b", ", workspace_view: integrated", seesA, "seen: {type: string, required: true}", "candidate", candidate) +
		"graph_input_bindings: [{from: inputs.seed, to: a.inputs.seed}]\n" +
		"edges:\n  - {from: a.outputs.summary, to: b.inputs.seen}\noutputs: {}\n"
}

func (f goLoopFixture) run(t *testing.T) (int, confinedJSON, string) {
	t.Helper()
	stdout, stderr, exit := runGolden(t, f.cli, "run", f.graphPath, "--input", "seed=x", "--adapter", "codex", "--codex-bin", f.codex, "--worktree-root", f.root, "--json")
	var document confinedJSON
	if err := json.Unmarshal(stdout, &document); err != nil {
		t.Fatalf("exit %d: %v\n%s\n%s", exit, err, stdout, stderr)
	}
	return exit, document, stderr
}

// An Agent's loop with isolation, a baseline, a golden proof, a correction and a
// view, with every check confined.
//
// roadmap: F3.9f-AC2, F3.9f-AC10
func TestAgentLoopWithAConfinedGoTestIsRedThenCorrected(t *testing.T) {
	requireConfinement(t)
	f := newGoLoopFixture(t)
	exit, document, stderr := f.run(t)
	if exit != 0 {
		t.Fatalf("exit %d: %s %+v", exit, stderr, document)
	}
	var verdicts []string
	for _, e := range document.Events {
		switch p := e.Payload.(type) {
		case events.BaselineCheckPayload:
			verdicts = append(verdicts, e.NodeID+" baseline "+string(p.Classification))
		case events.GateCheckPayload:
			verdicts = append(verdicts, e.NodeID+" "+string(p.Verdict))
			if !strings.Contains(p.Reason, "; confinement: network, writes, credentials; localhost: ") {
				t.Errorf("reason %q", p.Reason)
			}
		}
	}
	want := []string{"a baseline red", "a red", "a green", "b green"}
	if !slices.Equal(verdicts, want) {
		t.Fatalf("checks %v, want %v", verdicts, want)
	}
	if status := isolationGit(t, f.source, "status", "--porcelain"); status != "" {
		t.Fatalf("source checkout changed: %s", status)
	}
}

// Without a usable HOME the profile is not available: the run does not start.
//
// roadmap: F3.9f-AC4
func TestRunWhoseCheckCannotBeConfinedDoesNotStart(t *testing.T) {
	requireConfinement(t)
	f := newGoLoopFixture(t)
	t.Setenv("HOME", "")
	exit, document, stderr := f.run(t)
	if exit != exitGraph || len(document.Events) != 0 || len(document.Diagnostics) != 1 || document.Diagnostics[0].Code != "E_CONFINEMENT_UNAVAILABLE" {
		t.Fatalf("exit %d: %s %+v", exit, stderr, document)
	}
	if !strings.Contains(document.Diagnostics[0].Message, "the credential list cannot be made unreadable") {
		t.Errorf("message %q", document.Diagnostics[0].Message)
	}
	if entries, err := os.ReadDir(f.root); err == nil && len(entries) != 0 {
		t.Errorf("worktrees made: %v", entries)
	}
}

// A resumed run holds its check to the same limits, and a resume that cannot is
// refused before anything is written.
//
// roadmap: F3.9f-AC10
func TestResumedRunConfinesItsCheck(t *testing.T) {
	requireConfinement(t)
	home, work, outside, marks, dir := canonicalDir(t), canonicalDir(t), canonicalDir(t), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	die := filepath.Join(marks, "die")
	writeText(t, die, "")
	produce := fmt.Sprintf(`if [ -e %[1]s ]; then rm %[1]s; kill -9 $PPID $$; fi; printf done`, die)
	check := fmt.Sprintf(`echo x >inside && ! echo x 2>/dev/null >%s`, filepath.Join(outside, "leak"))
	graphPath := filepath.Join(t.TempDir(), "graph.yaml")
	writeText(t, graphPath, fmt.Sprintf(`schema_version: 0
id: confined-resume
inputs: {}
nodes:
  a:
    type: shell
    config: {command: /bin/sh, args: ["-c", %q], cwd: %q}
    outputs: {stdout: {type: string, required: true}}
    loop:
      max_attempts: 2
      gate:
        inputs: {candidate: {type: string, required: true}}
        config: {check_id: tests, kind: test_command, input: candidate, command: /bin/sh, args: ["-c", %q], cwd: %q, side_effects: workspace_writes, confinement: required}
      bindings:
        - {from: candidate.outputs.stdout, to: gate.inputs.candidate}
edges: []
outputs: {}
`, produce, work, check, work))
	crash(t, nil, "run", graphPath, "--resumable", "--store-dir", dir)
	run := isolatedRun{dir: dir}
	id := onlyRunID(t, dir)

	t.Setenv("HOME", "")
	before := logBytes(t, run.store(), id)
	code, printed, errout := resumeCLI(t, run.store(), id, "--retry", "a", "--json")
	if code != exitGraph || !strings.Contains(printed, "E_CONFINEMENT_UNAVAILABLE") {
		t.Fatalf("exit %d: %s %s", code, errout, printed)
	}
	if after := logBytes(t, run.store(), id); after != before {
		t.Fatal("a refused resume wrote to the log")
	}

	t.Setenv("HOME", home)
	code, document, errout := resumeJSON(t, run.store(), id, "--retry", "a")
	if code != exitOK {
		t.Fatalf("exit %d: %s %+v", code, errout, document)
	}
	if log := logBytes(t, run.store(), id); !strings.Contains(log, "confinement: network, writes, credentials") {
		t.Fatalf("the resumed check does not name its limits: %s", log)
	}
	if _, err := os.Stat(filepath.Join(outside, "leak")); !os.IsNotExist(err) {
		t.Fatalf("the check wrote outside: %v", err)
	}
}

// The probe grants what a start grants, so a runner whose TMPDIR lies inside the
// check's cwd is refused before the run starts.
//
// roadmap: F3.9f-AC4
func TestRunnerTemporaryDirectoryInsideTheCheckIsRefusedInPreflight(t *testing.T) {
	requireConfinement(t)
	t.Setenv("HOME", canonicalDir(t))
	work, store := canonicalDir(t), t.TempDir()
	inside := filepath.Join(work, "tmp")
	if err := os.Mkdir(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	graphPath := filepath.Join(t.TempDir(), "graph.yaml")
	writeText(t, graphPath, fmt.Sprintf(`schema_version: 0
id: confined-tmpdir
inputs: {}
nodes:
  a:
    type: shell
    config: {command: /bin/sh, args: ["-c", "echo x >produced"], cwd: %q}
    outputs: {stdout: {type: string, required: true}}
    loop:
      max_attempts: 1
      gate:
        inputs: {candidate: {type: string, required: true}}
        config: {check_id: tests, kind: test_command, input: candidate, command: /bin/true, cwd: %q, side_effects: none, confinement: required}
      bindings:
        - {from: candidate.outputs.stdout, to: gate.inputs.candidate}
edges: []
outputs: {}
`, work, work))
	t.Setenv("TMPDIR", inside)
	code, printed, errout := cli(t, "run", graphPath, "--json", "--store-dir", store)
	if code != exitGraph || !strings.Contains(printed, "E_CONFINEMENT_UNAVAILABLE") {
		t.Fatalf("exit %d: %s %s", code, errout, printed)
	}
	if entries, err := os.ReadDir(store); err != nil || len(entries) != 0 {
		t.Errorf("stored: %v, %v", entries, err)
	}
	if _, err := os.Stat(filepath.Join(work, "produced")); !os.IsNotExist(err) {
		t.Errorf("the producer ran: %v", err)
	}
	if strings.Contains(printed, "exit status") {
		t.Errorf("the reason names an exit status: %s", printed)
	}
}
