//go:build linux || darwin

package main

import (
	"strconv"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/orphans"
	"github.com/Neuvelia/tarmind/internal/store"
)

// killWhileHeld kills the runner of args, which run with the store dir, while
// the process of h runs, and requires it to be the only entry left, confirmed.
func killWhileHeld(t *testing.T, dir string, h hold, args []string) cliProcessEntry {
	t.Helper()
	runner := startCrashChild(t, "TestCrashHelperProcess", "cli", false, args...)
	pid := h.await(t, nil)
	id := onlyRunID(t, dir)
	awaitRunning(t, dir, id, pid)
	runner.kill()
	got := entryStates(t, dir, id)
	if got.Runner != orphans.RunnerOver || len(got.Entries) != 1 || got.Entries[0].State != orphans.Confirmed || got.Entries[0].PID != pid {
		t.Fatalf("%+v", got)
	}
	h.open(t) // the orphan is alive: it reads the release and ends
	return got.Entries[0]
}

func TestKillNineOfTheRunnerLeavesAConfirmedAgentProcess(t *testing.T) {
	dir, holds := t.TempDir(), t.TempDir()
	graphPath, _, h := heldAgent(t, holds, "work")
	e := killWhileHeld(t, dir, h, []string{"run", graphPath, "--adapter", "claude", "--claude-bin", heldClaude(t, holds), "--store-dir", dir})
	if e.NodeID != "work" || e.Kind != orphans.Kind(store.ProcessAgent) {
		t.Fatalf("%+v", e)
	}
}

func TestKillNineOfTheRunnerLeavesAConfirmedGateProcess(t *testing.T) {
	dir, h, cwd := t.TempDir(), newHold(t), t.TempDir()
	graph := `schema_version: 0
id: record-crashed-gate
inputs: {}
nodes:
  producer:
    type: shell
    config: {command: /bin/sh, args: [-c, "printf '{}'"], stdout_json: true}
    outputs: {json: {type: json, required: true}}
    loop:
      max_attempts: 1
      gate:
        inputs: {candidate: {type: json, required: true}}
        config: {check_id: tests, kind: test_command, command: /bin/sh, args: [-c, ` + strconv.Quote(h.script()) + `], cwd: ` + strconv.Quote(cwd) + `, side_effects: none, input: candidate}
      bindings: [{from: candidate.outputs.json, to: gate.inputs.candidate}]
edges: []
outputs: {}
`
	e := killWhileHeld(t, dir, h, []string{"run", graphFile(t, graph), "--store-dir", dir})
	if e.NodeID != "producer" || e.Kind != orphans.Kind(store.ProcessGate) {
		t.Fatalf("%+v", e)
	}
}
