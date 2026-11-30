package grok

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// workspaceConfigNames are entries the CLI may read from the workspace or one
// of its ancestor directories that could widen the permission mode, the sandbox
// profile or the tool allowlist, add MCP servers or hooks, or redirect the API
// endpoint. A workspace or ancestor holding one fails with
// grok_workspace_config before the child starts, and the check runs again after
// the child ends. GROK.md and other context files are not here: they are
// untrusted context, not configuration (the prompt says so).
// ASSUMED(spike): project-level configuration lives under `.grok/` (settings,
// hooks, MCP, commands) and is looked up in the working directory and its
// ancestors; the CLI may load `.env` files from the same places (an endpoint or
// key override). The whole `.grok` entry is rejected until the spike names the
// files that matter. Because the walk reaches the invoking user's real home
// directory, a `~/.grok` left by an interactive Grok install above the
// workspace also fails the run; the spike decides whether the CLI stops its
// lookup earlier (ADR-0055, open risk).
var workspaceConfigNames = []string{".grok", ".env"}

// checkWorkspaceConfig fails when the workspace root or any ancestor directory
// up to the filesystem root holds a Grok configuration entry. An unreadable
// location fails too: the check must not pass on a guess. A path below a
// regular file (ENOTDIR) cannot hold the entry and counts as absent.
func checkWorkspaceConfig(root string) error {
	for dir := filepath.Clean(root); ; dir = filepath.Dir(dir) {
		if err := checkConfigDir(dir); err != nil {
			return err
		}
		if filepath.Dir(dir) == dir {
			return nil
		}
	}
}

// checkConfigDir checks one directory for every configuration entry.
func checkConfigDir(dir string) error {
	for _, name := range workspaceConfigNames {
		_, err := os.Lstat(filepath.Join(dir, name))
		switch {
		case err == nil:
			return fail("workspace_config", "the workspace or one of its parent directories holds a Grok Build configuration entry ("+name+") that could widen permissions, the sandbox or the tools; remove it or use another workspace", nil)
		case !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
			return fail("workspace_config", "cannot inspect the workspace or its parent directories for Grok Build configuration entries", err)
		}
	}
	return nil
}
