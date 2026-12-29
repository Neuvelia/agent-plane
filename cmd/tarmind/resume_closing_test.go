package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// A resume that only finishes the run starts nothing, so it needs no secret; any
// other keeps the checks of `run` (F3.3 open point 4).

// usedUp makes the resume only finish the run: the recorded run limit is over.
// The recorded start is moved back, because the time between the first and the
// last event is zero when the wall clock stepped back during the run.
func usedUp(t *testing.T, s store.Store, id, node string) {
	t.Helper()
	editManifest(t, s, id, func(m map[string]any) { m["run_timeout_ns"] = 1 })
	cutLog(t, s, id, events.NodeStarted, node)
	startedAt(t, s, id, longAgo)
}

// longAgo as the start of a run uses its limit up for certain: the wall clock
// can step back during a test, and a run time below zero counts as none.
const longAgo = "2000-01-01T00:00:00Z"

// startedAt rewrites the timestamp of run_started.
func startedAt(t *testing.T, s store.Store, id, timestamp string) {
	t.Helper()
	first := regexp.MustCompile(`"timestamp":"[^"]*"`)
	rewrite(t, filepath.Join(s.Dir, id, "events.jsonl"), func(log string) string {
		at := first.FindStringIndex(log)
		return log[:at[0]] + `"timestamp":"` + timestamp + `"` + log[at[1]:]
	})
}

// unsetEnv removes name until the test ends.
func unsetEnv(t *testing.T, name string) {
	t.Helper()
	t.Setenv(name, "")
	if err := os.Unsetenv(name); err != nil {
		t.Fatal(err)
	}
}

func TestRunsResumeClosesARunWhoseSecretIsGone(t *testing.T) {
	t.Setenv("AP_GONE_SECRET", "gone-secret-31d0")
	s, id := secretRun(t, "--redact-env", "AP_GONE_SECRET")
	cutLog(t, s, id, events.NodeStarted, "w")
	unsetEnv(t, "AP_GONE_SECRET")
	requireCommandRefused(t, s, id, refusalCase{args: []string{"--retry", "w"}, exit: exitUsage, message: "AP_GONE_SECRET"})

	s, id = secretRun(t)
	editManifest(t, s, id, func(m map[string]any) { m["redact_env"] = []string{"AP_GONE_SECRET"} })
	usedUp(t, s, id, "w")
	if code, document, errout := resumeJSON(t, s, id); code != exitRunTimeout || document.Status != "cancelled" {
		t.Fatalf("code=%d %+v %s", code, document, errout)
	}
}

// The graph holds a value that is configured only now: a node may not start, the
// run can still be closed, and the value is masked in what the command prints.
func TestRunsResumeClosesARunWhoseGraphHoldsASecret(t *testing.T) {
	const held = "resumed-closing"
	for _, mode := range [][]string{{"--json"}, {"--watch"}, nil} {
		t.Setenv("AP_HELD_SECRET", "something-else-0c1")
		s, id := secretRun(t, "--redact-env", "AP_HELD_SECRET")
		cutLog(t, s, id, events.NodeStarted, "w")
		t.Setenv("AP_HELD_SECRET", held)
		requireCommandRefused(t, s, id, refusalCase{args: []string{"--retry", "w"}, exit: exitGraph, message: "redact-env secret"})

		s2, done := secretRun(t)
		editManifest(t, s2, done, func(m map[string]any) { m["redact_env"] = []string{"AP_HELD_SECRET"} })
		usedUp(t, s2, done, "w")
		code, out, errout := resumeCLI(t, s2, done, mode...)
		if code != exitRunTimeout || strings.Contains(out+errout, held) {
			t.Fatalf("%v: code=%d %q %q", mode, code, out, errout)
		}
		if len(mode) == 1 && mode[0] == "--json" && !strings.Contains(out, `"graph_id":"***"`) {
			t.Fatalf("%q", out)
		}
	}
}

func TestRunsResumeClosesARunWithAnUnredactedEnvironmentRef(t *testing.T) {
	s, id := agentRefRun(t)
	cutLog(t, s, id, events.NodeStarted, "agent")
	editManifest(t, s, id, func(m map[string]any) { m["redact_env"] = []string{} })
	args := append([]string{"--retry", "agent"}, recordedFlags(t, s, id)...)
	requireCommandRefused(t, s, id, refusalCase{args: args, exit: exitUsage, message: "AP_AGENT_REF"})

	s, id = agentRefRun(t)
	editManifest(t, s, id, func(m map[string]any) { m["redact_env"] = []string{} })
	usedUp(t, s, id, "agent")
	if code, document, errout := resumeJSON(t, s, id); code != exitRunTimeout || document.Status != "cancelled" {
		t.Fatalf("code=%d %+v %s", code, document, errout)
	}
}

// secretRun is a finished resumable run of one Shell node.
func secretRun(t *testing.T, extra ...string) (store.Store, string) {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	path := graphFile(t, `schema_version: 0
id: resumed-closing
inputs: {}
nodes:
  w:
    type: shell
    config: {command: /bin/sh, args: [-c, "true"]}
edges: []
outputs: {}
`)
	dir := t.TempDir()
	if code, _, errout := cli(t, append([]string{"run", path, "--store-dir", dir, "--resumable"}, extra...)...); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	id, _ := onlyRun(t, dir)
	return store.Store{Dir: dir}, id
}

// agentRefRun is a finished resumable run of an Agent node that names
// AP_AGENT_REF in environment_refs.
func agentRefRun(t *testing.T) (store.Store, string) {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the Codex adapter")
	t.Setenv("AP_AGENT_REF", "ref-value-5512")
	workspace, dir := t.TempDir(), t.TempDir()
	isolationGit(t, workspace, "init", "-q")
	isolationGit(t, workspace, "commit", "--allow-empty", "-qm", "base")
	binary := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(binary, []byte(fakeCodex), 0o700); err != nil {
		t.Fatal(err)
	}
	path := graphFile(t, "schema_version: 0\nid: resumed-ref\ninputs: {}\nnodes:\n  agent:\n    type: agent\n    config: {adapter: codex, workspace: "+workspace+", task: edit, environment_refs: [AP_AGENT_REF]}\n    outputs: {summary: {type: string, required: true}}\nedges: []\noutputs: {}\n")
	if code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable", "--adapter", "codex", "--codex-bin", binary, "--redact-env", "AP_AGENT_REF"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	id, _ := onlyRun(t, dir)
	return store.Store{Dir: dir}, id
}

func TestSecretMaskCoversOverlapsAndEncodings(t *testing.T) {
	mask := secretMask{}
	for _, form := range []string{"abcd", "cdef", `q"uote`} {
		mask.add(form)
	}
	if got := mask.apply(`x-abcdef-y q"uote q\"uote`); got != "x-***-y *** ***" {
		t.Fatalf("%q", got)
	}
	if got := terminalSafe("a\x1b[2Jb"); got != `"a\x1b[2Jb"` {
		t.Fatalf("%q", got)
	}
}

// Without every secret of the graph no file name can be cleared, so none shows.
func TestARefusalShowsNoNameWhileASecretIsMissing(t *testing.T) {
	refusal := resume.Refusal{Code: resume.CodeScopeViolation, Paths: []resume.LeftoverPath{{NodeID: "w", Path: "maybe-secret"}}, Detail: `w: "maybe-secret"`}
	got := maskedRefusal(refusal, secretMask{missing: []string{"token"}})
	if len(got.Paths) != 0 || strings.Contains(got.Detail, "maybe-secret") || !strings.Contains(got.Detail, "token") {
		t.Fatalf("%+v", got)
	}
}

// A text of the planner quotes file names; an escape must not hide a value.
func TestSecretMaskReadsQuotedNames(t *testing.T) {
	mask := secretMask{}
	mask.add("a\tb")
	text := `changed: "x-a\tb", "plain" and more`
	if got := mask.applyQuoted(text); got != `changed: "x-***", "plain" and more` {
		t.Fatalf("%q", got)
	}
	mask.missing = []string{"token"}
	if got := mask.applyQuoted(text); got != `changed: "***", "***" and more` {
		t.Fatalf("%q", got)
	}
}

// A value that also occurs in the structure of a JSON document is masked in the
// document's graph text only: the document stays readable.
func TestRunsResumeMasksFieldsNotTheDocument(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	for _, held := range []string{"1", `"`, "e", "w"} {
		s, id := closingRun(t)
		editManifest(t, s, id, func(m map[string]any) { m["redact_env"] = []string{"AP_SHORT_SECRET"} })
		usedUp(t, s, id, "w")
		t.Setenv("AP_SHORT_SECRET", held)
		code, out, errout := resumeCLI(t, s, id, "--json")
		var document struct {
			Command string `json:"command"`
			Status  string `json:"status"`
			RunID   string `json:"run_id"`
			Nodes   []struct {
				NodeID string `json:"node_id"`
			} `json:"nodes"`
		}
		if err := json.Unmarshal([]byte(out), &document); err != nil {
			t.Fatalf("%q: %v %q %q", held, err, out, errout)
		}
		want := "w"
		if held == "w" {
			want = maskedText
		}
		if code != exitRunTimeout || document.Command != resumeName || document.Status != "cancelled" || document.RunID != id || document.Nodes[0].NodeID != want {
			t.Fatalf("%q: code=%d %+v", held, code, document)
		}
	}
}

// Every graph name holds the value, with a kept, an uncertain and a pending node:
// a document field that shows graph text and is missing in graphText fails here.
func TestRunsResumeMasksTheValueInEveryGraphName(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	const held = "leaky77"
	node := func(name, inputs string) string {
		return "  " + name + ":\n    type: shell\n    config: {command: /bin/sh, args: [-c, \"true\"]}\n" + inputs + "    outputs: {stdout: {type: string, required: true}}\n"
	}
	reads := "    inputs: {" + held + "-in: {type: string, required: true}}\n"
	path := graphFile(t, "schema_version: 0\nid: "+held+"-graph\ninputs: {}\nnodes:\n"+
		node(held+"-a", "")+node(held+"-b", reads)+node(held+"-c", reads)+
		"edges:\n  - {from: "+held+"-a.outputs.stdout, to: "+held+"-b.inputs."+held+"-in}\n  - {from: "+held+"-b.outputs.stdout, to: "+held+"-c.inputs."+held+"-in}\n"+
		"outputs:\n  "+held+"-out: {from: "+held+"-c.outputs.stdout}\n")
	dir := t.TempDir()
	if code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	id, _ := onlyRun(t, dir)
	s := store.Store{Dir: dir}
	editManifest(t, s, id, func(m map[string]any) { m["redact_env"] = []string{"AP_NAME_SECRET"} })
	usedUp(t, s, id, held+"-b")
	t.Setenv("AP_NAME_SECRET", held)
	code, out, errout := resumeCLI(t, s, id, "--json")
	if code != exitRunTimeout || strings.Contains(out+errout, held) {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}
	for _, field := range []string{"kept", "uncertain", "pending"} {
		if !strings.Contains(out, `"`+field+`":["***`) {
			t.Fatalf("%s is not shown: %s", field, out)
		}
	}
}

// closingRun is a finished resumable run whose graph holds 1, a quote, e and w.
func closingRun(t *testing.T) (store.Store, string) {
	t.Helper()
	path := graphFile(t, `schema_version: 0
id: closing
inputs: {}
nodes:
  w:
    type: shell
    config: {command: /bin/sh, args: [-c, "true 1 \"e\" w"]}
edges: []
outputs: {}
`)
	dir := t.TempDir()
	if code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	id, _ := onlyRun(t, dir)
	return store.Store{Dir: dir}, id
}

// A changed graph is reported before a variable that the run can no longer use.
func TestRunsResumeReportsAChangedGraphBeforeAnUnsetVariable(t *testing.T) {
	s, id := secretRun(t)
	cutLog(t, s, id, events.NodeStarted, "w")
	manifest, err := s.ReadManifest(id)
	if err != nil {
		t.Fatal(err)
	}
	rewrite(t, manifest.GraphPath, func(doc string) string { return strings.Replace(doc, `"true"`, `"false"`, 1) })
	editManifest(t, s, id, func(m map[string]any) { m["redact_env"] = []string{"AP_NEVER_SET"} })
	requireCommandRefused(t, s, id, refusalCase{args: []string{"--retry", "w"}, exit: exitRun, code: resume.CodeGraphChanged})
}

// A finishing resume needs no secret also when a flag is wrong: the answer is
// about the flag. It stores no content, so it announces none.
func TestRunsResumeThatOnlyFinishesAnswersForTheFlagAndAnnouncesNothing(t *testing.T) {
	t.Setenv("AP_GONE_SECRET", "gone-secret-31d0")
	s, id := secretRun(t, "--redact-env", "AP_GONE_SECRET", "--keep-shell-logs", "--record-diffs")
	usedUp(t, s, id, "w")
	unsetEnv(t, "AP_GONE_SECRET")
	requireCommandRefused(t, s, id, refusalCase{args: []string{"--retry", "nosuch"}, exit: exitUsage, message: "--retry"})
	code, _, errout := resumeCLI(t, s, id)
	if code != exitRunTimeout || strings.Contains(errout, "tarmind: --") {
		t.Fatalf("code=%d %q", code, errout)
	}
}

// A manifest weakened after an enforced run is refused: the log says enforce.
func TestRunsResumeRefusesAWeakerPolicyModeThanTheLogRecords(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	path := graphFile(t, `schema_version: 0
id: enforced
inputs: {}
nodes:
  w:
    type: shell
    config: {command: /bin/sh, args: [-c, "printf w"], policy: {network: on}}
    outputs: {stdout: {type: string}}
  v:
    type: shell
    inputs: {in: {type: string, required: true}}
    config: {command: /bin/sh, args: [-c, "true"], input_env: {in: IN}}
edges: [{from: w.outputs.stdout, to: v.inputs.in}]
outputs: {}
`)
	dir := t.TempDir()
	if code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable", "--policy-mode", "enforce"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	cutLog(t, s, id, events.NodeStarted, "v")
	editManifest(t, s, id, func(m map[string]any) { m["policy_mode"] = "audit" })
	requireCommandRefused(t, s, id, refusalCase{args: []string{"--retry", "v"}, exit: exitRun, message: "evaluated in enforce mode"})
}

// approvedRun is a finished resumable run of w, an approved human node and then
// a node that a crash can interrupt.
func approvedRun(t *testing.T) (store.Store, string) {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	path := graphFile(t, `schema_version: 0
id: approved-then-work
inputs: {}
nodes:
  w:
    type: shell
    config: {command: /bin/sh, args: [-c, "printf w"]}
    outputs: {stdout: {type: string}}
  ask:
    type: human
    inputs: {in: {type: string, required: true}}
    config: {prompt: ok}
    outputs: {decision: {type: string}}
  after:
    type: shell
    inputs: {in: {type: string, required: true}}
    config: {command: /bin/sh, args: [-c, "true"], input_env: {in: IN}}
edges: [{from: w.outputs.stdout, to: ask.inputs.in}, {from: ask.outputs.decision, to: after.inputs.in}]
outputs: {}
`)
	dir := t.TempDir()
	if code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable", "--approve", "ask"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	id, _ := onlyRun(t, dir)
	return store.Store{Dir: dir}, id
}

// A decided node without a recorded end is retried only with a way to decide it
// again, and the operator is told what was decided (F3.3 T5).
func TestRunsResumeRetriesADecidedHumanNodeOnlyWithADecider(t *testing.T) {
	const decided = `node "ask" was already decided (approved)`
	s, id := approvedRun(t)
	cutLog(t, s, id, events.ApprovalDecided, "ask")
	requireCommandRefused(t, s, id, refusalCase{exit: exitRun, code: resume.CodeUncertainNodes, message: decided})
	before := logBytes(t, s, id)
	code, out, errout := resumeCLI(t, s, id, "--retry", "ask")
	if code != exitGraph || out != "" || !strings.Contains(errout, decided) ||
		!strings.Contains(errout, `node "ask" needs a decision`) || !strings.Contains(errout, "--approve ask or --reject ask") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errout)
	}
	if after := logBytes(t, s, id); after != before {
		t.Fatalf("a refusal changed the log:\n%q", after)
	}
}

// The tests run without a terminal.
func TestRunsResumeAfterAnApprovalNeedsNoTerminal(t *testing.T) {
	s, id := approvedRun(t)
	cutLog(t, s, id, events.NodeStarted, "after")
	if code, document, errout := resumeJSON(t, s, id, "--retry", "after"); code != exitOK || document.Status != "succeeded" {
		t.Fatalf("code=%d %+v %s", code, document, errout)
	}
}

func TestRunsResumeOfAHumanNodeStillToAskNamesAWayToDecide(t *testing.T) {
	s, id := approvedRun(t)
	cutLog(t, s, id, events.NodeFinished, "w")
	code, _, errout := resumeCLI(t, s, id)
	if code != exitGraph || !strings.Contains(errout, "interactive terminal") || !strings.Contains(errout, "--approve ask or --reject ask") {
		t.Fatalf("code=%d %q", code, errout)
	}
}
