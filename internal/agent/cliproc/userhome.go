package cliproc

import (
	"path/filepath"
)

// UserHome is the real user's home directory together with the CLI's
// user-level configuration entries: the paths below $HOME (slash-separated,
// relative) that the CLI reads through HOME. Adapters run the CLI with a
// private HOME, so those entries in the real home are not read through HOME,
// and the ancestor walk of a workspace-configuration check skips exactly them,
// and only at the real home directory (owner decision A, 2026-11-30; ADR-0053,
// ADR-0054). Every other entry and every other directory is still checked.
//
// The zero value skips nothing; the walk then fails closed at the home
// directory as at any other ancestor.
type UserHome struct {
	dir     string
	entries map[string]bool
}

// NewUserHome resolves dir with filepath.EvalSymlinks so it compares with a
// canonical workspace ancestor. The composition root supplies dir (R4); an
// empty, relative or unresolvable dir yields the zero UserHome.
func NewUserHome(dir string, entries ...string) UserHome {
	if dir == "" || !filepath.IsAbs(dir) {
		return UserHome{}
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return UserHome{}
	}
	set := make(map[string]bool, len(entries))
	for _, entry := range entries {
		set[entry] = true
	}
	return UserHome{dir: filepath.Clean(resolved), entries: set}
}

// SkipsAncestorEntry reports whether rel, found in the ancestor directory dir,
// is a user-level entry at the real home. dir must be canonical (symlinks
// resolved). Callers never ask it about the workspace root itself: a
// workspace that is the home directory is checked in full.
func (h UserHome) SkipsAncestorEntry(dir, rel string) bool {
	return h.dir != "" && filepath.Clean(dir) == h.dir && h.entries[rel]
}
