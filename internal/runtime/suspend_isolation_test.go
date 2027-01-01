package runtime_test

import (
	"context"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// hangingWorkspaces hangs up while the snapshot of an accepted unit is taken.
type hangingWorkspaces struct {
	*resumingWorkspaces
	hangUp func()
}

func (h hangingWorkspaces) Snapshot(ctx context.Context, w runtime.Workspace, ref string) (runtime.WorkspaceSnapshot, error) {
	h.hangUp()
	if err := ctx.Err(); err != nil {
		return runtime.WorkspaceSnapshot{}, err
	}
	return h.fakeWorkspaces.Snapshot(ctx, w, ref)
}

// The worktree of a unit without an end is neither released nor removed,
// whatever the retention says, and nothing is integrated.
//
// roadmap: F3.3-AC2, F3.4-AC2
func TestHangupKeepsTheWorktreeOfAnUncertainUnit(t *testing.T) {
	stops := map[string]func(hangUp func()) (runtime.WorkspaceManager, *fakeWorkspaces, runtime.Executor){
		"while it works": func(hangUp func()) (runtime.WorkspaceManager, *fakeWorkspaces, runtime.Executor) {
			w := &fakeWorkspaces{root: t.TempDir()}
			return &resumingWorkspaces{fakeWorkspaces: w}, w, shellWorking(func(ctx context.Context) error { hangUp(); <-ctx.Done(); return ctx.Err() })
		},
		"while its check passes": func(hangUp func()) (runtime.WorkspaceManager, *fakeWorkspaces, runtime.Executor) {
			w := &fakeWorkspaces{root: t.TempDir()}
			return &resumingWorkspaces{fakeWorkspaces: w}, w, hangingGate{shellWorking(func(context.Context) error { return nil }), hangUp}
		},
		"while it is integrated": func(hangUp func()) (runtime.WorkspaceManager, *fakeWorkspaces, runtime.Executor) {
			w := &fakeWorkspaces{root: t.TempDir()}
			return hangingWorkspaces{&resumingWorkspaces{fakeWorkspaces: w}, hangUp}, w, shellWorking(func(context.Context) error { return nil })
		},
	}
	for name, stop := range stops {
		for _, policy := range []runtime.RetainPolicy{runtime.RetainNever, runtime.RetainFailed} {
			t.Run(name+"/"+string(policy), func(t *testing.T) {
				ctx, hangUp := hangupContext(t)
				manager, workspaces, executor := stop(hangUp)
				definition := shellUnits(map[string]graph.NodeDefinition{"a": isolatedShell(t.TempDir(), "true", 1)})
				s := runSuspended(t, ctx, definition, executor, func(o *runtime.Options) {
					o.Workspaces, o.RetainWorktrees = manager, policy
				})
				if s.result.State != run.RunInterrupted || s.log.count(events.NodeFinished, "")+s.log.count(events.NodeTerminated, "") != 0 {
					t.Fatalf("run %s: %v", s.result.State, kinds(s.log.accepted))
				}
				if s.log.count(events.RunInterrupted, "") != 1 || s.log.count(events.WorkspaceIntegrated, "")+s.log.count(events.WorkspaceReleased, "") != 0 {
					t.Fatalf("%v", kinds(s.log.accepted))
				}
				if len(workspaces.created) != 1 || len(workspaces.removed) != 0 || len(workspaces.integrated) != 0 {
					t.Fatalf("workspaces %v", workspaces.order)
				}
				if got := s.uncertain(t, definition); !slices.Equal(got, []string{"a"}) {
					t.Fatalf("uncertain %v", got)
				}
			})
		}
	}
}

// hangingGate hangs up as the embedded Gate returns its verdict.
type hangingGate struct {
	workingShell
	hangUp func()
}

func (e hangingGate) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	values, evidence, err := e.workingShell.ExecuteNodeObserved(ctx, id, n, in, o)
	if n.Type == "gate" {
		e.hangUp()
	}
	return values, evidence, err
}

// workingShell is an executor whose Shell producer is work.
type workingShell struct {
	shellRunner
	work func(context.Context) error
}

func shellWorking(work func(context.Context) error) workingShell {
	return workingShell{shellRunner{agents: compose(newLoopAdapter())}, work}
}

func (e workingShell) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	if n.Type == "gate" {
		return e.shellRunner.ExecuteNodeObserved(ctx, id, n, in, o)
	}
	if err := e.work(ctx); err != nil {
		return nil, nil, err
	}
	value, err := graph.NewJSONValue([]byte(`{"ok":true}`))
	return map[string]graph.Value{"json": value}, nil, err
}
