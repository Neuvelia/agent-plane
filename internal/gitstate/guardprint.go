package gitstate

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Neuvelia/tarmind/internal/canonpath"
)

// Guard budget: the Git files the guard hashes are small in practice (config,
// hooks, info, small state files); a Git directory beyond these bounds fails
// closed rather than making every run slow.
const (
	maxGuardFiles       = 10000
	maxGuardBytes int64 = 64 << 20
)

var errGuardBudget = errors.New("guarded Git files exceed the guard budget")

// What the guard skips. Every entry is Git data that ordinary Git commands,
// IDEs or the engine rewrite during normal work and that neither names code
// Git runs nor hides a file from the evidence. The main worktree's state in a
// linked run (mainWorktreeState, mainStateDirs) is skipped because the user
// keeps working there; its todo lists, which can, stay guarded. Add to these
// lists only on that basis.
var (
	// dataDirs are skipped directly under a Git directory (the workspace's, or
	// a submodule's under modules/): objects, refs, reflogs, LFS content, the
	// rerere cache and other worktrees (handled by otherWorktrees).
	dataDirs = map[string]bool{"objects": true, "refs": true, "logs": true, "lfs": true, "rr-cache": true, "worktrees": true}
	// transientFiles are skipped at any depth: index data and the state files
	// of a commit, merge, cherry-pick, revert, fetch or gc.
	transientFiles = map[string]bool{
		"index": true, "packed-refs": true, "shallow": true, "FETCH_HEAD": true, "ORIG_HEAD": true,
		"COMMIT_EDITMSG": true, "AUTO_MERGE": true, "MERGE_HEAD": true, "MERGE_MSG": true, "MERGE_MODE": true,
		"MERGE_RR": true, "REBASE_HEAD": true, "CHERRY_PICK_HEAD": true, "REVERT_HEAD": true, "SQUASH_MSG": true,
		"gc.pid": true, "gc.log": true,
	}
	// transientPrefixes are skipped at any depth: split-index files, index
	// stashes, lock files and file-monitor cookies and sockets.
	transientPrefixes = []string{"sharedindex.", "index.stash.", ".watchman-cookie-", "fsmonitor--daemon"}
	// mainWorktreeState is the main worktree's own state, kept in the shared Git
	// directory. When the workspace is a linked worktree it belongs to the
	// user's main checkout, which they may keep using (a branch switch, a
	// rebase, a bisect), and it is skipped there; the linked worktree's own
	// state is its own Git directory, which is guarded in full.
	// `config.worktree` is not skipped: it is config, so it can name a hook or
	// a program (ADR-0051 §4).
	mainWorktreeState = map[string]bool{"HEAD": true, "info/sparse-checkout": true}
	// mainStateDirs hold the main worktree's rebase, am, cherry-pick or revert
	// in progress. Their state comes and goes with the user's work and is
	// skipped, except mainStateTodos.
	mainStateDirs = map[string]bool{"rebase-merge": true, "rebase-apply": true, "sequencer": true}
	// mainStateTodos are the todo lists in mainStateDirs: an `exec` line runs a
	// command at the user's next `--continue`, so they stay guarded.
	// rebase-apply holds patches and options only; its backend takes no `exec`.
	mainStateTodos = map[string]bool{"rebase-merge/git-rebase-todo": true, "sequencer/todo": true}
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
func fingerprintControl(root string, control ControlPaths) (map[string]string, error) {
	f := &fingerprinter{sums: map[string]string{}}
	if err := f.entry("entry", filepath.Join(root, ".git")); err != nil {
		return nil, err
	}
	linked := len(control.Dirs) > 1
	for i, dir := range control.Dirs {
		walk := gitDirWalk{f: f, dir: dir, prefix: fmt.Sprintf("dir%d:", i), skipMainState: linked && i == 0}
		if err := walk.run(); err != nil {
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

// gitDirWalk fingerprints one Git directory: every entry not skipped,
// following symlinked directories, plus the alternates files.
type gitDirWalk struct {
	f             *fingerprinter
	dir, prefix   string
	skipMainState bool
}

func (w gitDirWalk) run() error {
	if err := filepath.WalkDir(w.dir, w.visit); err != nil {
		return err
	}
	for _, rel := range alternateFiles {
		if err := w.f.entry(w.prefix+rel, filepath.Join(w.dir, filepath.FromSlash(rel))); err != nil {
			return err
		}
	}
	return nil
}

func (w gitDirWalk) visit(path string, entry fs.DirEntry, err error) error {
	if err != nil {
		return vanished(path != w.dir, entry, err)
	}
	if path == w.dir {
		return nil
	}
	rel, err := filepath.Rel(w.dir, path)
	if err != nil {
		return err
	}
	rel = filepath.ToSlash(rel)
	if w.skipMainState && mainStateDirs[rel] && entry.IsDir() {
		return nil // descend unrecorded: only the todo lists below are guarded
	}
	if w.skipped(path, rel, entry.Name()) {
		return skipEntry(entry)
	}
	if err := w.f.entry(w.prefix+rel, path); err != nil {
		return err
	}
	if canonpath.IsLink(entry.Type()) {
		return w.f.walkResolved(path, w.prefix+rel)
	}
	return nil
}

func (w gitDirWalk) skipped(path, rel, name string) bool {
	if transientName(name) {
		return true
	}
	if dataDirs[name] && isGitDir(filepath.Dir(path)) {
		return true
	}
	return w.skipMainState && mainStateSkipped(rel)
}

// mainStateSkipped reports whether rel is main worktree state a linked run
// skips: HEAD, the sparse-checkout file, bisect state, and everything in a
// rebase, am or sequencer directory except its todo list.
func mainStateSkipped(rel string) bool {
	if mainWorktreeState[rel] || strings.HasPrefix(rel, "BISECT_") {
		return true
	}
	top, _, nested := strings.Cut(rel, "/")
	return nested && mainStateDirs[top] && !mainStateTodos[rel]
}

func transientName(name string) bool {
	if transientFiles[name] || strings.HasSuffix(name, ".lock") {
		return true
	}
	for _, prefix := range transientPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// isGitDir reports whether dir is a Git directory (it holds a HEAD file), so
// data directories are skipped only at the top of the workspace's or a
// submodule's Git directory, not wherever a directory has that name.
func isGitDir(dir string) bool {
	info, err := os.Lstat(filepath.Join(dir, "HEAD"))
	return err == nil && info.Mode().IsRegular()
}

func skipEntry(entry fs.DirEntry) error {
	if entry.IsDir() {
		return filepath.SkipDir
	}
	return nil
}

// vanished tolerates an entry that disappeared while it was being walked (a
// lock, a cookie, a rebase directory finishing): the other fingerprint then
// decides whether its absence is a change. A missing walk root is an error.
func vanished(belowRoot bool, entry fs.DirEntry, err error) error {
	if !belowRoot || !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if entry != nil && entry.IsDir() {
		return filepath.SkipDir
	}
	return nil
}

// otherWorktrees fingerprints the redirect files and config of each linked
// worktree registered in the shared Git directory, with a marker per worktree
// so verify can ignore worktrees that are being added or removed.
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

// tree adds the entry at path and everything below it, following symlinks.
func (f *fingerprinter) tree(path, key string) error {
	if err := f.entry(key, path); err != nil {
		return err
	}
	return f.walkResolved(path, key)
}

// walkResolved adds every entry below path when path is, or links to, a
// directory, following symlinked directories inside it too. A symlink loop
// exhausts the guard budget and fails closed.
func (f *fingerprinter) walkResolved(path, key string) error {
	resolved, err := canonpath.Resolve(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info, err := os.Stat(resolved); err != nil || !info.IsDir() {
		return nil //nolint:nilerr // only a directory has entries below it; a vanished one has none
	}
	return filepath.WalkDir(resolved, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return vanished(file != resolved, entry, err)
		}
		if file == resolved {
			return nil
		}
		rel, err := filepath.Rel(resolved, file)
		if err != nil {
			return err
		}
		sub := key + "/" + filepath.ToSlash(rel)
		if err := f.entry(sub, file); err != nil {
			return err
		}
		if canonpath.IsLink(entry.Type()) {
			return f.walkResolved(file, sub)
		}
		return nil
	})
}

// entry records one digest of presence, mode and content. A symlink
// contributes its link text and, when it points at a regular file, that file's
// content, so editing the target of a pre-existing link is detected. An entry
// that disappears while it is read is recorded as absent.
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
	case canonpath.IsLink(info.Mode()):
		err = f.symlink(digest, path)
	case info.Mode().IsRegular():
		err = f.content(digest, path, info.Size())
	}
	if errors.Is(err, fs.ErrNotExist) {
		f.sums[key] = "absent"
		return nil
	}
	if err != nil {
		return err
	}
	f.sums[key] = fmt.Sprintf("%v:%x", info.Mode(), digest.Sum(nil))
	return nil
}

func (f *fingerprinter) symlink(digest hash.Hash, path string) error {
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

func (f *fingerprinter) content(digest hash.Hash, path string, size int64) error {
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
