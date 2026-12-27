package worktree

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"

	"agentplane/internal/gitstate"
)

// Delivered lists, sorted and unique, the paths that integrating the worktree
// now would deliver compared with the base commit: files of the index, staged
// or committed or only changed on disk, that differ from the base, deletions,
// both names of a rename, and untracked files that are not ignored.
//
// It stages nothing and never writes the worktree's index or an object: Git
// works on a private copy of the index, so that whatever runs next in the
// worktree sees the index as it was. It refuses what Snapshot refuses before a
// Git command: a replaced root or .git file and a configured filter driver.
func (m *Manager) Delivered(ctx context.Context, h *Handle) ([]string, error) {
	if err := m.requireLive(h); err != nil {
		return nil, err
	}
	if err := h.CheckDirectory("."); err != nil {
		return nil, err
	}
	ctx = h.src.context(ctx)
	if err := rejectFilterDrivers(ctx, h.path); err != nil {
		return nil, err
	}
	scratch, err := os.MkdirTemp("", "agentplane-index-")
	if err != nil {
		return nil, fail(CodeSnapshot, "cannot create a directory to inspect the worktree", err)
	}
	defer func() { _ = os.RemoveAll(scratch) }() // holds only a copy of the index
	index := filepath.Join(scratch, "index")
	if err := copyIndex(filepath.Join(h.metadata, "index"), index); err != nil {
		return nil, fail(CodeSnapshot, "cannot read the index of the worktree", err)
	}
	return h.compareWithBase(ctx, index)
}

// compareWithBase compares the worktree, seen through the index at path, with
// the base commit.
func (h *Handle) compareWithBase(ctx context.Context, path string) ([]string, error) {
	options := gitstate.RunOptions{Timeout: mutateTimeout}.WithoutReplaceObjects().WithIndexFile(path)
	list := func(args ...string) ([]string, error) {
		res, err := gitstate.Run(ctx, h.path, options, args...)
		if err != nil {
			return nil, fail(CodeSnapshot, "git could not inspect the worktree contents", err)
		}
		return nulList(res.Stdout), nil
	}
	// Without a refresh a file rewritten with the same content counts as changed.
	if _, err := list("update-index", "-q", "--unmerged", "--refresh"); err != nil {
		return nil, err
	}
	// Submodules are not entered: inspecting one runs Git under its own
	// configuration.
	tracked, err := list("diff-index", "--no-renames", "--ignore-submodules=dirty", "--name-only", "-z", h.src.BaseSHA, "--")
	if err != nil {
		return nil, err
	}
	untracked, err := list("ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	if err := rejectLinkedParents(h.path, untracked); err != nil {
		return nil, err
	}
	delivered := slices.Concat(tracked, untracked)
	slices.Sort(delivered)
	return slices.Compact(delivered), nil
}

// copyIndex copies the index file and its modification time, by which Git
// tells whether an entry may have changed within the same instant.
func copyIndex(from, to string) (err error) {
	info, err := os.Lstat(from)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("the index is not a regular file")
	}
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, source.Close()) }()
	target, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(target, source)
	if err := errors.Join(err, target.Close()); err != nil {
		return err
	}
	return os.Chtimes(to, info.ModTime(), info.ModTime())
}
