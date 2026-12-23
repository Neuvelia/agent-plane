package model

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
)

// abort undoes what this call installed and removes everything it made. What
// another writer has since changed is left alone, with its backup, and named in
// the error.
func (t *transaction) abort(cause error) error {
	failures := []error{cause}
	for i, f := range t.files {
		if i >= t.installed {
			t.discard(f.next)
			t.discard(f.backup)
			continue
		}
		if err := t.undo(f); err != nil {
			failures = append(failures, leftChanged(f, err))
		}
	}
	for _, dir := range slices.Backward(t.dirs) {
		t.removeDir(dir)
	}
	for _, l := range t.leftovers {
		failures = append(failures, fmt.Errorf("could not remove %q: %w", l.path, l.err))
	}
	return errors.Join(failures...)
}

// undo restores or removes one installed file, only while the path still leads,
// without links, to the file and content this call put there.
func (t *transaction) undo(f staged) error {
	info, reason, err := t.workspace.locate(f.change.path)
	switch {
	case err != nil:
		return err
	case reason != "" || info == nil || !os.SameFile(info, f.own):
		return errChanged
	}
	if err := t.holds(f.change.path, f.change.after); err != nil {
		return err
	}
	if !f.change.before.exists {
		return t.disk.remove(f.target)
	}
	return t.disk.rename(f.backup, f.target)
}

func leftChanged(f staged, err error) error {
	err = fmt.Errorf("workspace left changed at %q: %w", f.change.path, err)
	if f.backup != "" {
		err = fmt.Errorf("%w; the original stays in %q beside it", err, f.backup)
	}
	return err
}

func (t *transaction) removeDir(dir madeDir) {
	info, err := os.Lstat(dir.path)
	switch {
	case err != nil:
		t.note(dir.path, err)
	case info.Mode()&fs.ModeType != fs.ModeDir || !os.SameFile(info, dir.info):
		t.note(dir.path, errChanged)
	default:
		if err := t.disk.remove(dir.path); err != nil {
			t.note(dir.path, err)
		}
	}
}
