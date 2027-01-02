package worktree

import (
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
)

// CheckTree walks an adopted worktree as Contents does and fails when something
// in it cannot be inspected. A removal calls it again right before it deletes.
func (m *Manager) CheckTree(h *Handle) error {
	if err := m.requireLive(h); err != nil {
		return err
	}
	if h.empty || h.missing {
		return nil
	}
	if err := m.refuseMounts(h); err != nil {
		return err
	}
	_, err := walkTree(h.path)
	return err
}

// walkTree reads every entry below root, ignored ones too, and follows no
// link. It fails on a directory or entry that cannot be read, and on any entry
// named .git other than the worktree's own pointer file: Git's listings leave
// such entries and what they hold out. special says that there is an entry that
// is no file, directory or link, which Git does not list either.
func walkTree(root string) (special bool, err error) {
	own := filepath.Join(root, gitPointer)
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return unreadable(root, path, walkErr)
		}
		if path == root {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return unreadable(root, path, err)
		}
		if strings.EqualFold(entry.Name(), gitPointer) && (path != own || !info.Mode().IsRegular()) {
			return fail(CodeNestedRepo, "the worktree contains an entry named .git at "+nameBelow(root, path), nil)
		}
		special = special || info.Mode()&(fs.ModeType&^(fs.ModeDir|fs.ModeSymlink)) != 0
		return nil
	})
	return special, err
}

func unreadable(root, path string, cause error) error {
	return fail(CodeSnapshot, "the worktree cannot be read completely, at "+nameBelow(root, path), cause)
}

// nameBelow quotes path relative to root: the name is untrusted text.
func nameBelow(root, path string) string {
	name, err := filepath.Rel(root, path)
	if err != nil {
		name = path
	}
	return strconv.Quote(name)
}
