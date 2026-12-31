package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

// F3.5 T4 at the CLI boundary: `runs show` lists artifacts and a freshly
// started, built `serve` returns a stored artifact. Stores are seeded with the
// T1 writer and hand-built artifact_recorded events (the producer is T3).

const artifactRunID = "55555555-5555-4555-8555-555555555555"

const storedLog = "first line\nsecond line <b>not html</b>\n"

func artifactRunEvent(seq uint64, typ events.Type, p events.Payload) events.Event {
	e := events.Event{SchemaVersion: events.SchemaVersion, Type: typ, Timestamp: time.Now().UTC(), Sequence: seq, RunID: artifactRunID, GraphID: "g", GraphVersion: "v", Payload: p}
	if typ == events.ArtifactRecorded {
		e.NodeID, e.NodeRunID, e.AttemptID = "build", "nr-1", "at-1"
	}
	return e
}

// seedArtifactStore writes a finished run in dir whose events announce one
// stored stdout log, then stores the log with the T1 writer. Every handle is
// closed before it returns, as if the run's process had exited. It returns the
// artifact id and its file.
func seedArtifactStore(t *testing.T, dir string) (string, string) {
	t.Helper()
	runStore := store.Store{Dir: dir}
	sum := sha256.Sum256([]byte(storedLog))
	hexSum := hex.EncodeToString(sum[:])
	recorded := events.ArtifactRecordedPayload{ArtifactID: store.ArtifactID(hexSum), Type: events.ArtifactLog, MediaType: "text/plain; charset=utf-8", SizeBytes: int64(len(storedLog)), SHA256: hexSum, Stream: events.Stdout}
	w := runStore.NewWriter([]byte("schema_version: 0\n"))
	for _, e := range []events.Event{
		artifactRunEvent(1, events.RunStarted, events.RunStartedPayload{NodeCount: 1}),
		artifactRunEvent(2, events.ArtifactRecorded, recorded),
		artifactRunEvent(3, events.RunFinished, events.RunFinishedPayload{Status: "succeeded"}),
	} {
		if err := w.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	writer, err := runStore.OpenArtifacts(artifactRunID)
	if err != nil {
		t.Fatal(err)
	}
	stream := writer.Begin()
	if _, err := stream.Write([]byte(storedLog)); err != nil {
		t.Fatal(err)
	}
	if res, err := stream.Finish(); err != nil || res.ID != recorded.ArtifactID {
		t.Fatalf("store artifact: %+v %v", res, err)
	}
	return recorded.ArtifactID, filepath.Join(dir, artifactRunID, "artifacts", hexSum)
}

type shownArtifacts struct {
	Status    string `json:"status"`
	Artifacts []struct {
		ArtifactID string `json:"artifact_id"`
		SizeBytes  int64  `json:"size_bytes"`
		Stream     string `json:"stream"`
		NodeID     string `json:"node_id"`
		State      string `json:"state"`
		Location   string `json:"location"`
	} `json:"artifacts"`
}

func runsShow(t *testing.T, dir string, extra ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := runCommand(context.Background(), append([]string{"runs", "show", artifactRunID, "--store-dir", dir}, extra...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// `runs show` lists each artifact with its state and file location, in the
// human output and in --json, and never prints the content.
func TestRunsShowListsArtifactsWithStateAndLocation(t *testing.T) {
	dir := t.TempDir()
	id, file := seedArtifactStore(t, dir)
	code, out, errout := runsShow(t, dir, "--json")
	var doc shownArtifacts
	if code != exitOK || json.Unmarshal([]byte(out), &doc) != nil {
		t.Fatalf("--json: %d %q %q", code, out, errout)
	}
	if len(doc.Artifacts) != 1 || doc.Artifacts[0].ArtifactID != id || doc.Artifacts[0].State != "available" || doc.Artifacts[0].Location != file || doc.Artifacts[0].Stream != "stdout" || doc.Artifacts[0].NodeID != "build" {
		t.Fatalf("--json artifacts: %+v", doc.Artifacts)
	}
	code, out, errout = runsShow(t, dir)
	if code != exitOK || !strings.Contains(out, "Artifacts:") || !strings.Contains(out, "build  at-1  log/stdout  "+itoa(len(storedLog))+" bytes  available  "+file) {
		t.Fatalf("human: %d %q %q", code, out, errout)
	}
	if strings.Contains(out+errout, "second line") {
		t.Fatalf("runs show printed artifact content: %q", out)
	}
}

// Criterion 5 for the CLI: a deleted file shows as missing and the rest of the
// run still renders with exit 0.
//
// roadmap: F3.5-AC2
func TestRunsShowReportsADeletedArtifactAsMissing(t *testing.T) {
	dir := t.TempDir()
	_, file := seedArtifactStore(t, dir)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	code, out, errout := runsShow(t, dir, "--json")
	var doc shownArtifacts
	if code != exitOK || json.Unmarshal([]byte(out), &doc) != nil || doc.Status != "succeeded" {
		t.Fatalf("--json: %d %q %q", code, out, errout)
	}
	if len(doc.Artifacts) != 1 || doc.Artifacts[0].State != "missing" {
		t.Fatalf("--json artifacts: %+v", doc.Artifacts)
	}
	code, out, errout = runsShow(t, dir)
	if code != exitOK || !strings.Contains(out, " missing ") || !strings.Contains(errout, "Run started") {
		t.Fatalf("human: %d %q %q", code, out, errout)
	}
}

// A run without artifacts prints no artifact section and no artifacts key.
func TestRunsShowWithoutArtifactsAddsNothing(t *testing.T) {
	dir := t.TempDir()
	w := store.Store{Dir: dir}.NewWriter([]byte("schema_version: 0\n"))
	for _, e := range []events.Event{artifactRunEvent(1, events.RunStarted, events.RunStartedPayload{NodeCount: 1}), artifactRunEvent(2, events.RunFinished, events.RunFinishedPayload{Status: "succeeded"})} {
		if err := w.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runsShow(t, dir); code != exitOK || strings.Contains(out, "Artifacts:") {
		t.Fatalf("human: %d %q", code, out)
	}
	if code, out, _ := runsShow(t, dir, "--json"); code != exitOK || !strings.Contains(out, `"artifacts":[]`) {
		t.Fatalf("--json: %d %q", code, out)
	}
}

// startBuiltServe starts binary's `serve` on dir and returns its base URL and
// token. Closing its stdin stops it at cleanup.
func startBuiltServe(t *testing.T, binary, dir string) (string, string) {
	t.Helper()
	cmd := exec.Command(binary, "serve", "--store-dir", dir)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			_ = cmd.Process.Kill()
			t.Error("serve did not stop after its stdin closed")
		}
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("no announce line: %v", err)
	}
	var info struct {
		Port  int    `json:"port"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(line), &info); err != nil || info.Port == 0 {
		t.Fatalf("announce %q: %v", line, err)
	}
	return "http://127.0.0.1:" + itoa(info.Port), info.Token
}

// Criterion 2: after the process that wrote the run is gone, a new built
// `serve` on the same store returns the exact bytes as a plain-text attachment.
//
// roadmap: F3.5-AC1
func TestFreshBuiltServeReturnsAStoredArtifact(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	id, _ := seedArtifactStore(t, dir)
	base, token := startBuiltServe(t, builtCLI(t), dir)
	req, _ := http.NewRequest("GET", base+"/runs/"+artifactRunID+"/artifacts/"+id, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || string(body) != storedLog {
		t.Fatalf("%d %q %v", resp.StatusCode, body, err)
	}
	for header, want := range map[string]string{"Content-Type": "text/plain; charset=utf-8", "Content-Disposition": "attachment", "X-Content-Type-Options": "nosniff"} {
		if got := resp.Header.Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
}
