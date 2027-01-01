package gitstate

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/canonpath"
)

const (
	treeSymlink    = "120000"
	treeExecutable = "100755"
	treeSubmodule  = "160000"
)

// entryName returns the path to compare for a recorded one. On a file system
// that ignores case, a name that only a case-only rename gave the file of a
// baseline path finds that file although no folder lists it; the baseline path
// is what has to be compared then.
func (t *baselineTree) entryName(name string) (string, error) {
	if _, tracked := t.entries[name]; tracked || t.index[name] != "" {
		return name, nil
	}
	twin, ok := t.folded[strings.ToLower(name)]
	if !ok {
		return name, nil
	}
	info, err := t.lstat(name)
	if err != nil || info == nil {
		return name, err
	}
	listed, err := t.listed(name)
	if err != nil || listed {
		return name, err
	}
	return twin, nil
}

// listed reports that every component of name is spelled as its folder lists it.
func (t *baselineTree) listed(name string) (bool, error) {
	folder := t.root
	for _, component := range strings.Split(name, "/") {
		entries, err := os.ReadDir(folder)
		if err != nil {
			return false, fail("git", fmt.Sprintf("cannot list the folder of recorded path %q", name), err)
		}
		if !slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == component }) {
			return false, nil
		}
		folder = filepath.Join(folder, component)
	}
	return true, nil
}

func (t *baselineTree) differs(ctx context.Context, name string) (bool, error) {
	entry, tracked := t.entries[name]
	if entry.mode == treeSubmodule {
		return false, fail("git", fmt.Sprintf("submodules are unsupported: %q", name), nil)
	}
	want := ""
	if tracked {
		want = entry.mode + " " + entry.object + " 0"
	}
	if t.index[name] != want {
		return true, nil
	}
	info, err := t.lstat(name)
	switch {
	case err != nil:
		return false, err
	case !tracked:
		// A folder of the baseline that is a folder again is restored.
		return info != nil && (!info.IsDir() || !t.folders[name]), nil
	case info == nil:
		return true, nil
	}
	return t.contentDiffers(ctx, name, entry, info)
}

// lstat returns what is at name, nil when nothing is: also below an ancestor
// that is no real folder, because a link is never followed.
func (t *baselineTree) lstat(name string) (fs.FileInfo, error) {
	if !utf8.ValidString(name) || filepath.IsAbs(name) || strings.ContainsRune(name, 0) {
		return nil, fail("git", fmt.Sprintf("invalid recorded path %q", name), nil)
	}
	components := strings.Split(name, "/")
	if err := checkComponents(components); err != nil {
		return nil, fmt.Errorf("recorded path %q: %w", name, err)
	}
	full := t.root
	for _, ancestor := range components[:len(components)-1] {
		full = filepath.Join(full, ancestor)
		info, err := t.lstatPresent(full, name)
		if err != nil || info == nil || !info.IsDir() || canonpath.IsLink(info.Mode()) {
			return nil, err
		}
	}
	return t.lstatPresent(filepath.Join(full, components[len(components)-1]), name)
}

// lstatPresent is lstat of one component of name with nil where nothing is.
func (t *baselineTree) lstatPresent(full, name string) (fs.FileInfo, error) {
	info, err := t.lstatFile(full)
	switch {
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
		return nil, nil
	case err != nil:
		return nil, fail("git", fmt.Sprintf("cannot inspect workspace file %q", name), err)
	}
	return info, nil
}

// contentDiffers compares what is at a path of the baseline with its entry:
// content as Git would store it, so attributes and line-ending settings of the
// repository (ident, eol, an encoding) can hide a byte difference. Two settings
// relax the type of a link and the executable bit.
func (t *baselineTree) contentDiffers(ctx context.Context, name string, entry treeEntry, info fs.FileInfo) (bool, error) {
	link := entry.mode == treeSymlink
	if link && info.Mode()&fs.ModeSymlink != 0 {
		return t.targetDiffers(name, entry)
	}
	if !info.Mode().IsRegular() || t.typeDiffers(entry, info) {
		return true, nil
	}
	differs, err := t.bytesDiffer(name, entry, info)
	if err != nil || !differs || link {
		return differs, err
	}
	return t.convertedDiffers(ctx, name, entry)
}

// typeDiffers reports that a regular file is where the commit has a link, or has
// another executable bit, on a file system that can hold both.
func (t *baselineTree) typeDiffers(entry treeEntry, info fs.FileInfo) bool {
	if runtime.GOOS == windowsOS {
		return false
	}
	if entry.mode == treeSymlink {
		return !t.plainLinks
	}
	return !t.ignoreModes && (info.Mode()&0o100 != 0) != (entry.mode == treeExecutable)
}

func (t *baselineTree) targetDiffers(name string, entry treeEntry) (bool, error) {
	target, err := os.Readlink(filepath.Join(t.root, filepath.FromSlash(name)))
	if err != nil {
		return false, fail("git", fmt.Sprintf("cannot read workspace symlink %q", name), err)
	}
	return blobDiffers(entry, int64(len(target)), strings.NewReader(target), name)
}

// bytesDiffer compares the raw bytes of a regular file with the blob.
func (t *baselineTree) bytesDiffer(name string, entry treeEntry, info fs.FileInfo) (bool, error) {
	file, err := os.Open(filepath.Join(t.root, filepath.FromSlash(name)))
	if err != nil {
		return false, fail("git", fmt.Sprintf("cannot read workspace file %q", name), err)
	}
	defer func() { _ = file.Close() }() // read-only: a close failure loses nothing
	return blobDiffers(entry, info.Size(), file, name)
}

// convertedDiffers asks Git for the object a file would be stored as, so that a
// line-ending conversion of the repository is not taken for a change. It costs
// one Git process per file whose raw bytes differ. Filter drivers, which run
// programs, are refused; they are looked for once per call.
func (t *baselineTree) convertedDiffers(ctx context.Context, name string, entry treeEntry) (bool, error) {
	if !t.filters.done {
		t.filters.done, t.filters.err = true, rejectFilterDrivers(ctx, t.root)
	}
	if t.filters.err != nil {
		return false, fail("git", fmt.Sprintf("cannot compare %q: the repository configures Git filter drivers, which are not run; "+
			"write the committed bytes with `git show <commit>:<path> > <path>` and repeat", name), t.filters.err)
	}
	out, err := leftoverGit(ctx, t.root, "hash-object", "--path="+name, "--", name)
	if err != nil {
		return false, fmt.Errorf("compare %q: %w", name, err)
	}
	if strings.TrimSpace(string(out)) != entry.object {
		return true, nil
	}
	t.converted[name] = true
	return false, nil
}

// blobDiffers reports that content is not the blob of entry, in its hash format.
func blobDiffers(entry treeEntry, size int64, content io.Reader, name string) (bool, error) {
	digest := sha1.New()
	if len(entry.object) == hex.EncodedLen(sha256.Size) {
		digest = sha256.New()
	}
	header := strings.NewReader("blob " + strconv.FormatInt(size, 10) + "\x00")
	if _, err := io.Copy(digest, io.MultiReader(header, content)); err != nil {
		return false, fail("git", fmt.Sprintf("cannot read workspace file %q", name), err)
	}
	return hex.EncodeToString(digest.Sum(nil)) != entry.object, nil
}
