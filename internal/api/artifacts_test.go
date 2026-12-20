package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"agentplane/internal/domain/events"
	"agentplane/internal/store"
)

// seededArtifact writes a finished run with one stored log artifact through the
// T1 writer and hand-built schema-18 events, as a process that has exited would
// have left it.
func seededArtifact(t *testing.T, s *Server, content string) (artifactID, file string) {
	t.Helper()
	artifacts, err := s.Store.OpenArtifacts(runID)
	if err != nil {
		t.Fatal(err)
	}
	w := s.Store.NewWriter([]byte("schema_version: 0\n"))
	if err := w.Append(fakeEvent(1, events.RunStarted, events.RunStartedPayload{NodeCount: 1})); err != nil {
		t.Fatal(err)
	}
	stream := artifacts.Begin()
	if _, err := stream.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	res, err := stream.Finish()
	if err != nil {
		t.Fatal(err)
	}
	recorded := fakeEvent(2, events.ArtifactRecorded, events.ArtifactRecordedPayload{ArtifactID: res.ID, Type: events.ArtifactLog, MediaType: "text/plain; charset=utf-8", SizeBytes: res.Size, SHA256: res.SHA256, Stream: events.Stdout})
	recorded.NodeID, recorded.NodeRunID, recorded.AttemptID = "n", "nr", "att"
	for _, e := range []events.Event{recorded, fakeEvent(3, events.RunFinished, events.RunFinishedPayload{Status: "succeeded"})} {
		if err := w.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return res.ID, filepath.Join(s.Store.Dir, runID, "artifacts", strings.TrimPrefix(res.ID, "sha256-"))
}

func artifactPath(id string) string { return "/runs/" + runID + "/artifacts/" + id }

func getWith(t *testing.T, ts *httptest.Server, path string, header map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest("GET", ts.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func listedArtifacts(t *testing.T, ts *httptest.Server) []store.ArtifactEntry {
	t.Helper()
	resp, body := do(t, ts, "GET", "/runs/"+runID, "", true)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /runs/{id} = %d: %s", resp.StatusCode, body)
	}
	var doc struct {
		Artifacts []store.ArtifactEntry `json:"artifacts"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Artifacts
}

// roadmap: F3.5-AC1
func TestArtifactIsServedWithTheExactBytesAndSafeHeaders(t *testing.T) {
	s, ts := newServer(t, nil)
	content := strings.Repeat("log line <b>not html</b>\n", 100)
	id, _ := seededArtifact(t, s, content)
	resp, body := getWith(t, ts, artifactPath(id), nil)
	if resp.StatusCode != http.StatusOK || body != content {
		t.Fatalf("status %d, %d bytes, want 200 and %d bytes", resp.StatusCode, len(body), len(content))
	}
	want := map[string]string{"Content-Type": "text/plain; charset=utf-8", "Content-Disposition": "attachment", "X-Content-Type-Options": "nosniff", "Cache-Control": "no-store"}
	for name, value := range want {
		if got := resp.Header.Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
	resp, body = getWith(t, ts, artifactPath(id), map[string]string{"Range": "bytes=0-9"})
	if resp.StatusCode != http.StatusPartialContent || body != content[:10] {
		t.Fatalf("range: %d %q", resp.StatusCode, body)
	}
	if resp, _ = getWith(t, ts, artifactPath(id), map[string]string{"Range": "bytes=0-1,5-6"}); resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("multi-range = %d, want 416", resp.StatusCode)
	}
}

// roadmap: F3.5-AC1
func TestArtifactRouteRefusesWhatItShouldNeverServe(t *testing.T) {
	s, ts := newServer(t, nil)
	id, file := seededArtifact(t, s, "secret-free log\n")
	if resp, _ := do(t, ts, "GET", artifactPath(id), "", false); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without token = %d, want 401", resp.StatusCode)
	}
	s.addr = "127.0.0.1:1"
	if resp, _ := do(t, ts, "GET", artifactPath(id), "", true); resp.StatusCode != http.StatusMisdirectedRequest {
		t.Fatalf("wrong host = %d, want 421", resp.StatusCode)
	}
	s.addr = ""
	unnamed := "sha256-" + strings.Repeat("a", 64)
	for _, bad := range []string{unnamed, "sha256-xyz", "..%2F..%2Fevents.jsonl", strings.ToUpper(id)} {
		resp, body := getWith(t, ts, artifactPath(bad), nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("id %q = %d, want 404", bad, resp.StatusCode)
		}
		assertNoPath(t, s, body)
	}
	if runtime.GOOS == "windows" {
		return
	}
	moved := file + ".real"
	if err := os.Rename(file, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, file); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	resp, body := getWith(t, ts, artifactPath(id), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("symlinked file = %d, want 404", resp.StatusCode)
	}
	assertNoPath(t, s, body)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(file)
	if err := os.Rename(dir, dir+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir+".real", dir); err != nil {
		t.Fatal(err)
	}
	resp, body = getWith(t, ts, artifactPath(id), nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("symlinked artifacts/ = %d, want 404", resp.StatusCode)
	}
	assertNoPath(t, s, body)
}

func assertNoPath(t *testing.T, s *Server, body string) {
	t.Helper()
	if strings.Contains(body, s.Store.Dir) || strings.Contains(body, "artifacts/") {
		t.Fatalf("response echoes a path: %s", body)
	}
}

// roadmap: F3.5-AC2
func TestDeletedArtifactIsMissingAndTheRunStillRenders(t *testing.T) {
	s, ts := newServer(t, nil)
	id, file := seededArtifact(t, s, "gone soon\n")
	if got := listedArtifacts(t, ts); len(got) != 1 || got[0].State != store.ArtifactAvailable || got[0].NodeID != "n" || got[0].AttemptID != "att" {
		t.Fatalf("listing = %+v", got)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if got := listedArtifacts(t, ts); len(got) != 1 || got[0].State != store.ArtifactMissing {
		t.Fatalf("after delete listing = %+v", got)
	}
	resp, body := getWith(t, ts, artifactPath(id), nil)
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(body, `"state":"missing"`) {
		t.Fatalf("content of a deleted file = %d %s", resp.StatusCode, body)
	}
	if resp, _ := do(t, ts, "GET", "/runs/"+runID, "", true); resp.StatusCode != http.StatusOK {
		t.Fatalf("run detail = %d", resp.StatusCode)
	}
}

// roadmap: F3.5-AC2
func TestChangedArtifactIsCorruptAlsoThroughARangeBeforeIt(t *testing.T) {
	s, ts := newServer(t, nil)
	content := strings.Repeat("x", 2<<20)
	id, file := seededArtifact(t, s, content)
	f, err := os.OpenFile(file, os.O_WRONLY, 0)
	if err != nil {
		t.Skip("artifact file is read-only here:", err)
	}
	if _, err := f.WriteAt([]byte("Y"), 1<<20+5); err != nil {
		t.Fatal(err)
	}
	f.Close()
	for _, header := range []map[string]string{nil, {"Range": "bytes=0-1048575"}} {
		resp, body := getWith(t, ts, artifactPath(id), header)
		if resp.StatusCode != http.StatusConflict || !strings.Contains(body, `"state":"corrupt"`) || strings.Contains(body, "xxxx") {
			t.Fatalf("changed byte, header %v: %d, body starts %.60q", header, resp.StatusCode, body)
		}
		if resp.Header.Get("Content-Disposition") != "" {
			t.Fatal("a corrupt artifact must send no content headers")
		}
	}
	if err := os.WriteFile(file, []byte(content+"!"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := listedArtifacts(t, ts); len(got) != 1 || got[0].State != store.ArtifactCorrupt {
		t.Fatalf("appended byte listing = %+v", got)
	}
}

func TestRunWithoutArtifactsHasNoArtifactsKey(t *testing.T) {
	s, ts := newServer(t, nil)
	w := s.Store.NewWriter([]byte("schema_version: 0\n"))
	for _, e := range []events.Event{fakeEvent(1, events.RunStarted, events.RunStartedPayload{NodeCount: 1}), fakeEvent(2, events.RunFinished, events.RunFinishedPayload{Status: "succeeded"})} {
		if err := w.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, body := do(t, ts, "GET", "/runs/"+runID, "", true); strings.Contains(body, "artifacts") {
		t.Fatalf("a run without artifacts must not gain the key: %.200s", body)
	}
}
