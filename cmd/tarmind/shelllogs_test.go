package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// shellGraph writes a graph whose nodes each run /bin/sh -c script.
func shellGraph(t *testing.T, nodes string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "graph.yaml")
	doc := "schema_version: 0\nid: shell-logs\ninputs: {}\nnodes:\n" + nodes + "edges: []\noutputs: {}\n"
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// shNode is one graph node running script; extra is appended to the node body.
func shNode(id, script, extra string) string {
	quoted, _ := json.Marshal(script)
	return "  " + id + ":\n    type: shell\n    config: {command: /bin/sh, args: [\"-c\", " + string(quoted) + "]}\n" + extra
}

// onlyRun returns the one run stored in dir and its events.
func onlyRun(t *testing.T, dir string) (string, []events.Event) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	var runs []string
	for _, entry := range entries {
		if entry.IsDir() {
			runs = append(runs, entry.Name())
		}
	}
	if err != nil || len(runs) != 1 {
		t.Fatalf("store holds runs %v: %v", runs, err)
	}
	id := runs[0]
	record, err := store.Store{Dir: dir}.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	return id, record.Events
}

func artifactsOf(all []events.Event) []events.Event {
	var found []events.Event
	for _, e := range all {
		if e.Type == events.ArtifactRecorded {
			found = append(found, e)
		}
	}
	return found
}

// assertArtifactsPrecede checks that each artifact_recorded comes after no
// and before one terminal event of the same node run and attempt (F3.5
// requirement 3: the fact precedes the end of its attempt or node).
func assertArtifactsPrecede(t *testing.T, all []events.Event, terminal events.Type) {
	t.Helper()
	terminalAt := map[string]int{}
	for i, e := range all {
		if e.Type == terminal {
			terminalAt[string(e.NodeRunID)+"/"+string(e.AttemptID)] = i
		}
	}
	for i, e := range all {
		if e.Type != events.ArtifactRecorded {
			continue
		}
		if end, ok := terminalAt[string(e.NodeRunID)+"/"+string(e.AttemptID)]; !ok || end < i {
			t.Fatalf("artifact_recorded at %d is not before its %s (at %d, found %v)", i, terminal, end, ok)
		}
	}
}

func readArtifact(t *testing.T, dir, runID string, p events.ArtifactRecordedPayload) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, runID, "artifacts", p.SHA256))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// roadmap: F3.5-AC1
// F3.5 criterion 1: 3 MiB of stdout become one file named by its SHA-256 and
// announced with the same size and hash, while the Shell capture stays 1 MiB.
func TestKeepShellLogsStoresTheCompleteShellOutputAsOneArtifact(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	dir := t.TempDir()
	const size = 3 << 20
	graph := shellGraph(t, shNode("big", "head -c 3145728 /dev/zero", ""))
	code, _, errout := cli(t, "run", graph, "--store-dir", dir, "--keep-shell-logs", "--json")
	if code != 0 || strings.Count(errout, keepShellLogsNotice) != 1 {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	runID, all := onlyRun(t, dir)
	recorded := artifactsOf(all)
	if len(recorded) != 1 {
		t.Fatalf("artifact_recorded = %#v", recorded)
	}
	p := recorded[0].Payload.(events.ArtifactRecordedPayload)
	sum := sha256.Sum256(make([]byte, size))
	want := hex.EncodeToString(sum[:])
	files, _ := os.ReadDir(filepath.Join(dir, runID, "artifacts"))
	if len(files) != 1 || files[0].Name() != want || p.SHA256 != want || p.ArtifactID != "sha256-"+want || p.SizeBytes != size || p.Truncated {
		t.Fatalf("files %v, payload %#v", files, p)
	}
	if data := readArtifact(t, dir, runID, p); len(data) != size {
		t.Fatalf("artifact holds %d bytes", len(data))
	}
	// A declared stdout port still fails on the 1 MiB capture (ADR-0045 unchanged).
	capped := shellGraph(t, shNode("big", "head -c 3145728 /dev/zero", "    outputs: {stdout: {type: string}}\n"))
	code, out, errout := cli(t, "run", capped, "--store-dir", t.TempDir(), "--keep-shell-logs")
	if code == 0 || !strings.Contains(out+errout, "omitted 2097152 bytes") {
		t.Fatalf("declared port over the capture: code=%d %s %s", code, out, errout)
	}
}

// F3.5 criterion 8 (ADR-0074 decision 7): without a store the flag is a usage
// error before any node starts.
func TestKeepShellLogsWithoutAStoreIsAUsageErrorBeforeAnyNodeStarts(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	marker := filepath.Join(t.TempDir(), "started")
	graph := shellGraph(t, shNode("touch", "touch "+marker, ""))
	code, _, errout := cli(t, "run", graph, "--keep-shell-logs")
	if code != exitUsage || !strings.Contains(errout, errKeepShellLogsWithoutStore.Error()) {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("a node ran: %v", err)
	}
}

// F3.5 criterion 7: without the flag a stored run has no artifacts/ directory
// and no artifact_recorded event.
func TestWithoutKeepShellLogsAStoredRunHasNoArtifacts(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	dir := t.TempDir()
	code, _, errout := cli(t, "run", shellGraph(t, shNode("talk", "echo hello; echo oops >&2", "")), "--store-dir", dir)
	if code != 0 || strings.Contains(errout, keepShellLogsNotice) {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	runID, all := onlyRun(t, dir)
	if _, err := os.Stat(filepath.Join(dir, runID, "artifacts")); !os.IsNotExist(err) || len(artifactsOf(all)) != 0 {
		t.Fatalf("artifacts without the flag: %v %#v", err, artifactsOf(all))
	}
}

// roadmap: F3.8-AC1
// F3.5 criterion 9: a --redact-env value printed
// in two writes and again at the end of the stream never reaches the file.
func TestKeepShellLogsNeverStoresARedactedValue(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	const secret = "shell-log-SECRET-9150"
	t.Setenv("AP_SHELL_LOG_SECRET", secret)
	dir := t.TempDir()
	script := "printf 'one shell-log-'; printf 'SECRET-9150 two\\n'; printf 'end shell-log-SECRET'; printf -- '-9150'"
	code, _, errout := cli(t, "run", shellGraph(t, shNode("leak", script, "")), "--store-dir", dir, "--keep-shell-logs", "--redact-env", "AP_SHELL_LOG_SECRET")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	runID, all := onlyRun(t, dir)
	recorded := artifactsOf(all)
	if len(recorded) != 1 {
		t.Fatalf("artifact_recorded = %#v", recorded)
	}
	p := recorded[0].Payload.(events.ArtifactRecordedPayload)
	data := readArtifact(t, dir, runID, p)
	if bytes.Contains(data, []byte(secret)) || !p.RedactionsApplied || !bytes.HasPrefix(data, []byte("one ")) || !bytes.HasPrefix(bytes.SplitN(data, []byte("\n"), 2)[1], []byte("end ")) {
		t.Fatalf("artifact %q, payload %#v", data, p)
	}
}

// F3.5 criterion 11: every loop attempt keeps its own artifact, named by its
// attempt ID; an earlier attempt's file is never overwritten.
func TestKeepShellLogsKeepsOneArtifactPerLoopAttempt(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	dir := t.TempDir()
	script := `echo "attempt $TARMIND_ATTEMPT" >&2; if [ "$TARMIND_ATTEMPT" = 3 ]; then echo '{"ready":true}'; else echo '{"ready":false}'; fi`
	quoted, _ := json.Marshal(script)
	node := "  flaky:\n    type: shell\n    config: {command: /bin/sh, args: [\"-c\", " + string(quoted) + "], stdout_json: true}\n" +
		"    outputs: {json: {type: json, required: true}}\n    loop:\n      max_attempts: 3\n      gate:\n" +
		"        inputs: {candidate: {type: json, required: true}}\n" +
		"        config: {check_id: ready, kind: json_predicate, input: candidate, field: [ready], operator: eq, expected: true}\n" +
		"      bindings: [{from: candidate.outputs.json, to: gate.inputs.candidate}]\n"
	if code, _, errout := cli(t, "run", shellGraph(t, node), "--store-dir", dir, "--keep-shell-logs"); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	runID, all := onlyRun(t, dir)
	byAttempt := map[events.AttemptID]string{}
	for _, e := range artifactsOf(all) {
		if p := e.Payload.(events.ArtifactRecordedPayload); p.Stream == events.Stderr {
			byAttempt[e.AttemptID] = string(readArtifact(t, dir, runID, p))
		}
	}
	number := 0
	for _, e := range all {
		if e.Type == events.AttemptStarted {
			number++
			if got, want := byAttempt[e.AttemptID], "attempt "+itoa(number)+"\n"; got != want {
				t.Fatalf("attempt %d (%s): artifact %q, want %q", number, e.AttemptID, got, want)
			}
		}
	}
	if number != 3 || len(byAttempt) != 3 {
		t.Fatalf("%d attempts, %d stderr artifacts", number, len(byAttempt))
	}
	assertArtifactsPrecede(t, all, events.AttemptFinished)
}

// F3.5 criterion 12: a node ended by its timeout still keeps the bytes it
// printed before the kill.
func TestKeepShellLogsKeepsTheOutputBeforeATimeout(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	dir := t.TempDir()
	graph := shellGraph(t, shNode("slow", "printf partial; exec sleep 30", "    timeout_seconds: 1\n"))
	if code, _, _ := cli(t, "run", graph, "--store-dir", dir, "--keep-shell-logs"); code == 0 {
		t.Fatal("a timed-out run succeeded")
	}
	runID, all := onlyRun(t, dir)
	recorded := artifactsOf(all)
	if len(recorded) != 1 {
		t.Fatalf("artifact_recorded = %#v", recorded)
	}
	if data := readArtifact(t, dir, runID, recorded[0].Payload.(events.ArtifactRecordedPayload)); string(data) != "partial" {
		t.Fatalf("artifact = %q", data)
	}
	assertArtifactsPrecede(t, all, events.NodeFinished)
}

// roadmap: F3.5-AC2
// F3.5 criterion 17 (D4): when artifacts/ cannot be created the node still
// succeeds, the loss is announced as write_failed and stderr warns.
func TestKeepShellLogsWriteFailureLeavesTheNodeSucceeded(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	dir := t.TempDir()
	// The node blocks its own run's artifacts/ with a plain file before printing.
	script := "for d in " + dir + "/*/; do : > \"${d}artifacts\"; done; printf hello"
	code, _, errout := cli(t, "run", shellGraph(t, shNode("talk", script, "")), "--store-dir", dir, "--keep-shell-logs")
	if code != 0 || !strings.Contains(errout, "was not stored (write_failed)") {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	_, all := onlyRun(t, dir)
	recorded := artifactsOf(all)
	if len(recorded) != 1 {
		t.Fatalf("artifact_recorded = %#v", recorded)
	}
	p := recorded[0].Payload.(events.ArtifactRecordedPayload)
	if p.Failure != events.ArtifactFailureWriteFailed || p.SizeBytes != 0 || !p.Truncated || p.OmittedBytes != 5 || strings.Contains(p.Failure, dir) {
		t.Fatalf("payload = %#v", p)
	}
}

// F3.5 T3 on serve: a served run started with --keep-shell-logs stores the
// output of each Shell node and announces it.
func TestServeKeepShellLogsStoresTheShellLogsOfAServedRun(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /usr/bin/printf")
	s := startServe(t, "--keep-shell-logs")
	graphPath, _ := filepath.Abs(filepath.Join("testdata", "golden", "chain.yaml"))
	code, answer := s.call(t, "POST", "/runs", `{"graph_path":`+quote(graphPath)+`}`)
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
	contents := map[string]string{}
	for _, e := range artifactsOf(record.Events) {
		contents[e.NodeID] = string(readArtifact(t, s.dir, started.RunID, e.Payload.(events.ArtifactRecordedPayload)))
	}
	if contents["a"] != "alpha" || contents["b"] != "beta" || len(contents) != 2 {
		t.Fatalf("stored logs = %v", contents)
	}
}

// F3.5 requirement 11 on serve: the notice is printed once at server start,
// and not at all without the flag.
func TestServeKeepShellLogsPrintsTheNoticeOnce(t *testing.T) {
	old := serveStdin
	t.Cleanup(func() { serveStdin = old })
	for flags, want := range map[string]int{"--keep-shell-logs": 1, "": 0} {
		serveStdin = strings.NewReader("") // end of stdin stops the server
		args := []string{"serve", "--store-dir", t.TempDir()}
		if flags != "" {
			args = append(args, flags)
		}
		var errout bytes.Buffer
		if code := runCommand(context.Background(), args, io.Discard, &errout); code != 0 {
			t.Fatalf("serve %v: code=%d stderr=%s", args, code, errout.String())
		}
		if got := strings.Count(errout.String(), keepShellLogsNotice); got != want {
			t.Fatalf("serve %v printed the notice %d times: %s", args, got, errout.String())
		}
	}
}
