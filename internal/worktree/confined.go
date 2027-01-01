package worktree

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Neuvelia/tarmind/internal/canonpath"
	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// The retries after a failed Git removal (ADR-0082 section 4). They run with the
// registry held, so their total is kept short.
const (
	removalAttempts = 5
	removalBackoff  = 200 * time.Millisecond
)

// removalRetry returns the wait before each retry. Only Windows retries: there a
// locked file stops Git after it has deleted most of the worktree and dropped its
// registration, so Git cannot be asked again. nil means no retries.
func removalRetry(goos string) func(context.Context) error {
	if goos != "windows" {
		return nil
	}
	return func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(removalBackoff):
			return nil
		}
	}
}

// isRefusal tells a check that forbids the removal from a failure that may pass.
func isRefusal(err error) bool {
	var refusal *Error
	return errors.As(err, &refusal)
}

// identities are the worktree root and the worktree as they were before Git ran.
type identities struct{ root, worktree fs.FileInfo }

// finishRemoval removes what a failed `git worktree remove` left: the directory
// itself, then its registration if Git still lists it. `git worktree prune` is
// never used, because it would deregister the user's own worktrees whose
// directories are absent.
func (m *Manager) finishRemoval(ctx context.Context, h *Handle, created identities, cause error) error {
	left := cause
	for range removalAttempts {
		if err := m.backoff(ctx); err != nil {
			left = err
			break
		}
		// What Git or an attempt left may still be in use by a job.
		if err := m.endProcesses(ctx, h); err != nil {
			return err
		}
		if left = m.removeDirectory(h, created); left == nil {
			left = h.deregister(ctx, func() error { return m.requireRemovable(h, created.root) })
			if !isRefusal(left) {
				break
			}
		}
		if isRefusal(left) {
			return left // no later attempt may delete this either
		}
	}
	if left == nil {
		return nil
	}
	return fail(CodeRemove, "git could not remove the worktree, and retrying did not remove all of it; delete what is left of the directory by hand", errors.Join(cause, left))
}

// requireSameRoot refuses a worktree root that is not the directory Git ran in:
// what is or is not under another one says nothing about the worktree.
func (m *Manager) requireSameRoot(created fs.FileInfo) error {
	info, err := os.Lstat(m.root)
	if err != nil || created == nil || canonpath.IsLink(info.Mode()) || redirected(m.root) || !os.SameFile(created, info) {
		return rootReplaced(err)
	}
	return nil
}

// requireRemovable repeats the mount, link and root checks before Git is asked
// to remove a worktree whose directory is gone. The root is checked last.
func (m *Manager) requireRemovable(h *Handle, root fs.FileInfo) error {
	if err := m.refuseMounts(h); err != nil {
		return err
	}
	if err := h.checkMetadata(); err != nil {
		return err
	}
	return m.requireSameRoot(root)
}

// removeDirectory removes exactly the directory the manager created, after
// proving again that it is still that one. An *Error is a refusal that no retry
// can lift; any other error, such as a locked file, may pass.
func (m *Manager) removeDirectory(h *Handle, created identities) error {
	if err := m.requireSameRoot(created.root); err != nil {
		return err
	}
	// Whether the worktree is there and what is deleted are both decided in the
	// opened directory, which is the one Git ran in.
	root, err := m.openRoot(created.root)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }() // a directory handle: nothing to lose
	base := filepath.Base(h.path)
	if _, err := root.Lstat(base); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := m.requireUnchanged(h, created.worktree); err != nil {
		return err
	}
	// The checks above went by path. What is deleted goes by name in the opened
	// root, so that name must still be the created worktree there too.
	if info, err := root.Lstat(base); err != nil || !os.SameFile(created.worktree, info) {
		return worktreeReplaced(err)
	}
	// os.Root never follows a symlink, junction or mount point out of the root:
	// it removes the link itself. It also removes read-only files.
	return root.RemoveAll(base)
}

// openRoot opens the worktree root and refuses another directory than created.
func (m *Manager) openRoot(created fs.FileInfo) (*os.Root, error) {
	root, err := os.OpenRoot(m.root)
	if err != nil {
		return nil, err
	}
	info, err := root.Stat(".")
	if err != nil || !os.SameFile(created, info) {
		_ = root.Close() // nothing was done with it
		return nil, rootReplaced(err)
	}
	return root, nil
}

func rootReplaced(cause error) error {
	return fail(CodeReplaced, "the worktree root was replaced during the removal; nothing more was deleted, and the worktree may still exist elsewhere. Inspect the root yourself", cause)
}

func worktreeReplaced(cause error) error {
	return fail(CodeReplaced, "the worktree directory is no longer the one that was created; nothing more was deleted", cause)
}

// requireUnchanged repeats the checks made before Git ran: a process may have
// changed the worktree since, and Git may have refused it for good reason.
func (m *Manager) requireUnchanged(h *Handle, created fs.FileInfo) error {
	if err := m.refuseMounts(h); err != nil {
		return err
	}
	info, err := os.Lstat(h.path)
	if err != nil {
		return err
	}
	if filepath.Dir(h.path) != m.root || canonpath.IsLink(info.Mode()) || created == nil || !os.SameFile(created, info) {
		return worktreeReplaced(nil)
	}
	return h.requireSameRegistration()
}

// requireSameRegistration refuses a locked worktree and one whose .git file or
// Git directory changed.
func (h *Handle) requireSameRegistration() error {
	if err := h.requireUnlocked(); err != nil {
		return err
	}
	// The .git file may be gone already: Git deletes it with the other files.
	pointer, err := readPointer(h.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err == nil && !bytes.Equal(pointer, h.pointer) {
		return changedLinks(nil)
	}
	return h.checkMetadata()
}

// requireUnlocked keeps a worktree that someone locked: Git refuses to remove
// it, and removing its files here would override that.
func (h *Handle) requireUnlocked() error {
	reason, err := readSmall(filepath.Join(h.metadata, "locked"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case h.initializing && strings.TrimSpace(string(reason)) == initializingLock:
		return nil
	}
	return fail(CodeRemove, "the worktree is locked (git worktree unlock releases it); nothing was deleted", nil)
}

// identify returns the directory at path, with what os.SameFile compares read
// now: on Windows it is otherwise read later, from whatever is there by then.
func identify(path string) fs.FileInfo {
	info, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, info) {
		return nil
	}
	return info
}

// deregister drops the registration of the removed directory, if Git still has
// one, with a removal that names that directory alone, after check allows it.
func (h *Handle) deregister(ctx context.Context, check func() error) error {
	ctx = h.src.context(ctx)
	res, err := inspect(ctx, h.src.Root, inspectionOptions(), "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	for _, record := range strings.Split(string(res.Stdout), "\x00\x00") {
		listed := listedOf(record).Path
		// Resolve only a namesake: another worktree may be on a dead drive.
		if filepath.Base(listed) != filepath.Base(h.path) {
			continue
		}
		// The directory is gone, so only its parent can be resolved.
		if parent, err := canonpath.Resolve(filepath.Dir(listed)); err != nil || parent != filepath.Dir(h.path) {
			continue
		}
		if err := check(); err != nil {
			return err
		}
		_, err = gitstate.Run(ctx, h.src.Root, h.src.mutating(), h.removeArgs()...)
		return err
	}
	return nil
}
