package gitstate

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

// rewrittenByWin32 reports a path component that a plain Win32 path may resolve
// to something else than the file Git listed: a trailing dot or space is
// dropped, a backslash is a separator, and a device name opens the device on
// some Windows versions (refused on all, for one verdict).
func rewrittenByWin32(name string) bool {
	if runtime.GOOS != windowsOS {
		return false
	}
	return strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") || strings.ContainsRune(name, '\\') || !filepath.IsLocal(name)
}

const rewrittenNameMessage = "the workspace holds a file or folder whose name Windows rewrites " +
	"(it ends in a dot or a space, is a reserved device name, contains a colon or a backslash, or is not valid Unicode); " +
	"find it with `git ls-files`, `git ls-files --others` or a directory listing (Git may not list what such a folder holds), " +
	`then rename or delete it through a \\?\ path or from WSL; if it is only in the Git index, remove it from the index from WSL or Linux`

// CheckNames fails when any file or folder under root has a name Windows
// rewrites. Git's listing is not enough: Git for Windows opens the folder
// "dot." as "dot", so it lists nothing below it and still exits 0. The walk
// reads the real names, ignored folders included, and enters neither .git nor
// a symlink or junction. It does nothing on other systems.
func CheckNames(ctx context.Context, root string) error {
	if runtime.GOOS != windowsOS {
		return nil
	}
	return nameWalk{}.check(ctx, root)
}

// nameWalk reads the names below a folder, except inside the folders in skip
// (full paths). The names of skipped folders are still checked.
type nameWalk struct {
	skip map[string]bool
}

func (w nameWalk) check(ctx context.Context, dir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	entries, err := listDir(dir)
	if err != nil {
		return fail("git", "cannot list a workspace folder", err)
	}
	for _, entry := range entries {
		if err := w.checkEntry(ctx, dir, entry); err != nil {
			return err
		}
	}
	return nil
}

// readDir is a seam so a test can remove a folder under the walk.
var readDir = os.ReadDir

// listDir lists dir; a folder removed while walking has no names. Windows can
// report a pending delete as another error, so look once more before failing.
func listDir(dir string) ([]fs.DirEntry, error) {
	entries, err := readDir(dir)
	if err == nil {
		return entries, nil
	}
	if _, statErr := os.Lstat(dir); errors.Is(statErr, fs.ErrNotExist) {
		return nil, nil
	}
	return nil, err
}

func (w nameWalk) checkEntry(ctx context.Context, dir string, entry fs.DirEntry) error {
	name := entry.Name()
	if strings.EqualFold(name, ".git") {
		return nil
	}
	if rewrittenByWin32(name) || !utf8.ValidString(name) {
		return fail("git", rewrittenNameMessage, nil)
	}
	full := filepath.Join(dir, name)
	if w.skip[full] {
		return nil
	}
	enter, err := isRealDir(full, entry.Type())
	if err != nil {
		return fail("git", "cannot inspect a workspace entry", err)
	}
	if !enter {
		return nil
	}
	return w.check(ctx, full)
}

// isRealDir reports a folder that is not a link. Windows reports a junction as
// irregular, as it does some placeholder folders; only the first has a target.
// An entry that is still there but cannot be told apart is an error, because it
// may be a folder whose names would go unread.
func isRealDir(full string, mode fs.FileMode) (bool, error) {
	if mode&fs.ModeSymlink != 0 {
		return false, nil
	}
	if mode&fs.ModeIrregular == 0 {
		return mode.IsDir(), nil
	}
	if _, err := os.Readlink(full); err == nil {
		return false, nil
	}
	info, err := os.Stat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.IsDir(), nil
}
