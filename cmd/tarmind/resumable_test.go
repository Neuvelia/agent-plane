package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

const (
	inputSentinel  = "input-sentinel-7c1f"
	outputSentinel = "output-sentinel-93ab"
)

// sentinelGraph has one graph input, bound to a Shell node that prints a value
// of its own. The printed text is assembled so that the graph does not hold it.
func sentinelGraph(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "graph.yaml")
	doc := `schema_version: 0
id: resumable
inputs: {job: {type: string}, note: {type: string}}
nodes:
  say:
    type: shell
    inputs: {job: {type: string, required: true}}
    config: {command: /usr/bin/printf, args: ["%s-%s", "output-sentinel", "93ab"]}
    outputs: {stdout: {type: string, required: true}}
graph_input_bindings: [{from: inputs.job, to: say.inputs.job}]
edges: []
outputs: {}
`
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func valueRefOf(t *testing.T, all []events.Event, id string) map[string]string {
	t.Helper()
	for _, e := range all {
		if p, ok := e.Payload.(events.NodeFinishedPayload); ok && e.NodeID == id {
			return p.ValueRef
		}
	}
	t.Fatalf("node %s did not finish", id)
	return nil
}

func requireStoredText(t *testing.T, s store.Store, runID, hash, want string) {
	t.Helper()
	value, state, err := s.ReadValue(runID, hash)
	if text, _ := value.AsString(); err != nil || state != resume.ValueFileVerified || text != want {
		t.Fatalf("value %s = %q (state %v, %v), want %q", hash, text, state, err, want)
	}
}

// F3.3 criterion 6: values live in private files; the log names them by hash.
// It includes a --redact-env value, which the notice says is not redacted there.
func TestValueFileIsMode0600AndOutsideEvents(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /usr/bin/printf")
	t.Setenv("AP_RESUMABLE_SECRET", outputSentinel)
	dir := t.TempDir()
	code, out, errout := cli(t, "run", sentinelGraph(t), "--store-dir", dir, "--resumable", "--input", "job="+inputSentinel, "--redact-env", "AP_RESUMABLE_SECRET", "--json")
	if code != 0 || strings.Count(errout, resumableNotice) != 1 {
		t.Fatalf("code=%d stdout=%s stderr=%s", code, out, errout)
	}
	runID, all := onlyRun(t, dir)
	s := store.Store{Dir: dir}
	manifest, err := s.ReadManifest(runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.GraphInputs) != 1 {
		t.Fatalf("an input that was not supplied is listed: %v", manifest.GraphInputs)
	}
	requireStoredText(t, s, runID, manifest.GraphInputs["job"], inputSentinel)
	requireStoredText(t, s, runID, valueRefOf(t, all, "say")["stdout"], outputSentinel)
	log, err := os.ReadFile(filepath.Join(dir, runID, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"log": string(log), "manifest": string(encoded)} {
		if strings.Contains(text, inputSentinel) || strings.Contains(text, outputSentinel) {
			t.Errorf("the %s holds a value: %s", name, text)
		}
	}
	files, err := os.ReadDir(filepath.Join(dir, runID, "values"))
	if err != nil || len(files) != 2 {
		t.Fatalf("values: %v %v", files, err)
	}
	for _, name := range []string{filepath.Join("values", files[0].Name()), filepath.Join("values", files[1].Name()), "resume.json"} {
		if info, err := os.Stat(filepath.Join(dir, runID, name)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", name, info, err)
		}
	}
}

func TestRunWithoutResumableStoresNoValuesAndNoManifest(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /usr/bin/printf")
	dir := t.TempDir()
	code, _, errout := cli(t, "run", sentinelGraph(t), "--store-dir", dir, "--record-values", "--input", "job=x")
	if code != 0 || strings.Contains(errout, resumableNotice) {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	runID, all := onlyRun(t, dir)
	if ref := valueRefOf(t, all, "say"); ref != nil {
		t.Errorf("value_ref = %v", ref)
	}
	for _, name := range []string{"values", "resume.json"} {
		if _, err := os.Lstat(filepath.Join(dir, runID, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s exists: %v", name, err)
		}
	}
}

func TestResumableWithoutAStoreIsAUsageError(t *testing.T) {
	code, _, errout := cli(t, "run", sentinelGraph(t), "--resumable", "--input", "job=x")
	if code != exitUsage || !strings.Contains(errout, errResumableWithoutStore.Error()) {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
}

func TestResumableRunRecordsItsLaunchSettings(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /usr/bin/printf")
	t.Setenv("AP_RESUMABLE_NAME", "secret-value-51d0")
	dir, trees, path := t.TempDir(), t.TempDir(), sentinelGraph(t)
	opencode := filepath.Join(dir, "bin", "opencode")
	codex := filepath.Join(dir, "bin", "codex")
	code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable", "--input", "job=x",
		"--redact-env", "AP_RESUMABLE_NAME", "--run-timeout", "10m", "--cancel-grace", "7s",
		"--adapter", "opencode", "--opencode-bin", opencode, "--opencode-model", "provider/model", "--adapter", "codex", "--codex-bin", codex,
		"--worktree-root", trees, "--retain-worktrees", "always", "--record-values", "--record-diffs", "--keep-shell-logs", "--policy-mode", "enforce")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	runID, _ := onlyRun(t, dir)
	got, err := store.Store{Dir: dir}.ReadManifest(runID)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	want := store.Manifest{
		FormatVersion: store.ManifestVersion, RunID: runID, GraphInputs: got.GraphInputs,
		GraphPath: path, WorkspacePath: workspace, RedactEnv: []string{"AP_RESUMABLE_NAME"},
		RunTimeout: 10 * time.Minute, CancelGrace: 7 * time.Second,
		Adapters:     []store.ManifestAdapter{{ID: "codex", Binary: codex}, {ID: "opencode", Binary: opencode, Option: "provider/model"}},
		WorktreeRoot: trees, RetainWorktrees: "always", RecordValues: true, RecordDiffs: true, KeepShellLogs: true, PolicyMode: "enforce",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("manifest\n%+v\nwant\n%+v", got, want)
	}
	if data, err := os.ReadFile(filepath.Join(dir, runID, "resume.json")); err != nil || strings.Contains(string(data), "secret-value-51d0") {
		t.Fatalf("the manifest holds a secret value: %s %v", data, err)
	}
}

// serve has no --adapter flag: the adapters it could run are the registered
// ones. A binary without its required option only feeds detection.
func TestServeManifestListsOnlyRegisteredAdapters(t *testing.T) {
	adapters := serveAdapters{
		bins:    adapterBins{"codex": "/bin/codex", "opencode": "/bin/opencode"},
		options: map[agent.AdapterID]string{},
		table:   installedAdapters(),
	}
	adapters.build()
	want := []store.ManifestAdapter{{ID: "codex", Binary: "/bin/codex"}}
	if got := adapters.manifest(); !reflect.DeepEqual(got, want) {
		t.Fatalf("adapters %+v, want %+v", got, want)
	}
}

// F3.3 criterion 12: an export is the same with and without the private files.
func TestExportExcludesValueFilesAndManifest(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /usr/bin/printf")
	dir := t.TempDir()
	if code, _, errout := cli(t, "run", sentinelGraph(t), "--store-dir", dir, "--resumable", "--input", "job="+inputSentinel); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errout)
	}
	runID, _ := onlyRun(t, dir)
	export := func(format string) string {
		code, out, errout := cli(t, "runs", "export", runID, "--format", format, "--store-dir", dir)
		if code != exitOK || out == "" {
			t.Fatalf("code=%d stderr=%s", code, errout)
		}
		return out + errout
	}
	with := map[string]string{"json": export("json"), "csv": export("csv")}
	if err := errors.Join(os.RemoveAll(filepath.Join(dir, runID, "values")), os.Remove(filepath.Join(dir, runID, "resume.json"))); err != nil {
		t.Fatal(err)
	}
	for format, text := range with {
		if text != export(format) || strings.Contains(text, inputSentinel) || strings.Contains(text, outputSentinel) || strings.Contains(text, dir) {
			t.Errorf("the %s export depends on the private files:\n%s", format, text)
		}
	}
}

func TestServeResumableStoresValuesAndManifestOfAServedRun(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /usr/bin/printf")
	s := startServe(t, "--resumable")
	path := sentinelGraph(t)
	code, answer := s.call(t, "POST", "/runs", `{"graph_path":`+quote(path)+`,"inputs":[`+quote("job="+inputSentinel)+`]}`)
	var started struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal([]byte(answer), &started); code != http.StatusAccepted || err != nil {
		t.Fatalf("%d %s", code, answer)
	}
	recordedConcurrency(t, s, started.RunID) // the stream ends with the run
	runs := store.Store{Dir: s.dir}
	record, err := runs.Read(started.RunID)
	if err != nil {
		t.Fatal(err)
	}
	requireStoredText(t, runs, started.RunID, valueRefOf(t, record.Events, "say")["stdout"], outputSentinel)
	manifest, err := runs.ReadManifest(started.RunID)
	if err != nil || manifest.GraphPath != path || manifest.PolicyMode != "audit" {
		t.Fatalf("manifest %+v, %v", manifest, err)
	}
	requireStoredText(t, runs, started.RunID, manifest.GraphInputs["job"], inputSentinel)
}

func TestServeResumablePrintsTheNoticeOnce(t *testing.T) {
	old := serveStdin
	t.Cleanup(func() { serveStdin = old })
	for _, on := range []bool{true, false} {
		serveStdin = strings.NewReader("") // end of stdin stops the server
		args, want := []string{"serve", "--store-dir", t.TempDir()}, 0
		if on {
			args, want = append(args, "--resumable"), 1
		}
		var errout bytes.Buffer
		if code := runCommand(context.Background(), args, io.Discard, &errout); code != 0 {
			t.Fatalf("serve %v: code=%d stderr=%s", args, code, errout.String())
		}
		if got := strings.Count(errout.String(), resumableNotice); got != want {
			t.Fatalf("serve %v printed the notice %d times: %s", args, got, errout.String())
		}
	}
}

type refusingValues struct{}

func (refusingValues) KeepValue(graph.Value) (string, error) { return "", errors.New("disk full") }

func TestValueThatCannotBeStoredIsReportedWithoutItsContent(t *testing.T) {
	var warnings bytes.Buffer
	if _, err := (warningValues{values: refusingValues{}, warnings: &warnings}).KeepValue(graph.NewStringValue(outputSentinel)); err == nil {
		t.Fatal("the failure was hidden from the runtime")
	}
	if text := warnings.String(); !strings.Contains(text, "disk full") || strings.Contains(text, outputSentinel) || strings.Count(text, "\n") != 1 {
		t.Fatalf("warning %q", text)
	}
}
