package worktree

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"agentplane/internal/canonpath"
	"agentplane/internal/gitstate"
)

// Abandoned names the worktree of a node run of an earlier process. The IDs and
// the path come from the event log and are untrusted.
type Abandoned struct {
	RunID, NodeRunID string
	// RecordedPath is the path the log records; empty when it records none. It
	// is never deleted: only the path derived from the IDs is.
	RecordedPath string
}

// Git locks a worktree with this text while `git worktree add` builds it.
const initializingLock = "initializing"

// Adopt gives the manager the worktree an earlier process of the run left, so
// that Remove can delete it (F3.3 FR6). It reads and changes nothing.
//
// It returns nil and no error when nothing is there. It returns a handle and no
// error only for what is provably the run's own: the directory named after the
// two IDs below this root, a real directory, whose .git file and the Git
// directory in the source repository name each other, or an empty directory
// that an interrupted `git worktree add` or removal left. Anything else gives an
// error with code CodeNotProven and a handle that only names the path: Remove
// refuses it.
func (m *Manager) Adopt(ctx context.Context, src Source, abandoned Abandoned) (*Handle, error) {
	if err := m.validateCreate(src, abandoned.RunID, abandoned.NodeRunID); err != nil {
		return nil, err
	}
	path := filepath.Join(m.root, directoryName(abandoned.RunID, abandoned.NodeRunID))
	h := &Handle{path: path, src: src, runID: abandoned.RunID, nodeRunID: abandoned.NodeRunID}
	if redirected(m.root) {
		return h, notProven("the worktree root was replaced and now leads somewhere else", nil)
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return elsewhere(path, abandoned)
	}
	if err != nil {
		return h, notProven("the worktree directory cannot be inspected", err)
	}
	if canonpath.IsLink(info.Mode()) || !info.IsDir() || redirected(path) {
		return h, notProven("the worktree directory was replaced with a link or a file", nil)
	}
	if err := h.prove(ctx); err != nil {
		return h, err
	}
	m.mu.Lock()
	m.live[h] = struct{}{}
	m.mu.Unlock()
	return h, nil
}

// elsewhere answers when nothing is at the derived path. A directory at another
// recorded path, such as one below an earlier worktree root, is left alone.
func elsewhere(derived string, abandoned Abandoned) (*Handle, error) {
	recorded := abandoned.RecordedPath
	if recorded == "" || recorded == derived || !filepath.IsAbs(recorded) {
		return nil, nil
	}
	if _, err := os.Lstat(recorded); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return &Handle{path: recorded}, notProven("the recorded directory is not the one this run would use below its worktree root", nil)
}

// prove fills in what Remove needs, or says why the directory is kept.
func (h *Handle) prove(ctx context.Context) error {
	pointer, err := readPointer(h.path)
	if errors.Is(err, fs.ErrNotExist) {
		entries, err := os.ReadDir(h.path)
		if err != nil || len(entries) > 0 {
			return notProven("the directory has files and no .git file", err)
		}
		h.empty = true
		return nil
	}
	if err != nil {
		return notProven("the .git file of the directory cannot be read", err)
	}
	metadata, err := metadataDir(h.path, pointer)
	if err != nil {
		return notProven("the Git directory that the .git file names does not exist", err)
	}
	if err := checkRegistration(ctx, h.src.Root, h.path, metadata); err != nil {
		return err
	}
	h.pointer, h.metadata = pointer, metadata
	return h.readLock()
}

// checkRegistration requires metadata to be a worktree directory of the source
// repository that names path back.
func checkRegistration(ctx context.Context, sourceRoot, path, metadata string) error {
	res, err := gitstate.Run(ctx, sourceRoot, gitstate.OfflineOptions(), "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return notProven("the source repository cannot be read", err)
	}
	common, err := canonpath.Resolve(strings.TrimSuffix(string(res.Stdout), "\n"))
	if err != nil || filepath.Dir(metadata) != filepath.Join(common, "worktrees") {
		return notProven("the .git file does not name a worktree of the source repository", err)
	}
	back, err := readSmall(filepath.Join(metadata, "gitdir"))
	if err != nil {
		return notProven("the source repository does not say which directory the worktree is", err)
	}
	name := filepath.FromSlash(strings.TrimRight(string(back), "\r\n"))
	if !filepath.IsAbs(name) {
		name = filepath.Join(metadata, name)
	}
	resolved, err := canonpath.Resolve(name)
	if err != nil || resolved != filepath.Join(path, gitPointer) {
		return notProven("the source repository registers another directory for this worktree", err)
	}
	return nil
}

// readLock accepts only the lock of an interrupted add: any other was put there
// to protect the worktree.
func (h *Handle) readLock() error {
	reason, err := readSmall(filepath.Join(h.metadata, "locked"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err == nil && strings.TrimSpace(string(reason)) == initializingLock:
		h.initializing = true
		return nil
	}
	return notProven("the worktree is locked (git worktree unlock releases it)", err)
}

// readSmall reads a small regular file of Git's metadata; anything else, such as
// a link or a FIFO put in its place, is never opened.
func readSmall(path string) ([]byte, error) {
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
	data, err := io.ReadAll(io.LimitReader(file, maxPointer+1))
	if err == nil && len(data) > maxPointer {
		err = errors.New("larger than any path")
	}
	return data, err
}

func notProven(why string, cause error) *Error {
	return fail(CodeNotProven, "cannot prove that this is the run's own worktree, because "+why+"; it was kept. Check what is in it before you delete it", cause)
}
