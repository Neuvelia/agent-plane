package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// redThenGreenCheck prints more than the evidence bound on each stream, then
// fails once per directory and passes after that.
const redThenGreenCheck = `head -c 20000 /dev/zero | tr '\0' o; head -c 10000 /dev/zero | tr '\0' e >&2; if [ -f seen ]; then exit 0; fi; touch seen; exit 1`

// checkGraph is a Shell loop whose embedded test_command runs check in a fresh
// directory; extra is appended to the gate config.
func checkGraph(t *testing.T, check, extra string) string {
	t.Helper()
	dir := t.TempDir()
	quoted, _ := json.Marshal(check)
	node := "  fix:\n    type: shell\n    config: {command: /bin/sh, args: [\"-c\", \"true\"], cwd: " + quote(dir) + "}\n" +
		"    outputs: {stdout: {type: string, required: true}}\n    loop:\n      max_attempts: 2\n      gate:\n" +
		"        inputs: {candidate: {type: string, required: true}}\n" +
		"        config: {check_id: tests, kind: test_command, input: candidate, command: /bin/sh, args: [\"-c\", " + string(quoted) + "], cwd: " + quote(dir) + ", side_effects: workspace_writes" + extra + "}\n" +
		"      bindings: [{from: candidate.outputs.stdout, to: gate.inputs.candidate}]\n"
	return shellGraph(t, node)
}

func checkOutputArtifacts(all []events.Event) []events.Event {
	var found []events.Event
	for _, e := range artifactsOf(all) {
		if e.Payload.(events.ArtifactRecordedPayload).Type == events.ArtifactTestOutput {
			found = append(found, e)
		}
	}
	return found
}

// comparableChecks is what a run decided, without its clock readings.
func comparableChecks(t *testing.T, all []events.Event) string {
	t.Helper()
	checks := gateChecks(all)
	for i := range checks {
		checks[i].DurationNS = 0
	}
	data, err := json.Marshal(checks)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// roadmap: F3.5a-AC1, F3.5a-AC2
func TestKeepCheckOutputStoresBothStreamsOfEveryAttempt(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	dir, without := t.TempDir(), t.TempDir()
	code, _, errout := cli(t, "run", checkGraph(t, redThenGreenCheck, ""), "--store-dir", dir, "--keep-check-output")
	if code != 0 || strings.Count(errout, keepCheckOutputNotice) != 1 {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	runID, all := onlyRun(t, dir)
	recorded := checkOutputArtifacts(all)
	if len(recorded) != 4 || len(artifactsOf(all)) != 4 {
		t.Fatalf("artifact_recorded = %#v", artifactsOf(all))
	}
	var attempts []events.AttemptID
	for _, e := range all {
		if e.Type == events.AttemptStarted {
			attempts = append(attempts, e.AttemptID)
		}
	}
	for i, e := range recorded {
		p := e.Payload.(events.ArtifactRecordedPayload)
		letter, size := "o", 20000
		if p.Stream == events.Stderr {
			letter, size = "e", 10000
		}
		if got := string(readArtifact(t, dir, runID, p)); got != strings.Repeat(letter, size) || p.Truncated || e.AttemptID != attempts[i/2] || e.NodeID != "fix" {
			t.Fatalf("artifact %d: %d bytes, attempt %s of %v, %#v", i, len(got), e.AttemptID, attempts, p)
		}
	}
	assertArtifactsPrecede(t, all, events.GateCheck)

	code, _, errout = cli(t, "run", checkGraph(t, redThenGreenCheck, ""), "--store-dir", without)
	if code != 0 || strings.Contains(errout, keepCheckOutputNotice) {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	plainID, plain := onlyRun(t, without)
	if _, err := os.Stat(filepath.Join(without, plainID, "artifacts")); !os.IsNotExist(err) || len(artifactsOf(plain)) != 0 {
		t.Fatalf("artifacts without the flag: %v %#v", err, artifactsOf(plain))
	}
	if got, want := comparableChecks(t, all), comparableChecks(t, plain); got != want {
		t.Fatalf("checks differ:\n%s\n%s", got, want)
	}
	if len(all) != len(plain)+4 {
		t.Fatalf("%d events with the flag, %d without", len(all), len(plain))
	}
}

// roadmap: F3.5a-AC3
func TestKeepCheckOutputNeverStoresARedactedValue(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	const secret = "check-output-SECRET-5521"
	t.Setenv("AP_CHECK_OUTPUT_SECRET", secret)
	dir := t.TempDir()
	check := "printf 'one check-output-'; printf 'SECRET-5521 two\\n'; printf 'end check-output-SECRET' >&2; printf -- '-5521' >&2"
	code, _, errout := cli(t, "run", checkGraph(t, check, ""), "--store-dir", dir, "--keep-check-output", "--redact-env", "AP_CHECK_OUTPUT_SECRET")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	runID, all := onlyRun(t, dir)
	recorded := checkOutputArtifacts(all)
	if len(recorded) != 2 {
		t.Fatalf("artifact_recorded = %#v", recorded)
	}
	for _, e := range recorded {
		p := e.Payload.(events.ArtifactRecordedPayload)
		if data := readArtifact(t, dir, runID, p); bytes.Contains(data, []byte(secret)) || !p.RedactionsApplied {
			t.Fatalf("artifact %q, payload %#v", data, p)
		}
	}
}

// roadmap: F3.5a-AC4
func TestKeepCheckOutputWriteFailureLeavesTheVerdict(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	dir := t.TempDir()
	// The check blocks its own run's artifacts/ with a plain file.
	check := "for d in " + dir + "/*/; do : > \"${d}artifacts\"; done; printf hello"
	code, _, errout := cli(t, "run", checkGraph(t, check, ""), "--store-dir", dir, "--keep-check-output")
	if code != 0 || !strings.Contains(errout, "a check output of run") {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	_, all := onlyRun(t, dir)
	recorded := checkOutputArtifacts(all)
	if len(recorded) != 1 || recorded[0].Payload.(events.ArtifactRecordedPayload).Failure != events.ArtifactFailureWriteFailed || gateChecks(all)[0].Verdict != events.CheckGreen {
		t.Fatalf("artifact_recorded = %#v", recorded)
	}
}

// roadmap: F3.5a-AC5
// The baseline run is the one without an attempt; the golden proof keeps none.
func TestKeepCheckOutputKeepsTheBaselineAndNotTheGoldenProof(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "a golden proof")
	source, dir := scanRepo(t), t.TempDir()
	patch := filepath.Join(t.TempDir(), "golden.diff")
	if err := os.WriteFile(patch, []byte(goldenDone), 0o600); err != nil {
		t.Fatal(err)
	}
	graph := baselineGraph(t, source, "if test -f done; then echo passed; else echo failing; exit 1; fi")
	text, err := os.ReadFile(graph)
	if err == nil {
		err = os.WriteFile(graph, bytes.Replace(text, []byte("{require: red}"), []byte("{require: red, golden_patch: "+strconv.Quote(patch)+"}"), 1), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	args := []string{"run", graph, "--input", "task=fix", "--store-dir", dir, "--worktree-root", filepath.Join(t.TempDir(), "trees"), "--keep-check-output"}
	if code := runCommand(context.Background(), args, &stdout, &stderr); code != exitOK {
		t.Fatalf("code=%d %s %s", code, &stdout, &stderr)
	}
	runID, all := onlyRun(t, dir)
	recorded := checkOutputArtifacts(all)
	if len(recorded) != 2 {
		t.Fatalf("artifact_recorded = %#v", recorded)
	}
	baseline, attempt := recorded[0], recorded[1]
	if baseline.AttemptID != "" || attempt.AttemptID == "" || baseline.NodeRunID != attempt.NodeRunID {
		t.Fatalf("envelopes %#v %#v", baseline, attempt)
	}
	for e, want := range map[*events.Event]string{&baseline: "failing\n", &attempt: "passed\n"} {
		if got := string(readArtifact(t, dir, runID, e.Payload.(events.ArtifactRecordedPayload))); got != want {
			t.Fatalf("artifact = %q, want %q", got, want)
		}
	}
}

// roadmap: F3.5a-AC6
func TestKeepCheckOutputWithoutAStoreIsAUsageErrorBeforeAnyNodeStarts(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	marker := filepath.Join(t.TempDir(), "started")
	graph := shellGraph(t, shNode("touch", "touch "+marker, ""))
	code, _, errout := cli(t, "run", graph, "--keep-check-output")
	if code != exitUsage || !strings.Contains(errout, errKeepCheckOutputWithoutStore.Error()) {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("a node ran: %v", err)
	}
}

// roadmap: F3.5a-AC6, F3.5a-AC9
func TestServeKeepCheckOutputStoresAndServesTheOutputOfAServedRun(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	s := startServe(t, "--keep-check-output")
	code, answer := s.call(t, "POST", "/runs", `{"graph_path":`+quote(checkGraph(t, "echo served", ""))+`}`)
	var started struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal([]byte(answer), &started); code != http.StatusAccepted || err != nil {
		t.Fatalf("%d %s", code, answer)
	}
	recordedConcurrency(t, s, started.RunID) // the stream ends with the run
	record, err := store.Store{Dir: s.dir}.Read(started.RunID)
	if err != nil {
		t.Fatal(err)
	}
	recorded := checkOutputArtifacts(record.Events)
	if len(recorded) != 1 {
		t.Fatalf("artifact_recorded = %#v", recorded)
	}
	id := recorded[0].Payload.(events.ArtifactRecordedPayload).ArtifactID
	if code, body := s.call(t, "GET", "/runs/"+started.RunID+"/artifacts/"+id, ""); code != http.StatusOK || body != "served\n" {
		t.Fatalf("%d %q", code, body)
	}
}

// roadmap: F3.5a-AC6
func TestServeKeepCheckOutputPrintsTheNoticeOnce(t *testing.T) {
	old := serveStdin
	t.Cleanup(func() { serveStdin = old })
	serveStdin = strings.NewReader("") // end of stdin stops the server
	var errout bytes.Buffer
	if code := runCommand(context.Background(), []string{"serve", "--store-dir", t.TempDir(), "--keep-check-output"}, io.Discard, &errout); code != 0 || strings.Count(errout.String(), keepCheckOutputNotice) != 1 {
		t.Fatalf("code=%d stderr=%s", code, errout.String())
	}
}

// roadmap: F3.5a-AC7
// The run's time limit ends the check: a cancellation of the running command.
func TestKeepCheckOutputKeepsTheOutputBeforeATimeout(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	dir := t.TempDir()
	graph := checkGraph(t, "printf partial; exec sleep 30", "")
	if code, _, _ := cli(t, "run", graph, "--store-dir", dir, "--keep-check-output", "--run-timeout", "2s"); code == 0 {
		t.Fatal("a timed-out run succeeded")
	}
	runID, all := onlyRun(t, dir)
	recorded := checkOutputArtifacts(all)
	if len(recorded) != 1 || len(gateChecks(all)) != 0 {
		t.Fatalf("artifact_recorded = %#v, checks %#v", recorded, gateChecks(all))
	}
	if data := readArtifact(t, dir, runID, recorded[0].Payload.(events.ArtifactRecordedPayload)); string(data) != "partial" {
		t.Fatalf("artifact = %q", data)
	}
	if last := all[len(all)-1].Type; last != events.RunFinished {
		t.Fatalf("last event %s", last)
	}
}
