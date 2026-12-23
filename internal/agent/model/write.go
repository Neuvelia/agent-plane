package model

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	tempPattern              = ".agentplane-edit-*.tmp"
	backupSuffix             = ".bak.tmp"
	newDirMode   fs.FileMode = 0o755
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
	link   func(from, to string) error // never replaces an existing "to"
	remove func(string) error
}

func osDisk() disk {
	return disk{
		mkdir:  func(dir string) error { return os.Mkdir(dir, newDirMode) },
		stage:  stageFile,
		rename: os.Rename,
		link:   os.Link,
		remove: os.Remove,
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
			err = errors.Join(err, os.Remove(file.Name()))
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

// identify returns the file info of name with its identity already loaded, so
// that os.SameFile still works after a rename (Windows loads it lazily).
func identify(name string) (fs.FileInfo, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, info) {
		return nil, fmt.Errorf("cannot read the identity of %q", name)
	}
	return info, nil
}

// staged is one file on its way: next becomes the target, backup restores it.
type staged struct {
	change       change
	target       string
	next, backup string
	own          fs.FileInfo // identity of the file this call installs
}

type madeDir struct {
	path string
	info fs.FileInfo
}

// leftover is a temporary file or directory that could not be removed.
type leftover struct {
	path string // workspace-relative
	err  error
}

// transaction writes all changes or restores what it wrote. Every file and
// every backup is staged before the first install, so restoring needs no space.
type transaction struct {
	disk      disk
	workspace workspace
	dirs      []madeDir // created by this transaction
	files     []staged
	installed int
	leftovers []leftover
}

func (t *transaction) apply(changes []change) error {
	for _, c := range changes {
		if err := t.prepare(c); err != nil {
			return t.abort(fmt.Errorf("prepare %q: %w", c.path, err))
		}
	}
	for _, f := range t.files {
		if err := t.install(f); err != nil {
			return t.abort(fmt.Errorf("replace %q: %w", f.change.path, err))
		}
		t.installed++
	}
	for _, f := range t.files {
		t.discard(f.backup)
	}
	return nil
}

func (t *transaction) prepare(c change) error {
	if err := t.makeParents(c.path); err != nil {
		return err
	}
	f := staged{change: c, target: t.workspace.abs(c.path)}
	mode := defaultMode
	if c.before.exists {
		mode = c.before.mode
	}
	var err error
	if f.next, err = t.disk.stage(filepath.Dir(f.target), c.after, mode); err != nil {
		return err
	}
	f.own, err = identify(f.next)
	if err == nil && c.before.exists {
		f.backup, err = t.backup(f)
	}
	t.files = append(t.files, f) // also on error, so that abort removes next
	return err
}

// backup keeps the original file itself by a hard link, so that a rollback
// brings it back whole. Where the link fails, it keeps a copy of the content and
// permission bits.
func (t *transaction) backup(f staged) (string, error) {
	name := f.next + backupSuffix
	if t.disk.link(f.target, name) == nil {
		return name, nil
	}
	return t.disk.stage(filepath.Dir(f.target), f.change.before.data, f.change.before.mode)
}

// discard removes a temporary file, if there is one, and records a failure.
func (t *transaction) discard(name string) {
	if name == "" {
		return
	}
	if err := t.disk.remove(name); err != nil {
		t.note(name, err)
	}
}

func (t *transaction) note(name string, err error) {
	rel, relErr := filepath.Rel(t.workspace.root, name)
	if relErr != nil {
		rel = name
	}
	t.leftovers = append(t.leftovers, leftover{path: filepath.ToSlash(rel), err: err})
}
