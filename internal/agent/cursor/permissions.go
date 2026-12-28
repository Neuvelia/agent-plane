package cursor

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// permissionFile is the private configuration file the adapter writes; the CLI
// is assumed to read it from the directory CURSOR_CONFIG_DIR names.
const permissionFile = "cli-config.json"

// allowedPermissions and deniedPermissions are the whole permission boundary:
// --force allows whatever is not denied, so the deny list is what stops Shell
// and MCP. No Shell is allowed in v1 (a Shell node after the agent covers
// builds and tests in the graph).
// ASSUMED(spike): the file name, the schema (version, permissions.allow/deny),
// the rule syntax (Read(**), Shell(*), Mcp(server:tool)) and that deny wins over
// --force in print mode. The two Write denials are defence in depth for the Git
// control-file guard (ADR-0051 section 4) and for the workspace configuration
// rule (cursor_workspace_config); the guard remains the real check. A third
// Write denial, added per run, covers the private config directory so the agent
// cannot rewrite cli-config.json mid-run.
// ASSUMED(spike): relative patterns such as `**` and `.git/**` resolve against
// the workspace and do not match paths outside it. If `Read(**)`/`Write(**)`
// also cover absolute paths elsewhere, the agent can read and write outside
// the workspace, which Git evidence does not see: an open trust-boundary risk
// recorded in ADR-0053 D3.
var (
	allowedPermissions = []string{"Read(**)", "Write(**)"}
	deniedPermissions  = []string{"Shell(*)", "Mcp(*:*)", "Write(.git/**)", "Write(.cursor/**)"}
)

// workspaceConfigFiles are workspace files the CLI may read that could widen
// permissions or the sandbox, add MCP servers or set hooks: a repository does
// not configure the CLI (ADR-0053, amendment 2026-12-26). The Claude Code
// settings files are here because the CLI can load their hooks. A workspace, or any ancestor directory of it up to the
// filesystem root, holding one fails with cursor_workspace_config.
// ASSUMED(spike): the list itself, that the CLI loads hooks from
// `.cursor/hooks.json` and the Claude settings files in print mode,
// and that the CLI may look for these files in ancestor directories of the
// working directory. `.cursor/environment.json` and `.cursor/` directories
// nested below the workspace root are not checked (open items in ADR-0053 D4).
// Rules files and AGENTS.md are not here because they are untrusted context,
// not configuration.
var workspaceConfigFiles = []string{
	".cursor/cli.json", ".cursor/mcp.json", ".cursor/hooks.json", ".cursor/sandbox.json",
	".claude/settings.json", ".claude/settings.local.json",
}

// userLevelConfigFiles are the workspaceConfigFiles the CLI also reads from
// $HOME (global MCP servers, hooks and sandbox settings). The adapter gives the CLI a private
// HOME, so in the real home directory they are not read through HOME, and the
// ancestor walk skips them there (owner decision A, ADR-0053 D4).
// `.cursor/cli.json` is project configuration and is still checked in the
// home directory. ASSUMED(spike): the CLI does not also read these files from
// the real home by another path (its own ancestor lookup, an absolute path or
// a variable other than HOME); if it does, this skip lets them steer the run.
var userLevelConfigFiles = []string{".cursor/mcp.json", ".cursor/hooks.json", ".cursor/sandbox.json", ".claude/settings.json", ".claude/settings.local.json"}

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

// permissionConfig renders the private cli-config.json.
func permissionConfig(configDir string) ([]byte, error) {
	deny := append(append([]string{}, deniedPermissions...), "Write("+filepath.ToSlash(configDir)+"/**)")
	return json.Marshal(map[string]any{
		"version":     1,
		"permissions": map[string][]string{"allow": allowedPermissions, "deny": deny},
	})
}

// writePermissions writes cli-config.json into the private config directory
// before the child starts. A failure is reported without the path.
func writePermissions(home string) error {
	configDir := filepath.Join(home, ".cursor")
	data, err := permissionConfig(configDir)
	if err != nil {
		return fail("environment", "cannot render the private permission file", err)
	}
	path := filepath.Join(configDir, permissionFile)
	if err = os.WriteFile(path, data, 0o600); err != nil {
		return fail("environment", "cannot write the private permission file", err)
	}
	return nil
}

// checkWorkspaceConfig fails when the workspace root, or an ancestor
// directory of it up to walk.boundary (inclusive) or the filesystem root,
// holds a Cursor configuration file that could widen the private permissions
// or add MCP servers. root must be absolute and canonical; a non-empty boundary
// is compared with symlinks resolved, so a symlinked temporary directory cannot
// step past it. In an ancestor that is the real home, walk.home's user-level
// entries are skipped; the root itself is always checked in full. Errors name
// the file kind but never the directory.
func checkWorkspaceConfig(root string, walk configWalk) error {
	boundary, err := resolveBoundary(walk.boundary)
	if err != nil {
		return fail("workspace_config", "cannot inspect the workspace's parent directories for Cursor configuration files", err)
	}
	if err := checkConfigDir(root, "the workspace", cliproc.UserHome{}); err != nil {
		return err
	}
	for dir := root; dir != boundary; {
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
		if err := checkConfigDir(dir, "an ancestor directory of the workspace", walk.home); err != nil {
			return err
		}
	}
	return nil
}

// resolveBoundary resolves symlinks in a non-empty boundary; empty stays empty.
func resolveBoundary(boundary string) (string, error) {
	if boundary == "" {
		return "", nil
	}
	return filepath.EvalSymlinks(boundary)
}

// checkConfigDir checks one directory for workspaceConfigFiles, except the
// entries home skips there. An unreadable location fails too: the check must
// not pass on a guess. A path below a regular file (ENOTDIR) cannot hold the
// file and counts as absent.
func checkConfigDir(dir, where string, home cliproc.UserHome) error {
	for _, rel := range workspaceConfigFiles {
		if home.SkipsAncestorEntry(dir, rel) {
			continue
		}
		_, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
		switch {
		case err == nil:
			return fail("workspace_config", where+" holds a Cursor configuration file ("+rel+") that could widen permissions, add MCP servers or set hooks; remove it or use another workspace", nil)
		case !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
			return fail("workspace_config", "cannot inspect "+where+" for Cursor configuration files", err)
		}
	}
	return nil
}
