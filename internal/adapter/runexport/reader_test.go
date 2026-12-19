package runexport_test

import (
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The reader below uses only the standard library and the golden files, so
// "readable without the engine" is mechanical (F3.7 criterion 1, unit part).

type exportDoc struct {
	ExportSchemaVersion int     `json:"export_schema_version"`
	RunID               string  `json:"run_id"`
	FinishedAt          *string `json:"finished_at"`
	Nodes               []struct {
		NodeID   string `json:"node_id"`
		Attempts []struct {
			Attempt int `json:"attempt"`
			Checks  []struct {
				CheckID string `json:"check_id"`
				Verdict string `json:"verdict"`
			} `json:"checks"`
		} `json:"attempts"`
	} `json:"nodes"`
}

func goldenFiles(t *testing.T, pattern string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("testdata", "export", pattern))
	if err != nil || len(files) == 0 {
		t.Fatalf("no golden files for %s: %v", pattern, err)
	}
	return files
}

// roadmap: F3.7-AC1
func TestIndependentReaderDecodesJSONGoldens(t *testing.T) {
	sawChecks := false
	for _, f := range goldenFiles(t, "*.json") {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var doc exportDoc
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if doc.RunID == "" || len(doc.Nodes) == 0 {
			t.Fatalf("%s: run_id %q, %d nodes", f, doc.RunID, len(doc.Nodes))
		}
		for _, n := range doc.Nodes {
			if n.NodeID == "" || len(n.Attempts) == 0 {
				t.Fatalf("%s: node %+v", f, n)
			}
			for _, a := range n.Attempts {
				sawChecks = sawChecks || len(a.Checks) > 0 && a.Checks[0].CheckID != "" && a.Checks[0].Verdict != ""
			}
		}
		var generic map[string]any
		if err := json.Unmarshal(raw, &generic); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if v, ok := generic["export_schema_version"].(float64); !ok || v != 1 || doc.ExportSchemaVersion != 1 {
			t.Fatalf("%s: export_schema_version = %v", f, generic["export_schema_version"])
		}
		if _, ok := generic["finished_at"]; !ok {
			t.Fatalf("%s: finished_at must always be present", f)
		}
	}
	if !sawChecks {
		t.Fatal("no golden carries a check with an id and a verdict")
	}
}

// roadmap: F3.7-AC1
func TestIndependentReaderReadsCSVGoldens(t *testing.T) {
	for _, f := range goldenFiles(t, "*.csv") {
		fh, err := os.Open(f)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := csv.NewReader(fh).ReadAll()
		_ = fh.Close()
		if err != nil || len(rows) < 2 {
			t.Fatalf("%s: %d rows, %v", f, len(rows), err)
		}
		for i, r := range rows {
			if len(r) != 12 {
				t.Fatalf("%s: row %d has %d fields", f, i, len(r))
			}
		}
	}
}
