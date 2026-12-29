package runtime_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

type ownedKey struct{}

// ownedWorkspaces reports whether its preflight ran under the owner's context.
type ownedWorkspaces struct {
	*fakeWorkspaces
	owned bool
}

func (w *ownedWorkspaces) Preflight(ctx context.Context, source string) (runtime.WorkspaceSource, error) {
	w.owned = ctx.Value(ownedKey{}) != nil
	return w.fakeWorkspaces.Preflight(ctx, source)
}

// The owner has the preflight only: it is told of the end before run_started.
func TestPreflightRunsUnderItsOwnerUntilTheRunStarts(t *testing.T) {
	workspaces := &ownedWorkspaces{fakeWorkspaces: &fakeWorkspaces{}}
	options := isolationOptions(workspaces)
	ended := 0
	options.OwnPreflight = func(ctx context.Context) (context.Context, func(), bool) {
		return context.WithValue(ctx, ownedKey{}, true), func() { ended++ }, true
	}
	options.Persist = func(e events.Event) error {
		if ended != 1 {
			t.Errorf("%s with the preflight ended %d times", e.Type, ended)
		}
		return nil
	}
	if _, err := runtime.Run(context.Background(), isolatedLoop(t.TempDir()), nil, compose(newLoopAdapter()), options); err != nil {
		t.Fatal(err)
	}
	if !workspaces.owned {
		t.Error("the workspace preflight did not get the owner's context")
	}
}

func TestPreflightWithoutItsOwnerStartsNothing(t *testing.T) {
	workspaces := &fakeWorkspaces{preflightErr: errors.New("asked")}
	options := isolationOptions(workspaces)
	options.OwnPreflight = func(ctx context.Context) (context.Context, func(), bool) { return ctx, func() {}, false }
	options.Persist = func(e events.Event) error {
		t.Errorf("event %s", e.Type)
		return nil
	}
	if _, err := runtime.Run(context.Background(), isolatedLoop(t.TempDir()), nil, compose(newLoopAdapter()), options); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
}
