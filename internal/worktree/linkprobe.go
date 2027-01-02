package worktree

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Neuvelia/tarmind/internal/canonpath"
	"github.com/Neuvelia/tarmind/internal/privatedir"
)

// OpenManager completes read-only source preflight (ADR-0082 §5). Multiple
// sources may share one manager, even if only a later source needs links.
func (s Source) OpenManager(root string, current *Manager) (*Manager, error) {
	if !s.needsLinkProbe {
		if current != nil {
			return current, nil
		}
		return NewManager(root)
	}
	if current == nil {
		return newManager(root, probeLink)
	}
	// An earlier source may have opened this manager before the directory
	// or its permissions changed. Never recreate a missing cached root.
	if redirected(current.root) {
		return nil, fail(CodeWorktreeRoot, "the worktree root was redirected", nil)
	}
	info, err := os.Lstat(current.root)
	if err != nil {
		return nil, fail(CodeWorktreeRoot, "cannot inspect the worktree root", err)
	}
	if err := verifyRoot(current.root, info); err != nil {
		return nil, err
	}
	if err := probeLink(current.root); err != nil {
		return nil, linkProbeError(err)
	}
	return current, nil
}

func linkProbeError(err error) error {
	return fail(CodeSymlinksUnsupported, "cannot create and remove a symbolic link under the worktree root; check link privileges and the root or disable isolation", err)
}

func probeLink(root string) error {
	path := filepath.Join(root, rand.Text())
	if err := os.Symlink("target", path); err != nil {
		return err
	}
	return os.Remove(path)
}

// Remember only successful directory creations. Another process can create
// a missing component between preflight and setup.
type rootSetup []createdDirectory

type createdDirectory struct {
	path string
	info os.FileInfo
}

func (s *rootSetup) createPrivate(path string) error { return s.create(path, privatedir.Mkdir) }

func (s *rootSetup) create(path string, mkdir func(string) error) error {
	err := mkdir(path)
	if errors.Is(err, fs.ErrNotExist) && filepath.Dir(path) != path {
		if err := s.create(filepath.Dir(path), makeParent); err != nil {
			return err
		}
		err = mkdir(path)
	}
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// Windows Lstat may defer fetching the file ID until SameFile. Pin
	// the identity at creation using a handle instead of a deferred path.
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	info, err := directory.Stat()
	err = errors.Join(err, directory.Close())
	if err != nil {
		return err
	}
	if !info.IsDir() || canonpath.IsLink(info.Mode()) {
		return errors.New("created directory was replaced")
	}
	*s = append(*s, createdDirectory{path, info})
	return nil
}

func makeParent(path string) error { return os.Mkdir(path, 0o700) }

func (s rootSetup) rollback() error {
	for i := len(s) - 1; i >= 0; i-- {
		dir := s[i]
		info, err := os.Lstat(dir.path)
		if err != nil {
			return err
		}
		if canonpath.IsLink(info.Mode()) || !os.SameFile(info, dir.info) {
			return errors.New("created directory was replaced")
		}
		if err := os.Remove(dir.path); err != nil {
			return err
		}
	}
	return nil
}
