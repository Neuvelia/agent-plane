package model

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	tempPattern             = ".agentplane-edit-*.tmp"
	newDirMode  fs.FileMode = 0o755
	// defaultMode stages a new file with 0666 less the process umask, so that
	// no file gets wider permissions than the user's own tools would give it.
	// It is not a permission value.
	defaultMode = fs.ModeIrregular
)

// disk holds the write steps, so that tests can fail any of them.
type disk struct {
	mkdir  func(string) error
	stage  func(dir string, data []byte, mode fs.FileMode) (string, error)
	rename func(from, to string) error
}

func osDisk() disk {
	return disk{
		mkdir:  func(dir string) error { return os.Mkdir(dir, newDirMode) },
		stage:  stageFile,
		rename: os.Rename,
	}
}

// stageFile writes data to a new temporary file in dir and syncs it.
func stageFile(dir string, data []byte, mode fs.FileMode) (name string, err error) {
	file, err := createStage(dir, mode)
	if err != nil {
		return "", err
	}
	defer func() {
		err = errors.Join(err, file.Close())
		if err != nil {
			_ = os.Remove(file.Name()) // best effort; err already reports the failure
			name = ""
		}
	}()
	if _, err := file.Write(data); err != nil {
		return "", err
	}
	if mode != defaultMode {
		// By name: Go 1.23 cannot chmod an open file on Windows.
		if err := os.Chmod(file.Name(), mode); err != nil {
			return "", err
		}
	}
	return file.Name(), file.Sync()
}

// createStage opens a new, empty temporary file in dir.
func createStage(dir string, mode fs.FileMode) (*os.File, error) {
	file, err := os.CreateTemp(dir, tempPattern)
	if err != nil || mode != defaultMode {
		return file, err
	}
	// CreateTemp always asks for 0600: take only its unused name.
	if err := errors.Join(file.Close(), os.Remove(file.Name())); err != nil {
		return nil, err
	}
	return os.OpenFile(file.Name(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
}

// staged is one file on its way: next replaces target, backup restores it.
type staged struct {
	path, target, next, backup string
}

// transaction writes all changes or restores the tree. Every file and every
// backup is staged before the first rename, so restoring needs only renames.
type transaction struct {
	disk      disk
	workspace workspace
	dirs      []string // created by this transaction
	files     []staged
	installed int
}

func (t *transaction) apply(changes []change) error {
	for _, c := range changes {
		if err := t.prepare(c); err != nil {
			return t.abort(fmt.Errorf("prepare %q: %w", c.path, err))
		}
	}
	for _, f := range t.files {
		if err := t.install(f); err != nil {
			return t.abort(fmt.Errorf("replace %q: %w", f.path, err))
		}
		t.installed++
	}
	for _, f := range t.files {
		remove(f.backup)
	}
	return nil
}

func (t *transaction) prepare(c change) error {
	target := t.workspace.abs(c.path)
	if err := t.makeParents(c.path); err != nil {
		return err
	}
	mode := defaultMode
	if c.before.exists {
		mode = c.before.mode
	}
	next, err := t.disk.stage(filepath.Dir(target), c.after, mode)
	if err != nil {
		return err
	}
	t.files = append(t.files, staged{path: c.path, target: target, next: next})
	if !c.before.exists {
		return nil
	}
	backup, err := t.disk.stage(filepath.Dir(target), c.before.data, mode)
	t.files[len(t.files)-1].backup = backup
	return err
}

func (t *transaction) makeParents(path string) error {
	segments := strings.Split(path, "/")
	for depth := 1; depth < len(segments); depth++ {
		dir := t.workspace.abs(strings.Join(segments[:depth], "/"))
		info, err := os.Lstat(dir)
		switch {
		case err == nil && info.Mode()&fs.ModeType == fs.ModeDir:
			continue
		case err == nil:
			return errors.New("a parent is no longer a directory")
		case !errors.Is(err, fs.ErrNotExist):
			return err
		}
		if err := t.disk.mkdir(dir); err != nil {
			return err
		}
		t.dirs = append(t.dirs, dir)
	}
	return nil
}

// install looks at the path once more before the rename. This narrows, and does
// not close, the window for a concurrent change.
func (t *transaction) install(f staged) error {
	info, reason, err := t.workspace.locate(f.path)
	switch {
	case err != nil:
		return err
	case reason != "" || (info != nil) != (f.backup != ""):
		return errors.New("the path changed while the reply was being applied")
	}
	return t.disk.rename(f.next, f.target)
}

// abort restores installed files and removes everything the transaction made.
// A backup whose restore fails is left on disk and named in the error.
func (t *transaction) abort(cause error) error {
	failures := []error{cause}
	for i, f := range t.files {
		if i >= t.installed {
			remove(f.next)
			remove(f.backup)
			continue
		}
		if err := t.restore(f); err != nil {
			failures = append(failures, fmt.Errorf("workspace left changed, restore %q: %w", f.path, err))
		}
	}
	for _, dir := range slices.Backward(t.dirs) {
		remove(dir)
	}
	return errors.Join(failures...)
}

func (t *transaction) restore(f staged) error {
	if f.backup == "" {
		return os.Remove(f.target)
	}
	return t.disk.rename(f.backup, f.target)
}

// remove deletes a leftover of the transaction, if there is one. It is best
// effort: the outcome of the transaction is already decided.
func remove(name string) {
	if name != "" {
		_ = os.Remove(name)
	}
}
