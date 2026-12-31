package gitstate

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
)

// UncommittedFiles are the files of a work tree that the compared commit does
// not hold as they are, sorted and relative to Root, and what of it the files
// alone do not show. Ignored files are listed apart.
type UncommittedFiles struct {
	Root           string
	Paths, Ignored []string
	// Unlisted reports that Git warned while it listed the files, as it does
	// for a folder it cannot open: the lists may miss files.
	Unlisted bool
	// Moved reports that HEAD is not the compared commit.
	Moved bool
	// Staged counts the paths whose indexed content is neither that of the
	// compared commit nor that of the file.
	Staged int
}

// Uncommitted lists every file of the work tree rooted at workspace that
// differs from the commit since, in the index or in the work tree, and every
// untracked one; an empty since compares with HEAD. A file that cannot be
// compared is listed, and so is a repository below the work tree, for the
// reader to refuse. It runs no program that the repository names and fetches
// nothing. A workspace that is no work tree root, a commit that is missing and
// a listing that fails are errors.
func Uncommitted(ctx context.Context, workspace, since string) (UncommittedFiles, error) {
	root, err := CanonicalWorkspace(ctx, workspace)
	if err != nil {
		return UncommittedFiles{}, err
	}
	raw, err := git(ctx, root, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return UncommittedFiles{}, err
	}
	head := strings.TrimSpace(string(raw))
	if since == "" {
		since = head
	}
	tree, err := readBaseline(ctx, root, since)
	if err != nil {
		return UncommittedFiles{}, err
	}
	files := UncommittedFiles{Root: root, Moved: head != since}
	if err := tree.list(ctx, &files); err != nil {
		return UncommittedFiles{}, err
	}
	files.Staged, err = tree.stagedElsewhere(ctx)
	return files, err
}

// list fills the two lists of files.
func (t *baselineTree) list(ctx context.Context, files *UncommittedFiles) error {
	known, warned, err := listFiles(ctx, t.root, "--cached", "--others", "--exclude-standard")
	if err != nil {
		return err
	}
	ignored, warnedIgnored, err := listFiles(ctx, t.root, "--others", "--ignored", "--exclude-standard")
	if err != nil {
		return err
	}
	for name := range t.entries {
		known = append(known, name)
	}
	files.Unlisted, files.Ignored = warned || warnedIgnored, ignored
	files.Paths, err = t.present(ctx, known)
	return err
}

// listFiles runs one ls-files listing and reports whether Git warned.
func listFiles(ctx context.Context, root string, selection ...string) ([]string, bool, error) {
	result, err := Run(ctx, root, OfflineOptions(), append([]string{"ls-files", "-z"}, selection...)...)
	if err != nil {
		return nil, false, fail("git", "cannot list the files of the workspace", err)
	}
	names := []string{}
	for _, name := range bytes.Split(result.Stdout, []byte{0}) {
		if path := strings.TrimSuffix(string(name), "/"); path != "" {
			names = append(names, path)
		}
	}
	return names, result.Warned, nil
}

// present keeps the candidates that have something in the work tree and are not
// known to be as the compared commit holds them.
func (t *baselineTree) present(ctx context.Context, candidates []string) ([]string, error) {
	kept := []string{}
	for _, name := range slices.Compact(slices.Sorted(slices.Values(candidates))) {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("list uncommitted files: %w", err)
		}
		info, err := t.lstat(name)
		if err != nil {
			return nil, err
		}
		if info == nil {
			continue
		}
		// A comparison that fails leaves the file in the list: reading it is
		// what then says whether it can be read.
		if differs, err := t.differs(ctx, name); differs || err != nil {
			kept = append(kept, name)
		}
	}
	return kept, nil
}

// stagedElsewhere counts the indexed paths whose content is found neither in
// the compared commit nor in the file.
func (t *baselineTree) stagedElsewhere(ctx context.Context) (int, error) {
	count := 0
	for name, staged := range t.index {
		if err := ctx.Err(); err != nil {
			return 0, fmt.Errorf("compare the index: %w", err)
		}
		entry, tracked := t.entries[name]
		if tracked && staged == entry.mode+" "+entry.object+" 0" {
			continue
		}
		if !t.fileHolds(ctx, name, staged) {
			count++
		}
	}
	return count, nil
}

// fileHolds reports that the file at name has the content of the index line
// "mode object stage". Anything that cannot be shown is false.
func (t *baselineTree) fileHolds(ctx context.Context, name, staged string) bool {
	fields := strings.Fields(staged)
	if len(fields) != 3 || fields[2] != "0" {
		return false
	}
	info, err := t.lstat(name)
	if err != nil || info == nil {
		return false
	}
	differs, err := t.contentDiffers(ctx, name, treeEntry{mode: fields[0], object: fields[1]}, info)
	return err == nil && !differs
}
