package model

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// abort undoes what this call installed and removes everything it made. What
// another writer has since changed is left alone, with its backup, and named in
// the error.
func (t *transaction) abort(cause error) error {
	failures := []error{cause}
	for i, f := range t.files {
		if err := t.settle(f, i < t.installed); err != nil {
			failures = append(failures, err)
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

// settle undoes one file and removes its temporary files. A backup goes only
// when the target is known not to hold the file this call staged.
func (t *transaction) settle(f staged, installed bool) error {
	switch {
	case installed:
		defer t.discardPresent(f.next)
		if err := t.undo(f); err != nil {
			return keptAs(f, fmt.Errorf("workspace left changed at %q: %w", f.change.path, err))
		}
	case f.unsure != nil:
		t.discardPresent(f.next)
		return keptAs(f, fmt.Errorf("workspace may be left changed at %q: %w", f.change.path, f.unsure))
	default:
		t.discard(f.next)
		t.discard(f.backup)
	}
	return nil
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

// keptAs adds the name of the backup. It does not say where that now is: its
// directory may have moved.
func keptAs(f staged, err error) error {
	if f.backup == "" {
		return err
	}
	return fmt.Errorf("%w; the original was kept as %q", err, filepath.Base(f.backup))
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
