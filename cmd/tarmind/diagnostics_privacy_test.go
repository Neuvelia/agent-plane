package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/diagnostics"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// marker is in every planted string, so one search finds any leak.
const marker = "zzMARKzz"

func planted(place string) string { return marker + "-" + place }

// A repo ID has a fixed format, so its marker is hex digits.
const plantedRepoID = "badc0ffee0ddf00d"

// fullRun stores a readable run with a marker in every place a run can hold
// text, and in every other file of its directory.
func fullRun(t *testing.T, storeDir string) {
	t.Helper()
	id := diagRunID(1)
	named := map[string]any{"graph_id": planted("graph-id")}
	node := map[string]any{"graph_id": planted("graph-id"), "node_id": planted("node-id"), "node_run_id": "nr", "attempt_id": "a"}
	value := planted("recorded-value")
	digest := sha256.Sum256([]byte(value))
	diagWriteRun(t, storeDir, id,
		diagLine(t, id, 1, events.RunStarted, map[string]any{"node_count": 1, "repo_name": planted("repo-name"), "repo_id": plantedRepoID, "repo_branch": planted("branch"), "repo_commit": planted("commit"), "runtime_version": planted("runtime")}, named),
		diagLine(t, id, 2, events.LogChunk, map[string]any{"stream": "stdout", "data": []byte(planted("log-chunk"))}, node),
		diagLine(t, id, 3, events.ValueRecorded, map[string]any{"node_run_id": "nr", "attempt_id": "a", "port": strings.ToLower(marker) + "_port", "type": "string", "size_bytes": len(value), "sha256": hex.EncodeToString(digest[:]), "value": value}, node),
		diagLine(t, id, 4, events.NodeFinished, map[string]any{"status": "failed", "failure_kind": planted("node-failure"), "diagnostic_codes": []string{planted("code")}}, node),
		diagLine(t, id, 5, events.RunFinished, map[string]any{"status": "succeeded", "duration_ms": 5, "node_counts": map[string]any{}}, named))
	diagWriteFile(t, storeDir, id, "graph.yaml", planted("graph-file-text"))
	diagWriteFile(t, storeDir, id, "values/"+planted("value-name")+".json", planted("value-file"))
	diagWriteFile(t, storeDir, id, "resume.json", planted("resume"))
	diagWriteFile(t, storeDir, id, "processes.jsonl", planted("processes"))
	diagWriteFile(t, storeDir, id, "artifacts/diff", planted("file-content"))
}

// markedStore adds the runs whose own fields are outside their sets.
func markedStore(t *testing.T, storeDir string) {
	t.Helper()
	fullRun(t, storeDir)
	diagFinishedRun(t, storeDir, 2, map[string]any{"status": planted("status")}, nil)
	diagFinishedRun(t, storeDir, 3, nil, map[string]any{"graph_version": planted("graph-version")})
	diagFinishedRun(t, storeDir, 4, map[string]any{"status": "failed", "failure_kind": planted("failure-kind")}, nil)
	diagFinishedRun(t, storeDir, 5, map[string]any{"status": "cancelled", "reason": planted("reason")}, nil)
	// A run whose log cannot be read carries its Error text in `runs list`.
	diagWriteRun(t, storeDir, diagRunID(6), `{"type":"`+planted("error-text")+`"}`+"\n")
	// A snapshot is trusted without the log, so its strings are untrusted too.
	diagFinishedRun(t, storeDir, 7, nil, nil)
	info, err := os.Stat(filepath.Join(storeDir, diagRunID(7), "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	diagWriteFile(t, storeDir, diagRunID(7), "summary.json", fmt.Sprintf(
		`{"run_id":%q,"graph_id":%q,"graph_version":%q,"status":%q,"error":"","repo_name":%q,"started_at":"2026-12-01T09:00:00Z","finished_at":"2026-12-01T09:00:02Z","event_count":2,"last_sequence":2,"log_bytes":%d}`,
		diagRunID(7), planted("snapshot-graph"), planted("snapshot-version"), planted("snapshot-status"), planted("snapshot-repo"), info.Size()))
	diagWriteFile(t, storeDir, planted("directory-name"), "events.jsonl", "x\n")
	diagWriteFile(t, storeDir, "", "store.json", `{"store_format":1,"note":"`+planted("store-json")+`"}`)
}

// roadmap: F3.11-AC1
func TestDiagnosticsNeverCarriesPlantedText(t *testing.T) {
	home := filepath.Join(t.TempDir(), planted("home"))
	storeDir := filepath.Join(home, planted("repository"), "runs")
	markedStore(t, storeDir)
	t.Setenv("HOME", home)
	t.Setenv("USER", planted("user"))
	t.Setenv("ZZMARKZZ_NAME", planted("env-value"))

	deps := diagDeps()
	deps.capabilities = fixedDetector{
		Engine: diagnostics.Engine{Version: planted("engine version"), OS: planted("os"), Arch: planted("arch")},
		Tools: []diagnostics.Tool{{
			ID: planted("tool-id"), Kind: planted("tool-kind"), Status: planted("tool-status"),
			Version: "2.43.0." + planted("host"), Reason: planted("tool-reason"),
		}},
	}
	deps.selfCheck = fixedSelfCheck{Reason: planted("self-check")}
	deps.runtime = diagnostics.Runtime{Version: planted("build version"), GoVersion: "go1.25 " + planted("go")}
	out := diagnose(t, deps, "--store-dir", storeDir)

	// Log data is base64 in the store, so that form must not appear either.
	for _, leak := range []string{marker, strings.ToLower(marker), "ZZMARKZZ", plantedRepoID, base64.StdEncoding.EncodeToString([]byte(planted("log-chunk")))} {
		if strings.Contains(out, leak) {
			t.Errorf("output holds %q:\n%s", leak, out)
		}
	}
	doc := decodeDiagnostics(t, out)
	checkMarkedRuns(t, doc.Store.Health)
	if tool := doc.Capabilities.Tools[0]; tool.Version != "2.43.0" {
		t.Errorf("tool version %q", tool.Version)
	}
	// The same must hold with the real detector and self-check.
	code, real, stderr := cli(t, "diagnostics", "--store-dir", storeDir)
	if code != exitOK || strings.Contains(strings.ToLower(real), strings.ToLower(marker)) {
		t.Errorf("exit=%d stderr=%q output=%s", code, stderr, real)
	}
}

func checkMarkedRuns(t *testing.T, health *diagnostics.Health) {
	t.Helper()
	runs := map[string]diagnostics.Run{}
	for _, r := range health.RecentRuns {
		runs[r.RunID] = r
	}
	if len(runs) != 7 || runs[diagRunID(1)].Status != "succeeded" || runs[diagRunID(1)].DurationMS == nil {
		t.Fatalf("runs %+v", runs)
	}
	if runs[diagRunID(2)].Status != "unknown" || runs[diagRunID(7)].Status != "unknown" || health.RunsByStatus.Unknown != 2 {
		t.Errorf("marked status: %+v %+v", runs, health.RunsByStatus)
	}
	if r := runs[diagRunID(3)]; r.GraphVersion != "" || r.Status != "succeeded" {
		t.Errorf("marked graph version: %+v", r)
	}
	if r := runs[diagRunID(4)]; r.FailureKind != "" || r.Status != "failed" {
		t.Errorf("marked failure kind: %+v", r)
	}
	if runs[diagRunID(5)].Status != "corrupt" || runs[diagRunID(6)].Status != "corrupt" {
		t.Errorf("unreadable runs: %+v", runs)
	}
}
