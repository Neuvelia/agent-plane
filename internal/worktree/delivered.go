package worktree

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// Delivered lists, sorted, the paths that integrating the worktree now would
// deliver: what Snapshot would record, compared with the base commit. Both
// names of a rename are listed.
//
// It stages as Snapshot does, but into a private copy of the index and a
// private object directory that reads the repository's objects as alternates.
// It writes nothing into the worktree, its Git metadata or the repository's
// objects, so whatever runs next sees the worktree as it was. It refuses what
// Snapshot refuses, a nested repository among it.
func (m *Manager) Delivered(ctx context.Context, h *Handle) ([]string, error) {
	if err := m.requireLive(h); err != nil {
		return nil, err
	}
	if err := h.CheckDirectory("."); err != nil {
		return nil, err
	}
	scratch, err := os.MkdirTemp("", "tarmind-index-")
	if err != nil {
		return nil, fail(CodeSnapshot, "cannot create a directory to inspect the worktree", err)
	}
	defer func() { _ = os.RemoveAll(scratch) }() // holds only copies
	ctx = h.src.context(ctx)
	options, err := h.privateOptions(ctx, scratch)
	if err != nil {
		return nil, err
	}
	if err := h.stage(ctx, options, options); err != nil {
		return nil, err
	}
	res, err := gitstate.Run(ctx, h.path, options, "diff-index", "--cached", "--no-renames", "--name-only", "-z", h.src.BaseSHA, "--")
	if err != nil {
		return nil, fail(CodeSnapshot, "git could not compare the worktree contents", err)
	}
	delivered := nulList(res.Stdout)
	slices.Sort(delivered)
	return delivered, nil
}

// privateOptions prepares, below scratch, the index and the object directory of
// one inspection and returns the options of the Git commands that use them.
func (h *Handle) privateOptions(ctx context.Context, scratch string) (gitstate.RunOptions, error) {
	none := gitstate.RunOptions{}
	// The source may itself be a linked worktree, so Git names the directory.
	found, err := gitstate.Run(ctx, h.path, h.src.stored(), "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return none, fail(CodeSnapshot, "git could not find the object directory of the repository", err)
	}
	shared := strings.TrimSuffix(string(found.Stdout), "\n")
	objects := filepath.Join(scratch, "objects")
	if err := os.MkdirAll(filepath.Join(objects, "info"), 0o700); err != nil {
		return none, fail(CodeSnapshot, "cannot create a directory to inspect the worktree", err)
	}
	// An alternates file holds one path a line, whatever characters it has.
	if strings.ContainsAny(shared, "\n\r") {
		return none, fail(CodeSnapshot, "the path of the repository's object directory holds a line break", nil)
	}
	if err := os.WriteFile(filepath.Join(objects, "info", "alternates"), []byte(shared+"\n"), 0o600); err != nil {
		return none, fail(CodeSnapshot, "cannot prepare a directory to inspect the worktree", err)
	}
	index := filepath.Join(scratch, "index")
	if err := copyIndex(filepath.Join(h.metadata, "index"), index); err != nil {
		return none, fail(CodeSnapshot, "cannot read the index of the worktree", err)
	}
	options := gitstate.RunOptions{Timeout: mutateTimeout}.WithoutReplaceObjects()
	return options.WithIndexFile(index).WithObjectDirectory(objects), nil
}

// copyIndex copies the index file and its modification time, by which Git
// tells whether an entry may have changed within the same instant.
func copyIndex(from, to string) (err error) {
	info, err := os.Lstat(from)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // Git starts from an empty index, as staging for a snapshot would
	}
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
