package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

// F3.5 T4: the artifact content route and the artifacts[] listing (spec
// criteria 2, 3, 5 and 6). Stores are seeded with the T1 writer and
// hand-built artifact_recorded events, so no producer is needed.

// artifactContent looks like HTML on purpose: the route must never let a
// client render it.
const artifactContent = "<html><script>alert(1)</script></html>\nline two\n"

type seededArtifact struct {
	id, hex string
	path    string
	size    int64
}

// seedArtifactRun stores content as an artifact of runID and writes a finished
// run whose events announce it, plus extra records (e.g. a write failure).
func seedArtifactRun(t *testing.T, s *Server, content string, extra ...events.ArtifactRecordedPayload) seededArtifact {
	t.Helper()
	sum := sha256.Sum256([]byte(content))
	hexSum := hex.EncodeToString(sum[:])
	recorded := events.ArtifactRecordedPayload{ArtifactID: store.ArtifactID(hexSum), Type: events.ArtifactLog, MediaType: "text/plain; charset=utf-8", SizeBytes: int64(len(content)), SHA256: hexSum, Stream: events.Stdout}
	evs := []events.Event{fakeEvent(1, events.RunStarted, events.RunStartedPayload{NodeCount: 1}), artifactEvent(2, recorded)}
	for i, p := range extra {
		evs = append(evs, artifactEvent(uint64(3+i), p))
	}
	evs = append(evs, fakeEvent(uint64(3+len(extra)), events.RunFinished, events.RunFinishedPayload{Status: "succeeded"}))
	writeStoredRun(t, s.Store, evs)
	res := storeArtifact(t, s.Store, content)
	if res.ID != recorded.ArtifactID {
		t.Fatalf("stored %q, announced %q", res.ID, recorded.ArtifactID)
	}
	return seededArtifact{id: res.ID, hex: res.SHA256, path: filepath.Join(s.Store.Dir, runID, "artifacts", res.SHA256), size: res.Size}
}

// writeStoredRun writes evs as a run whose writer has exited (the lock is gone).
func writeStoredRun(t *testing.T, runStore store.Store, evs []events.Event) {
	t.Helper()
	w := runStore.NewWriter([]byte("schema_version: 0\n"))
	for _, e := range evs {
		if err := w.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

// storeArtifact writes content through the T1 writer into the run directory.
func storeArtifact(t *testing.T, runStore store.Store, content string) store.ArtifactResult {
	t.Helper()
	writer, err := runStore.OpenArtifacts(runID)
	if err != nil {
		t.Fatal(err)
	}
	stream := writer.Begin()
	if _, err := stream.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	res, err := stream.Finish()
	if err != nil || !res.Stored {
		t.Fatalf("store artifact: %+v %v", res, err)
	}
	return res
}

func artifactEvent(seq uint64, p events.ArtifactRecordedPayload) events.Event {
	e := fakeEvent(seq, events.ArtifactRecorded, p)
	e.NodeID, e.NodeRunID, e.AttemptID = "build", "nr-1", "at-1"
	return e
}

func artifactRoute(id string) string { return "/runs/" + runID + "/artifacts/" + id }

func getWithRange(t *testing.T, ts *httptest.Server, url, rangeHeader string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(b)
}

func assertAttachmentHeaders(t *testing.T, resp *http.Response) {
	t.Helper()
	for header, want := range map[string]string{
		"Content-Type":           "text/plain; charset=utf-8",
		"Content-Disposition":    "attachment",
		"X-Content-Type-Options": "nosniff",
		"Cache-Control":          "no-store",
	} {
		if got := resp.Header.Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
}

// Criterion 2 at the handler level: exact bytes and the attachment headers.
//
// roadmap: F3.5-AC1
func TestArtifactRouteServesExactBytesAsAPlainTextAttachment(t *testing.T) {
	s, ts := newServer(t, nil)
	a := seedArtifactRun(t, s, artifactContent)
	resp, body := do(t, ts, "GET", artifactRoute(a.id), "", true)
	if resp.StatusCode != http.StatusOK || body != artifactContent {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	assertAttachmentHeaders(t, resp)
}

// A single Range serves the requested bytes from the verified handle (the
// desktop previews the first MiB); a multi-range request gets the whole body,
// never a multipart answer.
func TestArtifactRouteServesASingleRangeAndIgnoresMultipleRanges(t *testing.T) {
	s, ts := newServer(t, nil)
	a := seedArtifactRun(t, s, artifactContent)
	resp, body := getWithRange(t, ts, ts.URL+artifactRoute(a.id), "bytes=0-5")
	if resp.StatusCode != http.StatusPartialContent || body != artifactContent[:6] {
		t.Fatalf("range: %d %q", resp.StatusCode, body)
	}
	assertAttachmentHeaders(t, resp)
	resp, body = getWithRange(t, ts, ts.URL+artifactRoute(a.id), "bytes=0-1048575")
	if resp.StatusCode != http.StatusPartialContent || body != artifactContent {
		t.Fatalf("first MiB of a shorter file: %d %q", resp.StatusCode, body)
	}
	resp, body = getWithRange(t, ts, ts.URL+artifactRoute(a.id), "bytes=0-1,4-5")
	if resp.StatusCode != http.StatusOK || body != artifactContent {
		t.Fatalf("multi-range: %d %q", resp.StatusCode, body)
	}
	assertAttachmentHeaders(t, resp)
}

// Criterion 3: the route is behind the bearer token and the Host check.
//
// roadmap: F3.5-AC1
func TestArtifactRouteRequiresTheTokenAndTheHost(t *testing.T) {
	s, ts := newServer(t, nil)
	a := seedArtifactRun(t, s, artifactContent)
	if resp, body := do(t, ts, "GET", artifactRoute(a.id), "", false); resp.StatusCode != http.StatusUnauthorized || strings.Contains(body, "html") {
		t.Fatalf("without token: %d %q", resp.StatusCode, body)
	}
	s.ExpectHost("127.0.0.1:1")
	if resp, body := do(t, ts, "GET", artifactRoute(a.id), "", true); resp.StatusCode != http.StatusMisdirectedRequest || strings.Contains(body, "html") {
		t.Fatalf("wrong host: %d %q", resp.StatusCode, body)
	}
}

// Criterion 3: an id the run never announced, a malformed id, an unknown run,
// a symlinked file and a symlinked artifacts/ directory are all 404, and no
// answer carries a filesystem path.
//
// roadmap: F3.5-AC1
func TestArtifactRouteRefusesUnannouncedMalformedAndSymlinkedArtifacts(t *testing.T) {
	s, ts := newServer(t, nil)
	a := seedArtifactRun(t, s, artifactContent)
	// a real file in the run that no event names
	other := strings.Repeat("ab", 32)
	if err := os.WriteFile(filepath.Join(filepath.Dir(a.path), other), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	paths := []string{
		artifactRoute("sha256-" + other),
		artifactRoute(a.hex),
		artifactRoute("sha256-" + strings.ToUpper(a.hex)),
		artifactRoute("..%2Fevents.jsonl"),
		"/runs/44444444-4444-4444-8444-444444444444/artifacts/" + a.id,
		"/runs/not-a-run/artifacts/" + a.id,
	}
	for _, path := range paths {
		assertNotFoundWithoutPath(t, ts, s.Store.Dir, path)
	}
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Rename(a.path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, a.path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	assertNotFoundWithoutPath(t, ts, s.Store.Dir, artifactRoute(a.id))
	dir := filepath.Dir(a.path)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(filepath.Dir(target), "artifacts"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(target, filepath.Join(filepath.Dir(target), "artifacts", a.hex)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(filepath.Dir(target), "artifacts"), dir); err != nil {
		t.Fatal(err)
	}
	assertNotFoundWithoutPath(t, ts, s.Store.Dir, artifactRoute(a.id))
}

func assertNotFoundWithoutPath(t *testing.T, ts *httptest.Server, storeDir, path string) {
	t.Helper()
	resp, body := do(t, ts, "GET", path, "", true)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("%s: %d %q", path, resp.StatusCode, body)
	}
	if strings.Contains(body, storeDir) || strings.Contains(body, "artifacts/") || strings.Contains(body, "html") {
		t.Fatalf("%s: body leaks a path or content: %q", path, body)
	}
}

type listedArtifact struct {
	ArtifactID string `json:"artifact_id"`
	SizeBytes  int64  `json:"size_bytes"`
	Failure    string `json:"failure"`
	NodeID     string `json:"node_id"`
	AttemptID  string `json:"attempt_id"`
	State      string `json:"state"`
}

func getRunArtifacts(t *testing.T, ts *httptest.Server) []listedArtifact {
	t.Helper()
	resp, body := do(t, ts, "GET", "/runs/"+runID, "", true)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET run: %d %s", resp.StatusCode, body)
	}
	var doc struct {
		Run       listedRun         `json:"run"`
		Artifacts *[]listedArtifact `json:"artifacts"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil || doc.Artifacts == nil || doc.Run.Status != "succeeded" {
		t.Fatalf("GET run: %v %s", err, body)
	}
	return *doc.Artifacts
}

// GET /runs/{id} lists every artifact_recorded record with its state; a write
// failure has no file and lists as missing (F3.5 criterion 17, listing part).
//
// roadmap: F3.5-AC2
func TestGetRunListsArtifactsWithTheirState(t *testing.T) {
	s, ts := newServer(t, nil)
	failed := events.ArtifactRecordedPayload{Type: events.ArtifactLog, MediaType: "text/plain; charset=utf-8", Stream: events.Stderr, Truncated: true, OmittedBytes: 7, Failure: events.ArtifactFailureWriteFailed}
	a := seedArtifactRun(t, s, artifactContent, failed)
	got := getRunArtifacts(t, ts)
	if len(got) != 2 {
		t.Fatalf("artifacts: %+v", got)
	}
	if got[0].ArtifactID != a.id || got[0].SizeBytes != a.size || got[0].State != "available" || got[0].NodeID != "build" || got[0].AttemptID != "at-1" {
		t.Fatalf("stored: %+v", got[0])
	}
	if got[1].ArtifactID != "" || got[1].Failure != "write_failed" || got[1].State != "missing" {
		t.Fatalf("write failure: %+v", got[1])
	}
}

// A run without artifacts (any older build's) has an empty list, not an error.
func TestGetRunWithoutArtifactsHasAnEmptyList(t *testing.T) {
	s, ts := newServer(t, nil)
	writeStoredRun(t, s.Store, []events.Event{fakeEvent(1, events.RunStarted, events.RunStartedPayload{NodeCount: 1}), fakeEvent(2, events.RunFinished, events.RunFinishedPayload{Status: "succeeded"})})
	if got := getRunArtifacts(t, ts); len(got) != 0 {
		t.Fatalf("artifacts: %+v", got)
	}
}

// Criterion 5: a deleted file lists as missing, the content route answers 404
// with state missing, and the rest of the run still reads.
//
// roadmap: F3.5-AC2
func TestDeletedArtifactIsMissingInTheListingAnd404OnRead(t *testing.T) {
	s, ts := newServer(t, nil)
	a := seedArtifactRun(t, s, artifactContent)
	if err := os.Remove(a.path); err != nil {
		t.Fatal(err)
	}
	if got := getRunArtifacts(t, ts); len(got) != 1 || got[0].State != "missing" {
		t.Fatalf("listing: %+v", got)
	}
	resp, body := do(t, ts, "GET", artifactRoute(a.id), "", true)
	if resp.StatusCode != http.StatusNotFound || artifactState(t, body) != "missing" {
		t.Fatalf("read: %d %s", resp.StatusCode, body)
	}
	if resp, body := do(t, ts, "GET", "/runs/"+runID+"/events", "", true); resp.StatusCode != http.StatusOK || !strings.Contains(body, "run_finished") {
		t.Fatalf("events: %d %s", resp.StatusCode, body)
	}
}

// Criterion 6: one changed byte is 409 corrupt with no file bytes, also for a
// Range request that ends before the changed byte; an appended byte makes the
// listing report corrupt.
//
// roadmap: F3.5-AC2
func TestChangedArtifactIs409CorruptEvenThroughARangeBeforeTheChange(t *testing.T) {
	s, ts := newServer(t, nil)
	a := seedArtifactRun(t, s, artifactContent)
	changed := []byte(artifactContent)
	changed[len(changed)-2] ^= 0x01
	if err := os.WriteFile(a.path, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := getRunArtifacts(t, ts); got[0].State != "available" {
		t.Fatalf("same size lists as %q (the listing checks size only)", got[0].State)
	}
	for _, rangeHeader := range []string{"", "bytes=0-5"} {
		resp, body := getWithRange(t, ts, ts.URL+artifactRoute(a.id), rangeHeader)
		if resp.StatusCode != http.StatusConflict || artifactState(t, body) != "corrupt" || strings.Contains(body, "html") || strings.Contains(body, "line") {
			t.Fatalf("range %q: %d %q", rangeHeader, resp.StatusCode, body)
		}
	}
	if err := os.WriteFile(a.path, []byte(artifactContent+"x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := getRunArtifacts(t, ts); got[0].State != "corrupt" {
		t.Fatalf("appended byte lists as %q", got[0].State)
	}
	if resp, body := do(t, ts, "GET", artifactRoute(a.id), "", true); resp.StatusCode != http.StatusConflict || artifactState(t, body) != "corrupt" {
		t.Fatalf("appended byte read: %d %q", resp.StatusCode, body)
	}
}

func artifactState(t *testing.T, body string) store.ArtifactState {
	t.Helper()
	var doc struct {
		State store.ArtifactState `json:"state"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("%v %q", err, body)
	}
	return doc.State
}

// roadmap: F3.5a-AC9
func TestCheckOutputIsServedAsPlainTextAndOtherTypesAsBytes(t *testing.T) {
	for artifact, want := range map[events.ArtifactType]string{
		events.ArtifactLog:        "text/plain; charset=utf-8",
		events.ArtifactTestOutput: "text/plain; charset=utf-8",
		events.ArtifactReport:     "application/octet-stream",
	} {
		if got := artifactContentType(artifact); got != want {
			t.Errorf("%s: %q, want %q", artifact, got, want)
		}
	}
}
