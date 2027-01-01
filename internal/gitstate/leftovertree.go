package gitstate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/scope"
)

var commitID = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

type treeEntry struct{ mode, object string }

// baselineTree is what one call reads of the baseline commit, HEAD and the
// index, seen from one workspace.
type baselineTree struct {
	root    string
	entries map[string]treeEntry
	head    map[string]treeEntry
	folders map[string]bool
	// folded maps the lower-case form of a baseline path to the path.
	folded map[string]string
	// index holds the stage lines of each indexed path, "mode object stage".
	index map[string]string
	// ignoreModes and plainLinks are core.fileMode=false and
	// core.symlinks=false: the file system cannot hold the bit or the link.
	ignoreModes, plainLinks bool
	filters                 *filterCheck
	// converted names the files compared so far whose bytes are not the blob of
	// the baseline although Git would store them as that blob.
	converted map[string]bool
	lstatFile func(string) (fs.FileInfo, error)
}

// filterCheck is the one look for filter drivers of a call.
type filterCheck struct {
	done bool
	err  error
}

// leftoverGit runs Git so that no replacement ref can disguise the baseline
// commit, no path is read as a pathspec pattern, and a commit that is missing
// from a partial clone is not fetched: no network and no program of the remote.
func leftoverGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	offline := RunOptions{extraEnv: []string{"GIT_ALLOW_PROTOCOL=none", "GIT_NO_LAZY_FETCH=1"}}
	result, err := Run(ctx, root, offline, append([]string{"--no-replace-objects", "--literal-pathspecs"}, args...)...)
	if err != nil {
		return nil, fail("git", "cannot read the repository to compare it with the baseline commit", err)
	}
	return result.Stdout, nil
}

func readBaseline(ctx context.Context, root, head string) (*baselineTree, error) {
	if !commitID.MatchString(head) {
		return nil, fail("git", "the recorded baseline commit is not a commit ID; the workspace cannot be compared with it", nil)
	}
	if _, err := leftoverGit(ctx, root, "rev-parse", "--verify", "--quiet", "--end-of-options", head+"^{commit}"); err != nil {
		return nil, fail("git", "the baseline commit "+head+" is not in the repository; the workspace cannot be compared with it", err)
	}
	if err := CheckNames(ctx, root); err != nil {
		return nil, err
	}
	tree := &baselineTree{root: root, folders: map[string]bool{}, folded: map[string]string{}, filters: &filterCheck{}, converted: map[string]bool{}, lstatFile: os.Lstat}
	var err error
	if tree.entries, err = readTree(ctx, root, head); err != nil {
		return nil, err
	}
	if tree.head, err = readTree(ctx, root, "HEAD"); err != nil {
		return nil, err
	}
	for name := range tree.entries {
		tree.folded[strings.ToLower(name)] = name
		for folder := path.Dir(name); folder != "."; folder = path.Dir(folder) {
			tree.folders[folder] = true
		}
	}
	return tree, tree.readIndex(ctx)
}

// readTree lists the files of a commit.
func readTree(ctx context.Context, root, commit string) (map[string]treeEntry, error) {
	listing, err := leftoverGit(ctx, root, "ls-tree", "-r", "-z", "--full-tree", "--end-of-options", commit)
	if err != nil {
		return nil, err
	}
	entries := map[string]treeEntry{}
	for _, record := range bytes.Split(listing, []byte{0}) {
		if len(record) == 0 {
			continue
		}
		header, name, ok := strings.Cut(string(record), "\t")
		parts := strings.Fields(header) // mode type object
		if !ok || len(parts) != 3 {
			return nil, fail("git", "cannot read a commit tree", nil)
		}
		entries[name] = treeEntry{mode: parts[0], object: parts[2]}
	}
	return entries, nil
}

// readIndex reads every stage, so that an unmerged path never equals a
// baseline entry, and the two settings that relax the comparison.
func (t *baselineTree) readIndex(ctx context.Context) error {
	listing, err := leftoverGit(ctx, t.root, "ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	t.index = map[string]string{}
	for _, record := range bytes.Split(listing, []byte{0}) {
		if header, name, ok := strings.Cut(string(record), "\t"); ok {
			t.index[name] += header
		}
	}
	if t.ignoreModes, err = setToFalse(ctx, t.root, "core.filemode"); err != nil {
		return err
	}
	t.plainLinks, err = setToFalse(ctx, t.root, "core.symlinks")
	return err
}

// setToFalse reports that the repository sets the boolean key to false.
func setToFalse(ctx context.Context, root, key string) (bool, error) {
	out, err := leftoverGit(ctx, root, "config", "--type=bool", "--get", key)
	var runErr *RunError
	if errors.As(err, &runErr) && runErr.Class == RunExit && runErr.ExitCode == 1 {
		return false, nil // the key is not set
	}
	if err != nil {
		return false, fmt.Errorf("read %s: %w", key, err)
	}
	return strings.TrimSpace(string(out)) == "false", nil
}

// outsideScope lists every path of the baseline, the index and the untracked,
// not ignored files that no allowed path covers.
func (t *baselineTree) outsideScope(ctx context.Context, allowed []string) ([]string, error) {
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
