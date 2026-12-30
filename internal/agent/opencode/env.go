package opencode

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// arguments is the exact argv of one invocation; the task never appears here.
// The permission boundary is the private config file (config.go), not a flag.
// Never add --dangerously-skip-permissions, --attach, --share, --port, the
// `serve` subcommand, a positional message or an API key flag (the key travels
// only through environment_refs or secret_env), and never put task text here. The model is a
// validated PROVIDER/MODEL name (ValidateModel), so it cannot be read as a flag.
// ASSUMED(spike): `opencode run` without a positional message reads the whole
// prompt from stdin; `--format json` selects the JSON event stream; `--model`
// takes PROVIDER/MODEL.
func arguments(model string) []string {
	return []string{"run", "--format", "json", "--model", model}
}

// modelPattern is the accepted shape of --opencode-model: a lower-case provider
// ID, a slash and a model ID that may itself hold slashes (an aggregator such as
// openrouter names models as vendor/model). Neither part may start with a
// dash, and no whitespace or control character is allowed.
// ASSUMED(spike): OpenCode provider IDs are lower-case [a-z0-9._-] and model IDs
// fit the second part.
var modelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}/[A-Za-z0-9][A-Za-z0-9._:@+/-]{0,191}$`)

// errModel is the cause of every rejected model name.
var errModel = errors.New("model must be PROVIDER/MODEL, for example a provider ID, a slash and a model ID, with no spaces")

// ValidateModel reports whether model is a PROVIDER/MODEL name the adapter can
// pass as one argv element. The composition root uses it to reject a bad
// --opencode-model before any run starts; Execute checks it again.
func ValidateModel(model string) error {
	if !modelPattern.MatchString(model) || strings.Contains(model, "//") || strings.HasSuffix(model, "/") {
		return errModel
	}
	return nil
}

// configPathVar names the variable that points the CLI at the private config
// file the adapter writes.
// ASSUMED(spike): OPENCODE_CONFIG names a config file merged above the global
// config and, per the documented order, above the project config (the spike must
// confirm the precedence; ADR-0057).
const configPathVar = "OPENCODE_CONFIG"

// fixedEnvironment are adapter constants that switch off behaviour the private
// config may not cover: the updater, default plugins and LSP server downloads.
// ASSUMED(spike): the variable names and that "1" enables them.
var fixedEnvironment = []string{
	"OPENCODE_DISABLE_AUTOUPDATE=1",
	"OPENCODE_DISABLE_DEFAULT_PLUGINS=1",
	"OPENCODE_DISABLE_LSP_DOWNLOAD=1",
}

// reservedPrefixes are owned by the adapter: neither environment_refs nor
// secret_env may name any variable starting with one. Every OPENCODE_* variable is reserved because
// several of them (OPENCODE_CONFIG, OPENCODE_CONFIG_DIR, OPENCODE_CONFIG_CONTENT,
// OPENCODE_PERMISSION) replace or widen the private config; XDG_* would move the
// CLI's global config and data directories out of the private HOME.
var reservedPrefixes = []string{"OPENCODE_", "XDG_"}

// reservedEnvironment are reserved exact names.
var reservedEnvironment = map[string]bool{"HOME": true}

// loginKeyPattern is the shape of a provider's API key variable, which depends
// on the model: an upper-case provider name and the suffix _API_KEY. Variables
// that move the CLI's configuration, its endpoint or what it loads do not end
// so; a name the adapter owns is refused too.
var loginKeyPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]*_API_KEY$`)

// environment builds the caller-controlled child variables: environment_refs
// and the granted secret_env values.
func environment(refs []string, granted secrets.Env) ([]string, error) {
	return cliproc.Environment{
		Refs: refs, Secrets: granted, Reserved: reservedEnvironment, ReservedPrefixes: reservedPrefixes,
		Owned: " (HOME, OPENCODE_* and XDG_* are owned by the adapter)",
	}.Build(fail)
}

// reserved reports whether the adapter owns name.
func reserved(name string) bool {
	owned := func(prefix string) bool { return strings.HasPrefix(name, prefix) }
	return reservedEnvironment[name] || slices.ContainsFunc(reservedPrefixes, owned)
}

// privateVars are the variables the adapter points into its private HOME.
// ASSUMED(spike): with no XDG_* variable set the CLI keeps its global config,
// data (sessions, auth.json), cache and state under HOME, so a private HOME
// keeps every write out of the workspace and away from the user's real config.
var privateVars = cliproc.DirVars{{Name: "HOME"}}

// adapterEnvironment is the fixed adapter-owned part of an invocation's
// environment: the private HOME, the config path and the switches.
func adapterEnvironment(home string) []string {
	env := append(privateVars.Environment(home), configPathVar+"="+configPath(home))
	return append(env, fixedEnvironment...)
}

// probeEnvironment is the environment of a capability probe: the private HOME
// and the switches, without a config file.
func probeEnvironment(home string) []string {
	return append(privateVars.Environment(home), fixedEnvironment...)
}

// newPrivateHome creates a private temporary HOME outside the workspace. The
// caller removes it after the run. An empty workspace skips the containment
// check (capability probes have no workspace).
func newPrivateHome(workspace string) (string, error) {
	home, err := cliproc.NewPrivateDir("tarmind-opencode-", workspace, privateVars)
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
