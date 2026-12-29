package worktree

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Neuvelia/tarmind/internal/canonpath"
	"github.com/Neuvelia/tarmind/internal/gitstate"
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

// Inspect returns the directory of the worktree that Adopt would hand over to be
// removed, and "" when there is none. It creates and changes nothing.
func Inspect(ctx context.Context, root string, src Source, abandoned Abandoned) string {
	if _, err := os.Lstat(root); err != nil {
		return ""
	}
	m, err := NewManager(root)
	if err != nil {
		return ""
	}
	return m.inspect(ctx, src, abandoned)
}

// inspect is Inspect with the manager of the root.
func (m *Manager) inspect(ctx context.Context, src Source, abandoned Abandoned) string {
	h, err := m.Adopt(ctx, src, abandoned)
	if h == nil || err != nil || m.refuseMounts(h) != nil {
		return ""
	}
	return h.path
}

// Present returns the directory a failed Adopt must still report when no manager
// can be built: the derived one, if something is there.
func Present(root, runID, nodeRunID string) string {
	path := filepath.Join(root, directoryName(runID, nodeRunID))
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	return path
}

// Named is a handle that only names a directory that was not adopted: Remove
// refuses it.
func Named(path string) *Handle { return &Handle{path: path} }

// Adopt gives the manager the worktree an earlier process of the run left, so
// that Remove can delete it (F3.3 FR6). It reads and changes nothing.
//
// It returns nil and no error when nothing is there. It returns a handle and no
// error only for what is provably the run's own: the directory named after the
// two IDs below this root, a real directory, and the metadata in the source
// repository, which must carry the name of the node run and name the directory
// back. The .git file of the directory names that metadata, or is missing
// because a removal was cut off. An empty directory that an interrupted
// `git worktree add` or removal left is the run's own too. Anything else gives
// an error with code CodeNotProven and a handle that only names the path:
// Remove refuses it.
func (m *Manager) Adopt(ctx context.Context, src Source, abandoned Abandoned) (*Handle, error) {
	if err := m.validateCreate(src, abandoned.RunID, abandoned.NodeRunID); err != nil {
		if path := Present(m.root, abandoned.RunID, abandoned.NodeRunID); path != "" {
			return Named(path), err
		}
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
	if err := h.prove(src.context(ctx)); err != nil {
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
		return h.proveWithoutPointer(ctx)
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
	return h.readAdopted()
}

// proveWithoutPointer accepts an empty directory, and one that still has files
// while the metadata of its node run names it: a removal that was cut off.
func (h *Handle) proveWithoutPointer(ctx context.Context) error {
	entries, err := os.ReadDir(h.path)
	if err != nil {
		return notProven("the directory cannot be listed", err)
	}
	if len(entries) == 0 {
		h.empty = true
		return nil
	}
	metadata, err := h.registration(ctx)
	if err != nil {
		return err
	}
	h.pointer, h.metadata = []byte("gitdir: "+filepath.ToSlash(metadata)+"\n"), metadata
	h.restorePointer = true
	return h.readAdopted()
}

// registration is the only metadata directory of the node run in the source
// repository that names the directory.
func (h *Handle) registration(ctx context.Context) (string, error) {
	const why = "the directory has files and no .git file, and the source repository has no single worktree of this node run that names it"
	worktrees, err := worktreesDir(ctx, h.src.Root)
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(worktrees)
	if err != nil {
		return "", notProven(why, err)
	}
	var found []string
	for _, e := range entries {
		metadata := filepath.Join(worktrees, e.Name())
		if e.IsDir() && namedAfter(e.Name(), filepath.Base(h.path)) && registers(metadata, h.path) {
			found = append(found, metadata)
		}
	}
	if len(found) != 1 {
		return "", notProven(why, nil)
	}
	return found[0], nil
}

// worktreesDir holds the metadata of the linked worktrees of the source.
func worktreesDir(ctx context.Context, sourceRoot string) (string, error) {
	res, err := gitstate.Run(ctx, sourceRoot, gitstate.OfflineOptions(), "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", notProven("the source repository cannot be read", err)
	}
	common, err := canonpath.Resolve(strings.TrimSuffix(string(res.Stdout), "\n"))
	if err != nil {
		return "", notProven("the Git directory of the source repository cannot be found", err)
	}
	return filepath.Join(common, "worktrees"), nil
}

// checkRegistration requires metadata to be a worktree directory of the source
// repository that carries the name of the node run and names path back.
func checkRegistration(ctx context.Context, sourceRoot, path, metadata string) error {
	worktrees, err := worktreesDir(ctx, sourceRoot)
	if err != nil {
		return err
	}
	if filepath.Dir(metadata) != worktrees {
		return notProven("the .git file does not name a worktree of the source repository", nil)
	}
	if !namedAfter(filepath.Base(metadata), filepath.Base(path)) {
		return notProven("the metadata that the .git file names does not carry the name of the node run", nil)
	}
	if !registers(metadata, path) {
		return notProven("the source repository registers another directory for this worktree", nil)
	}
	return nil
}

// namedAfter reports whether name is what Git calls the metadata of a worktree
// in the directory dir: that name, with digits appended when it was taken.
func namedAfter(name, dir string) bool {
	rest, found := strings.CutPrefix(name, dir)
	return found && strings.Trim(rest, "0123456789") == ""
}

// registers reports whether metadata names the .git file of the directory path,
// which need not exist.
func registers(metadata, path string) bool {
	back, err := readSmall(filepath.Join(metadata, "gitdir"))
	if err != nil {
		return false
	}
	name := filepath.FromSlash(strings.TrimRight(string(back), "\r\n"))
	if !filepath.IsAbs(name) {
		name = filepath.Join(metadata, name)
	}
	dir, err := canonpath.Resolve(filepath.Dir(name))
	return err == nil && dir == path && filepath.Base(name) == gitPointer
}

// readAdopted records the links Remove compares, then accepts the lock.
func (h *Handle) readAdopted() error {
	links, err := readLinks(h.metadata)
	if err != nil {
		return notProven("the Git directory of the worktree cannot be read", err)
	}
	h.links = links
	return h.readLock()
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
