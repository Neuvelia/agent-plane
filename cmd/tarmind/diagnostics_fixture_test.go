package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/app/diagnostics"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// Fixed run IDs of the diagnostics fixtures.
func diagRunID(n int) string {
	return "00000000-0000-4000-8000-0000000000" + string("0123456789"[n/10]) + string("0123456789"[n%10])
}

const diagGraphVersion = "sha256-v0:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// fixtureLine is one stored event; extra overrides envelope fields.
func diagLine(t *testing.T, runID string, seq int, typ events.Type, payload any, extra map[string]any) string {
	t.Helper()
	event := map[string]any{
		"event_schema_version": events.SchemaVersion, "type": typ, "sequence": seq, "run_id": runID,
		"graph_id": "fixture", "graph_version": diagGraphVersion, "payload": payload,
		"timestamp": time.Date(2026, 12, 1, 9, 0, seq, 0, time.UTC),
	}
	maps.Copy(event, extra)
	line, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	return string(line) + "\n"
}

func diagWriteFile(t *testing.T, storeDir, runID, name, content string) {
	t.Helper()
	path := filepath.Join(storeDir, runID, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func diagWriteRun(t *testing.T, storeDir, runID string, lines ...string) {
	t.Helper()
	diagWriteFile(t, storeDir, runID, "graph.yaml", "schema_version: 0\n")
	diagWriteFile(t, storeDir, runID, "events.jsonl", strings.Join(lines, ""))
}

// finishedRun is a run_started and run_finished pair.
func diagFinishedRun(t *testing.T, storeDir string, n int, finished map[string]any, extra map[string]any) {
	t.Helper()
	id := diagRunID(n)
	payload := map[string]any{"status": "succeeded", "duration_ms": 1500, "node_counts": map[string]any{}}
	maps.Copy(payload, finished)
	diagWriteRun(t, storeDir, id,
		diagLine(t, id, 1, events.RunStarted, map[string]any{"node_count": 1}, extra),
		diagLine(t, id, 2, events.RunFinished, payload, extra))
}

type fixedDetector diagnostics.Capabilities

func (d fixedDetector) Detect(context.Context) diagnostics.Capabilities {
	return diagnostics.Capabilities(d)
}

type fixedSelfCheck diagnostics.SelfCheck

func (s fixedSelfCheck) SelfCheck(context.Context) diagnostics.SelfCheck {
	return diagnostics.SelfCheck(s)
}

func diagDeps() diagnosticsDeps {
	checked := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	return diagnosticsDeps{
		capabilities: fixedDetector{
			Version: 1, CheckedAt: &checked,
			Engine: diagnostics.Engine{Version: "1.2.3", OS: "linux", Arch: "amd64"},
			Tools: []diagnostics.Tool{
				{ID: "git", Kind: "tool", Status: "available", Version: "2.43.0"},
				{ID: "shell", Kind: "tool", Status: "error", Reason: "not_executable"},
			},
		},
		selfCheck: fixedSelfCheck{Passed: true},
		now:       func() time.Time { return time.Date(2026, 12, 2, 10, 0, 1, 0, time.UTC) },
		runtime:   diagnostics.Runtime{Version: "1.2.3", GoVersion: "go1.25.1"},
		os:        diagnostics.OS{Name: "linux", Arch: "amd64"},
	}
}

// diagnose runs the command with deps and requires exit 0.
func diagnose(t *testing.T, deps diagnosticsDeps, args ...string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := diagnosticsWith(context.Background(), deps, args, &out, &errOut); code != exitOK {
		t.Fatalf("diagnostics %q: exit=%d stderr=%s stdout=%s", args, code, errOut.String(), out.String())
	}
	return out.String()
}

func decodeDiagnostics(t *testing.T, raw string) diagnostics.Document {
	t.Helper()
	var doc diagnostics.Document
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("decode %q: %v", raw, err)
	}
	return doc
}

// treeState is every file below dir with its mode, time and content.
func treeState(t *testing.T, dir string) string {
	t.Helper()
	var state strings.Builder
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		state.WriteString(path + " " + info.Mode().String() + " " + info.ModTime().String() + " ")
		if info.Mode().IsRegular() {
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			state.Write(content)
		}
		state.WriteByte('\n')
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return state.String()
}
