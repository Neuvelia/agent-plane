package copilot

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// workspaceConfigPaths are paths the CLI may read in the workspace that could
// widen the argv boundary: add tools or MCP servers, run commands or relocate
// configuration. A workspace holding one fails with copilot_workspace_config,
// before the child starts and again after it ends.
//
// `.github/agents` holds custom agent profiles, which can declare their own
// tool lists and MCP servers and which the model may delegate to, so they are
// configuration, not context. Instruction files (`.github/copilot-instructions.md`,
// `.github/instructions/`, `AGENTS.md` and similar) are not here: they only add
// text, which is untrusted context, as rules files are for the Cursor adapter
// and GEMINI.md for the Gemini adapter (see prompt.go).
// ASSUMED(spike): `.github/hooks` can run commands around tool calls;
// `.copilot` can hold workspace settings or an MCP configuration; `.mcp.json`
// and `.vscode/mcp.json` are read as MCP server definitions. The spike decides
// the final list (including `.github/skills`).
var workspaceConfigPaths = []string{
	".github/agents",
	".github/hooks",
	".copilot",
	".mcp.json",
	".vscode/mcp.json",
}

// ancestorConfigPaths are the configuration paths also checked in every
// ancestor directory of the workspace, up to the filesystem root, in case the
// CLI walks up from its working directory.
// ASSUMED(spike): whether, and how far, the CLI looks in parent directories is
// unknown, so every ancestor is checked. `.copilot` is left out: in the user's
// home directory it is the CLI's own user configuration, which the private
// HOME replaces, and checking it would reject every workspace under HOME.
var ancestorConfigPaths = []string{
	".github/agents",
	".github/hooks",
	".mcp.json",
	".vscode/mcp.json",
}

// checkWorkspaceConfig fails when the workspace, or one of its ancestors, holds
// a Copilot configuration path that could widen the boundary. An unreadable
// location fails too: the check must not pass on a guess.
func checkWorkspaceConfig(root string) error {
	if err := checkConfigPaths(root, workspaceConfigPaths); err != nil {
		return err
	}
	for dir := filepath.Dir(root); ; dir = filepath.Dir(dir) {
		if err := checkConfigPaths(dir, ancestorConfigPaths); err != nil {
			return err
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

// checkConfigPaths checks one directory. A path below a regular file (ENOTDIR)
// cannot hold the entry and counts as absent. The message names the relative
// path only, never the directory, which may lie outside the workspace.
func checkConfigPaths(dir string, paths []string) error {
	for _, rel := range paths {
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
