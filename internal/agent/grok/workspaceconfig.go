package grok

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// workspaceConfigNames are entries the CLI may read from the workspace or one
// of its ancestor directories that could widen the permission mode, the sandbox
// profile or the tool allowlist, add MCP servers or hooks, or redirect the API
// endpoint: a repository does not configure the CLI. They include the Claude
// Code and Cursor files its compatibility scanners read (ADR-0055, amendment
// 2026-12-26). A workspace or ancestor holding one fails with
// grok_workspace_config before the child starts, and the check runs again after
// the child ends. GROK.md and other context files are not here: they are
// untrusted context, not configuration (the prompt says so).
// ASSUMED(spike): project-level configuration lives under `.grok/` (settings,
// hooks, MCP, commands) and is looked up in the working directory and its
// ancestors; the CLI may load `.env` files from the same places (an endpoint or
// key override). The whole `.grok` entry is rejected until the spike names the
// files that matter.
var workspaceConfigNames = []string{
	".grok", ".env", ".mcp.json",
	".claude/settings.json", ".claude/settings.local.json",
	".cursor/hooks.json", ".cursor/mcp.json",
}

// userLevelConfigFiles are the workspaceConfigNames the CLI also reads from
// $HOME (its user-level `~/.grok` directory and the user-level Claude Code and
// Cursor files). The adapter gives the CLI a
// private HOME, so in the real home directory they are not read through HOME,
// and the ancestor walk skips them there (owner decision A, ADR-0055
// "Workspace configuration"). The other entries are project-style and are
// still checked in the home directory.
// ASSUMED(spike): `~/.grok` holds the CLI's user-level configuration and the
// CLI does not also read it from the real home by another path (its own
// ancestor lookup, an absolute path or a variable other than HOME); if it
// does, this skip lets it steer the run.
var userLevelConfigFiles = []string{".grok", ".claude/settings.json", ".claude/settings.local.json", ".cursor/hooks.json", ".cursor/mcp.json"}

// configWalk bounds the ancestor walk of the configuration check.
type configWalk struct {
	// boundary is the last ancestor inspected; empty means the filesystem root.
	boundary string
	// home skips the CLI's user-level entries in the real home directory.
	home cliproc.UserHome
}

// configWalk is the adapter's walk: its test boundary and the real home.
func (a Adapter) configWalk() configWalk {
	return configWalk{boundary: a.configBoundary, home: cliproc.NewUserHome(a.UserHome, userLevelConfigFiles...)}
}

// WithConfigBoundary returns a copy of the adapter whose configuration walk
// stops at dir (inclusive); an empty dir keeps the walk to the filesystem root.
// The composition root passes empty in production. Only the CLI's end-to-end
// tests pass a directory, so a stray entry above their temp directory cannot
// fail them.
func (a Adapter) WithConfigBoundary(dir string) Adapter {
	a.configBoundary = dir
	return a
}

// checkWorkspaceConfig fails when the workspace root, or an ancestor directory
// up to walk.boundary (inclusive) or the filesystem root, holds a Grok
// configuration entry. The workspace root is always checked in full; only the
// ancestor loop skips user-level entries in the real home. Root and boundary
// are compared with symlinks resolved, so a symlinked temporary directory
// cannot step past the boundary. An unreadable location fails too: the check
// must not pass on a guess. A path below a regular file (ENOTDIR) cannot hold
// the entry and counts as absent.
func checkWorkspaceConfig(root string, walk configWalk) error {
	root, boundary, err := resolveWalk(root, walk.boundary)
	if err != nil {
		return fail("workspace_config", "cannot inspect the workspace or its parent directories for Grok Build configuration entries", err)
	}
	if err := checkConfigDir(root, cliproc.UserHome{}); err != nil {
		return err
	}
	for dir := root; dir != boundary; {
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
		if err := checkConfigDir(dir, walk.home); err != nil {
			return err
		}
	}
	return nil
}

// resolveWalk resolves symlinks in root and in a non-empty boundary.
func resolveWalk(root, boundary string) (string, string, error) {
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil || boundary == "" {
		return resolvedRoot, "", err
	}
	resolvedBoundary, err := filepath.EvalSymlinks(boundary)
	return resolvedRoot, resolvedBoundary, err
}

// checkConfigDir checks one directory for every configuration entry, except
// the entries home skips there. The message names the entry but never the
// directory.
func checkConfigDir(dir string, home cliproc.UserHome) error {
	for _, name := range workspaceConfigNames {
		if home.SkipsAncestorEntry(dir, name) {
			continue
		}
		_, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(name)))
		switch {
		case err == nil:
			return fail("workspace_config", "the workspace or one of its parent directories holds a Grok Build configuration entry ("+name+") that could widen permissions, the sandbox or the tools; remove it or use another workspace", nil)
		case !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
			return fail("workspace_config", "cannot inspect the workspace or its parent directories for Grok Build configuration entries", err)
		}
	}
	return nil
}
