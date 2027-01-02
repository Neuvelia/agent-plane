package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// This pins the wiring: recordResult itself must close the window of a
// node it finishes. The worker result carries no scan (the worker expected a
// retry), the node fails, and the coordinator records the unobserved scan after
// node_finished. The disagreement cannot be produced through runtime.Run with
// the public ports, so the coordinator is driven directly.
func TestRecordResultClosesWindowOfFinishedNode(t *testing.T) {
	m, emitted := scanTestMachine()
	m.nodes["a"].State = run.NodeRunning
	m.nodeStarted = map[string]time.Time{"a": {}}
	m.scans.store("a", scanSession{window: noopWindow{}, permissions: []string{events.PolicyPermissionSecrets}})
	definition := &graph.Definition{Nodes: map[string]graph.NodeDefinition{"a": {Type: "shell"}}}
	if m.recordResult(context.Background(), definition, completedNode{id: "a", err: errors.New("boom")}, &batchState{}) {
		t.Fatal("the failed node was offered another attempt")
	}
	finished, scanned := -1, -1
	for i, e := range *emitted {
		if e.Type == events.NodeFinished {
			finished = i
		}
		if check, ok := e.Payload.(events.GateCheckPayload); ok && check.Kind == events.CheckSecretInWorkspace {
			scanned = i
			if check.Reason != "secret_scan_unobserved" || check.Evidence[0].Reference.Reason != "scan_not_completed" {
				t.Errorf("check = %s, reference %+v", check.Reason, check.Evidence[0].Reference)
			}
		}
	}
	if finished < 0 || scanned < finished {
		t.Fatalf("node_finished at %d, scan at %d, want the scan result after node_finished", finished, scanned)
	}
}

func TestRecordResultLeavesTheWindowOfARetriedNodeOpen(t *testing.T) {
	m, emitted := scanTestMachine()
	m.scans.store("a", scanSession{window: noopWindow{}, permissions: []string{events.PolicyPermissionSecrets}})
	definition := &graph.Definition{Nodes: map[string]graph.NodeDefinition{"a": {Type: "shell"}}}
	red := completedNode{id: "a", loopBaseline: &baselineOutcome{}} // attempt 1 follows
	if !m.recordResult(context.Background(), definition, red, &batchState{}) {
		t.Fatal("the node was not offered its attempt")
	}
	if got := secretScanReasons(emitted); len(got) != 0 {
		t.Fatalf("reasons = %v, want none while an attempt follows", got)
	}
	if _, open := m.scans.lookup("a"); !open {
		t.Error("the window must stay open for the attempt")
	}
}
