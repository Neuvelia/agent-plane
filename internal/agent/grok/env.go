package grok

import (
	"errors"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// maxTurns bounds the agent's own turn loop inside one invocation. The node's
// correction loop (F1.6) stays the retry budget; this only stops a runaway turn.
const maxTurns = 50

// allowedTools is the file-tools-only allowlist (ADR-0055 D2): no Bash, no web
// tools, no MCP in v1. A tool_use of any other name fails the run with
// grok_permissions (progress.go).
// ASSUMED(spike): the built-in tool names, and that `--tools` hides every other
// tool from the model.
var allowedTools = []string{"Read", "Edit", "Write", "Glob", "Grep"}

// arguments is the exact argv of one invocation; the task never appears here.
// `--sandbox workspace` is defence in depth for the file tools, not the only
// boundary (ADR-0055 D2). Never add `--permission-mode bypassPermissions`,
// `--permission-mode auto`, `--sandbox off`, any `--dangerously-*` flag, a
// model or API key flag, or task text.
// ASSUMED(spike): every flag and value; that `-p` without a value reads the
// prompt from stdin; that `dontAsk` denies whatever is not pre-approved instead
// of prompting; that `workspace` confines writes to the working directory; and
// that `--no-telemetry` turns off telemetry and every remote feature beyond the
// model call (ADR-0055 D4).
func arguments() []string {
	return []string{
		"-p",
		"--output-format", "stream-json",
		"--json-schema", resultSchema,
		"--permission-mode", "dontAsk",
		"--sandbox", "workspace",
		"--max-turns", strconv.Itoa(maxTurns),
		"--tools", strings.Join(allowedTools, ","),
		"--no-telemetry",
	}
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// reservedEnvironment names are owned by the adapter; environment_refs may not
// override them.
// ASSUMED(spike): GROK_HOME and GROK_CONFIG_DIR relocate the CLI's
// configuration; a ref setting either would undo the private HOME.
var reservedEnvironment = map[string]bool{"HOME": true, "GROK_HOME": true, "GROK_CONFIG_DIR": true}

// compatibilitySwitches turn off the CLI's scanners for Claude Code and Cursor
// files, all on by default. The names are documented by the vendor
// (https://docs.grok.com/build/settings/reference). Unverified against a real
// CLI: that "false" is honoured with these flags.
var compatibilitySwitches = []string{
	"GROK_CLAUDE_SKILLS_ENABLED", "GROK_CLAUDE_RULES_ENABLED", "GROK_CLAUDE_AGENTS_ENABLED",
	"GROK_CLAUDE_MCPS_ENABLED", "GROK_CLAUDE_HOOKS_ENABLED",
	"GROK_CURSOR_SKILLS_ENABLED", "GROK_CURSOR_RULES_ENABLED", "GROK_CURSOR_AGENTS_ENABLED",
	"GROK_CURSOR_MCPS_ENABLED", "GROK_CURSOR_HOOKS_ENABLED",
}

// environment resolves environment_refs, the only caller-controlled source of
// child variables.
func environment(refs []string) ([]string, error) {
	env := make([]string, 0, len(refs)+1)
	seen := map[string]bool{}
	for _, name := range refs {
		if !envName.MatchString(name) || reservedEnvironment[name] || slices.Contains(compatibilitySwitches, name) {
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
// ASSUMED(spike): the CLI keeps its configuration, sessions, logs and caches
// under ~/.grok, so a private HOME keeps every write out of the workspace and
// away from the user's own configuration and sign-in.
var privateVars = cliproc.DirVars{{Name: "HOME"}}

// adapterEnvironment is the fixed adapter-owned part of the environment: the
// private HOME and the compatibility switches. Telemetry is switched off in argv
// (`--no-telemetry`).
func adapterEnvironment(home string) []string {
	env := privateVars.Environment(home)
	for _, name := range compatibilitySwitches {
		env = append(env, name+"=false")
	}
	return env
}

// newPrivateHome creates a private temporary HOME outside the workspace. The
// caller removes it after the run. An empty workspace skips the containment
// check (capability probes have no workspace).
func newPrivateHome(workspace string) (string, error) {
	home, err := cliproc.NewPrivateDir("tarmind-grok-", workspace, privateVars)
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
