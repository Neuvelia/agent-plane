package main

import (
	"context"
	"io"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/store"
)

// processRecorders gives the recorders of the owned-process record of one run
// (ADR-0083). The zero value, a run without a record, records nothing.
type processRecorders struct{ record *store.ProcessRecord }

// recordProcesses switches the record of writer on, before its first event.
// Every executor of the run has to be composed with the answer. A run without a
// store, or with a persister that keeps no record, gets the zero value.
func recordProcesses(writer persister, warnings io.Writer) processRecorders {
	recording, ok := writer.(interface {
		RecordProcesses(io.Writer)
		Processes() *store.ProcessRecord
	})
	if !ok {
		return processRecorders{}
	}
	recording.RecordProcesses(warnings)
	return processRecorders{record: recording.Processes()}
}

// of returns the recorder of the processes of kind that nodeID starts, or an
// untyped nil without a record.
func (p processRecorders) of(kind store.ProcessKind, nodeID string) proctree.Recorder {
	if p.record == nil {
		return nil
	}
	return p.record.Recorder(kind, nodeID)
}

// nodes is of for an executor that names the node itself; nil without a record.
func (p processRecorders) nodes(kind store.ProcessKind) func(string) proctree.Recorder {
	if p.record == nil {
		return nil
	}
	return func(nodeID string) proctree.Recorder { return p.of(kind, nodeID) }
}

// isolation hands the recorders to the worktree manager of the run, which is
// composed before the record is switched on. Call it before the run starts.
func (p processRecorders) isolation(manager runtime.WorkspaceManager) {
	if workspaces, ok := manager.(*gitWorkspaces); ok {
		workspaces.record = p
	}
}

// agent marks ctx, the context of one Agent execution of nodeID, so that every
// process the adapter starts under it is recorded, its Detect probe included.
func (p processRecorders) agent(ctx context.Context, nodeID string) context.Context {
	recorder := p.of(store.ProcessAgent, nodeID)
	if recorder == nil {
		return ctx
	}
	return cliproc.WithRecorder(ctx, recorder)
}
