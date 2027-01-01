package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F3.3-Q13: a graph output that reads a succeeded node without a recorded value
// ends the run, also while other nodes are unfinished.

// dropValueRef removes what node_finished of node recorded about its values, as
// when the value file could not be written.
func dropValueRef(t *testing.T, s store.Store, id, node string) {
	t.Helper()
	valueRef := regexp.MustCompile(`,"value_ref":\{[^}]*\}`)
	rewrite(t, filepath.Join(s.Dir, id, "events.jsonl"), func(log string) string {
		lines := strings.SplitAfter(log, "\n")
		for i, line := range lines {
			if strings.Contains(line, `"node_finished"`) && strings.Contains(line, `"node_id":"`+node+`"`) {
				lines[i] = valueRef.ReplaceAllString(line, "")
			}
		}
		return strings.Join(lines, "")
	})
}

// lostOutputRun is resumeDoc with the graph output `early` of a, cut while b ran.
func lostOutputRun(t *testing.T) (store.Store, string, string) {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "runs resume is not offered on Windows")
	work, dir := t.TempDir(), t.TempDir()
	doc := strings.NewReplacer("@DIR@", work, "@EXIT@", "", "outputs: {last: {from: d.outputs.stdout}}", "outputs: {early: {from: a.outputs.stdout}}").Replace(resumeDoc)
	if err := os.WriteFile(graphOf(work), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errout := cli(t, "run", graphOf(work), "--store-dir", dir, "--resumable", "--input", "job=j"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	cutLog(t, s, id, events.NodeStarted, "b")
	dropValueRef(t, s, id, "a")
	return s, work, id
}

const lostEarly = `graph output "early" has no recorded value`

// requireEndedForEarly checks the stored run: it ended failed for the output,
// and nothing of it can be resumed, but it can be shown, exported and pruned.
func requireEndedForEarly(t *testing.T, s store.Store, id string) {
	t.Helper()
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	last := record.Events[len(record.Events)-1]
	if p, ok := last.Payload.(events.RunFinishedPayload); !ok || p.Status != "failed" || p.FailureKind != "graph_output" {
		t.Fatalf("last event %+v", last)
	}
	// No node failed and nothing asked the run to stop: no cancel has a reason.
	cancelled := 0
	for _, e := range record.Events {
		if p, ok := e.Payload.(events.NodeFinishedPayload); ok && p.Status == "cancelled" {
			cancelled++
			if p.Reason != "" {
				t.Fatalf("node %s cancelled with reason %q", e.NodeID, p.Reason)
			}
		}
	}
	if cancelled != 1 {
		t.Fatalf("%d cancelled nodes", cancelled)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"runs", "show", id}, "Run failed"},
		{[]string{"runs", "export", id, "--format", "json"}, `"status": "failed"`},
		{[]string{"runs", "export", id, "--format", "csv"}, id},
	} {
		if code, out, errout := cli(t, append(c.args, "--store-dir", s.Dir)...); code != exitOK || !strings.Contains(out+errout, c.want) {
			t.Fatalf("%v: code=%d %q %q", c.args, code, out, errout)
		}
	}
	requireCommandRefused(t, s, id, refusalCase{exit: exitRun, code: resume.CodeTerminal})
	configureRetention(t, s.Dir, store.Retention{MaxTotalBytes: 1})
	if code, out, errout := cli(t, "runs", "prune", "--store-dir", s.Dir); code != exitOK || runOnDisk(s.Dir, id) {
		t.Fatalf("prune: code=%d %q %q", code, out, errout)
	}
}

// roadmap: F3.3-AC2
func TestRunsResumeEndsAnUnfinishedRunWhoseOutputHasNoValue(t *testing.T) {
	s, work, id := lostOutputRun(t)
	before := counts(t, work)
	code, document, errout := resumeJSON(t, s, id)
	want := []resume.WarningCode{resume.WarnNoRecord, resume.WarnOutputUnrecorded, warnFinishOnly}
	if code != exitRun || document.Status != "failed" || !slices.Equal(warningNames(document), want) {
		t.Fatalf("code=%d %+v %s", code, document, errout)
	}
	if !strings.Contains(errout, `graph output "early" reads "a.outputs.stdout"`) {
		t.Fatalf("stderr %q", errout)
	}
	if after := counts(t, work); !reflect.DeepEqual(after, before) {
		t.Fatalf("a node ran: %v, before %v", after, before)
	}
	requireEndedForEarly(t, s, id)
}

func TestRunsResumeThatEndsForAnOutputSaysSoInText(t *testing.T) {
	s, _, id := lostOutputRun(t)
	code, out, errout := resumeCLI(t, s, id, "--retry", "b")
	if code != exitRun || !strings.Contains(out+errout, lostEarly) || !strings.Contains(errout, "have no effect") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errout)
	}
}

// A waiting node ends without a decision, also with --approve, and nothing
// after it starts.
//
// roadmap: F3.3-AC2
func TestRunsResumeDecidesNothingForARunEndedByAnOutput(t *testing.T) {
	work, dir := t.TempDir(), t.TempDir()
	path := writeHumanGraph(t, work, "")
	rewrite(t, path, func(doc string) string {
		return strings.Replace(doc, "outputs: {}\n", "outputs: {early: {from: w.outputs.stdout}}\n", 1)
	})
	if code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable", "--approve", "ask"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	cutLog(t, s, id, events.ApprovalRequested, "ask")
	dropValueRef(t, s, id, "w")
	after := fileText(t, filepath.Join(work, "after"))
	code, document, errout := resumeJSON(t, s, id, "--approve", "ask")
	if code != exitRun || document.Status != "failed" || !slices.Contains(warningNames(document), warnNoEffect) {
		t.Fatalf("code=%d %+v %s", code, document, errout)
	}
	if len(decisionsOf(t, s, id)) != 0 || fileText(t, filepath.Join(work, "after")) != after {
		t.Fatal("the waiting node was decided or its successor ran")
	}
	requireEndedForEarly(t, s, id)
}

// The entry of a value whose file is gone stays a refusal: the file can be
// restored.
func TestRunsResumeKeepsRefusingARecordedOutputWithoutItsFile(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "runs resume is not offered on Windows")
	s, work, id := cutRun(t)
	removeValue(t, s, work, id)
	requireCommandRefused(t, s, id, refusalCase{args: retryB, exit: exitRun, code: resume.CodeValuesMissing})
}

// The route takes the same path through the engine as the command.
//
// roadmap: F3.3-AC2
func TestResumeAPIEndsAnUnfinishedRunWhoseOutputHasNoValue(t *testing.T) {
	s, work, id := lostOutputRun(t)
	before := counts(t, work)
	served := serveStore(t, s)
	answer := postResume(t, served, id, `{"retry":["b"]}`)
	if answer.status != http.StatusAccepted || !hasWarning(answer.Warnings, resume.WarnOutputUnrecorded) {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	if encoded, err := json.Marshal(answer.Warnings); err != nil || !strings.Contains(string(encoded), "early") {
		t.Fatalf("warnings %s %v", encoded, err)
	}
	requireStream(t, served, s, id)
	if status, run := served.call(t, "GET", "/runs/"+id, ""); status != http.StatusOK || !strings.Contains(run, `"status":"failed"`) {
		t.Fatalf("%d %s", status, run)
	}
	if after := counts(t, work); !reflect.DeepEqual(after, before) {
		t.Fatalf("a node ran: %v, before %v", after, before)
	}
	if again := postResume(t, served, id, `{}`); again.Error.Code != string(resume.CodeTerminal) {
		t.Fatalf("%d %s", again.status, again.body)
	}
}
