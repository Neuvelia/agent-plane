package gemini

import (
	"errors"
	"path/filepath"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// arguments is the exact argv of one invocation; the task never appears here.
// The permission boundary is the private system settings file (settings.go),
// not a flag. Never add --yolo, -y, --approval-mode yolo, a --sandbox override,
// --allowed-mcp-server-names, --stream-partial-output or an API key flag (the
// key travels only through environment_refs or secret_env), and never put task
// text here.
// ASSUMED(spike): every flag and its value; that `-p` without a value reads the
// prompt from stdin (the real CLI may need `-p ""` or may append stdin to the
// prompt); that `auto_edit` auto-approves file edits headless and nothing
// else; that `--extensions none` disables every extension; and that omitting
// --model selects a working default.
func arguments() []string {
	return []string{
		"-p",
		"--output-format", "stream-json",
		"--approval-mode", "auto_edit",
		"--extensions", "none",
	}
}

// settingsPathVar names the variable that points the CLI at the system
// settings file the adapter writes.
const settingsPathVar = "GEMINI_CLI_SYSTEM_SETTINGS_PATH"

// reservedEnvironment names are owned by the adapter; neither environment_refs
// nor secret_env may override them.
// ASSUMED(spike): GEMINI_CLI_HOME relocates the CLI's home and
// GEMINI_CLI_SYSTEM_DEFAULTS_PATH names a lower-precedence settings file; both
// would undo the private directory or the settings if a ref could set them.
var reservedEnvironment = map[string]bool{
	"HOME":                            true,
	"GEMINI_CLI_HOME":                 true,
	settingsPathVar:                   true,
	"GEMINI_CLI_SYSTEM_DEFAULTS_PATH": true,
}

// loginKeyName is the variable the CLI's API key travels in (ADR-0054 D3).
const loginKeyName = "GEMINI_API_KEY"

// environment builds the caller-controlled child variables: environment_refs
// and the granted secret_env values.
func environment(refs []string, granted secrets.Env) ([]string, error) {
	return cliproc.Environment{Refs: refs, Secrets: granted, Reserved: reservedEnvironment}.Build(fail)
}

// privateVars are the variables the adapter points into its private HOME.
// ASSUMED(spike): the CLI keeps its configuration and state under ~/.gemini, so
// a private HOME keeps every write out of the workspace.
var privateVars = cliproc.DirVars{{Name: "HOME"}}

// settingsDir and settingsFile locate the adapter's system settings file inside
// the private HOME. It sits outside ~/.gemini and outside the workspace.
const (
	settingsDir  = "system"
	settingsFile = "settings.json"
)

func settingsPath(home string) string {
	return filepath.Join(home, settingsDir, settingsFile)
}

// adapterEnvironment is the fixed adapter-owned part of an invocation's
// environment: the private HOME and the system settings path. No telemetry or
// updater environment switch is known yet; the settings file carries them
// (ASSUMED(spike)).
func adapterEnvironment(home string) []string {
	return append(privateVars.Environment(home), settingsPathVar+"="+settingsPath(home))
}

// probeEnvironment is the environment of a capability probe: only the private
// HOME, since a probe has no settings file.
func probeEnvironment(home string) []string {
	return privateVars.Environment(home)
}

// newPrivateHome creates a private temporary HOME outside the workspace. The
// caller removes it after the run. An empty workspace skips the containment
// check (capability probes have no workspace).
func newPrivateHome(workspace string) (string, error) {
	home, err := cliproc.NewPrivateDir("tarmind-gemini-", workspace, privateVars)
	if err != nil {
		return "", privateFailure(err)
	}
	return home, nil
}

// removePrivate deletes a private home created by newPrivateHome. The message
// never carries the path or the underlying error text.
func removePrivate(home string) error {
	if err := cliproc.RemovePrivateDir(home); err != nil {
		return privateFailure(err)
	}
	return nil
}

// privateFailure reports a private directory failure under its stage's code.
func privateFailure(err error) error {
	var typed *cliproc.PrivateDirError
	if errors.As(err, &typed) {
		return fail(string(typed.Stage), typed.Message, typed.Cause)
	}
	return fail("environment", "private home directory failed", err)
}

// within reports whether path equals root or lies below it, lexically.
func within(root, path string) bool { return cliproc.Within(root, path) }
