package main

import (
	"context"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/shell"
	"github.com/Neuvelia/tarmind/internal/store"
)

// Without a store there is no record: no executor gets a recorder, so none is
// ever called.
func TestRunWithoutAStoreComposesNoRecorder(t *testing.T) {
	record := recordProcesses(nil, nil)
	ctx := context.Background()
	if record.of(store.ProcessShell, "a") != nil || record.nodes(store.ProcessGate) != nil || record.agent(ctx, "a") != ctx {
		t.Fatal("a recorder without a record")
	}
	plain := parseGraph(t, "schema_version: 0\nid: g\ninputs: {}\nnodes:\n  a:\n    type: shell\n    config: {command: x}\nedges: []\noutputs: {}\n")
	executor, ok := selectAgentExecutor(plain, agent.Executor{}, proctree.Policy{}, record).(shell.Executor)
	if !ok || executor.Recorder != nil {
		t.Fatalf("executor %+v", executor)
	}
	workspaces := &gitWorkspaces{}
	record.isolation(workspaces, func() runJobs { return nil })
	if node, ok := workspaces.ForNode("a").(nodeWorkspaces); !ok || node.recorder != nil {
		t.Fatalf("workspaces %+v", node)
	}
}
