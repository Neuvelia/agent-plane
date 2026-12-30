package store

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Even a size-matched terminal snapshot cannot authorize deleting an
// interrupted run. Only the complete lines of the locked log can.
//
// roadmap: F3.2-AC1
func TestPruneRechecksTheLogBeforeDeletingRecoveryHistory(t *testing.T) {
	for name, damage := range map[string]func(*testing.T, []byte){
		"torn terminal":      func(_ *testing.T, log []byte) { log[len(log)-1] = '!' },
		"malformed terminal": func(_ *testing.T, log []byte) { log[len(log)-2] = '!' },
		"running status":     replaceSuccessStatus(`"running"  `),
		"unknown status":     replaceSuccessStatus(`"untrusted"`),
	} {
		t.Run(name, func(t *testing.T) {
			history := Store{Dir: t.TempDir()}
			keep := finishedAgo(t, history, 1, 100)
			remove := finishedAgo(t, history, 2, 90)
			setRetention(t, history, Retention{MaxAgeDays: 1})
			plan, err := history.PlanPrune(t.Context(), pruneNow)
			if err != nil || !slices.Equal(plan.Remove, []string{keep, remove}) {
				t.Fatalf("plan %+v: %v", plan, err)
			}
			path := filepath.Join(history.Dir, keep, eventsFile)
			log, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			// Preserve the length so summary.json still looks current.
			damage(t, log)
			if err := os.WriteFile(path, log, fileMode); err != nil {
				t.Fatal(err)
			}
			result, err := history.Prune(t.Context(), plan)
			if err == nil || len(result.Failed) != 1 || result.Failed[0].RunID != keep ||
				!slices.Equal(result.Removed, []string{remove}) {
				t.Fatalf("expected one refusal and one removal: %+v, %v", result, err)
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(log, got) {
				t.Fatalf("recovery history changed or missing: %v", err)
			}
		})
	}
}

// roadmap: F3.2-AC1
func TestPruneRefusesForeignNamesInAPlan(t *testing.T) {
	history := Store{Dir: t.TempDir()}
	path := filepath.Join(history.Dir, "other")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	result, err := history.Prune(t.Context(), PrunePlan{Remove: []string{"other"}})
	if err == nil || len(result.Failed) != 1 || !exists(t, path) || exists(t, filepath.Join(path, lockFile)) {
		t.Fatalf("foreign directory must be left untouched: %+v, %v", result, err)
	}
}

func replaceSuccessStatus(replacement string) func(*testing.T, []byte) {
	return func(t *testing.T, log []byte) {
		const original = `"status":"succeeded"`
		start := bytes.Index(log, []byte(original))
		if start < 0 || len(replacement) != len(`"succeeded"`) {
			t.Fatal("invalid status fixture")
		}
		copy(log[start+len(`"status":`):], replacement)
	}
}
