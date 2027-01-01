package runtime_test

import (
	"context"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

func TestIsolationHungCleanupIsBoundedAndReported(t *testing.T) {
	w := &fakeWorkspaces{root: t.TempDir(), removeBlocks: true}
	options := isolationOptions(w)
	options.CleanupTimeout = 20 * time.Millisecond
	result, err := runtime.Run(context.Background(), isolatedLoop(t.TempDir()), nil, compose(okAdapter()), options)
	if err != nil || result.State != run.RunSucceeded {
		t.Fatalf("err=%v state=%s", err, result.State)
	}
	released := eventsOf(result, events.WorkspaceReleased)
	if len(released) != 1 {
		t.Fatalf("%d released events", len(released))
	}
	p := released[0].Payload.(events.WorkspaceReleasedPayload)
	if p.Reason != events.ReleaseCleanupError || p.CleanupError != "remove_timeout" {
		t.Fatalf("payload %+v", p)
	}
}

type mountedError struct {
	cause    error
	replaced bool
	alive    bool
}

func (mountedError) Error() string         { return "refused /secret/path" }
func (mountedError) CleanupAdvice() string { return "unmount /secret/path" }
func (e mountedError) MountRefused() bool  { return !e.replaced && !e.alive }
func (e mountedError) ProcessAlive() bool  { return e.alive }
func (e mountedError) Unwrap() error       { return e.cause }

// A refusal because of a mount, a replaced root or a living process changes no status. The event carries only the
// error class; the path and the instructions stay in the run result.
//
// roadmap: F3.1-AC9
func TestIsolationMountRefusalIsReportedWithAdvice(t *testing.T) {
	for class, refusal := range map[string]error{
		"mount_check_failed": mountedError{},
		"remove_timeout":     mountedError{cause: context.DeadlineExceeded},
		"remove_failed":      mountedError{replaced: true},
		"process_alive":      mountedError{alive: true, cause: context.DeadlineExceeded},
	} {
		t.Run(class, func(t *testing.T) {
			w := &fakeWorkspaces{root: t.TempDir(), removeErr: refusal}
			result, err := runtime.Run(context.Background(), isolatedLoop(t.TempDir()), nil, compose(okAdapter()), isolationOptions(w))
			if err != nil || result.State != run.RunSucceeded {
				t.Fatalf("err=%v state=%s", err, result.State)
			}
			p := eventsOf(result, events.WorkspaceReleased)[0].Payload.(events.WorkspaceReleasedPayload)
			if p.Action != events.WorkspaceRetained || p.Reason != events.ReleaseCleanupError || p.CleanupError != class {
				t.Fatalf("payload %+v", p)
			}
			if kept := result.Isolation.Retained; len(kept) != 1 || kept[0].CleanupAdvice != "unmount /secret/path" {
				t.Fatalf("retained %+v", kept)
			}
		})
	}
}
