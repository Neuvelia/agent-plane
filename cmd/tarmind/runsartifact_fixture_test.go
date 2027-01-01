package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

// artifactMarker is in every test artifact, so that a test can prove that the
// content reached no stream.
const artifactMarker = "ARTIFACT-MARKER-739"

// binaryContent holds NUL, CR LF, bytes that are not UTF-8 and an escape.
const binaryContent = artifactMarker + "\x00one\r\ntwo\n\xff\xfe\x1b[2J"

// recordOf is the artifact_recorded payload of data stored as typ.
func recordOf(data string, typ events.ArtifactType) events.ArtifactRecordedPayload {
	sum := sha256.Sum256([]byte(data))
	hexSum := hex.EncodeToString(sum[:])
	p := events.ArtifactRecordedPayload{ArtifactID: store.ArtifactID(hexSum), Type: typ, MediaType: "text/plain", SizeBytes: int64(len(data)), SHA256: hexSum}
	if typ == events.ArtifactLog {
		p.Stream = events.Stdout
	}
	return p
}

// writeArtifactRun stores the run artifactRunID that announces records. The
// returned writer still holds the run lock; an unfinished run has no
// run_finished event.
func writeArtifactRun(t *testing.T, dir string, finished bool, records ...events.ArtifactRecordedPayload) *store.Writer {
	t.Helper()
	list := []events.Event{artifactRunEvent(1, events.RunStarted, events.RunStartedPayload{NodeCount: 1})}
	for i, p := range records {
		list = append(list, artifactRunEvent(uint64(i+2), events.ArtifactRecorded, p))
	}
	if finished {
		list = append(list, artifactRunEvent(uint64(len(records)+2), events.RunFinished, events.RunFinishedPayload{Status: "succeeded"}))
	}
	w := store.Store{Dir: dir}.NewWriter([]byte("schema_version: 0\n"))
	t.Cleanup(func() { _ = w.Close() })
	for _, e := range list {
		if err := w.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

// putArtifact stores data in the run and returns its file.
func putArtifact(t *testing.T, dir, data string) string {
	t.Helper()
	writer, err := store.Store{Dir: dir}.OpenArtifacts(artifactRunID)
	if err != nil {
		t.Fatal(err)
	}
	stream := writer.Begin()
	if _, err := stream.Write([]byte(data)); err != nil {
		t.Fatal(err)
	}
	res, err := stream.Finish()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, artifactRunID, "artifacts", res.SHA256)
}

// finishedArtifact stores a finished run with one log holding data.
func finishedArtifact(t *testing.T, data string) (dir, id, file string) {
	t.Helper()
	dir = t.TempDir()
	p := recordOf(data, events.ArtifactLog)
	if err := writeArtifactRun(t, dir, true, p).Close(); err != nil {
		t.Fatal(err)
	}
	return dir, p.ArtifactID, putArtifact(t, dir, data)
}

func runArtifactCLI(t *testing.T, dir, id, output string) (int, string, string) {
	t.Helper()
	return cli(t, "runs", "artifact", artifactRunID, id, "--output", output, "--store-dir", dir)
}

func outputPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "out.log")
}

func assertContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("%s holds %q (%v), want %q", path, got, err, want)
	}
}

// assertEntries fails unless dir holds exactly names: no temporary file stays.
func assertEntries(t *testing.T, dir string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if !slices.Equal(got, names) {
		t.Fatalf("%s holds %v, want %v", dir, got, names)
	}
}

// storeState describes every entry below dir: name, mode, modification time and
// the bytes of a file.
func storeState(t *testing.T, dir string) string {
	t.Helper()
	var state strings.Builder
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		var data []byte
		if info.Mode().IsRegular() {
			if data, err = os.ReadFile(path); err != nil {
				return err
			}
		}
		fmt.Fprintf(&state, "%s %v %d %x\n", path, info.Mode(), info.ModTime().UnixNano(), sha256.Sum256(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return state.String()
}

// assertRefused checks exit code, message and that no file was created.
func assertRefused(t *testing.T, dir, id string, wantCode int, message string) {
	t.Helper()
	output := outputPath(t)
	code, stdout, stderr := runArtifactCLI(t, dir, id, output)
	if code != wantCode || stdout != "" || !strings.Contains(stderr, message) || strings.Contains(stderr, artifactMarker) {
		t.Fatalf("code=%d stdout=%q stderr=%q, want %d with %q", code, stdout, stderr, wantCode, message)
	}
	assertEntries(t, filepath.Dir(output))
}

func appendToLog(t *testing.T, dir, text string) {
	t.Helper()
	log, err := os.OpenFile(filepath.Join(dir, artifactRunID, "events.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := log.WriteString(text)
	if err := errors.Join(writeErr, log.Close()); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}
