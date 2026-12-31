package gitstate

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
)

// UncommittedFiles are the files of a work tree that HEAD does not hold as they
// are, sorted and relative to Root. Ignored files are listed apart.
type UncommittedFiles struct {
	Root           string
	Paths, Ignored []string
}

// Uncommitted lists every file of the work tree rooted at workspace that
// differs from HEAD, in the index or in the work tree, and every untracked one.
// A file that cannot be compared is listed, and so is an entry that is no file
// (a repository below the work tree), for the reader to refuse. It runs no
// program that the repository names and fetches nothing. A workspace that is no
// work tree root and a listing that fails are errors.
func Uncommitted(ctx context.Context, workspace string) (UncommittedFiles, error) {
	root, err := CanonicalWorkspace(ctx, workspace)
	if err != nil {
		return UncommittedFiles{}, err
	}
	head, err := git(ctx, root, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return UncommittedFiles{}, err
	}
	tree, err := readBaseline(ctx, root, strings.TrimSpace(string(head)))
	if err != nil {
		return UncommittedFiles{}, err
	}
	candidates, err := tree.outsideScope(ctx, nil)
	if err != nil {
		return UncommittedFiles{}, err
	}
	paths, err := tree.present(ctx, candidates)
	if err != nil {
		return UncommittedFiles{}, err
	}
	ignored, err := ignoredFiles(ctx, root)
	if err != nil {
		return UncommittedFiles{}, err
	}
	return UncommittedFiles{Root: root, Paths: paths, Ignored: ignored}, nil
}

// present keeps the candidates that have something in the work tree and are not
// known to be as HEAD holds them.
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

func ignoredFiles(ctx context.Context, root string) ([]string, error) {
	listing, err := git(ctx, root, "ls-files", "-z", "--others", "--ignored", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	files := []string{}
	for _, name := range bytes.Split(listing, []byte{0}) {
		if path := strings.TrimSuffix(string(name), "/"); path != "" {
			files = append(files, path)
		}
	}
	return files, nil
}
