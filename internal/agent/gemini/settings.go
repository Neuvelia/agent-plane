package gemini

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// allowedTools and excludedTools are the tool boundary written into the system
// settings: an allowlist of file tools (`tools.core`) and an explicit exclusion
// of every tool that runs commands, reaches the network or writes outside the
// workspace (`tools.exclude`). No Shell is allowed in v1 (a Shell node after the
// agent covers builds and tests in the graph).
// ASSUMED(spike): the settings schema (nested `tools.core` / `tools.exclude`),
// the built-in tool names (`grep_search` replaced `search_file_content` in newer
// versions, so both are listed), that the allowlist hides every other tool from
// the model, and that exclusion wins over `--approval-mode auto_edit`.
var (
	allowedTools  = []string{"read_file", "read_many_files", "list_directory", "glob", "search_file_content", "grep_search", "write_file", "replace"}
	excludedTools = []string{"run_shell_command", "web_fetch", "google_web_search", "save_memory"}
)

// settingsConfig renders the private system settings file.
// ASSUMED(spike): every key below. MCP is switched off by an empty allowlist and
// an empty server table, telemetry and usage statistics are off, the updater is
// off and YOLO mode is disabled by policy. GEMINI_CLI_SYSTEM_SETTINGS_PATH
// (the file location) is assumed to have the highest precedence, so a user or
// workspace `settings.json` cannot widen any of it; the spike must confirm that.
func settingsConfig() ([]byte, error) {
	return json.Marshal(map[string]any{
		"tools":      map[string]any{"core": allowedTools, "exclude": excludedTools},
		"mcp":        map[string]any{"allowed": []string{}},
		"mcpServers": map[string]any{},
		"telemetry":  map[string]any{"enabled": false},
		"privacy":    map[string]any{"usageStatisticsEnabled": false},
		"general":    map[string]any{"disableAutoUpdate": true, "disableUpdateNag": true},
		"security":   map[string]any{"disableYoloMode": true},
	})
}

// writeSettings writes the system settings file into the private home before
// the child starts and returns the exact bytes, which verifySettings compares
// after the run. The file is read-only (0400) so an ordinary write by the CLI
// or its file tools fails; that is the only protection the adapter can add
// (ASSUMED(spike): the CLI's file tools are confined to the workspace, so they
// cannot reach the private directory at all). A failure is reported without the
// path.
func writeSettings(home string) ([]byte, error) {
	data, err := settingsConfig()
	if err != nil {
		return nil, fail("environment", "cannot render the private settings file", err)
	}
	if err = os.MkdirAll(filepath.Join(home, settingsDir), 0o700); err != nil {
		return nil, fail("environment", "cannot create the private settings directory", err)
	}
	if err = os.WriteFile(settingsPath(home), data, 0o400); err != nil {
		return nil, fail("environment", "cannot write the private settings file", err)
	}
	return data, nil
}

// verifySettings fails with gemini_permissions when the private settings file
// is missing or differs from what writeSettings wrote: the agent (or the CLI)
// rewrote its own boundary. It runs on every exit path once the child has run.
func verifySettings(home string, want []byte) error {
	got, err := os.ReadFile(settingsPath(home))
	if err != nil || !bytes.Equal(got, want) {
		return fail("permissions", "the private settings file was removed or changed during the run; details withheld", nil)
	}
	return nil
}

// workspaceConfigFiles are workspace paths the CLI may read that could widen
// permissions, run commands, load extensions or redirect the API endpoint, none
// of which the private system settings may be overridable by. A workspace
// holding one fails with gemini_workspace_config. GEMINI.md and other context
// files are not here because they are untrusted context, not configuration.
// ASSUMED(spike): `.gemini/settings.json` can carry hooks and tool settings;
// `.gemini/extensions`, `.gemini/commands` and `.gemini/policies` can add tools,
// commands or policy rules; `.env` and `.gemini/.env` are loaded into the CLI's
// environment (an endpoint or auth override). The spike decides the final list
// (and whether the CLI also looks in ancestor directories of the workspace).
var workspaceConfigFiles = []string{
	".gemini/settings.json",
	".gemini/extensions",
	".gemini/commands",
	".gemini/policies",
	".gemini/.env",
	".env",
}

// checkWorkspaceConfig fails when the workspace holds a Gemini configuration
// path that could widen the private settings. An unreadable location fails too:
// the check must not pass on a guess. A path below a regular file (ENOTDIR)
// cannot hold the entry and counts as absent.
func checkWorkspaceConfig(root string) error {
	for _, rel := range workspaceConfigFiles {
		_, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel)))
		switch {
		case err == nil:
			return fail("workspace_config", "the workspace holds a Gemini configuration path ("+rel+") that could widen permissions, run commands or load extensions; remove it or use another workspace", nil)
		case !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
			return fail("workspace_config", "cannot inspect the workspace for Gemini configuration paths", err)
		}
	}
	return nil
}
