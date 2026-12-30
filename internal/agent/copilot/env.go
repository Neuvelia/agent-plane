package copilot

import (
	"errors"
	"slices"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// promptFromStdin is the fixed value of -p: it tells the CLI to read the prompt
// from stdin. It is an adapter constant, never task text.
// ASSUMED(spike): `-p -` reads the prompt from stdin. If the real CLI cannot,
// the spike decides between a prompt file in the private HOME and another
// form; task text must never move into argv.
const promptFromStdin = "-"

// arguments is the exact argv of one invocation; the task never appears here.
// The permission boundary is these flags: file writes are allowed, the shell
// tool and the GitHub MCP server are denied (a deny rule wins over an allow
// rule), the built-in MCP servers are disabled (D3), and the system temporary
// directory, where the private HOME lives, is not reachable by the file tools.
// Never add --allow-all-tools, --allow-all-paths, --allow-all, --yolo, an
// --allow-tool 'shell...' rule, --allow-all-urls, --allow-url, --add-dir, any
// MCP enable flag (--additional-mcp-config, --enable-all-github-mcp-tools,
// --add-github-mcp-tool, --add-github-mcp-toolset), --agent, --model, --resume
// or --continue, and never put task text here.
// ASSUMED(spike): every flag and its value; that `write` covers the file edit
// tools; that `--deny-tool shell` denies every shell command; that the deny
// rules are session-only and are never written to the private configuration.
func arguments() []string {
	return []string{
		"-p", promptFromStdin,
		"--output-format", "json",
		"--allow-tool", "write",
		"--deny-tool", "shell",
		"--deny-tool", "github-mcp-server",
		mcpSwitch,
		"--disallow-temp-dir",
		"--no-auto-update",
	}
}

// reservedEnvironment names are owned by the adapter or would widen its
// boundary; neither environment_refs nor secret_env may name them.
// ASSUMED(spike): COPILOT_ALLOW_ALL is the environment form of
// --allow-all-tools, and COPILOT_HOME relocates the configuration directory;
// either would undo the argv boundary or the private directory.
var reservedEnvironment = map[string]bool{
	"HOME":              true,
	"XDG_CONFIG_HOME":   true,
	"XDG_STATE_HOME":    true,
	"COPILOT_HOME":      true,
	"COPILOT_ALLOW_ALL": true,
}

// tokenName and fallbackTokenName are the variables the CLI reads its token
// from (ADR-0056 D2).
const (
	tokenName         = "COPILOT_GITHUB_TOKEN"
	fallbackTokenName = "GH_TOKEN"
)

// environment builds the caller-controlled child variables: environment_refs
// and the granted secret_env values. The token arrives only this way.
func environment(refs []string, granted secrets.Env) ([]string, error) {
	if err := oneToken(refs, granted.Names()); err != nil {
		return nil, err
	}
	return cliproc.Environment{Refs: refs, Secrets: granted, Reserved: reservedEnvironment}.Build(fail)
}

// oneToken refuses, for a node with a token from secret_env, naming both token
// variables: which one the CLI would use is its own precedence and not visible
// in the graph (ADR-0101). environment_refs alone keep their meaning.
func oneToken(refs, secretNames []string) error {
	names := slices.Concat(refs, secretNames)
	if len(secretNames) == 0 || !slices.Contains(names, tokenName) || !slices.Contains(names, fallbackTokenName) {
		return nil
	}
	return fail("environment", "environment_refs and secret_env together name both "+tokenName+" and "+fallbackTokenName+"; name exactly one token", nil)
}

// privateVars are the variables the adapter points into its private HOME.
// ASSUMED(spike): the CLI keeps its configuration, session state and logs under
// ~/.copilot, or under $XDG_CONFIG_HOME and $XDG_STATE_HOME when they are set,
// so pointing all three into the private directory keeps every write out of
// the workspace and out of the real user configuration.
var privateVars = cliproc.DirVars{{Name: "HOME"}, {Name: "XDG_CONFIG_HOME", Sub: ".config"}, {Name: "XDG_STATE_HOME", Sub: ".local/state"}}

// adapterEnvironment is the fixed adapter-owned part of an invocation's (and a
// probe's) environment: the private HOME and XDG directories. No telemetry
// switch is known yet; finding one is a spike item.
func adapterEnvironment(home string) []string {
	return privateVars.Environment(home)
}

// newPrivateHome creates a private temporary HOME outside the workspace. The
// caller removes it after the run. An empty workspace skips the containment
// check (capability probes have no workspace).
func newPrivateHome(workspace string) (string, error) {
	home, err := cliproc.NewPrivateDir("tarmind-copilot-", workspace, privateVars)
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
