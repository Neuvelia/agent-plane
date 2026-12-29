package runtime

import (
	"context"
	"errors"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// removeInto removes the worktree and records the outcome in the release fact.
func (m *runMachine) removeInto(ctx context.Context, w *isolatedWorkspace, released *events.WorkspaceReleasedPayload) {
	err := w.doubt
	if err == nil {
		err = m.removeBounded(ctx, w.handle)
	}
	var refusal cleanupRefusal
	refused := errors.As(err, &refusal)
	if refused {
		w.advice = refusal.CleanupAdvice()
	}
	switch {
	case err == nil:
		released.Action = events.WorkspaceRemoved
	case w.doubt != nil:
		released.Reason, released.CleanupError = events.ReleaseCleanupError, "not_proven"
	case errors.Is(err, context.DeadlineExceeded):
		released.Reason, released.CleanupError = events.ReleaseCleanupError, "remove_timeout"
	case refused && refusal.MountRefused():
		released.Reason, released.CleanupError = events.ReleaseCleanupError, "mount_check_failed"
	default:
		released.Reason, released.CleanupError = events.ReleaseCleanupError, "remove_failed"
	}
}

// cleanupRefusal is an error of WorkspaceManager.Remove that knows why deleting
// by force could destroy files. The advice is safe to show; it is "" when the
// general advice holds.
type cleanupRefusal interface {
	CleanupAdvice() string
	MountRefused() bool
}

// removeBounded removes a worktree under a context detached from cancellation
// (a cancelled run must still clean up) but bounded in time.
func (m *runMachine) removeBounded(ctx context.Context, w Workspace) error {
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), m.isolation.timeout)
	defer cancel()
	return m.isolation.manager.Remove(bounded, w)
}
