package main

import (
	"encoding/csv"
	"encoding/json"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// exportFresh runs `runs export` in a new process that reads only the store.
func exportFresh(t *testing.T, binary, dir, runID, format string) []byte {
	t.Helper()
	out, err := exec.Command(binary, "runs", "export", runID, "--format", format, "--store-dir", dir).Output()
	if err != nil {
		t.Fatalf("runs export --format %s: %v", format, err)
	}
	return out
}

// A run that really ended by interrupt, node timeout or run timeout shows its
// reason in history (`runs show`) and in the JSON export's appended
// run.reason, while the CSV keeps its 12 columns (F3.4 D5, #335).
//
// roadmap: F3.4-AC2
func TestRunsExportShowsTheReasonOfARealCancelledOrTimedOutRun(t *testing.T) {
	t.Parallel()
	binary := builtCLI(t)
	for _, tc := range durableCases() {
		t.Run(tc.name, func(t *testing.T) {
			if tc.interrupt && runtime.GOOS == "windows" {
				t.Skip("interrupt test uses Unix process signals")
			}
			dir := t.TempDir()
			doc := startDurableRun(t, binary, dir, tc)
			if history := showFresh(t, binary, dir, doc.RunID); history.RunReason != tc.wantReason {
				t.Fatalf("runs show reason = %q, want %q", history.RunReason, tc.wantReason)
			}
			var exported struct {
				Status string `json:"status"`
				Reason string `json:"reason"`
			}
			if err := json.Unmarshal(exportFresh(t, binary, dir, doc.RunID, "json"), &exported); err != nil {
				t.Fatal(err)
			}
			if exported.Status != tc.wantStatus || exported.Reason != tc.wantReason {
				t.Fatalf("export status %q reason %q, want %q %q", exported.Status, exported.Reason, tc.wantStatus, tc.wantReason)
			}
			rows, err := csv.NewReader(strings.NewReader(string(exportFresh(t, binary, dir, doc.RunID, "csv")))).ReadAll()
			if err != nil || len(rows) < 2 || len(rows[0]) != 12 {
				t.Fatalf("csv rows %q, err %v", rows, err)
			}
		})
	}
}
