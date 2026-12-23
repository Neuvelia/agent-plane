package model

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

var errChanged = errors.New("the path changed while the reply was being applied")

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
		made, err := identify(dir)
		if err != nil {
			return fmt.Errorf("the new directory %q stays: %w", dir, err)
		}
		t.dirs = append(t.dirs, madeDir{path: dir, info: made})
	}
	return nil
}

// unchanged looks at the path once more, without following links, and
// compares it with what was read before. It narrows, and does not close, the
// window for a concurrent change.
func (t *transaction) unchanged(c change) error {
	info, reason, err := t.workspace.locate(c.path)
	switch {
	case err != nil:
		return err
	case reason != "" || (info != nil) != c.before.exists:
		return errChanged
	case !c.before.exists:
		return nil
	case info.Mode().Perm() != c.before.mode:
		return errChanged
	}
	return t.holds(c.path, c.before.data)
}

// holds reports errChanged unless the file at path has exactly this content.
func (t *transaction) holds(path string, content []byte) error {
	data, err := readBounded(t.workspace.abs(path))
	if err != nil {
		return err
	}
	if !bytes.Equal(data, content) {
		return errChanged
	}
	return nil
}

func (t *transaction) install(f staged) error {
	if err := t.unchanged(f.change); err != nil {
		return err
	}
	if f.change.before.exists {
		return t.disk.rename(f.next, f.target)
	}
	return t.create(f)
}

// create installs a new file with a hard link, which cannot replace a file that
// appeared meanwhile. On a file system without links it looks again and renames.
func (t *transaction) create(f staged) error {
	err := t.disk.link(f.next, f.target)
	switch {
	case err == nil:
		t.discard(f.next)
		return nil
	case errors.Is(err, fs.ErrExist):
		return errors.Join(errChanged, err)
	}
	if err := t.unchanged(f.change); err != nil {
		return err
	}
	return t.disk.rename(f.next, f.target)
}
