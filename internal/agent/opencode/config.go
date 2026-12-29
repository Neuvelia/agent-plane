package opencode

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// configDir and configFile locate the adapter's private config file inside
// the private HOME, outside the CLI's own ~/.config/opencode and outside the
// workspace.
const (
	configDir  = "tarmind"
	configFile = "opencode.json"
)

func configPath(home string) string {
	return filepath.Join(home, configDir, configFile)
}

// permissions is the permission boundary (ADR-0057 D3): `opencode run`
// auto-approves every permission it is not told to deny, so edits are allowed
// and Shell and network fetches are denied. No Shell in v1 (a Shell node after
// the agent covers builds and tests in the graph).
// ASSUMED(spike): the `permission` schema and that "deny" makes a call fail
// without running in `run` mode.
var permissions = map[string]string{"edit": "allow", "bash": "deny", "webfetch": "deny"}

// disabledTools switches off, as defence in depth, the tools that run commands,
// reach the network or start a subagent whose permissions are not pinned here.
// ASSUMED(spike): the `tools` map disables a built-in tool by name, and these
// names are the built-ins.
var disabledTools = map[string]bool{"bash": false, "webfetch": false, "task": false}

// configDocument renders the private config file.
// ASSUMED(spike): every key below. `mcp` and `plugin` empty disable MCP servers
// and plugins; `share: disabled` stops session sharing to opencode.ai;
// `autoupdate: false` stops the updater; `formatter: false` and `lsp: false`
// stop formatters and language servers, which are external commands the CLI
// would otherwise run after an edit. The spike must confirm that each key
// exists and that OPENCODE_CONFIG outranks a workspace config.
func configDocument() ([]byte, error) {
	return json.Marshal(map[string]any{
		"permission": permissions,
		"tools":      disabledTools,
		"mcp":        map[string]any{},
		"plugin":     []string{},
		"share":      "disabled",
		"autoupdate": false,
		"formatter":  false,
		"lsp":        false,
	})
}

// writeConfig writes the private config file before the child starts and
// returns the exact bytes, which verifyConfig compares after the run. The file
// is read-only (0400) so an ordinary write by the CLI fails; that is the only
// protection the adapter can add. A failure is reported without the path.
func writeConfig(home string) ([]byte, error) {
	data, err := configDocument()
	if err != nil {
		return nil, fail("environment", "cannot render the private config file", err)
	}
	if err = os.MkdirAll(filepath.Join(home, configDir), 0o700); err != nil {
		return nil, fail("environment", "cannot create the private config directory", err)
	}
	if err = os.WriteFile(configPath(home), data, 0o400); err != nil {
		return nil, fail("environment", "cannot write the private config file", err)
	}
	return data, nil
}

// verifyConfig fails with opencode_config when the private config file is
// missing or differs from what writeConfig wrote: the agent (or the CLI)
// rewrote its own boundary. It runs on every exit path once the child has run.
func verifyConfig(home string, want []byte) error {
	got, err := os.ReadFile(configPath(home))
	if err != nil || !bytes.Equal(got, want) {
		return fail("config", "the private config file was removed or changed during the run; details withheld", nil)
	}
	return nil
}

// projectConfigPaths are paths the CLI may read from the workspace and from
// every directory above it that could widen permissions, add tools, plugins,
// agents or MCP servers. A workspace holding one, or an ancestor directory
// holding one, fails with opencode_config before the child starts and again
// after it ends (D3=A): the adapter cannot prove OPENCODE_CONFIG outranks them,
// so it refuses to run next to them. AGENTS.md and other instruction files are
// not here: they are untrusted context, not config.
// ASSUMED(spike): `opencode.json` and `opencode.jsonc` are project config and
// `.opencode/` holds project agents, commands, plugins, custom tools and
// config; the CLI merges them from the working directory upwards (the spike
// decides whether it stops at the Git worktree root; until then every ancestor
// up to / is checked).
var projectConfigPaths = []string{"opencode.json", "opencode.jsonc", ".opencode"}

// workspaceOnlyPaths are checked in the workspace root only.
// ASSUMED(spike): the CLI's runtime loads `.env` from its working directory into
// its environment (a provider endpoint or key override), and from nowhere else.
var workspaceOnlyPaths = []string{".env"}

// installerDir is the one entry an ancestor `.opencode` may hold without being
// configuration: the default installer puts the binary in ~/.opencode/bin.
// ASSUMED(spike): the installer location and that a `.opencode` holding only
// `bin` adds no configuration.
const installerDir = "bin"

// userLevelConfigFiles are the projectConfigPaths entries the CLI also reads
// from $HOME: its global `~/.opencode` directory (agents, commands, plugins and
// config next to the installer's `bin`). The adapter gives the CLI a private
// HOME, so in the real home directory that entry is not read through HOME, and
// the ancestor walk skips it there (owner decision A, ADR-0057 "Workspace
// configuration"). `opencode.json` and `opencode.jsonc` are project-style and
// are still checked in the home directory. The global `~/.config/opencode`
// directory is not a projectConfigPaths entry, so the walk never inspects it;
// the private HOME (and the reserved XDG_* variables) keep the CLI from it.
// ASSUMED(spike): the CLI reads `~/.opencode` through HOME and not also by
// another path. Its own upward lookup of `.opencode` directories may reach the
// real home for a workspace below it; if it does, this skip lets that
// directory steer the run.
var userLevelConfigFiles = []string{".opencode"}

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

// checkWorkspaceConfig fails when the workspace or one of its ancestor
// directories holds an OpenCode config path that could widen the private
// config. The workspace root is always checked in full. An unreadable location
// fails too: the check must not pass on a guess. A path below a regular file
// (ENOTDIR) cannot hold the entry and counts as absent.
func checkWorkspaceConfig(root string, walk configWalk) error {
	for _, rel := range append(append([]string{}, projectConfigPaths...), workspaceOnlyPaths...) {
		if err := checkConfigPath(root, rel, false); err != nil {
			return err
		}
	}
	return checkAncestorConfig(root, walk)
}

// checkAncestorConfig walks the ancestors of root up to walk.boundary
// (inclusive) or the filesystem root, skipping user-level entries in the real
// home. Root and boundary are compared with symlinks resolved, so a symlinked
// temporary directory cannot step past the boundary.
func checkAncestorConfig(root string, walk configWalk) error {
	root, boundary, err := resolveWalk(root, walk.boundary)
	if err != nil {
		return fail("config", "cannot inspect the workspace or its parent directories for OpenCode configuration paths", err)
	}
	for dir := root; dir != boundary; {
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
		if err := checkAncestorDir(dir, walk.home); err != nil {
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

// checkAncestorDir checks one ancestor for projectConfigPaths, except the
// entries home skips there.
func checkAncestorDir(dir string, home cliproc.UserHome) error {
	for _, rel := range projectConfigPaths {
		if home.SkipsAncestorEntry(dir, rel) {
			continue
		}
		if err := checkConfigPath(dir, rel, true); err != nil {
			return err
		}
	}
	return nil
}

// checkConfigPath fails when dir holds rel. In an ancestor directory a
// `.opencode` that holds only the installer's `bin` is not configuration.
func checkConfigPath(dir, rel string, ancestor bool) error {
	path := filepath.Join(dir, rel)
	_, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
		return nil
	case err != nil:
		return fail("config", "cannot inspect the workspace or its parent directories for OpenCode configuration paths", err)
	case ancestor && rel == ".opencode" && onlyInstaller(path):
		return nil
	case ancestor:
		return fail("config", "a parent directory of the workspace holds an OpenCode configuration path ("+rel+") that could widen permissions, add tools or plugins; remove it or use a workspace outside that directory", nil)
	}
	return fail("config", "the workspace holds an OpenCode configuration path ("+rel+") that could widen permissions, add tools or plugins, or redirect the provider; remove it or use another workspace", nil)
}

// onlyInstaller reports whether dir is a readable directory whose only entry
// is the installer's bin directory (or that is empty).
func onlyInstaller(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.Name() != installerDir || !entry.IsDir() {
			return false
		}
	}
	return true
}
