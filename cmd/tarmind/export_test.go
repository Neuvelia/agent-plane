package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

// fixtureRunID is the run id of the hand-written logs in internal/store/testdata.
const fixtureRunID = "11111111-1111-4111-8111-111111111111"

// fixtureGraph names the one node of the store fixtures, so the export can
// carry its node type.
const fixtureGraph = "schema_version: 0\nid: g\nnodes:\n  n:\n    type: shell\n    config:\n      command: /usr/bin/true\n"

// standaloneExport is decoded with encoding/json into local structs only: the
// reader needs neither the engine nor the store (F3.7 criteria 1-2).
type standaloneExport struct {
	ExportSchemaVersion int     `json:"export_schema_version"`
	RunID               string  `json:"run_id"`
	Status              string  `json:"status"`
	FinishedAt          *string `json:"finished_at"`
	Truncated           bool    `json:"truncated"`
	Nodes               []struct {
		NodeID   string `json:"node_id"`
		NodeType string `json:"node_type"`
		Attempts []struct {
			Attempt int `json:"attempt"`
		} `json:"attempts"`
	} `json:"nodes"`
}

func decodeStandalone(t *testing.T, raw []byte) standaloneExport {
	t.Helper()
	var doc standaloneExport
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("export is not a JSON document: %v\n%s", err, raw)
	}
	if doc.ExportSchemaVersion != 1 {
		t.Fatalf("export_schema_version = %d", doc.ExportSchemaVersion)
	}
	return doc
}

// attemptCounts derives each node's attempt count from the stored events: the
// number of attempt_started events, or the one synthetic attempt.
func attemptCounts(record store.Record) map[string]int {
	counts := map[string]int{}
	for _, e := range record.Events {
		if e.NodeID == "" {
			continue
		}
		if _, seen := counts[string(e.NodeID)]; !seen {
			counts[string(e.NodeID)] = 0
		}
		if e.Type == events.AttemptStarted {
			counts[string(e.NodeID)]++
		}
	}
	for id, n := range counts {
		if n == 0 {
			counts[id] = 1
		}
	}
	return counts
}

// roadmap: F3.7-AC1
func TestRunsExportEndToEndStandsAloneAfterStoreRemoval(t *testing.T) {
	storeDir := filepath.Join(t.TempDir(), "runs")
	id := storedRun(t, storeDir)
	record, err := store.Store{Dir: storeDir}.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	want := attemptCounts(record)
	output := filepath.Join(t.TempDir(), "export.json")
	if code, out, errout := cli(t, "runs", "export", id, "--format", "json", "--output", output, "--store-dir", storeDir); code != exitOK || out != "" {
		t.Fatalf("code=%d stdout=%q stderr=%s", code, out, errout)
	}
	if err := os.RemoveAll(storeDir); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	doc := decodeStandalone(t, raw)
	if doc.RunID != id || doc.Status != "succeeded" || len(doc.Nodes) != len(want) {
		t.Fatalf("run %q status %q with %d nodes, want %q succeeded with %d", doc.RunID, doc.Status, len(doc.Nodes), id, len(want))
	}
	for _, n := range doc.Nodes {
		if len(n.Attempts) != want[n.NodeID] || n.NodeType == "" {
			t.Fatalf("node %q (%q): %d attempts, want %d", n.NodeID, n.NodeType, len(n.Attempts), want[n.NodeID])
		}
	}
	if want["flaky"] != 2 {
		t.Fatalf("the demo loop node should record two attempts, got %d", want["flaky"])
	}
}

func TestRunsExportCSVToStdoutHasTheHeaderAndOneRowPerAttempt(t *testing.T) {
	storeDir := t.TempDir()
	id := storedRun(t, storeDir)
	record, err := store.Store{Dir: storeDir}.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	rows := 0
	for _, n := range attemptCounts(record) {
		rows += n
	}
	code, out, errout := cli(t, "runs", "export", id, "--format", "csv", "--store-dir", storeDir)
	if code != exitOK || errout != "" {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if lines[0] != "run_id,node_id,node_type,attempt,status,verdict,reason_code,duration_ms,human_decision,usage_input_tokens,usage_output_tokens,usage_cost" || len(lines) != rows+1 {
		t.Fatalf("%d lines for %d attempts:\n%s", len(lines), rows, out)
	}
	if !strings.Contains(out, ",approve,human,1,succeeded,") || !strings.Contains(out, ",approved,") {
		t.Fatalf("the human node row must carry its decision:\n%s", out)
	}
}

func TestRunsExportIsByteIdenticalAcrossInvocationsAndOutputs(t *testing.T) {
	storeDir := t.TempDir()
	id := storedRun(t, storeDir)
	for _, format := range []string{"json", "csv"} {
		_, first, _ := cli(t, "runs", "export", id, "--format", format, "--store-dir", storeDir)
		_, second, _ := cli(t, "runs", "export", id, "--format", format, "--store-dir", storeDir)
		output := filepath.Join(t.TempDir(), "export."+format)
		if code, _, errout := cli(t, "runs", "export", id, "--format", format, "--output", output, "--store-dir", storeDir); code != exitOK {
			t.Fatalf("%s: code=%d %s", format, code, errout)
		}
		written, err := os.ReadFile(output)
		if err != nil || first == "" || first != second || string(written) != first {
			t.Fatalf("%s: exports differ (%v)", format, err)
		}
	}
}

// storeLogFixture stores an internal/store testdata log as run fixtureRunID,
// with no lock file, as a run written before run locks existed.
func storeLogFixture(t *testing.T, storeDir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "internal", "store", "testdata", "schemas", name))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(storeDir, fixtureRunID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "graph.yaml"), []byte(fixtureGraph), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func checkExportGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "export", name)
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./cmd/tarmind -run Golden -update)", err)
	}
	if string(want) != got {
		t.Fatalf("%s differs from the export:\n%s", path, got)
	}
}

func TestRunsExportOfAnOlderSchemaStoreMatchesTheGoldens(t *testing.T) {
	for _, format := range []string{"json", "csv"} {
		storeDir := t.TempDir()
		storeLogFixture(t, storeDir, "v1.jsonl")
		code, out, errout := cli(t, "runs", "export", fixtureRunID, "--format", format, "--store-dir", storeDir)
		if code != exitOK || errout != "" {
			t.Fatalf("%s: code=%d stderr=%s", format, code, errout)
		}
		checkExportGolden(t, "schema-v1."+format, out)
	}
}

func TestRunsExportOmitsNodeTypesWhenTheGraphSnapshotCannotBeParsed(t *testing.T) {
	storeDir := t.TempDir()
	dir := storeLogFixture(t, storeDir, "v1.jsonl")
	if err := os.WriteFile(filepath.Join(dir, "graph.yaml"), []byte("nodes: [unclosed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errout := cli(t, "runs", "export", fixtureRunID, "--format", "json", "--store-dir", storeDir)
	if code != exitOK || !strings.Contains(errout, "graph snapshot cannot be parsed") {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	doc := decodeStandalone(t, []byte(out))
	if len(doc.Nodes) != 1 || doc.Nodes[0].NodeType != "" {
		t.Fatalf("node type must be omitted: %+v", doc.Nodes)
	}
}

// interruptedRun stores the demo run and cuts its log before run_finished, as
// a killed process leaves it; a torn log also ends with a half-written line.
func interruptedRun(t *testing.T, storeDir, tail string) string {
	t.Helper()
	id := storedRun(t, storeDir)
	path := filepath.Join(storeDir, id, "events.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(strings.TrimSuffix(string(data), "\n"), "\n")
	cut := strings.Join(lines[:len(lines)-1], "") + tail
	if err := os.WriteFile(path, []byte(cut), 0o600); err != nil {
		t.Fatal(err)
	}
	return id
}

const tornTail = `{"event_schema_version":`

func TestRunsExportOfAnInterruptedRunHasNoFinishFacts(t *testing.T) {
	storeDir := t.TempDir()
	id := interruptedRun(t, storeDir, "")
	code, out, errout := cli(t, "runs", "export", id, "--format", "json", "--store-dir", storeDir)
	if code != exitOK || errout != "" {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	doc := decodeStandalone(t, []byte(out))
	if doc.Status != "interrupted" || doc.FinishedAt != nil || doc.Truncated {
		t.Fatalf("%+v", doc)
	}
	if !strings.Contains(out, `"finished_at": null`) || !strings.Contains(out, `"duration_ms": null`) {
		t.Fatalf("finish facts must be present and null:\n%s", out)
	}
}

func TestRunsExportOfATornLogIsTruncatedWithAWarning(t *testing.T) {
	storeDir := t.TempDir()
	id := interruptedRun(t, storeDir, tornTail)
	code, out, errout := cli(t, "runs", "export", id, "--format", "json", "--store-dir", storeDir)
	if code != exitOK || !strings.Contains(errout, "incomplete line") {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	if doc := decodeStandalone(t, []byte(out)); !doc.Truncated || doc.Status != "interrupted" {
		t.Fatalf("%+v", doc)
	}
}

// liveRun opens a run with a store writer and keeps its run lock held, as a
// run in progress does; the writer is closed when the test ends.
func liveRun(t *testing.T, storeDir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "internal", "store", "testdata", "schemas", "v18.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var first events.Event
	if err := json.Unmarshal(bytes.SplitN(data, []byte("\n"), 2)[0], &first); err != nil {
		t.Fatal(err)
	}
	writer := store.Store{Dir: storeDir}.NewWriter([]byte(fixtureGraph))
	t.Cleanup(func() { _ = writer.Close() })
	if err := writer.Append(first); err != nil {
		t.Fatal(err)
	}
	return string(first.RunID)
}

func TestRunsExportRefusesALiveRunWithoutWriting(t *testing.T) {
	storeDir := t.TempDir()
	id := liveRun(t, storeDir)
	output := filepath.Join(t.TempDir(), "export.json")
	code, out, errout := cli(t, "runs", "export", id, "--format", "json", "--output", output, "--store-dir", storeDir)
	if code != exitUsage || out != "" || !strings.Contains(errout, "still running") {
		t.Fatalf("code=%d stdout=%q stderr=%s", code, out, errout)
	}
	if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused export must write nothing: %v", err)
	}
	// A live run whose first event is not durable yet is refused the same way.
	if err := os.Truncate(filepath.Join(storeDir, id, "events.jsonl"), 0); err != nil {
		t.Fatal(err)
	}
	code, out, errout = cli(t, "runs", "export", id, "--format", "csv", "--store-dir", storeDir)
	if code != exitUsage || out != "" || !strings.Contains(errout, "still running") {
		t.Fatalf("starting run: code=%d stderr=%s", code, errout)
	}
}

func TestRunsExportOfAMissingOrUnreadableRunExitsFour(t *testing.T) {
	storeDir := t.TempDir()
	dir := storeLogFixture(t, storeDir, "v1.jsonl")
	for name, id := range map[string]string{"missing": "22222222-2222-4222-8222-222222222222", "invalid id": "not-a-run"} {
		if code, out, _ := cli(t, "runs", "export", id, "--format", "json", "--store-dir", storeDir); code != exitRun || out != "" {
			t.Fatalf("%s: code=%d stdout=%q", name, code, out)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(data), "\n")
	corrupt := lines[0] + "{not json}\n" + strings.Join(lines[1:], "")
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte(corrupt), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errout := cli(t, "runs", "export", fixtureRunID, "--format", "csv", "--store-dir", storeDir)
	if code != exitRun || out != "" || !strings.Contains(errout, "corrupt") {
		t.Fatalf("corrupt: code=%d stdout=%q stderr=%s", code, out, errout)
	}
}

func TestRunsExportUsageErrorsExitTwo(t *testing.T) {
	storeDir := t.TempDir()
	storeLogFixture(t, storeDir, "v1.jsonl")
	cases := map[string][]string{
		"no run id":         {"--format", "json"},
		"missing format":    {fixtureRunID},
		"unknown format":    {fixtureRunID, "--format", "xml"},
		"empty format":      {fixtureRunID, "--format", ""},
		"unknown flag":      {fixtureRunID, "--format", "json", "--json"},
		"extra argument":    {fixtureRunID, "--format", "json", "extra"},
		"flag before run":   {"--format", "csv", fixtureRunID},
		"output not a file": {fixtureRunID, "--format", "json", "--output", t.TempDir() + string(filepath.Separator)},
		"output dot-dot":    {fixtureRunID, "--format", "json", "--output", ".."},
	}
	for name, args := range cases {
		args = append(append([]string{"runs", "export"}, args...), "--store-dir", storeDir)
		if code, out, _ := cli(t, args...); code != exitUsage || out != "" {
			t.Fatalf("%s: code=%d stdout=%q", name, code, out)
		}
	}
}

func TestRunsExportOutputReplacesAnExistingFileAtomically(t *testing.T) {
	storeDir := t.TempDir()
	storeLogFixture(t, storeDir, "v1.jsonl")
	outDir := t.TempDir()
	output := filepath.Join(outDir, "export.csv")
	if err := os.WriteFile(output, []byte("previous export\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, want, _ := cli(t, "runs", "export", fixtureRunID, "--format", "csv", "--store-dir", storeDir)
	if code, _, errout := cli(t, "runs", "export", fixtureRunID, "--format", "csv", "--output", output, "--store-dir", storeDir); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	got, err := os.ReadFile(output)
	if err != nil || string(got) != want {
		t.Fatalf("output %q, want %q (%v)", got, want, err)
	}
	if entries, err := os.ReadDir(outDir); err != nil || len(entries) != 1 {
		t.Fatalf("only the export may remain: %v %v", entries, err)
	}
	info, err := os.Stat(output)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("export mode %v, want 0600", info.Mode().Perm())
	}
}

func TestRunsExportToAnUnwritableOutputExitsOneAndLeavesNothing(t *testing.T) {
	storeDir := t.TempDir()
	storeLogFixture(t, storeDir, "v1.jsonl")
	outDir := t.TempDir()
	output := filepath.Join(outDir, "missing", "export.json")
	code, out, errout := cli(t, "runs", "export", fixtureRunID, "--format", "json", "--output", output, "--store-dir", storeDir)
	if code != exitInternal || out != "" || !strings.Contains(errout, "write export") {
		t.Fatalf("code=%d stdout=%q stderr=%s", code, out, errout)
	}
	if entries, err := os.ReadDir(outDir); err != nil || len(entries) != 0 {
		t.Fatalf("nothing may be left behind: %v %v", entries, err)
	}
}

func TestRunsExportRefusesAnOutputInsideTheStore(t *testing.T) {
	storeDir := t.TempDir()
	runDir := storeLogFixture(t, storeDir, "v1.jsonl")
	relative, err := filepath.Rel(chdirToTemp(t), filepath.Join(runDir, "export.json"))
	if err != nil {
		t.Fatal(err)
	}
	targets := map[string]string{
		"store root":         filepath.Join(storeDir, "export.json"),
		"run directory":      filepath.Join(runDir, "export.json"),
		"relative path":      relative,
		"missing store path": filepath.Join(storeDir, "new", "export.json"),
	}
	if link, ok := symlinkTo(t, runDir); ok {
		targets["symlinked directory"] = filepath.Join(link, "export.json")
		// The kernel resolves "link/.." to the store root; a lexical clean would
		// check the link's parent instead.
		// filepath.Join would clean the ".." away, so the path is built by hand.
		sep := string(filepath.Separator)
		targets["symlink then parent"] = link + sep + ".." + sep + "export.json"
	}
	before := runDirectoryState(t, storeDir)
	for name, output := range targets {
		code, out, errout := cli(t, "runs", "export", fixtureRunID, "--format", "json", "--output", output, "--store-dir", storeDir)
		if code != exitUsage || out != "" || !strings.Contains(errout, "inside --store-dir") {
			t.Fatalf("%s: code=%d stdout=%q stderr=%s", name, code, out, errout)
		}
	}
	if after := runDirectoryState(t, storeDir); after != before {
		t.Fatalf("the store changed:\n%s\n%s", before, after)
	}
}

// symlinkTo creates a symlink to target in a fresh directory outside the store,
// or reports false where symlinks cannot be created (Windows without the
// privilege).
func symlinkTo(t *testing.T, target string) (string, bool) {
	t.Helper()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			return "", false
		}
		t.Fatal(err)
	}
	return link, true
}

func TestRunsExportToADirectoryOutputExitsOneAndLeavesNothing(t *testing.T) {
	storeDir := t.TempDir()
	storeLogFixture(t, storeDir, "v1.jsonl")
	outDir := t.TempDir()
	output := filepath.Join(outDir, "taken")
	if err := os.Mkdir(output, 0o700); err != nil {
		t.Fatal(err)
	}
	code, out, errout := cli(t, "runs", "export", fixtureRunID, "--format", "json", "--output", output, "--store-dir", storeDir)
	if code != exitInternal || out != "" || !strings.Contains(errout, "write export") {
		t.Fatalf("code=%d stdout=%q stderr=%s", code, out, errout)
	}
	entries, err := os.ReadDir(outDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("only the existing directory may remain: %v %v", entries, err)
	}
	if inner, err := os.ReadDir(output); err != nil || len(inner) != 0 {
		t.Fatalf("nothing may be written into the directory: %v %v", inner, err)
	}
}

// chdirToTemp makes a fresh temporary directory the working directory for the
// test and returns it. On Windows a relative path cannot cross drives, and the
// checkout and the temporary directory may be on different ones; two temporary
// directories of a test never are.
func chdirToTemp(t *testing.T) string {
	t.Helper()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(previous); err != nil {
			t.Error(err)
		}
	})
	return dir
}

// runDirectoryState lists every entry under dir with its mode, mtime and bytes.
func runDirectoryState(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		b.WriteString(path + " " + info.ModTime().Format(time.RFC3339Nano) + " " + info.Mode().String())
		if !entry.IsDir() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			b.WriteString(" " + string(data))
		}
		b.WriteString("\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestRunsExportLeavesTheRunDirectoryUnchanged(t *testing.T) {
	storeDir := t.TempDir()
	finished := storedRun(t, storeDir)
	interrupted := interruptedRun(t, storeDir, tornTail)
	for _, id := range []string{finished, interrupted} {
		for _, format := range []string{"json", "csv"} {
			before := runDirectoryState(t, storeDir)
			output := filepath.Join(t.TempDir(), "export."+format)
			if code, _, errout := cli(t, "runs", "export", id, "--format", format, "--output", output, "--store-dir", storeDir); code != exitOK {
				t.Fatalf("%s %s: code=%d %s", id, format, code, errout)
			}
			if code, _, errout := cli(t, "runs", "export", id, "--format", format, "--store-dir", storeDir); code != exitOK {
				t.Fatalf("%s %s stdout: code=%d %s", id, format, code, errout)
			}
			if after := runDirectoryState(t, storeDir); after != before {
				t.Fatalf("%s %s: the store changed", id, format)
			}
		}
	}
}
