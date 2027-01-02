package worktree

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const headName = "HEAD"

// knownMetadata are the entries of a worktree's Git directory that hold nothing
// Contents does not read.
var knownMetadata = []string{"COMMIT_EDITMSG", headName, "ORIG_HEAD", "commondir", "gitdir", "index", "index.lock", "locked", "logs", "refs"}

// Contents is what an adopted worktree holds, compared with a commit.
type Contents struct {
	// Empty is an empty directory that Git does not know.
	Empty bool
	// Unfamiliar lists entries of the Git directory that are not known.
	Unfamiliar []string
	// Changed says that files were added, modified or ignored by the ignore
	// rules, that there is a FIFO, socket or device, or that the index holds
	// neither the base nor the compared commit.
	Changed bool
	// Deleted says that files of the commit are missing, and Partial that an
	// interrupted add or removal explains that.
	Deleted, Partial bool
	// Commits are the commits the worktree's HEAD, its reflog and its own refs
	// name.
	Commits []string
}

// Contents reads what the worktree holds compared with commit. It writes
// nothing into the worktree, its Git directory or the repository: the
// comparison uses a private index and object directory.
func (m *Manager) Contents(ctx context.Context, h *Handle, commit string) (Contents, error) {
	if err := m.requireLive(h); err != nil {
		return Contents{}, err
	}
	if h.empty {
		return Contents{Empty: true}, nil
	}
	if err := m.refuseMounts(h); err != nil {
		return Contents{}, err
	}
	if !shaPattern.MatchString(commit) {
		return Contents{}, fail(CodeInvalidInput, "not a full commit id", nil)
	}
	// Before anything reads the files with Git, which leaves some of them out.
	special := false
	if !h.missing {
		var err error
		if special, err = walkTree(h.path); err != nil {
			return Contents{}, err
		}
	}
	r, err := newReading(ctx, h)
	if err != nil {
		return Contents{}, err
	}
	defer r.close()
	c, err := r.contents(commit)
	c.Changed = c.Changed || special
	return c, err
}

// reading is one inspection of a worktree through a private index.
type reading struct {
	ctx     context.Context
	h       *Handle
	scratch string
}

func newReading(ctx context.Context, h *Handle) (*reading, error) {
	scratch, err := os.MkdirTemp("", "tarmind-index-")
	if err != nil {
		return nil, fail(CodeSnapshot, "cannot create a directory to inspect the worktree", err)
	}
	return &reading{ctx: h.src.context(ctx), h: h, scratch: scratch}, nil
}

func (r *reading) close() { _ = os.RemoveAll(r.scratch) } // holds only copies

// git runs Git on the worktree with the given index, naming both directories, so
// that it works without the .git file too.
func (r *reading) git(index string, args ...string) ([]byte, error) {
	objects := filepath.Join(r.scratch, "objects")
	options := inspectionOptions().WithIndexFile(index).WithObjectDirectory(objects)
	options.Timeout = mutateTimeout
	all := append([]string{"--git-dir=" + r.h.metadata, "--work-tree=" + r.h.path}, args...)
	dir := r.h.path
	if r.h.missing {
		dir = r.h.metadata
	}
	res, err := inspect(r.ctx, dir, options, all...)
	if err != nil {
		return res.Stdout, fail(CodeSnapshot, "git could not inspect the worktree", err)
	}
	return res.Stdout, nil
}

// prepare creates the private object directory, which reads the repository's
// objects as alternates.
func (r *reading) prepare() error {
	common, err := CommonDir(r.ctx, r.h.src.Root)
	if err != nil {
		return err
	}
	shared := filepath.Join(common, "objects")
	if strings.ContainsAny(shared, "\n\r") {
		return fail(CodeSnapshot, "the path of the repository's object directory holds a line break", nil)
	}
	info := filepath.Join(r.scratch, "objects", "info")
	if err := os.MkdirAll(info, 0o700); err != nil {
		return fail(CodeSnapshot, "cannot create a directory to inspect the worktree", err)
	}
	if err := os.WriteFile(filepath.Join(info, "alternates"), []byte(shared+"\n"), 0o600); err != nil {
		return fail(CodeSnapshot, "cannot prepare a directory to inspect the worktree", err)
	}
	return nil
}

func (r *reading) contents(commit string) (Contents, error) {
	var c Contents
	var err error
	if c.Unfamiliar, err = unfamiliar(r.h.metadata); err != nil || len(c.Unfamiliar) > 0 {
		return c, err
	}
	// Staging runs a clean filter, so a configured one refuses the inspection.
	if err := rejectConfigured(r.ctx, r.h.src.Root, filterDrivers, "--git-dir="+r.h.metadata); err != nil {
		return c, err
	}
	if err := r.prepare(); err != nil {
		return c, err
	}
	if err := r.files(&c, commit); err != nil {
		return c, err
	}
	if err := r.index(&c, commit); err != nil {
		return c, err
	}
	c.Commits, err = r.commits()
	return c, err
}

func unfamiliar(metadata string) ([]string, error) {
	entries, err := os.ReadDir(metadata)
	if err != nil {
		return nil, fail(CodeSnapshot, "cannot read the Git directory of the worktree", err)
	}
	var found []string
	for _, e := range entries {
		if !slices.Contains(knownMetadata, e.Name()) {
			found = append(found, e.Name())
		}
	}
	return found, nil
}

// files stages the worktree on top of commit and reports what differs, and what
// the ignore rules leave out.
func (r *reading) files(c *Contents, commit string) error {
	if r.h.missing {
		c.Deleted = true // index says that a removal explains it
		return nil
	}
	index := filepath.Join(r.scratch, "files")
	if _, err := r.git(index, "read-tree", commit); err != nil {
		return err
	}
	if _, err := r.git(index, "add", "--all"); err != nil {
		return err
	}
	staged, err := r.git(index, "ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	if hasGitlink(staged) {
		return fail(CodeNestedRepo, "the worktree contains a nested Git repository", nil)
	}
	changed, err := r.git(index, "diff-index", "--cached", "--no-renames", "--name-status", "-z", commit, "--")
	if err != nil {
		return err
	}
	// The fields alternate: status, path.
	fields := nulList(changed)
	for i := 0; i < len(fields); i += 2 {
		if fields[i] == "D" {
			c.Deleted = true
		} else {
			c.Changed = true
		}
	}
	ignored, err := r.git(index, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	c.Changed = c.Changed || len(ignored) > 0
	return err
}

// index compares the worktree's own index, on a copy, with commit and the base:
// a unit stages its files, so either one is what the run left there.
func (r *reading) index(c *Contents, commit string) error {
	original := filepath.Join(r.h.metadata, "index")
	if _, err := os.Lstat(original); errors.Is(err, fs.ErrNotExist) {
		c.Partial = true
		return nil
	}
	c.Partial = r.h.initializing || r.h.restorePointer
	index := filepath.Join(r.scratch, "own")
	if err := copyIndex(original, index); err != nil {
		return fail(CodeSnapshot, "cannot read the index of the worktree", err)
	}
	for _, against := range []string{commit, r.h.src.BaseSHA} {
		differs, err := r.git(index, "diff-index", "--cached", "--no-renames", "--name-only", "-z", against, "--")
		if err != nil || len(differs) == 0 {
			return err
		}
	}
	c.Changed = c.Changed || !c.Partial
	return nil
}

// commits lists what the worktree's HEAD, its earlier values and its own refs
// name.
func (r *reading) commits() ([]string, error) {
	index := filepath.Join(r.scratch, "files")
	var found []string
	for _, args := range [][]string{
		{"rev-parse", "--verify", headName},
		{"rev-list", "--walk-reflogs", headName, "--"},
		{"for-each-ref", "--format=%(objectname)", "refs/worktree", "refs/bisect", "refs/rewritten"},
	} {
		out, err := r.git(index, args...)
		if err != nil {
			return nil, err
		}
		found = append(found, strings.Fields(string(out))...)
	}
	if original, err := readSmall(filepath.Join(r.h.metadata, "ORIG_HEAD")); err == nil {
		found = append(found, strings.Fields(string(original))...)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fail(CodeSnapshot, "cannot read the Git directory of the worktree", err)
	}
	slices.Sort(found)
	return slices.Compact(found), nil
}
