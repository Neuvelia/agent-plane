package cursor

import (
	"errors"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// arguments is the exact argv of one invocation; the task never appears here.
// The permission boundary is the private cli-config.json (permissions.go), not
// a flag: --force means "allow unless denied", so its deny list is the whole
// boundary. Never add --yolo, --approve-mcps, --sandbox disabled,
// --stream-partial-output or --api-key (the key travels only through
// environment_refs or secret_env), and never put task text here.
// ASSUMED(spike): every flag and its value, that the prompt is read from stdin
// when no positional prompt is given, that --trust persists only in the private
// HOME, and that --sandbox enabled is honoured headless on Linux (a forum
// report says it ignored sandbox.json there).
func arguments() []string {
	return []string{
		"-p",
		"--output-format", "stream-json",
		"--force",
		"--trust",
		"--sandbox", "enabled",
	}
}

// reservedEnvironment names are owned by the adapter; neither environment_refs
// nor secret_env may override them.
var reservedEnvironment = map[string]bool{"HOME": true, "CURSOR_CONFIG_DIR": true}

// loginKeyName is the variable the CLI's API key travels in (ADR-0053 D5).
const loginKeyName = "CURSOR_API_KEY"

// environment builds the caller-controlled child variables: environment_refs
// and the granted secret_env values.
func environment(refs []string, granted secrets.Env) ([]string, error) {
	return cliproc.Environment{Refs: refs, Secrets: granted, Reserved: reservedEnvironment}.Build(fail)
}

// privateVars are the variables the adapter points into its private HOME.
// CURSOR_CONFIG_DIR is where permissions.go writes cli-config.json.
// ASSUMED(spike): the CLI reads its configuration from ~/.cursor (and honours
// CURSOR_CONFIG_DIR), and a private HOME keeps every write out of the workspace.
var privateVars = cliproc.DirVars{{Name: "HOME"}, {Name: "CURSOR_CONFIG_DIR", Sub: ".cursor"}}

// adapterEnvironment is the fixed adapter-owned part of the environment: the
// private HOME and config directory. No telemetry or updater switch is known
// yet; finding them is a spike item.
func adapterEnvironment(home string) []string {
	return privateVars.Environment(home)
}

// newPrivateHome creates a private temporary HOME outside the workspace. The
// caller removes it after the run. An empty workspace skips the containment
// check (capability probes have no workspace).
func newPrivateHome(workspace string) (string, error) {
	home, err := cliproc.NewPrivateDir("tarmind-cursor-", workspace, privateVars)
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
