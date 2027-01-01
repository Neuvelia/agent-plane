package gitstate

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// UncommittedFiles are the files of a work tree that the compared commit does
// not hold as they are, sorted and relative to Root, and what of it the files
// alone do not show. Ignored files are listed apart.
type UncommittedFiles struct {
	Root           string
	Paths, Ignored []string
	// Unlisted reports that Git could not open a folder while it listed the
	// files: the lists miss what is below it. Warned reports any other warning
	// of a listing.
	Unlisted, Warned bool
	// Moved reports that HEAD is not the compared commit.
	Moved bool
	// Staged counts the paths whose indexed content is neither that of the
	// compared commit nor that of the file.
	Staged int
}

// Uncommitted lists every file of the work tree rooted at workspace that
// differs from the commit since, in the index or in the work tree, and every
// untracked one; an empty since compares with HEAD. A file that Git would store
// as the commit holds it is listed when its own bytes can hold other text
// (convertedText). A file that cannot be compared is listed, and so is a repository below the work tree, for the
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
	files.Ignored = ignored
	files.Unlisted = warned.Unopened || warnedIgnored.Unopened
	files.Warned = !files.Unlisted && (warned.Warned || warnedIgnored.Warned)
	files.Paths, err = t.present(ctx, known)
	return err
}

// listFiles runs one ls-files listing and returns its result for the warnings.
func listFiles(ctx context.Context, root string, selection ...string) ([]string, RunResult, error) {
	result, err := Run(ctx, root, OfflineOptions(), append([]string{"ls-files", "-z"}, selection...)...)
	if err != nil {
		return nil, RunResult{}, fail("git", "cannot list the files of the workspace", err)
	}
	names := []string{}
	for _, name := range bytes.Split(result.Stdout, []byte{0}) {
		if path := strings.TrimSuffix(string(name), "/"); path != "" {
			names = append(names, path)
		}
	}
	return names, result, nil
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
		if differs, err := t.differs(ctx, name); differs || err != nil || t.convertedText(name) {
			kept = append(kept, name)
		}
	}
	return kept, nil
}

// maxConvertedFile is the largest file convertedText reads; a larger one counts
// as holding other text.
const maxConvertedFile = 32 << 20

// convertedText reports that the file at name, which differs found to be stored
// as the commit holds it, can hold text that the commit does not. Git drops what
// stands between "$Id:" and "$" (ident) and converts a working-tree-encoding.
// CRLF line endings and the blob ID that a checkout writes into $Id$ are no such
// text, so a plain checkout is not listed.
func (t *baselineTree) convertedText(name string) bool {
	if !t.converted[name] {
		return false
	}
	file, err := os.Open(filepath.Join(t.root, filepath.FromSlash(name)))
	if err != nil {
		return true
	}
	defer func() { _ = file.Close() }() // read-only: a close failure loses nothing
	raw, err := io.ReadAll(io.LimitReader(file, maxConvertedFile+1))
	if err != nil || len(raw) > maxConvertedFile {
		return true
	}
	entry := t.entries[name]
	plain := bytes.ReplaceAll(raw, []byte("$Id: "+entry.object+" $"), []byte("$Id$"))
	for _, content := range [][]byte{plain, bytes.ReplaceAll(plain, []byte("\r\n"), []byte("\n"))} {
		if differs, err := blobDiffers(entry, int64(len(content)), bytes.NewReader(content), name); err == nil && !differs {
			return false
		}
	}
	return true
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
