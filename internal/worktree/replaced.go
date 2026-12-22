package worktree

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"agentplane/internal/canonpath"
)

// gitPointer is the file that links a worktree to its Git directory.
const gitPointer = ".git"

// maxPointer bounds how much of that file is read: "gitdir: " and one path.
const maxPointer = 8 << 10

// CheckDirectory fails when relative, a directory Directory returned, can no
// longer be trusted to be the worktree's own: the worktree root resolves
// elsewhere, its .git file names another repository, or a component of
// relative is a symlink or junction (#425). Create made the root canonical and a Git tree
// path never passes through a symlink, so any of these was put there later.
//
// A missing directory is not an error: a process started there fails by itself
// and a snapshot records the deletion. The answer holds only for the moment of
// the call; a process that is still running can change it.
func (h *Handle) CheckDirectory(relative string) error {
	if !filepath.IsLocal(relative) {
		return fail(CodeInvalidInput, "the directory is not a path inside the worktree", nil)
	}
	if redirected(h.path) {
		return fail(CodeReplaced, "the worktree root was replaced and now leads somewhere else", nil)
	}
	pointer, err := readPointer(h.path)
	if err != nil || !bytes.Equal(pointer, h.pointer) {
		return fail(CodeReplaced, "the worktree's .git file was removed or changed", err)
	}
	return checkComponents(h.path, relative)
}

func checkComponents(root, relative string) error {
	path := root
	for _, name := range strings.Split(filepath.Clean(relative), string(filepath.Separator)) {
		path = filepath.Join(path, name)
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fail(CodeReplaced, "the directory can no longer be inspected", err)
		}
		if canonpath.IsLink(info.Mode()) {
			return fail(CodeReplaced, "the directory or a parent of it was replaced with a symlink or junction", nil)
		}
		if !info.IsDir() {
			return nil // like a missing directory: it leads nowhere else
		}
	}
	return nil
}

// redirected reports whether an existing canonical path no longer resolves to
// itself. A path that does not exist leads nowhere.
func redirected(path string) bool {
	resolved, err := canonpath.Resolve(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	return err != nil || resolved != path
}

// readPointer reads the .git file of a linked worktree. It refuses anything but
// a small regular file: a FIFO or a directory put in its place is never opened
// and a huge file is never read into memory.
func readPointer(root string) ([]byte, error) {
	path := filepath.Join(root, gitPointer)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }() // read-only: a close failure loses nothing
	pointer, err := io.ReadAll(io.LimitReader(file, maxPointer+1))
	if err != nil {
		return nil, err
	}
	if len(pointer) > maxPointer {
		return nil, errors.New("larger than any path")
	}
	return pointer, nil
}
