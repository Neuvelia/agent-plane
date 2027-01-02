package worktree

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Neuvelia/tarmind/internal/canonpath"
)

// links are the two files of a worktree's metadata directory that say which
// directory and which repository it belongs to. A file that is absent, as an
// interrupted `git worktree add` can leave it, is nil.
type links struct{ gitdir, commondir []byte }

func readLinks(metadata string) (links, error) {
	var found links
	for name, into := range map[string]*[]byte{"gitdir": &found.gitdir, "commondir": &found.commondir} {
		data, err := readSmall(filepath.Join(metadata, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return links{}, err
		}
		*into = data
	}
	return found, nil
}

// checkLinks refuses to hand a worktree to Git for removal when its .git file or
// its metadata directory differs from what was stored with the handle: Git
// follows both to decide what it deletes.
func (h *Handle) checkLinks() error {
	if h.empty { // adopted, and unknown to Git
		return nil
	}
	if err := h.checkPointer(); err != nil {
		return changedLinks(err)
	}
	return h.checkMetadata()
}

// checkMetadata compares the metadata directory and its two files.
func (h *Handle) checkMetadata() error {
	info, err := os.Lstat(h.metadata)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // Git no longer knows the worktree and deletes nothing
	}
	if err != nil || canonpath.IsLink(info.Mode()) || !info.IsDir() || redirected(h.metadata) {
		return changedLinks(err)
	}
	now, err := readLinks(h.metadata)
	if err != nil || !bytes.Equal(now.gitdir, h.links.gitdir) || !bytes.Equal(now.commondir, h.links.commondir) {
		return changedLinks(err)
	}
	return nil
}

// checkPointer compares the .git file. It may be missing with the whole
// directory, and in an adopted worktree whose removal was cut off.
func (h *Handle) checkPointer() error {
	if _, err := os.Lstat(h.path); errors.Is(err, fs.ErrNotExist) || h.restorePointer {
		return nil
	}
	pointer, err := readPointer(h.path)
	if err == nil && !bytes.Equal(pointer, h.pointer) {
		err = errors.New("the .git file changed")
	}
	return err
}

func changedLinks(cause error) error {
	return fail(CodeReplaced, "the worktree's .git file or its Git directory in the source repository is not as it was created; nothing is deleted while that is so. Inspect both yourself, and do not delete the worktree with git worktree remove --force: that can delete files elsewhere", cause)
}
