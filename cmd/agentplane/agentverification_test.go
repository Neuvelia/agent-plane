package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"testing"
)

// agentVerificationPath is the desktop's real-CLI verification badge source
// (F2.14 requirement 12), relative to this package. scripts/roadmapcheck
// compares its met flags with the registry; this test compares its adapter
// ids with the engine table, so neither side can drift alone.
var agentVerificationPath = filepath.Join("..", "..", "desktop", "src", "agentVerification.json")

// roadmap: F2.14-AC2
func TestAgentVerificationCoversTheAdapterTable(t *testing.T) {
	data, err := os.ReadFile(agentVerificationPath)
	if err != nil {
		t.Fatalf("read the badge source: %v", err)
	}
	var file struct {
		Adapters map[string]json.RawMessage `json:"adapters"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse %s: %v", agentVerificationPath, err)
	}
	var listed, table []string
	for id := range file.Adapters {
		listed = append(listed, id)
	}
	for _, row := range installedAdapters() {
		table = append(table, string(row.id))
	}
	sort.Strings(listed)
	sort.Strings(table)
	if !slices.Equal(listed, table) {
		t.Fatalf("%s lists %v, the adapter table has %v", agentVerificationPath, listed, table)
	}
}
