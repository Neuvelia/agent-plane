package gitstate

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/Neuvelia/tarmind/internal/canonpath"
)

// maxWorkspaceEntries bounds the walk for nested .git entries. It only reads
// directory listings, about one second per million entries, so the bound is far
// above what dependency folders hold; a larger workspace fails closed.
const maxWorkspaceEntries = 2_000_000

var errWorkspaceBudget = errors.New("the workspace holds too many entries to search")

// nestedGitEntries returns every `.git` entry below root, except root's own,
// which is fingerprinted. Such an entry makes Git read another repository there,
// and neither snapshots nor evidence show it in an ignored folder. All folders
// are searched, links are never followed and a `.git` directory is not entered.
// The name is compared without case, as Git finds it on some file systems.
func nestedGitEntries(ctx context.Context, root string, limit int) (map[string]bool, error) {
	root, err := canonpath.Resolve(root)
	if err != nil {
		return nil, err
	}
	own := filepath.Join(root, ".git")
	found, seen := map[string]bool{}, 0
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return unlisted(path == root, err)
		}
		if seen++; seen > limit {
			return errWorkspaceBudget
		}
		if path == root || !strings.EqualFold(entry.Name(), ".git") {
			return ctx.Err()
		}
		if path != own {
			found[path] = true
		}
		return skipEntry(entry)
	})
	return found, err
}

// unlisted tolerates a folder below the root that vanished or that this user may
// not list, as Git itself passes over both.
func unlisted(isRoot bool, err error) error {
	if !isRoot && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission)) {
		return nil
	}
	return err
}

// appeared reports whether after holds an entry that before does not.
func appeared(before, after map[string]bool) bool {
	for path := range after {
		if !before[path] {
			return true
		}
	}
	return false
}
