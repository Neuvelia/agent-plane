package model

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// workspace is the resolved root directory and the files a reply may write.
type workspace struct {
	root    string
	allowed map[string]bool
}

// openWorkspace checks the caller's input. Its errors are operational: they are
// never the model's fault.
func openWorkspace(dir string, allowed []string) (workspace, error) {
	if !filepath.IsAbs(dir) {
		return workspace{}, errors.New("workspace must be an absolute path")
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return workspace{}, fmt.Errorf("resolve workspace: %w", err)
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return workspace{}, errors.Join(errors.New("workspace is not a directory"), err)
	}
	w := workspace{root: root, allowed: map[string]bool{}}
	for i, path := range allowed {
		if err := w.checkEntry(path); err != nil {
			return workspace{}, fmt.Errorf("allowed_paths[%d]: %w", i, err)
		}
		w.allowed[path] = true
	}
	return w, nil
}

// checkEntry accepts one authored path that names a file, existing or not.
func (w workspace) checkEntry(path string) error {
	if err := checkAllowedPath(path); err != nil {
		return err
	}
	if w.isDirectory(path) {
		return errors.New("names a directory, not a file")
	}
	return nil
}

// read returns the state of one file under the path and link rules of Apply,
// with its content bounded as readBounded bounds it. A reason says why the path
// may not be used; a file that does not exist is not an error.
func (w workspace) read(path string) (fileState, string, error) {
	info, reason, err := w.locate(path)
	if err != nil || reason != "" || info == nil {
		return fileState{}, reason, err
	}
	data, err := readBounded(w.abs(path))
	if err != nil {
		return fileState{}, "", fmt.Errorf("read %q: %w", path, err)
	}
	return fileState{exists: true, data: data, mode: info.Mode().Perm()}, "", nil
}

func (w workspace) abs(path string) string {
	return filepath.Join(w.root, filepath.FromSlash(path))
}

// isDirectory reports whether path names a directory, reached without following
// links: a path through a link is rejected later and nothing behind it is read.
func (w workspace) isDirectory(path string) bool {
	name := w.root
	for _, segment := range strings.Split(path, "/") {
		name = filepath.Join(name, segment)
		info, err := os.Lstat(name)
		if err != nil || info.Mode()&fs.ModeType != fs.ModeDir {
			return false
		}
	}
	return true
}

// authorize rejects blocks outside allowed_paths, then block paths that would
// collide with each other.
func (w workspace) authorize(blocks []block) *Rejection {
	for i, b := range blocks {
		if !w.allowed[b.path] {
			return &Rejection{Kind: KindOutOfScope, Reason: reasonNotAllowed, Block: i + 1, Line: b.line}
		}
	}
	return checkCollisions(blocks)
}

// checkCollisions rejects two blocks where one path is a parent directory of
// the other, or where a shared part is spelled with different case.
func checkCollisions(blocks []block) *Rejection {
	type node struct {
		spelling string
		isFile   bool
	}
	nodes := map[string]node{}
	for i, b := range blocks {
		segments := strings.Split(b.path, "/")
		for depth := range segments {
			spelling := strings.Join(segments[:depth+1], "/")
			isFile := depth == len(segments)-1
			known, ok := nodes[foldKey(spelling)]
			if ok && (known.spelling != spelling || known.isFile || isFile) {
				return &Rejection{Kind: KindFormat, Reason: reasonPathConflict, Block: i + 1, Line: b.line, Path: b.path}
			}
			nodes[foldKey(spelling)] = node{spelling, isFile}
		}
	}
	return nil
}

// locate walks path below the root without following links. It returns the
// file's info, nil when the file does not exist, or the reason the path may not
// be written.
func (w workspace) locate(path string) (fs.FileInfo, string, error) {
	dir := w.root
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		info, reason, err := lookup(dir, segment)
		if err != nil || reason != "" || info == nil {
			return nil, reason, err
		}
		last := i == len(segments)-1
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			return nil, reasonSymlink, nil
		case last && !info.Mode().IsRegular():
			return nil, reasonNotRegular, nil
		case last:
			return info, "", nil
		case info.Mode()&fs.ModeType != fs.ModeDir:
			return nil, reasonSymlink, nil
		}
		dir = filepath.Join(dir, segment)
	}
	return nil, "", nil
}

// lookup finds one directory entry by its exact name. A case-insensitive or
// name-folding file system would otherwise open another file than the one
// allowed_paths names.
func lookup(dir, name string) (fs.FileInfo, string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, "", fmt.Errorf("read workspace directory: %w", err)
	}
	exact, folded := false, false
	for _, entry := range entries {
		exact = exact || entry.Name() == name
		folded = folded || strings.EqualFold(entry.Name(), name)
	}
	info, err := os.Lstat(filepath.Join(dir, name))
	switch {
	case errors.Is(err, fs.ErrNotExist) && !folded:
		return nil, "", nil
	case errors.Is(err, fs.ErrNotExist):
		return nil, reasonNameAlias, nil
	case err != nil:
		return nil, "", fmt.Errorf("inspect workspace path: %w", err)
	case !exact:
		return nil, reasonNameAlias, nil
	}
	return info, "", nil
}

// inspect reads the state of every block's path. Every path is located before
// any content is judged, so a forbidden path wins over a bad hunk.
func (w workspace) inspect(blocks []block) ([]fileState, *Rejection, error) {
	states := make([]fileState, len(blocks))
	for i, b := range blocks {
		info, reason, err := w.locate(b.path)
		if err != nil {
			return nil, nil, err
		}
		if reason != "" {
			return nil, &Rejection{Kind: KindOutOfScope, Reason: reason, Block: i + 1, Line: b.line, Path: b.path}, nil
		}
		if info != nil {
			states[i] = fileState{exists: true, mode: info.Mode().Perm()}
		}
	}
	for i, b := range blocks {
		if !states[i].exists || b.create {
			continue
		}
		data, err := readBounded(w.abs(b.path))
		if err != nil {
			return nil, nil, fmt.Errorf("read %q: %w", b.path, err)
		}
		states[i].data = data
	}
	return states, nil, nil
}

// readBounded reads at most one byte past MaxFileBytes, enough to see excess.
func readBounded(name string) (data []byte, err error) {
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	return io.ReadAll(io.LimitReader(file, MaxFileBytes+1))
}
