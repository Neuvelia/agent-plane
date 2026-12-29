package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
)

// agentVerificationPath is the desktop's real-CLI verification badge source
// (F2.14 requirement 12), relative to this package. scripts/roadmapcheck
// compares its met flags with the registry; this test compares its adapter
// ids and proofs with the engine table, so neither side can drift alone.
var agentVerificationPath = filepath.Join("..", "..", "desktop", "src", "agentVerification.json")

// adapterProofs is requirement 12's mapping: the registry entry that proves
// each adapter's real CLI was run (an AC10 criterion, or F1.2 for Codex). A
// new adapter row needs its entry here and in the badge source.
var adapterProofs = map[agent.AdapterID]string{
	codexAdapterID:    "F1.2",
	claudeAdapterID:   "F1.2b-AC10",
	geminiAdapterID:   "F1.2c-AC10",
	cursorAdapterID:   "F1.2d-AC10",
	grokAdapterID:     "F1.2e-AC10",
	copilotAdapterID:  "F1.2f-AC10",
	opencodeAdapterID: "F1.2g-AC10",
}

// verificationProof is the part of a badge source entry this test pins.
type verificationProof struct {
	Criterion  string `json:"criterion"`
	VerifiedBy string `json:"verified_by"`
}

func readAgentVerification(t *testing.T) map[string]verificationProof {
	t.Helper()
	data, err := os.ReadFile(agentVerificationPath)
	if err != nil {
		t.Fatalf("read the badge source: %v", err)
	}
	var file struct {
		Adapters map[string]verificationProof `json:"adapters"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse %s: %v", agentVerificationPath, err)
	}
	return file.Adapters
}

// roadmap: F2.14-AC2
func TestAgentVerificationCoversTheAdapterTable(t *testing.T) {
	adapters := readAgentVerification(t)
	var listed, table []string
	for id := range adapters {
		listed = append(listed, id)
	}
	for _, row := range installedAdapters() {
		table = append(table, string(row.id))
	}
	sort.Strings(listed)
	sort.Strings(table)
	if !slices.Equal(listed, table) {
		t.Fatalf("%s lists %v, the adapter table has %v: add or remove entries to match", agentVerificationPath, listed, table)
	}
}

// roadmap: F2.14-AC2
func TestAgentVerificationNamesEachAdaptersOwnProof(t *testing.T) {
	adapters := readAgentVerification(t)
	for _, row := range installedAdapters() {
		want, known := adapterProofs[row.id]
		if !known {
			t.Errorf("adapter %q has no proof in adapterProofs: add its real-CLI smoke criterion here and in %s", row.id, agentVerificationPath)
			continue
		}
		entry := adapters[string(row.id)]
		if got := entry.Criterion + entry.VerifiedBy; got != want {
			t.Errorf("%s %s names %q, want %q (F2.14 requirement 12)", agentVerificationPath, row.id, got, want)
		}
	}
}
