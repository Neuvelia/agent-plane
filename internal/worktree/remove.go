package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// Remove deletes a worktree this manager created, including untracked and
// ignored files inside it. It never accepts a path, so a graph-controlled
// string can never select what is deleted, and it refuses a path that now leads
// somewhere else, such as the source checkout, a worktree whose .git file or
// metadata directory is not as it was at creation, and one with a mount in it.
// On failure the handle stays tracked, so the caller can report its path and
// retry. On Windows a failed Git removal is retried
// (finishRemoval), and an adopted worktree goes without Git first (removeAdopted). A time limit of ctx bounds this removal alone:
// the wait for the removals and creations before it does not count.
//
// Mounts are checked twice. The first check comes before anything touches the
// directory: a dead FUSE or network mount over it fails like a replaced root, or
// blocks. The second one stands directly before Git, to keep the race short.
func (m *Manager) Remove(ctx context.Context, h *Handle) error {
	if err := m.requireLive(h); err != nil {
		return err
	}
	if err := m.endProcesses(ctx, h); err != nil {
		return err
	}
	if err := m.refuseMounts(h); err != nil {
		return err
	}
	if redirected(h.path) {
		return fail(CodeReplaced, "the worktree root was replaced and now leads somewhere else; nothing was deleted. Inspect it yourself, and do not delete it with git worktree remove --force: that can delete the files it leads to", nil)
	}
	if err := h.checkLinks(); err != nil {
		return err
	}
	if err := m.deleteUnmounted(ctx, h); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.live, h)
	m.mu.Unlock()
	return nil
}

func (m *Manager) deleteUnmounted(ctx context.Context, h *Handle) error {
	restart := limitRestarter(ctx)
	m.registry.Lock()
	defer m.registry.Unlock()
	// The restarted context learns of a cancellation a moment later.
	if h.before != nil && errors.Is(ctx.Err(), context.Canceled) {
		return interruptedRemoval(h, ctx.Err())
	}
	ctx, cancel := restart()
	defer cancel()
	if err := m.refuseMounts(h); err != nil {
		return err
	}
	if h.before != nil && !h.empty {
		return m.removeAdopted(ctx, h)
	}
	var created identities
	if m.backoff != nil {
		created = identities{root: identify(m.root), worktree: identify(h.path)}
	}
	err := h.delete(ctx)
	switch {
	case err == nil:
		return nil
	case m.backoff == nil || h.empty:
		return m.removeFailure(h, err)
	}
	return m.finishRemoval(ctx, h, created, err)
}

// limitRestarter remembers the time limit that ctx has now and returns a
// function that gives the whole of it again, counted from that call. A
// cancellation of ctx still cancels. A ctx without a limit stays as it is.
func limitRestarter(ctx context.Context) func() (context.Context, context.CancelFunc) {
	deadline, limited := ctx.Deadline()
	limit := time.Until(deadline)
	return func() (context.Context, context.CancelFunc) {
		if !limited {
			return ctx, func() {}
		}
		restarted, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)
		stop := context.AfterFunc(ctx, func() {
			if errors.Is(ctx.Err(), context.Canceled) {
				cancel()
			}
		})
		return restarted, func() { stop(); cancel() }
	}
}

// delete removes the directory: an empty one without Git, which does not know
// it and which fails should anything be in it.
func (h *Handle) delete(ctx context.Context) error {
	if h.empty {
		return os.Remove(h.path)
	}
	if h.restorePointer {
		if err := writeNew(filepath.Join(h.path, gitPointer), h.pointer); err != nil {
			return err
		}
		h.restorePointer = false
	}
	_, err := gitstate.Run(h.src.context(ctx), h.src.Root, h.src.mutating(), h.removeArgs(h.path)...)
	return err
}

// removeArgs is the Git command that removes this worktree, called path, and no
// other.
func (h *Handle) removeArgs(path string) []string {
	args := []string{"worktree", "remove", "--force"}
	if h.initializing {
		args = append(args, "--force") // Git's own lock of an interrupted add
	}
	return append(args, path)
}

// writeNew writes a file that must not exist, so it follows no link.
func writeNew(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return errors.Join(err, file.Close())
}

// removeFailure describes a failed Git removal. A mount that appeared after the
// check makes Git fail with a busy directory; the general advice to delete by
// force would then finish off the files behind it. The same holds when a mount
// can no longer be ruled out.
func (m *Manager) removeFailure(h *Handle, cause error) error {
	const lost = "; files behind a mount may already be deleted. "
	inside, err := m.mountsIn(h)
	if err != nil {
		return fail(CodeMountTable, "git could not remove the worktree, and it is unknown whether something was mounted inside it meanwhile, because "+unlistedReason(err)+lost+unlistedAdvice+leftoverAdvice, errors.Join(cause, err))
	}
	if len(inside) > 0 {
		return fail(CodeMounted, "git could not remove the worktree, and something was mounted inside it or its Git directory meanwhile, at "+nameMounts(inside)+lost+unmountAdvice+leftoverAdvice, cause)
	}
	return fail(CodeRemove, "git could not remove the worktree; delete the directory manually", cause)
}
