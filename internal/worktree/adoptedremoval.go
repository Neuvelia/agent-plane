package worktree

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/Neuvelia/tarmind/internal/canonpath"
	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// An adopted worktree loses its directory first and its registration last on
// Windows (ADR-0095, amendment B3). When a locked file stops the removal, the
// registration is still there and proves the rest of the directory to the next
// call. Git itself would drop it first.

// remember makes the removal of h follow that order, for exactly the
// directories that are there now.
func (m *Manager) remember(h *Handle) error {
	before := identities{root: identify(m.root), worktree: identify(h.path)}
	if before.root == nil || before.worktree == nil && !h.missing {
		return notProven("the worktree root or the directory cannot be inspected", nil)
	}
	h.before = &before
	return nil
}

// adoptMissing answers when nothing is at the derived path: with the
// registration that a removal left when it was cut off between its two steps,
// or with nothing.
func (m *Manager) adoptMissing(ctx context.Context, h *Handle, abandoned Abandoned) (*Handle, error) {
	if other, err := elsewhere(h.path, abandoned); err != nil || !m.directoryFirst {
		return other, err
	}
	found, err := h.registrations(ctx)
	if err != nil {
		return h, err
	}
	if len(found) == 0 {
		return nil, nil
	}
	h.missing = true
	if err := m.remember(h); err != nil {
		return h, err
	}
	if err := h.proveByMetadata(found); err != nil {
		return h, err
	}
	m.track(h)
	return h, nil
}

// removeAdopted removes the directory, then its registration. It deletes
// nothing but the directory that Adopt proved, and repeats the checks before
// each step.
func (m *Manager) removeAdopted(ctx context.Context, h *Handle) error {
	final, left := true, error(nil)
	if h.missing {
		left = m.dropRegistration(ctx, h)
	} else {
		if _, err := os.Lstat(h.path); errors.Is(err, fs.ErrNotExist) {
			return worktreeReplaced(err) // moved away: this removal has deleted nothing yet
		}
		final, left = m.removeOnce(ctx, h, *h.before)
	}
	if !final {
		left = m.retryRemoval(ctx, h, *h.before, left)
	}
	if left == nil || isRefusal(left) {
		return left
	}
	if ctx.Err() != nil {
		return interruptedRemoval(h, left)
	}
	if h.missing {
		return fail(CodeRemove, "the directory of the worktree is gone, but git could not drop its registration; run the command again", left)
	}
	return fail(CodeRemove, "not all of the worktree could be removed: "+strconv.Quote(m.firstLeft(h))+" is still there. Close the program that uses it or works in it, then run the command again", left)
}

func interruptedRemoval(h *Handle, cause error) error {
	if h.missing {
		return fail(CodeRemove, "the removal was interrupted: the directory of the worktree is gone, but git may still list it; run the command again", cause)
	}
	return fail(CodeRemove, "the removal was interrupted before the worktree was removed completely; run the command again", cause)
}

// requireRegistration keeps the directory of an adopted worktree whose metadata
// is gone: the next call could not prove what a stopped removal leaves. For a
// live worktree that is normal, because Git drops it first.
func (h *Handle) requireRegistration() error {
	if h.before == nil {
		return nil
	}
	_, err := os.Lstat(h.metadata)
	if errors.Is(err, fs.ErrNotExist) {
		return fail(CodeReplaced, "the source repository no longer registers the worktree; its directory is not deleted without that", err)
	}
	return err
}

// dropRegistration makes Git forget the directory of h, which is gone: exactly
// the registration that Adopt proved, and never with `git worktree prune`.
func (m *Manager) dropRegistration(ctx context.Context, h *Handle) error {
	ctx = h.src.context(ctx)
	listed, err := h.listedAt(ctx)
	if err != nil {
		return err
	}
	_, err = os.Lstat(h.metadata)
	gone := errors.Is(err, fs.ErrNotExist)
	if gone && len(listed) == 0 {
		return nil
	}
	if gone || len(listed) != 1 {
		return fail(CodeRemove, "the directory of the worktree is gone, but git does not list exactly the one registration that was proven for it; no registration was dropped. Compare git worktree list with "+strconv.Quote(h.metadata)+" yourself", err)
	}
	if err := m.requireGone(h, listed[0]); err != nil {
		return err
	}
	// Git finds a missing directory only by the spelling that it has stored, and
	// whatever it is given, it would delete what is at that spelling then.
	_, err = gitstate.Run(ctx, h.src.Root, h.src.mutating(), h.removeArgs(filepath.ToSlash(listed[0]))...)
	return err
}

// requireGone allows the registration to be dropped: it is unlocked and
// unchanged, and nothing is at the place of the directory in the same root. The
// spelling that Git follows is checked last, directly before Git runs: a link in
// it can lead somewhere else by then.
//
// Two windows are left, as observed with Git 2.43.0 on Linux. A directory that
// appears before Git first looks at the path is deleted only if its .git file
// names this metadata. One that appears after that, before Git looks again to
// delete, is deleted recursively whatever it is.
func (m *Manager) requireGone(h *Handle, listed string) error {
	if err := h.requireUnlocked(); isRefusal(err) {
		return fail(CodeRemove, "the directory of the worktree is gone, but its registration is locked (git worktree unlock releases it); it was kept", err)
	} else if err != nil {
		return err
	}
	if err := m.requireVacant(h); err != nil {
		return err
	}
	if err := m.requireRemovable(h, h.before.root); err != nil {
		return err
	}
	if !registers(h.metadata, h.path) {
		return registeredElsewhere(nil)
	}
	if _, err := os.Lstat(listed); !errors.Is(err, fs.ErrNotExist) {
		return registeredElsewhere(err)
	}
	return nil
}

func registeredElsewhere(cause error) error {
	return fail(CodeReplaced, "the path that git has stored for the worktree leads somewhere else now; the registration was kept. Inspect it yourself, and do not run git worktree remove --force: that can delete the files it leads to", cause)
}

// requireVacant refuses when something is at the place of the directory. It
// looks in the opened root, so that the answer is about that root.
func (m *Manager) requireVacant(h *Handle) error {
	root, err := m.openRoot(h.before.root)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }() // a directory handle: nothing to lose
	if _, err := root.Lstat(filepath.Base(h.path)); !errors.Is(err, fs.ErrNotExist) {
		return fail(CodeReplaced, "something is at the place of the removed worktree again; it was kept, and so was the registration", err)
	}
	return nil
}

// firstLeft names a file or an empty directory that is still there. A removal
// goes on after a failure, so whatever is left could not be deleted.
func (m *Manager) firstLeft(h *Handle) string {
	root, err := m.openRoot(h.before.root)
	if err != nil {
		return h.path
	}
	defer func() { _ = root.Close() }() // a directory handle: nothing to lose
	name := filepath.Base(h.path)
	for {
		below := firstEntry(root, name)
		if below == "" {
			return filepath.Join(m.root, name)
		}
		name = filepath.Join(name, below)
	}
}

// firstEntry names one entry of a directory in root, "" for anything else. It
// follows no link.
func firstEntry(root *os.Root, name string) string {
	info, err := root.Lstat(name)
	if err != nil || !info.IsDir() || canonpath.IsLink(info.Mode()) {
		return ""
	}
	dir, err := root.Open(name)
	if err != nil {
		return ""
	}
	defer func() { _ = dir.Close() }() // read-only: a close failure loses nothing
	names, err := dir.Readdirnames(1)
	if err != nil || len(names) == 0 {
		return ""
	}
	return names[0]
}
