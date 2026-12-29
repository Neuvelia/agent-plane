package copilot

import (
	"errors"
	"os"
	"regexp"
	"strings"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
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

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// reservedEnvironment names are owned by the adapter or would widen its
// boundary; environment_refs may not name them.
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

// environment resolves environment_refs, the only caller-controlled source of
// child variables. The token (COPILOT_GITHUB_TOKEN or GH_TOKEN, D2) arrives
// only this way.
func environment(refs []string) ([]string, error) {
	env := make([]string, 0, len(refs)+3)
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
