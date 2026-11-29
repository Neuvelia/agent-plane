package claudecode

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Guard budget: the Git files the guard hashes are small in practice (config,
// hooks, info, small state files); a Git directory beyond these bounds fails
// closed rather than making every run slow.
const (
	maxGuardFiles       = 10000
	maxGuardBytes int64 = 64 << 20
)

var errGuardBudget = errors.New("guarded Git files exceed the guard budget")

// skippedDirs and skippedFiles are Git data that Git and the engine rewrite
// during normal work (objects, refs, reflogs, the index, lock files, the
// state of a commit or gc) and that never runs code or changes which files Git
// reports. They are skipped at any depth. Other linked worktrees are handled
// separately (worktreeFiles).
var (
	skippedDirs  = map[string]bool{"objects": true, "refs": true, "logs": true, "lfs": true, "rr-cache": true, "worktrees": true}
	skippedFiles = map[string]bool{"index": true, "packed-refs": true, "FETCH_HEAD": true, "ORIG_HEAD": true, "COMMIT_EDITMSG": true, "AUTO_MERGE": true, "gc.pid": true, "gc.log": true}
	// alternateFiles redirect object lookup and live under the skipped objects/.
	alternateFiles = []string{"objects/info/alternates", "objects/info/http-alternates"}
	// worktreeFiles are what another linked worktree's admin directory holds
	// that redirects Git or changes its config.
	worktreeFiles = []string{"commondir", "gitdir", "config.worktree"}
)

const worktreePrefix = "worktree:"

func worktreeKey(name, rel string) string { return worktreePrefix + name + "/" + rel }

// fingerprinter maps guarded entries to digests within the guard budget.
type fingerprinter struct {
	sums  map[string]string
	files int
	bytes int64
}

// fingerprintControl fingerprints every guarded location of the workspace
// root under keys naming its group and position.
func fingerprintControl(root string, control GitControl) (map[string]string, error) {
	f := &fingerprinter{sums: map[string]string{}}
	if err := f.entry("entry", filepath.Join(root, ".git")); err != nil {
		return nil, err
	}
	for i, dir := range control.Dirs {
		if err := f.gitDir(dir, fmt.Sprintf("dir%d:", i)); err != nil {
			return nil, err
		}
	}
	if err := f.otherWorktrees(control.Dirs[0]); err != nil {
		return nil, err
	}
	for i, hooks := range control.Hooks {
		if err := f.tree(hooks, fmt.Sprintf("hookspath%d:", i)); err != nil {
			return nil, err
		}
	}
	for i, file := range control.Files {
		if err := f.entry(fmt.Sprintf("file%d", i), file); err != nil {
			return nil, err
		}
	}
	return f.sums, nil
}

// gitDir fingerprints one Git directory: every entry not skipped, the
// alternates files and, followed through a symlink, the hooks directory.
func (f *fingerprinter) gitDir(dir, prefix string) error {
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return f.gitDirEntry(dir, prefix, path, entry)
	})
	if err != nil {
		return err
	}
	for _, rel := range alternateFiles {
		if err := f.entry(prefix+rel, filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			return err
		}
	}
	return f.tree(filepath.Join(dir, "hooks"), prefix+"hooks-resolved")
}

// gitDirEntry fingerprints one walked entry of a Git directory unless it is
// skipped data; a skipped directory is not descended into.
func (f *fingerprinter) gitDirEntry(dir, prefix, path string, entry fs.DirEntry) error {
	name := entry.Name()
	if path != dir && entry.IsDir() && skippedDirs[name] {
		return filepath.SkipDir
	}
	if skippedFiles[name] || strings.HasSuffix(name, ".lock") {
		return nil
	}
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return err
	}
	return f.entry(prefix+filepath.ToSlash(rel), path)
}

// otherWorktrees fingerprints the redirect files and config of each linked
// worktree registered in the shared Git directory, with a marker per worktree
// so verify can ignore worktrees that exist on one side only.
func (f *fingerprinter) otherWorktrees(common string) error {
	entries, err := os.ReadDir(filepath.Join(common, "worktrees"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		f.sums[worktreeKey(entry.Name(), "")] = "present"
		for _, rel := range worktreeFiles {
			if err := f.entry(worktreeKey(entry.Name(), rel), filepath.Join(common, "worktrees", entry.Name(), rel)); err != nil {
				return err
			}
		}
	}
	return nil
}

// tree adds the entry at path and, following path if it is a symlink, every
// entry below it.
func (f *fingerprinter) tree(path, key string) error {
	if err := f.entry(key, path); err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return filepath.WalkDir(resolved, func(file string, _ fs.DirEntry, err error) error {
		if err != nil || file == resolved {
			return err
		}
		rel, err := filepath.Rel(resolved, file)
		if err != nil {
			return err
		}
		return f.entry(key+"/"+filepath.ToSlash(rel), file)
	})
}

// entry records one digest of presence, mode and content. A symlink
// contributes its link text and, when it points at a regular file, that file's
// content, so editing the target of a pre-existing link is detected.
func (f *fingerprinter) entry(key, path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		f.sums[key] = "absent"
		return nil
	}
	if err != nil {
		return err
	}
	f.files++
	if f.files > maxGuardFiles {
		return errGuardBudget
	}
	digest := sha256.New()
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		err = f.symlink(digest, path)
	case info.Mode().IsRegular():
		err = f.content(digest, path, info.Size())
	}
	if err != nil {
		return err
	}
	f.sums[key] = fmt.Sprintf("%v:%x", info.Mode(), digest.Sum(nil))
	return nil
}

func (f *fingerprinter) symlink(digest interface{ Write([]byte) (int, error) }, path string) error {
	target, err := os.Readlink(path)
	if err != nil {
		return err
	}
	_, _ = digest.Write([]byte("link:" + target + "\x00"))
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		_, _ = digest.Write([]byte("no-regular-target"))
		return nil //nolint:nilerr // a dangling or non-file target is part of the fingerprint, not a failure
	}
	return f.content(digest, path, info.Size())
}

func (f *fingerprinter) content(digest interface{ Write([]byte) (int, error) }, path string, size int64) error {
	f.bytes += size
	if f.bytes > maxGuardBytes {
		return errGuardBudget
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	_, _ = digest.Write(data)
	return nil
}
