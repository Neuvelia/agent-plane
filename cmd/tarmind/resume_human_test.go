package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F3.3 T5: human nodes through `runs resume`. Here a crash is a log cut after a
// chosen event; killed runners are in resume_human_linux_test.go.

// humanDoc is w -> ask -> after. w and after append to a file in @DIR@, after
// the decision it received.
const humanDoc = `schema_version: 0
id: resumed-human
inputs: {}
nodes:
  w:
    type: shell
    config: {command: /bin/sh, args: [-c, "echo ran >> @DIR@/w; printf build-7"]}
    outputs: {stdout: {type: string, required: true}}
  ask:
    type: human
    inputs: {build: {type: string, required: true}}
    config: {prompt: "ship this build?", context_inputs: [build]@REJECT@}
    outputs: {decision: {type: string, required: true}}
@AFTER@`

const humanAfter = `  after:
    type: shell
    inputs: {decision: {type: string, required: true}}
    config: {command: /bin/sh, args: [-c, "echo \"$DECISION\" >> @DIR@/after"], input_env: {decision: DECISION}}
edges:
  - {from: w.outputs.stdout, to: ask.inputs.build}
  - {from: ask.outputs.decision, to: after.inputs.decision}
outputs: {}
`

// writeHumanGraph writes the graph into work; reject is the on_reject mode, empty
// for the default. A rejected decision may only reach graph outputs, so that
// graph has no node after ask.
func writeHumanGraph(t *testing.T, work, reject string) string {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	after := humanAfter
	if reject != "" {
		reject = ", on_reject: " + reject
		after = "edges:\n  - {from: w.outputs.stdout, to: ask.inputs.build}\noutputs: {verdict: {from: ask.outputs.decision}}\n"
	}
	doc := strings.NewReplacer("@AFTER@", after, "@REJECT@", reject).Replace(humanDoc)
	path := filepath.Join(work, "graph.yaml")
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(doc, "@DIR@", work)), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// waitingRun is a resumable run of humanDoc cut while ask waits.
func waitingRun(t *testing.T, reject string) (store.Store, string, string) {
	t.Helper()
	work, dir := t.TempDir(), t.TempDir()
	path := writeHumanGraph(t, work, reject)
	if code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable", "--approve", "ask"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	cutLog(t, s, id, events.ApprovalRequested, "ask")
	// The run had gone on: what it left behind is not part of the cut log.
	if err := os.Remove(filepath.Join(work, "after")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return s, work, id
}

func fileText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

// decisionsOf lists the recorded decisions and comments of a run.
func decisionsOf(t *testing.T, s store.Store, id string) []events.ApprovalDecidedPayload {
	t.Helper()
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	var found []events.ApprovalDecidedPayload
	for _, e := range record.Events {
		if p, ok := e.Payload.(events.ApprovalDecidedPayload); ok {
			found = append(found, p)
		}
	}
	return found
}

// Without a terminal and without a decision the resume exits 3 as `run` does,
// appends nothing and names flags that work.
func TestRunsResumeAsksForADecisionWithoutATerminal(t *testing.T) {
	s, work, id := waitingRun(t, "")
	before := logBytes(t, s, id)
	code, out, errout := resumeCLI(t, s, id)
	if code != exitGraph || out != "" || !strings.Contains(errout, "E_HUMAN_NO_PROVIDER at nodes.ask") || !strings.Contains(errout, "--approve ask or --reject ask") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errout)
	}
	if logBytes(t, s, id) != before {
		t.Fatal("a refusal changed the log")
	}
	if code, _, errout = resumeCLI(t, s, id, "--approve", "ask"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	want := []events.ApprovalDecidedPayload{{Decision: events.ApprovalApproved, Comment: decidedByFlag}}
	if got := decisionsOf(t, s, id); !slices.Equal(got, want) || fileText(t, filepath.Join(work, "after")) != "approved\n" || fileText(t, filepath.Join(work, "w")) != "ran\n" {
		t.Fatalf("decisions %v, after %q", got, fileText(t, filepath.Join(work, "after")))
	}
}

func TestRunsResumeRejectsAsRunDoes(t *testing.T) {
	for mode, want := range map[string]int{"fail": exitRun, "continue": exitOK} {
		t.Run(mode, func(t *testing.T) {
			s, _, id := waitingRun(t, mode)
			code, out, errout := resumeCLI(t, s, id, "--reject", "ask")
			record, err := s.Read(id)
			if code != want || err != nil || (mode == "continue") != (record.Summary.Status == "succeeded") {
				t.Fatalf("code=%d %q %q %v", code, out, errout, err)
			}
			if got := decisionsOf(t, s, id); len(got) != 1 || got[0].Decision != events.ApprovalRejected {
				t.Fatalf("decisions %v", got)
			}
		})
	}
}

// A decision given for a node that has yet to ask is applied when it asks.
func TestRunsResumeDecidesInAdvance(t *testing.T) {
	s, work, id := waitingRun(t, "")
	cutLog(t, s, id, events.NodeFinished, "w")
	if code, _, errout := resumeCLI(t, s, id, "--approve", "ask"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	if got := decisionsOf(t, s, id); len(got) != 1 || fileText(t, filepath.Join(work, "after")) != "approved\n" {
		t.Fatalf("decisions %v", got)
	}
}

// completedRun is a finished resumable run of humanDoc, approved by flag.
func completedRun(t *testing.T) (store.Store, string, string) {
	t.Helper()
	work, dir := t.TempDir(), t.TempDir()
	path := writeHumanGraph(t, work, "")
	if code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable", "--approve", "ask"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	id, _ := onlyRun(t, dir)
	return store.Store{Dir: dir}, work, id
}

// A crash between approval_decided and node_finished leaves the node uncertain;
// one command retries and decides it.
func TestRunsResumeRetriesAndDecidesInOneCommand(t *testing.T) {
	s, work, id := completedRun(t)
	cutLog(t, s, id, events.ApprovalDecided, "ask")
	if code, _, errout := resumeCLI(t, s, id, "--retry", "ask", "--approve", "ask"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	if got := decisionsOf(t, s, id); len(got) != 2 || fileText(t, filepath.Join(work, "after")) != "approved\napproved\n" {
		t.Fatalf("decisions %v, after %q", got, fileText(t, filepath.Join(work, "after")))
	}
}

// A node run that continued across run_resumed reads as one node with its
// decision everywhere the log is folded.
func TestResumedHumanNodeInExportAndShow(t *testing.T) {
	s, _, id := waitingRun(t, "")
	if code, _, errout := resumeCLI(t, s, id, "--approve", "ask"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	for format, want := range map[string]string{"json": "approved", "csv": "approved"} {
		code, out, errout := cli(t, "runs", "export", id, "--store-dir", s.Dir, "--format", format)
		if code != exitOK || !strings.Contains(out, want) {
			t.Errorf("%s: code=%d %s %s", format, code, out, errout)
		}
	}
	code, out, errout := cli(t, "runs", "show", id, "--store-dir", s.Dir)
	if code != exitOK || !strings.Contains(out, "resume count: 1") || !strings.Contains(errout, "ask succeeded") || !strings.Contains(errout, "Run succeeded") {
		t.Errorf("code=%d %s %s", code, out, errout)
	}
}

// recordedOf returns the events of one type.
func recordedOf(t *testing.T, s store.Store, id string, kind events.Type) []events.Event {
	t.Helper()
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(record.Events, func(e events.Event) bool { return e.Type != kind })
}
