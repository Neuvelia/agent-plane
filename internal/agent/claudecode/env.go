package claudecode

import (
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// arguments is the exact argv of one invocation for the authentication mode;
// the task never appears here. Bash is deliberately absent from --tools (plan
// D4, fallback a): the CLI has no OS sandbox by default, so only workspace
// file tools are enabled until the spike confirms a sandbox. No bypass,
// dangerous-skip or background flag may ever be added.
// ASSUMED(spike): every flag, its value and `--permission-prompts none`
// combined with `acceptEdits` (whatever would prompt is denied).
func arguments(mode authMode) []string {
	return append([]string{
		"-p",
		"--output-format", "stream-json", "--verbose", "--input-format", "text",
		"--json-schema", resultSchema,
		"--no-session-persistence",
		"--permission-mode", "acceptEdits", "--permission-prompts", "none",
		"--tools", "Read,Edit,Write,Glob,Grep",
		"--strict-mcp-config", "--disable-slash-commands",
	}, isolationArguments[mode]...)
}

// isolationArguments are the configuration-isolation flags per mode (ADR-0051
// D3 as amended by ADR-0081 D2). `--bare` skips hooks, plugins, keychain reads
// and CLAUDE.md, and its help text of Claude Code 2.1.355 says it reads only
// ANTHROPIC_API_KEY or an apiKeyHelper ("OAuth and keychain are never read"),
// so the account-token mode uses the ADR-0051 reserve instead: no settings
// source at all, next to the --strict-mcp-config every mode passes.
// ASSUMED(spike): `--bare` also skips hooks, plugins and CLAUDE.md in a real
// run, and `--setting-sources ""` loads no user, project or local
// settings file (and so no hook, plugin or permission rule from them).
var isolationArguments = map[authMode][]string{
	apiKeyMode:       {"--bare"},
	accountTokenMode: {"--setting-sources", ""},
}

// authMode is how the child authenticates (ADR-0081 D3).
type authMode int

const (
	// apiKeyMode is the ADR-0051 D6 default: ANTHROPIC_API_KEY, if named, and
	// --bare. It is also the mode when no credential is named.
	apiKeyMode authMode = iota
	// accountTokenMode delivers a Claude account token (`claude setup-token`)
	// named as CLAUDE_CODE_OAUTH_TOKEN.
	accountTokenMode
)

const (
	apiKeyName       = "ANTHROPIC_API_KEY"
	accountTokenName = "CLAUDE_CODE_OAUTH_TOKEN"
)

// authModeFor picks the mode from the names alone, before any value is read:
// naming the account token selects accountTokenMode; naming it together with
// the API key is refused, because which one the CLI would use is its own
// precedence (an API key decides before a claude.ai login) and not visible in
// the graph.
func authModeFor(refs []string) (authMode, error) {
	if !slices.Contains(refs, accountTokenName) {
		return apiKeyMode, nil
	}
	if slices.Contains(refs, apiKeyName) {
		return apiKeyMode, fail("environment", "environment_refs name both "+apiKeyName+" and "+accountTokenName+"; name exactly one: the API key or the Claude account token from `claude setup-token`", nil)
	}
	return accountTokenMode, nil
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// reservedEnvironment names are owned by the adapter; environment_refs may not
// override them.
var reservedEnvironment = map[string]bool{
	"HOME": true, "CLAUDE_CONFIG_DIR": true,
	"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": true, "DISABLE_AUTOUPDATER": true,
	"CLAUDE_CODE_DISABLE_CLAUDE_MDS": true,
}

// environment resolves environment_refs, the only caller-controlled source of
// child variables.
func environment(refs []string) ([]string, error) {
	env := make([]string, 0, len(refs)+4)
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

// privateVars are the variables the adapter points into its private HOME
// (plan D5).
var privateVars = cliproc.DirVars{{Name: "HOME"}, {Name: "CLAUDE_CONFIG_DIR", Sub: "config"}}

// adapterEnvironment is the fixed adapter-owned part of the environment: a
// private HOME and config directory (plan D5) and telemetry/updater switches.
// ASSUMED(spike): these variable names are honored by the CLI, and a private
// HOME keeps every config write out of the workspace.
func adapterEnvironment(home string) []string {
	return append([]string{
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"DISABLE_AUTOUPDATER=1",
	}, privateVars.Environment(home)...)
}

// modeEnvironment is the adapter-owned environment of an invocation: the
// fixed part plus, without --bare, the switch that keeps project and user
// CLAUDE.md files out of the session as --bare does (ADR-0081 D2).
// ASSUMED(spike): CLAUDE_CODE_DISABLE_CLAUDE_MDS is read by the CLI; the name
// is taken from the strings of the Claude Code 2.1.355 binary, not from a run.
func modeEnvironment(mode authMode, home string) []string {
	env := adapterEnvironment(home)
	if mode == accountTokenMode {
		env = append(env, "CLAUDE_CODE_DISABLE_CLAUDE_MDS=1")
	}
	return env
}

// newPrivateHome creates a private temporary HOME outside the workspace. The
// caller removes it after the run. An empty workspace skips the containment
// check (capability probes have no workspace).
func newPrivateHome(workspace string) (string, error) {
	home, err := cliproc.NewPrivateDir("tarmind-claude-", workspace, privateVars)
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
