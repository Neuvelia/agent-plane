package worktree

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Neuvelia/tarmind/internal/canonpath"
	"github.com/Neuvelia/tarmind/internal/gitstate"
)

// CanonicalPath returns the form in which paths from Git, a log and Git's
// metadata are compared (ADR-0095, amendment B1). When nothing is at path, its
// parent is resolved and the last name stays as it is written.
func CanonicalPath(path string) (string, error) {
	resolved, err := canonpath.Resolve(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return resolved, err
	}
	parent, err := canonpath.Resolve(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

// SamePath reports whether two paths name one directory. Two different texts
// that cannot be resolved are not the same.
func SamePath(a, b string) bool {
	if a == b {
		return true
	}
	first, err := CanonicalPath(a)
	if err != nil {
		return false
	}
	second, err := CanonicalPath(b)
	return err == nil && first == second
}

// registrations are the metadata directories of the node run in the source
// repository that name the directory of h.
func (h *Handle) registrations(ctx context.Context) ([]string, error) {
	worktrees, err := worktreesDir(ctx, h.src.Root)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(worktrees)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil // Git deletes it with the last worktree
	}
	if err != nil {
		return nil, notProven("the worktrees of the source repository cannot be listed", err)
	}
	var found []string
	for _, e := range entries {
		metadata := filepath.Join(worktrees, e.Name())
		if e.IsDir() && namedAfter(e.Name(), filepath.Base(h.path)) && registers(metadata, h.path) {
			found = append(found, metadata)
		}
	}
	return found, nil
}

// worktreesDir holds the metadata of the linked worktrees of the source.
func worktreesDir(ctx context.Context, sourceRoot string) (string, error) {
	res, err := gitstate.Run(ctx, sourceRoot, gitstate.OfflineOptions(), "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", notProven("the source repository cannot be read", err)
	}
	common, err := canonpath.Resolve(strings.TrimSuffix(string(res.Stdout), "\n"))
	if err != nil {
		return "", notProven("the Git directory of the source repository cannot be found", err)
	}
	return filepath.Join(common, "worktrees"), nil
}

// checkRegistration requires metadata to be a worktree directory of the source
// repository that carries the name of the node run and names path back.
func checkRegistration(ctx context.Context, sourceRoot, path, metadata string) error {
	worktrees, err := worktreesDir(ctx, sourceRoot)
	if err != nil {
		return err
	}
	if filepath.Dir(metadata) != worktrees {
		return notProven("the .git file does not name a worktree of the source repository", nil)
	}
	if !namedAfter(filepath.Base(metadata), filepath.Base(path)) {
		return notProven("the metadata that the .git file names does not carry the name of the node run", nil)
	}
	if !registers(metadata, path) {
		return notProven("the source repository registers another directory for this worktree", nil)
	}
	return nil
}

// namedAfter reports whether name is what Git calls the metadata of a worktree
// in the directory dir: that name, with digits appended when it was taken.
func namedAfter(name, dir string) bool {
	rest, found := strings.CutPrefix(name, dir)
	return found && strings.Trim(rest, "0123456789") == ""
}

// registers reports whether metadata names the directory path, which is
// canonical and need not exist.
func registers(metadata, path string) bool {
	written, err := registeredDirectory(metadata)
	if err != nil {
		return false
	}
	dir, err := CanonicalPath(written)
	return err == nil && dir == path
}

// registeredDirectory is the directory whose .git file metadata names, as it is
// written there.
func registeredDirectory(metadata string) (string, error) {
	back, err := readSmall(filepath.Join(metadata, "gitdir"))
	if err != nil {
		return "", err
	}
	name := filepath.FromSlash(strings.TrimRight(string(back), "\r\n"))
	if !filepath.IsAbs(name) {
		name = filepath.Join(metadata, name)
	}
	if filepath.Base(name) != gitPointer {
		return "", errors.New("the gitdir file names no .git file")
	}
	return filepath.Dir(name), nil
}

// listedAt returns the worktrees that Git lists at the directory of h, as Git
// writes their paths.
func (h *Handle) listedAt(ctx context.Context) ([]string, error) {
	res, err := inspect(ctx, h.src.Root, inspectionOptions(), "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	var found []string
	for _, record := range strings.Split(string(res.Stdout), "\x00\x00") {
		if listed := listedOf(record).Path; listed != "" && (listed == h.registeredAs || h.isNamesake(listed)) {
			found = append(found, listed)
		}
	}
	return found, nil
}

// isNamesake reports whether a listed path is the directory of h. Only a
// namesake is resolved: another worktree may be on a dead drive. The directory
// is gone when this is asked, so only its parent can be resolved.
func (h *Handle) isNamesake(listed string) bool {
	if !strings.EqualFold(filepath.Base(listed), filepath.Base(h.path)) {
		return false
	}
	parent, err := canonpath.Resolve(filepath.Dir(listed))
	return err == nil && parent == filepath.Dir(h.path)
}
