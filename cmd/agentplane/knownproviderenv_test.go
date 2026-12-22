package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// knownProviderEnvPath is Electron main's copy of the provider catalogue's
// names, relative to this package. Main strips them from the sidecar's
// environment when `agentplane adapters --json` fails and it has no table
// (F2.14 Failure behavior, ADR-0062 owner decision of 2026-12-20).
var knownProviderEnvPath = filepath.Join("..", "..", "desktop", "electron", "knownProviderEnv.json")

// providerCatalogue is the union of every row's providerEnv, in table order.
func providerCatalogue() []string {
	var names []string
	for _, row := range installedAdapters() {
		for _, name := range row.providerEnv {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	return names
}

// roadmap: F2.14-AC4, F1.2b-AC14
func TestKnownProviderEnvMatchesTheAdapterTable(t *testing.T) {
	data, err := os.ReadFile(knownProviderEnvPath)
	if err != nil {
		t.Fatalf("read %s: %v", knownProviderEnvPath, err)
	}
	var file struct {
		Version     int      `json:"version"`
		ProviderEnv []string `json:"provider_env"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parse %s: %v", knownProviderEnvPath, err)
	}
	if file.Version != 1 {
		t.Fatalf("%s version = %d, want 1", knownProviderEnvPath, file.Version)
	}
	if want := providerCatalogue(); !slices.Equal(file.ProviderEnv, want) {
		t.Fatalf("%s lists %v, the adapter table's providerEnv union is %v: update the file with the table", knownProviderEnvPath, file.ProviderEnv, want)
	}
}
