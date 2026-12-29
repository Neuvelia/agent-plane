package main

import (
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/capability"
)

// The desktop's Connect action looks up the command named like the adapter id
// (ADR-0088), so every adapter's id must be the command detection looks for.
// roadmap: F2.14-AC11
func TestAdapterCommandIsItsID(t *testing.T) {
	table := installedAdapters()
	if len(table) != 7 {
		t.Fatalf("adapters %v: check the new adapter's command", table.idList())
	}
	commands := map[string]string{}
	for _, cli := range capability.AgentCLIs {
		commands[cli.ID] = cli.Command
	}
	for _, a := range table.capabilityAgents(nil) {
		commands[a.ID] = a.Command
	}
	for _, id := range table.idList() {
		if commands[id] != id {
			t.Errorf("adapter %q is detected as command %q", id, commands[id])
		}
	}
	for command := range commands {
		if !slices.Contains(table.idList(), command) {
			t.Errorf("command %q has no adapter", command)
		}
	}
}
