package gemini

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// arguments is the exact argv of one invocation; the task never appears here.
// The permission boundary is the private system settings file (settings.go),
// not a flag. Never add --yolo, -y, --approval-mode yolo, a --sandbox override,
// --allowed-mcp-server-names, --stream-partial-output or an API key flag (the
// key travels only through environment_refs), and never put task text here.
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

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// settingsPathVar names the variable that points the CLI at the system
// settings file the adapter writes.
const settingsPathVar = "GEMINI_CLI_SYSTEM_SETTINGS_PATH"

// reservedEnvironment names are owned by the adapter; environment_refs may not
// override them.
// ASSUMED(spike): GEMINI_CLI_HOME relocates the CLI's home and
// GEMINI_CLI_SYSTEM_DEFAULTS_PATH names a lower-precedence settings file; both
// would undo the private directory or the settings if a ref could set them.
var reservedEnvironment = map[string]bool{
	"HOME":                            true,
	"GEMINI_CLI_HOME":                 true,
	settingsPathVar:                   true,
	"GEMINI_CLI_SYSTEM_DEFAULTS_PATH": true,
}

// environment resolves environment_refs, the only caller-controlled source of
// child variables.
func environment(refs []string) ([]string, error) {
	env := make([]string, 0, len(refs)+2)
	seen := map[string]bool{}
	for _, name := range refs {
		if !envName.MatchString(name) || reservedEnvironment[name] {
			return nil, fail("environment", "environment_refs must contain valid, non-reserved variable names", nil)
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		value, ok := os.LookupEnv(name)
		if !ok || strings.ContainsRune(value, 0) {
			return nil, fail("environment", "referenced environment variable is missing or invalid", nil)
		}
		env = append(env, name+"="+value)
	}
	return env, nil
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
