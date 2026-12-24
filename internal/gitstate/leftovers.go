package gitstate

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"agentplane/internal/canonpath"
	"agentplane/internal/domain/scope"
)

// LeftoverRequest names what an abandoned node run is recorded to have changed
// (F3.3-Q14). Every field comes from the event log and is untrusted.
type LeftoverRequest struct {
	// BaselineHead is the commit the workspace is compared with.
	BaselineHead string
	// Paths are workspace-relative, slash-separated paths.
	Paths []string
	// AllowedPaths is the recorded scope; read only when Complete is false.
	AllowedPaths []string
	// Complete reports that Paths names every recorded change. When it is false,
	// every differing path outside AllowedPaths counts as well: a tracked one, or
	// an untracked one that is not ignored.
	Complete bool
}

var commitID = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

const (
	treeSymlink    = "120000"
	treeExecutable = "100755"
	treeSubmodule  = "160000"
)

type treeEntry struct{ mode, object string }

// baselineTree is the content of the baseline commit, seen from one workspace.
type baselineTree struct {
	root    string
	entries map[string]treeEntry
	folders map[string]bool
}

// Leftovers returns, sorted, the paths of request that still differ from the
// baseline commit: a path of that commit whose content, type or mode differs in
// the working tree, or another path where anything exists, ignored or not. Links
// are not followed. It changes nothing. A baseline that cannot be used and a path
// that leaves the workspace are errors.
func Leftovers(ctx context.Context, workspace string, request LeftoverRequest) ([]string, error) {
	root, err := CanonicalWorkspace(ctx, workspace)
	if err != nil {
		return nil, err
	}
	tree, err := readBaseline(ctx, root, request.BaselineHead)
	if err != nil {
		return nil, err
	}
	candidates := request.Paths
	if !request.Complete {
		outside, err := tree.outsideScope(ctx, request.AllowedPaths)
		if err != nil {
			return nil, err
		}
		candidates = slices.Concat(candidates, outside)
	}
	return tree.differing(ctx, candidates)
}

// leftoverGit runs Git so that no replacement ref can disguise the baseline
// commit and no path is read as a pathspec pattern.
func leftoverGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	return git(ctx, root, append([]string{"--no-replace-objects", "--literal-pathspecs"}, args...)...)
}

func readBaseline(ctx context.Context, root, head string) (baselineTree, error) {
	tree := baselineTree{root: root, entries: map[string]treeEntry{}, folders: map[string]bool{}}
	if !commitID.MatchString(head) {
		return tree, fail("git", "the recorded baseline commit is not a commit ID; the workspace cannot be compared with it", nil)
	}
	if _, err := leftoverGit(ctx, root, "rev-parse", "--verify", "--quiet", "--end-of-options", head+"^{commit}"); err != nil {
		return tree, fail("git", "the baseline commit "+head+" is not in the repository; the workspace cannot be compared with it", err)
	}
	listing, err := leftoverGit(ctx, root, "ls-tree", "-r", "-z", "--full-tree", "--end-of-options", head)
	if err != nil {
		return tree, err
	}
	for _, record := range bytes.Split(listing, []byte{0}) {
		if err := tree.add(string(record)); err != nil {
			return tree, err
		}
	}
	return tree, nil
}

// add reads one `mode type object TAB path` record of ls-tree.
func (t baselineTree) add(record string) error {
	if record == "" {
		return nil
	}
	header, name, ok := strings.Cut(record, "\t")
	parts := strings.Fields(header)
	if !ok || len(parts) != 3 {
		return fail("git", "cannot read the baseline tree", nil)
	}
	t.entries[name] = treeEntry{mode: parts[0], object: parts[2]}
	for folder := path.Dir(name); folder != "."; folder = path.Dir(folder) {
		t.folders[folder] = true
	}
	return nil
}

// outsideScope lists every path of the baseline, the index and the untracked,
// not ignored files that no allowed path covers.
func (t baselineTree) outsideScope(ctx context.Context, allowed []string) ([]string, error) {
	if err := CheckNames(ctx, t.root); err != nil {
		return nil, err
	}
	listing, err := leftoverGit(ctx, t.root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	// A rule that redaction made unreadable is dropped: less is allowed then.
	rules := scope.Rules{}
	for _, rule := range allowed {
		if normalized, err := scope.Normalize([]string{rule}); err == nil {
			rules = append(rules, normalized...)
		}
	}
	outside := []string{}
	add := func(name string) {
		if name = strings.TrimSuffix(name, "/"); name != "" && !rules.Allows(name) {
			outside = append(outside, name)
		}
	}
	for _, name := range bytes.Split(listing, []byte{0}) {
		add(string(name))
	}
	for name := range t.entries {
		add(name)
	}
	return outside, nil
}

func (t baselineTree) differing(ctx context.Context, candidates []string) ([]string, error) {
	differing := []string{}
	for _, name := range slices.Compact(slices.Sorted(slices.Values(candidates))) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		differs, err := t.differs(ctx, name)
		if err != nil {
			return nil, err
		}
		if differs {
			differing = append(differing, name)
		}
	}
	return differing, nil
}

func (t baselineTree) differs(ctx context.Context, name string) (bool, error) {
	info, err := t.lstat(name)
	if err != nil {
		return false, err
	}
	entry, tracked := t.entries[name]
	switch {
	case !tracked:
		// A folder of the baseline that is a folder again is restored.
		return info != nil && (!info.IsDir() || !t.folders[name]), nil
	case entry.mode == treeSubmodule:
		return false, fail("git", "submodules are unsupported", nil)
	case info == nil:
		return true, nil
	}
	return t.contentDiffers(ctx, name, entry, info)
}

// lstat returns what is at name, nil when nothing is: also below an ancestor
// that is no real folder, because a link is never followed.
func (t baselineTree) lstat(name string) (fs.FileInfo, error) {
	if !utf8.ValidString(name) || filepath.IsAbs(name) || strings.ContainsRune(name, 0) {
		return nil, fail("git", "invalid recorded path", nil)
	}
	components := strings.Split(name, "/")
	if err := checkComponents(components); err != nil {
		return nil, err
	}
	full := t.root
	for _, ancestor := range components[:len(components)-1] {
		full = filepath.Join(full, ancestor)
		info, err := lstatPresent(full)
		if err != nil || info == nil || !info.IsDir() || canonpath.IsLink(info.Mode()) {
			return nil, err
		}
	}
	return lstatPresent(filepath.Join(full, components[len(components)-1]))
}

// lstatPresent is os.Lstat with nil for a path where nothing is.
func lstatPresent(full string) (fs.FileInfo, error) {
	info, err := os.Lstat(full)
	switch {
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
		return nil, nil
	case err != nil:
		return nil, fail("git", "cannot inspect workspace file", err)
	}
	return info, nil
}

// contentDiffers compares what is at a path of the baseline with its entry.
func (t baselineTree) contentDiffers(ctx context.Context, name string, entry treeEntry, info fs.FileInfo) (bool, error) {
	full := filepath.Join(t.root, filepath.FromSlash(name))
	isLink := info.Mode()&fs.ModeSymlink != 0
	switch {
	case isLink && entry.mode == treeSymlink:
		target, err := os.Readlink(full)
		if err != nil {
			return false, fail("git", "cannot read workspace symlink", err)
		}
		return blobID(entry.object, int64(len(target)), strings.NewReader(target)) != entry.object, nil
	case !info.Mode().IsRegular():
		return true, nil
	case runtime.GOOS != windowsOS && (entry.mode == treeSymlink || (info.Mode()&0o100 != 0) != (entry.mode == treeExecutable)):
		return true, nil
	}
	file, err := os.Open(full)
	if err != nil {
		return false, fail("git", "cannot read workspace file", err)
	}
	defer func() { _ = file.Close() }() // read-only: a close failure loses nothing
	if blobID(entry.object, info.Size(), file) == entry.object {
		return false, nil
	}
	return t.convertedDiffers(ctx, name, entry)
}

// convertedDiffers asks Git for the object a file would be stored as, so that a
// line-ending conversion of the repository is not taken for a change. Filter
// drivers, which run programs, are refused.
func (t baselineTree) convertedDiffers(ctx context.Context, name string, entry treeEntry) (bool, error) {
	if err := rejectFilterDrivers(ctx, t.root); err != nil {
		return false, fail("git", "cannot compare a file in a repository that configures filter drivers", err)
	}
	out, err := leftoverGit(ctx, t.root, "hash-object", "--path="+name, "--", name)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(string(out)) != entry.object, nil
}

// blobID is the Git object ID of content in the hash format of like; empty when
// content cannot be read in full.
func blobID(like string, size int64, content io.Reader) string {
	digest := sha1.New()
	if len(like) == hex.EncodedLen(sha256.Size) {
		digest = sha256.New()
	}
	header := strings.NewReader("blob " + strconv.FormatInt(size, 10) + "\x00")
	if _, err := io.Copy(digest, io.MultiReader(header, content)); err != nil {
		return ""
	}
	return hex.EncodeToString(digest.Sum(nil))
}
