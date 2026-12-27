package model

import (
	"errors"
	"io"
	"io/fs"
	"os"
)

// readLocated reads the file that locate found at path, and no other: a path
// swapped for a link or another file since that look is errChanged. The path is
// located once more after the open, which also refuses a parent directory that
// was swapped for a link while it was first walked. A process that swaps a
// parent and puts it back between these steps is not detected.
func (w workspace) readLocated(path string, seen fs.FileInfo) (data []byte, err error) {
	if w.looked != nil {
		w.looked(path)
	}
	file, opened, err := openSame(w.abs(path), seen)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	again, reason, err := w.locate(path)
	switch {
	case err != nil:
		return nil, err
	case reason != "" || again == nil || !os.SameFile(again, opened):
		return nil, errChanged
	}
	return readLimited(file)
}

// readBounded reads at most one byte past MaxFileBytes, enough to see excess,
// from the regular file that is at name without following a link.
func readBounded(name string) (data []byte, err error) {
	seen, err := lstatPinned(name)
	if err != nil {
		return nil, err
	}
	file, _, err := openSame(name, seen)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	return readLimited(file)
}

func readLimited(file *os.File) ([]byte, error) {
	return io.ReadAll(io.LimitReader(file, MaxFileBytes+1))
}

// lstatPinned is os.Lstat with the file's identity fixed now. On Windows Lstat
// leaves it to be read from the path at the first comparison, which would then
// describe whatever is there by that time.
func lstatPinned(name string) (fs.FileInfo, error) {
	info, err := os.Lstat(name)
	if err == nil {
		os.SameFile(info, info)
	}
	return info, err
}

// openSame opens name and keeps the handle only if it is the regular file seen
// describes. The open does not block on a named pipe or device put there since.
func openSame(name string, seen fs.FileInfo) (*os.File, fs.FileInfo, error) {
	file, err := os.OpenFile(name, os.O_RDONLY|openNonBlocking, 0)
	if err != nil {
		return nil, nil, err
	}
	opened, err := file.Stat()
	if err == nil && (!opened.Mode().IsRegular() || !os.SameFile(seen, opened)) {
		err = errChanged
	}
	if err != nil {
		return nil, nil, errors.Join(err, file.Close())
	}
	return file, opened, nil
}
