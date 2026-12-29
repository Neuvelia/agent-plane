package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/diagnostics"
	"github.com/Neuvelia/tarmind/internal/capability"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

func goldenStore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	diagFinishedRun(t, dir, 1, nil, nil)
	diagFinishedRun(t, dir, 2, map[string]any{"status": "failed", "failure_kind": "timeout", "reason": "node_timeout"}, nil)
	id := diagRunID(3)
	diagWriteRun(t, dir, id, diagLine(t, id, 1, events.RunStarted, map[string]any{"node_count": 1}, nil))
	diagWriteRun(t, dir, diagRunID(4), "not json\n")
	id = diagRunID(5)
	diagWriteRun(t, dir, id, diagLine(t, id, 1, events.RunStarted, map[string]any{}, map[string]any{"event_schema_version": events.SchemaVersion + 1}))
	if err := os.WriteFile(filepath.Join(dir, "store.json"), []byte(`{"store_format":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// roadmap: F3.11-AC1
// The golden document pins every key the command emits. Run with -update only
// when a change of the public contract is intended (ADR-0076).
func TestGoldenDiagnostics(t *testing.T) {
	got := diagnose(t, diagDeps(), "--store-dir", goldenStore(t))
	var indented bytes.Buffer
	if err := json.Indent(&indented, []byte(got), "", "  "); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", "diagnostics.golden.json")
	if *updateGolden {
		if err := os.WriteFile(path, indented.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if indented.String() != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("document differs from %s:\n%s", path, indented.String())
	}
}

func TestDiagnosticsWithoutAStoreIsStillADocument(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "absent")
	doc := decodeDiagnostics(t, diagnose(t, diagDeps(), "--store-dir", dir))
	if doc.Store.Present || doc.Store.Readable != nil || doc.Store.Health != nil || doc.Capabilities.Tools[1].Status != "error" {
		t.Fatalf("document %+v", doc)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatalf("the command created the store: %v", err)
	}
}

func TestDiagnosticsOfAStoreThatIsNotADirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out := diagnose(t, diagDeps(), "--store-dir", path)
	if !strings.Contains(out, `"store":{"present":true,"readable":false}`) {
		t.Fatalf("document %s", out)
	}
}

func TestDiagnosticsWithAMalformedStoreFormat(t *testing.T) {
	dir := goldenStore(t)
	if err := os.WriteFile(filepath.Join(dir, "store.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := diagnose(t, diagDeps(), "--store-dir", dir)
	if !strings.Contains(out, `"store_format":null`) {
		t.Fatalf("document %s", out)
	}
	if h := decodeDiagnostics(t, out).Store.Health; h.RunsByStatus.Succeeded != 1 || h.UnreadableRuns != 2 {
		t.Fatalf("store %+v", h)
	}
}

func TestDiagnosticsDoesNotChangeTheStore(t *testing.T) {
	dir := goldenStore(t)
	// A finished run without summary.json is what `runs list` would rewrite.
	before := treeState(t, dir)
	diagnose(t, diagDeps(), "--store-dir", dir)
	if after := treeState(t, dir); after != before {
		t.Fatalf("store changed:\n%s\n%s", before, after)
	}
}

func TestDiagnosticsJSONEnvelopeCarriesTheSameBytes(t *testing.T) {
	dir := goldenStore(t)
	bare := diagnose(t, diagDeps(), "--store-dir", dir)
	out := diagnose(t, diagDeps(), "--store-dir", dir, "--json")
	var envelope struct {
		Status      string          `json:"status"`
		Diagnostics []any           `json:"diagnostics"`
		Bundle      json.RawMessage `json:"diagnostics_bundle"`
		Runs        json.RawMessage `json:"runs"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Status != "ok" || envelope.Diagnostics == nil || len(envelope.Diagnostics) != 0 || envelope.Runs != nil || string(envelope.Bundle)+"\n" != bare {
		t.Fatalf("envelope %s\nbare %s", out, bare)
	}
}

func TestDiagnosticsOutputFile(t *testing.T) {
	store := goldenStore(t)
	path := filepath.Join(t.TempDir(), "report.json")
	var out, errOut bytes.Buffer
	args := []string{"--store-dir", store, "--output", path}
	if code := diagnosticsWith(context.Background(), diagDeps(), args, &out, &errOut); code != exitOK || out.Len() != 0 {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
	if !strings.Contains(errOut.String(), path) {
		t.Fatalf("stderr %q lacks the path", errOut.String())
	}
	written, err := os.ReadFile(path)
	if err != nil || string(written) != diagnose(t, diagDeps(), "--store-dir", store) {
		t.Fatalf("file %q (%v)", written, err)
	}
	if info, err := os.Stat(path); err != nil || (goruntime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("mode %v (%v)", info.Mode(), err)
	}
	with := diagnose(t, diagDeps(), "--store-dir", store, "--json", "--output", path+"2")
	if strings.Contains(with, "diagnostics_bundle") {
		t.Fatalf("envelope with --output carries the bundle: %s", with)
	}
}

func TestDiagnosticsOutputRefusals(t *testing.T) {
	store := goldenStore(t)
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing")
	if err := os.WriteFile(existing, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		output string
		code   int
	}{
		"existing file":     {existing, exitInternal},
		"missing directory": {filepath.Join(dir, "no", "report"), exitInternal},
		"inside the store":  {filepath.Join(store, "report"), exitUsage},
	} {
		for _, jsonFlag := range []string{"--json=false", "--json"} {
			var out, errOut bytes.Buffer
			code := diagnosticsWith(context.Background(), diagDeps(), []string{"--store-dir", store, "--output", c.output, jsonFlag}, &out, &errOut)
			if code != c.code || (jsonFlag == "--json") != strings.Contains(out.String(), `"error":{`) {
				t.Errorf("%s %s: exit=%d stdout=%q stderr=%q", name, jsonFlag, code, out.String(), errOut.String())
			}
		}
	}
	if content, err := os.ReadFile(existing); err != nil || string(content) != "keep" {
		t.Fatalf("existing file %q (%v)", content, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("left behind %v (%v)", entries, err)
	}
}

type cancellingSelfCheck struct{ cancel context.CancelFunc }

func (c cancellingSelfCheck) SelfCheck(context.Context) diagnostics.SelfCheck {
	c.cancel()
	return diagnostics.SelfCheck{}
}

func TestCancelledDiagnosticsWritesNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	deps := diagDeps()
	deps.selfCheck = cancellingSelfCheck{cancel}
	path := filepath.Join(t.TempDir(), "report.json")
	var out, errOut bytes.Buffer
	code := diagnosticsWith(ctx, deps, []string{"--store-dir", goldenStore(t), "--output", path}, &out, &errOut)
	if code != exitInterrupted || out.Len() != 0 {
		t.Fatalf("exit=%d stdout=%q", code, out.String())
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("file left behind: %v", err)
	}
}

// The command as it is composed: the real detector and self-check.
func TestDiagnosticsCommandOnThisMachine(t *testing.T) {
	code, stdout, stderr := cli(t, "diagnostics", "--store-dir", filepath.Join(t.TempDir(), "runs"))
	if code != exitOK || stderr != "" {
		t.Fatalf("exit=%d stderr=%q", code, stderr)
	}
	doc := decodeDiagnostics(t, stdout)
	posix := goruntime.GOOS == "linux" || goruntime.GOOS == "darwin"
	if doc.DiagnosticsVersion != 1 || doc.SelfCheck.Passed != posix || doc.OS.Name != goruntime.GOOS || doc.Runtime.GoVersion == "unknown" {
		t.Fatalf("document %s", stdout)
	}
	for _, tool := range doc.Capabilities.Tools {
		if tool.ID == "unknown" || tool.Kind == "unknown" || tool.Status == "unknown" {
			t.Errorf("tool row %+v", tool)
		}
	}
}

// Every value the capability report can hold must pass the allowlist, or it
// would read as unknown in the file.
func TestDiagnosticsAdmitsEveryCapabilityValue(t *testing.T) {
	var tools []diagnostics.Tool
	for _, status := range capability.Statuses {
		for _, reason := range capability.Reasons {
			tools = append(tools, diagnostics.Tool{ID: "cursor-agent", Kind: "agent_cli", Status: string(status), Reason: reason})
		}
	}
	deps := diagDeps()
	deps.capabilities = fixedDetector{Tools: tools}
	doc := decodeDiagnostics(t, diagnose(t, deps, "--store-dir", t.TempDir()))
	if !slices.Equal(doc.Capabilities.Tools, tools) {
		t.Fatalf("tools changed: %+v", doc.Capabilities.Tools)
	}
}

func TestSelfCheckReasonCodes(t *testing.T) {
	if got := (selfCheckPort{}).SelfCheck(context.Background()); goruntime.GOOS != "windows" && !got.Passed {
		t.Fatalf("self-check %+v", got)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	got := selfCheckPort{}.SelfCheck(cancelled)
	if got.Passed || (got.Reason != diagnostics.SelfCheckRunNotSucceeded && got.Reason != diagnostics.SelfCheckInternal) {
		t.Fatalf("self-check %+v", got)
	}
}

func TestDiagnosticsOutputMustNotTakeTheAbsentStorePath(t *testing.T) {
	store := filepath.Join(t.TempDir(), "runs")
	for _, output := range []string{store, store + string(os.PathSeparator)} {
		var out, errOut bytes.Buffer
		code := diagnosticsWith(context.Background(), diagDeps(), []string{"--store-dir", store + string(os.PathSeparator), "--output", output}, &out, &errOut)
		if code != exitUsage {
			t.Errorf("%q: exit=%d stderr=%q", output, code, errOut.String())
		}
	}
	if _, err := os.Lstat(store); !os.IsNotExist(err) {
		t.Fatalf("something was created at the store path: %v", err)
	}
}

func TestAFailedWriteRemovesTheNewFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")
	broken := errors.New("disk full")
	err := writeNewFile(path, func(f *os.File) error {
		_, writeErr := f.WriteString("part")
		return errors.Join(writeErr, f.Close(), broken)
	})
	if !errors.Is(err, broken) {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("partial file left: %v", err)
	}
}
