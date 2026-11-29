package claudecode

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
)

// guardedFiles are the Git control files that Git snapshots exclude but that
// change what Git reports or runs: `config` and `config.worktree` (including
// `core.hooksPath` and `core.excludesFile`), `info/exclude` (which can hide a new
// file from the untracked listing) and `info/attributes`. Every file under
// `hooks/` is guarded too. The index is not guarded: Git and the CLI may refresh
// its stat cache legitimately.
var guardedFiles = []string{"config", "config.worktree", "info/exclude", "info/attributes"}

// gitGuard fingerprints the Git control locations the workspace uses: the
// guarded files and hooks of every Git directory, every hooks directory named by
// core.hooksPath and every other file the local config names. A file tool that
// writes there is invisible to the changed-file evidence (an ignored
// `.husky/_` hooks directory, for example), so any difference between the
// fingerprints taken before and after the run fails closed.
type gitGuard struct {
	control GitControl
	before  map[string]string
}

// newGitGuard resolves the control locations through the Workspaces port and
// records the baseline fingerprints.
func (a Adapter) newGitGuard(ctx context.Context, root string) (*gitGuard, error) {
	control, err := a.Workspaces.GitControl(ctx, root)
	if err != nil || len(control.Dirs) == 0 || !allAbsolute(control.Dirs, control.Hooks, control.Files) {
		return nil, fail("git", "cannot resolve the Git directory (Git 2.5 or later is required)", err)
	}
	before, err := fingerprintAll(control)
	if err != nil {
		return nil, fail("git", "cannot fingerprint Git control files", err)
	}
	return &gitGuard{control: control, before: before}, nil
}

// verify fails with claude_git when any guarded file was added, changed,
// removed or had its mode changed. The message names no path.
func (g *gitGuard) verify() error {
	after, err := fingerprintAll(g.control)
	if err != nil {
		return fail("git", "cannot fingerprint Git control files after execution", err)
	}
	if !maps.Equal(g.before, after) {
		return fail("git", "Git configuration, exclude rules, hooks or attributes changed during execution; output rejected", nil)
	}
	return nil
}

func allAbsolute(groups ...[]string) bool {
	for _, paths := range groups {
		for _, path := range paths {
			if !filepath.IsAbs(path) {
				return false
			}
		}
	}
	return true
}

// fingerprintAll fingerprints every location under a key naming its group and
// position, so the same relative file in two places stays distinct.
func fingerprintAll(control GitControl) (map[string]string, error) {
	sums := map[string]string{}
	for i, dir := range control.Dirs {
		if err := fingerprintGitDir(dir, fmt.Sprintf("dir%d:", i), sums); err != nil {
			return nil, err
		}
	}
	for i, hooks := range control.Hooks {
		if err := fingerprintTree(hooks, fmt.Sprintf("hookspath%d:", i), sums); err != nil {
			return nil, err
		}
	}
	for i, file := range control.Files {
		sum, err := fileSum(file)
		if err != nil {
			return nil, err
		}
		sums[fmt.Sprintf("file%d", i)] = sum
	}
	return sums, nil
}

// fingerprintGitDir adds each guarded file of one Git directory and its hooks.
func fingerprintGitDir(dir, prefix string, sums map[string]string) error {
	for _, rel := range guardedFiles {
		sum, err := fileSum(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			return err
		}
		sums[prefix+rel] = sum
	}
	return fingerprintTree(filepath.Join(dir, "hooks"), prefix+"hooks", sums)
}

// fingerprintTree adds the entry at path itself (absent, a link's text or a
// directory's mode) and every file below it. A symlinked directory is followed,
// so the files it points at are guarded too.
func fingerprintTree(path, key string, sums map[string]string) error {
	sum, err := fileSum(path)
	if err != nil {
		return err
	}
	sums[key] = sum
	resolved, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return filepath.WalkDir(resolved, func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		rel, err := filepath.Rel(resolved, file)
		if err != nil {
			return err
		}
		sum, err := fileSum(file)
		sums[key+"/"+filepath.ToSlash(rel)] = sum
		return err
	})
}

// fileSum digests presence, mode and content; a symlink contributes its target
// text and never its destination.
func fileSum(path string) (string, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "absent", nil
	}
	if err != nil {
		return "", err
	}
	var content []byte
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		target, linkErr := os.Readlink(path)
		content, err = []byte(target), linkErr
	case info.Mode().IsRegular():
		content, err = os.ReadFile(path)
	}
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%v:%x", info.Mode(), sha256.Sum256(content)), nil
}
