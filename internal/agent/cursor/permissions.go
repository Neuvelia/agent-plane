package cursor

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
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
// permissions or add MCP servers, which the private configuration must not be
// overridable by. A workspace, or any ancestor directory of it up to the
// filesystem root, holding one fails with cursor_workspace_config.
// ASSUMED(spike): the list itself, that `.cursor/hooks.json` can run commands,
// and that the CLI may look for these files in ancestor directories of the
// working directory. `.cursor/environment.json` and `.cursor/` directories
// nested below the workspace root are not checked (open items in ADR-0053 D4).
// Rules files and AGENTS.md are not here because they are untrusted context,
// not configuration.
var workspaceConfigFiles = []string{".cursor/cli.json", ".cursor/mcp.json", ".cursor/hooks.json"}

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

// checkWorkspaceConfig fails when the workspace root, or any ancestor
// directory of it up to the filesystem root, holds a Cursor configuration file
// that could widen the private permissions or add MCP servers. root must be
// absolute and canonical. Errors name the file kind but never the directory.
func checkWorkspaceConfig(root string) error {
	if err := checkConfigDir(root, "the workspace"); err != nil {
		return err
	}
	for dir := filepath.Dir(root); ; dir = filepath.Dir(dir) {
		if err := checkConfigDir(dir, "an ancestor directory of the workspace"); err != nil {
			return err
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

// checkConfigDir checks one directory for workspaceConfigFiles. An unreadable
// location fails too: the check must not pass on a guess. A path below a
// regular file (ENOTDIR) cannot hold the file and counts as absent.
func checkConfigDir(dir, where string) error {
	for _, rel := range workspaceConfigFiles {
		_, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
		switch {
		case err == nil:
			return fail("workspace_config", where+" holds a Cursor configuration file ("+rel+") that could widen permissions or add MCP servers; remove it or use another workspace", nil)
		case !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
			return fail("workspace_config", "cannot inspect "+where+" for Cursor configuration files", err)
		}
	}
	return nil
}
