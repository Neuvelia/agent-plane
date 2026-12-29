package copilot

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// workspaceConfigPaths are paths the CLI may read in the workspace that could
// widen the argv boundary: add tools or MCP servers, run commands or relocate
// configuration: a repository does not configure the CLI. A workspace holding
// one fails with copilot_workspace_config, before the child starts and again
// after it ends. The repository settings files (`.github/copilot/`, `.claude/`)
// and `.github/mcp.json` are documented by the vendor (ADR-0056, amendment
// 2026-12-26).
//
// `.github/agents` and `.claude/agents` hold custom agent profiles, which can
// declare their own tool lists, hooks and MCP servers and which the model may
// delegate to, so they are configuration, not context (the help of copilot
// 1.0.129 names both; ADR-0056, amendment 2026-12-29). Instruction files (`.github/copilot-instructions.md`,
// `.github/instructions/`, `AGENTS.md` and similar) are not here: they only add
// text, which is untrusted context, as rules files are for the Cursor adapter
// and GEMINI.md for the Gemini adapter (see prompt.go).
// ASSUMED(spike): `.github/hooks` can run commands around tool calls;
// `.copilot` can hold workspace settings or an MCP configuration; `.mcp.json`
// and `.vscode/mcp.json` are read as MCP server definitions. The spike decides
// the final list (including `.github/skills`).
var workspaceConfigPaths = []string{
	".github/agents",
	".claude/agents",
	".github/hooks",
	".copilot",
	".mcp.json",
	".vscode/mcp.json",
	".github/mcp.json",
	".github/copilot/settings.json",
	".github/copilot/settings.local.json",
	".claude/settings.json",
	".claude/settings.local.json",
}

// ancestorConfigPaths are the configuration paths also checked in every
// ancestor directory of the workspace, up to the filesystem root, in case the
// CLI walks up from its working directory.
// ASSUMED(spike): whether, and how far, the CLI looks in parent directories is
// unknown, so every ancestor is checked for every workspace configuration path.
var ancestorConfigPaths = workspaceConfigPaths

// userLevelConfigFiles are the ancestorConfigPaths that the ancestor walk skips
// in the real home directory, and only there, as user-level configuration: the
// adapter gives the CLI a private HOME, so they are not read through HOME
// (owner decision A, 2026-11-30; ADR-0056 "Workspace configuration").
// The help of copilot 1.0.129 does not confirm that ~/.claude/settings.json is
// read as a personal file; whether the skip of the Claude settings files stays
// is an open owner question (ADR-0056, amendment 2026-12-29).
// `.github/agents`, `.github/hooks`, `.mcp.json` and `.vscode/mcp.json` are
// project-style and are checked in the home directory. So is `.claude/agents`:
// the CLI documents no user-level use of it, only a project lookup through
// parent directories.
// ASSUMED(spike): the CLI reads `<real home>/.copilot` only through HOME (or
// XDG_CONFIG_HOME, which the private home also replaces), not by another path
// such as its own ancestor lookup; if it does, this skip lets the directory
// steer the run.
var userLevelConfigFiles = []string{".copilot", ".claude/settings.json", ".claude/settings.local.json"}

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

// checkWorkspaceConfig fails when the workspace, or one of its ancestors, holds
// a Copilot configuration path that could widen the boundary. The workspace
// root is always checked in full; only the ancestor walk skips user-level
// entries at the real home. An unreadable location fails too: the check must
// not pass on a guess.
func checkWorkspaceConfig(root string, walk configWalk) error {
	if err := checkConfigPaths(root, workspaceConfigPaths, cliproc.UserHome{}); err != nil {
		return err
	}
	return checkAncestors(root, walk)
}

// checkAncestors walks the ancestors of root up to walk.boundary (inclusive)
// or the filesystem root. Root and boundary are compared with symlinks
// resolved, so a symlinked temporary directory cannot step past the boundary.
func checkAncestors(root string, walk configWalk) error {
	root, boundary, err := resolveWalk(root, walk.boundary)
	if err != nil {
		return fail("workspace_config", "cannot inspect the workspace or its parent directories for Copilot configuration paths", err)
	}
	for dir := root; dir != boundary; {
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
		if err := checkConfigPaths(dir, ancestorConfigPaths, walk.home); err != nil {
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

// checkConfigPaths checks one directory, except the entries home skips there.
// A path below a regular file (ENOTDIR) cannot hold the entry and counts as
// absent. The message names the relative path only, never the directory, which
// may lie outside the workspace.
func checkConfigPaths(dir string, paths []string, home cliproc.UserHome) error {
	for _, rel := range paths {
		if home.SkipsAncestorEntry(dir, rel) {
			continue
		}
		_, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
		switch {
		case err == nil:
			return fail("workspace_config", "the workspace or one of its parent directories holds a Copilot configuration path ("+rel+") that could add tools, MCP servers or commands; remove it or use another workspace", nil)
		case !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
			return fail("workspace_config", "cannot inspect the workspace or its parent directories for Copilot configuration paths", err)
		}
	}
	return nil
}
