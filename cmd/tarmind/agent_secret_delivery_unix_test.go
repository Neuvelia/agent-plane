//go:build unix

package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/secrets"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

const (
	firstLogin  = "sk-ant-fake-first-login"
	secondLogin = "sk-ant-fake-second-login"
)

// loginCase is one adapter's stand-in CLI and the login variable a graph names
// for it.
type loginCase struct {
	adapter, variable string
	version, help     string
	// result is what the stand-in prints for a task: a successful run in the
	// adapter's own record shapes.
	result []string
	// flags are the adapter's extra `run` flags.
	flags []string
	// runnerOwn are login variables set in the runner itself, which no process
	// may receive.
	runnerOwn []string
}

const doneStructured = `{"type":"result","subtype":"success","is_error":false,"structured_output":{"summary":"done","artifacts":[]}}`

func loginCases() []loginCase {
	copilot := loginCase{
		adapter: "copilot", version: "0.0.354", help: fakeCopilotHelp,
		result: []string{
			`{"type":"session.start","data":{}}`,
			`{"type":"assistant.message","data":{"content":"{\"summary\":\"done\",\"artifacts\":[]}"}}`,
			`{"type":"session.idle","data":{}}`,
		},
		runnerOwn: []string{"COPILOT_GITHUB_TOKEN", "GH_TOKEN"},
	}
	token, fallback := copilot, copilot
	token.variable, fallback.variable = "COPILOT_GITHUB_TOKEN", "GH_TOKEN"
	return []loginCase{
		{adapter: "claude", variable: "ANTHROPIC_API_KEY", version: "2.1.332 (Claude Code)", help: fakeClaudeHelp,
			result: []string{`{"type":"system","subtype":"init"}`, doneStructured}, runnerOwn: []string{"ANTHROPIC_API_KEY"}},
		{adapter: "cursor-agent", variable: "CURSOR_API_KEY", version: "2025.10.02-abc123", help: fakeCursorHelp,
			result: []string{
				`{"type":"system","subtype":"init"}`,
				`{"type":"result","subtype":"success","is_error":false,"result":"{\"summary\":\"done\",\"artifacts\":[]}"}`,
			}, runnerOwn: []string{"CURSOR_API_KEY"}},
		{adapter: "gemini", variable: "GEMINI_API_KEY", version: "0.20.0", help: fakeGeminiHelp,
			result: []string{
				`{"type":"init"}`,
				`{"type":"message","role":"assistant","content":"{\"summary\":\"done\",\"artifacts\":[]}"}`,
				`{"type":"result","status":"success"}`,
			}, runnerOwn: []string{"GEMINI_API_KEY"}},
		{adapter: "grok", variable: "XAI_API_KEY", version: "grok 1.0.92", help: fakeGrokHelp,
			result: []string{`{"type":"system","subtype":"init"}`, doneStructured}, runnerOwn: []string{"XAI_API_KEY"}},
		token,
		fallback,
		{adapter: "opencode", variable: "OPENROUTER_API_KEY", version: "1.0.150", help: fakeOpenCodeHelp,
			result: []string{
				`{"type":"step_start","part":{}}`,
				`{"type":"text","part":{"type":"text","text":"{\"summary\":\"done\",\"artifacts\":[]}"}}`,
				`{"type":"step_finish","part":{"reason":"stop"}}`,
			}, flags: []string{"--opencode-model", "openrouter/vendor/model"}, runnerOwn: []string{"OPENROUTER_API_KEY"}},
	}
}

// recordingCLI is a stand-in CLI. It records the environment of every probe,
// and the environment, argv, stdin and private HOME of every task, each under
// the first word of its task.
func recordingCLI(t *testing.T, records string, c loginCase) string {
	t.Helper()
	printed := ""
	for _, line := range c.result {
		printed += "printf '%s\\n' '" + line + "'\n"
	}
	script := fmt.Sprintf(`#!/bin/sh
rec='%s'
case "$*" in
 *--version*) /usr/bin/env >>"$rec/probe.env"; echo '%s'; exit;;
 *--help*) /usr/bin/env >>"$rec/probe.env"; echo '%s'; exit;;
esac
prompt=$(/bin/cat)
name=${prompt%%%%[!A-Z_]*}
/usr/bin/env >"$rec/$name.env"
printf '%%s\n' "$@" >"$rec/$name.argv"
printf '%%s' "$prompt" >"$rec/$name.stdin"
/usr/bin/find "$HOME" -type f -exec /bin/cat {} + >"$rec/$name.home"
`, records, c.version, c.help) + printed
	binary := filepath.Join(t.TempDir(), c.adapter)
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return binary
}

// deliveryGraph has two agents with their own key under the same variable, one
// without a key, and a loop whose test_command Gate records its environment.
func deliveryGraph(t *testing.T, c loginCase, workspace, records string) string {
	t.Helper()
	agentNode := func(id, task, extra string) string {
		return fmt.Sprintf("  %s:\n    type: agent\n    config:\n      adapter: %s\n      workspace: %q\n      task: %s\n%s", id, c.adapter, workspace, task, extra)
	}
	key := func(secret string) string { return fmt.Sprintf("      secret_env: {%s: %s}\n", c.variable, secret) }
	gate := fmt.Sprintf("/usr/bin/env >%q", filepath.Join(records, "gate.env"))
	text := "schema_version: 0\nid: delivery\ninputs: {}\nsecrets:\n  first: {secret_ref: env/TARMIND_TEST_FIRST}\n  second: {secret_ref: env/TARMIND_TEST_SECOND}\nnodes:\n" +
		agentNode("one", "ONE", key("first")) +
		agentNode("two", "TWO", key("second")) +
		agentNode("plain", "PLAIN", "") +
		agentNode("looped", "LOOPED", key("first")+"      allowed_paths: [out]\n") +
		"    outputs:\n      summary: {type: string, required: true}\n    loop:\n      max_attempts: 1\n      gate:\n        inputs:\n          candidate: {type: string, required: true}\n" +
		fmt.Sprintf("        config: {check_id: env, kind: test_command, input: candidate, command: /bin/sh, args: [\"-c\", %q], cwd: %q, side_effects: none}\n", gate, workspace) +
		"      bindings:\n        - {from: candidate.outputs.summary, to: gate.inputs.candidate}\n" +
		"edges: []\noutputs: {}\n"
	path := filepath.Join(t.TempDir(), "graph.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// runLogin runs the delivery graph with the case's stand-in CLI and returns the
// workspace and the directory the stand-in recorded into.
func runLogin(t *testing.T, c loginCase) (workspace, records string, exit int, output string) {
	t.Helper()
	workspace, records = canonicalDir(t), t.TempDir()
	isolationGit(t, workspace, "init", "-q")
	isolationGit(t, workspace, "commit", "--allow-empty", "-qm", "base")
	args := []string{"run", deliveryGraph(t, c, workspace, records), "--adapter", c.adapter, "--" + c.adapter + "-bin", recordingCLI(t, records, c), "--json"}
	exit, out, errOut := cli(t, append(args, c.flags...)...)
	return workspace, records, exit, out + errOut
}

func readRecorded(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// filesText is the content of every file below dir outside Git's own.
func filesText(t *testing.T, dir string) string {
	t.Helper()
	text := ""
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case entry.IsDir() && entry.Name() == ".git":
			return filepath.SkipDir
		case !entry.IsDir():
			text += readRecorded(t, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// roadmap: F3.8-AC4
func TestOnlyTheAssignedAgentProcessGetsItsSecret(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the CLI Agent adapters")
	for _, c := range loginCases() {
		t.Run(c.adapter+"/"+c.variable, func(t *testing.T) { requireAssignedDelivery(t, c) })
	}
}

func requireAssignedDelivery(t *testing.T, c loginCase) {
	t.Setenv("TARMIND_TEST_FIRST", firstLogin)
	t.Setenv("TARMIND_TEST_SECOND", secondLogin)
	for _, variable := range c.runnerOwn {
		t.Setenv(variable, "sk-ant-fake-runner-own")
	}
	workspace, records, exit, output := runLogin(t, c)
	if exit != 0 {
		t.Fatalf("exit=%d out=%s", exit, output)
	}
	read := func(name string) string { return readRecorded(t, filepath.Join(records, name)) }
	for name, value := range map[string]string{"ONE": firstLogin, "TWO": secondLogin, "LOOPED": firstLogin} {
		env := "\n" + read(name+".env")
		if !strings.Contains(env, "\n"+c.variable+"="+value+"\n") || strings.Count(env, "-fake-") != 1 {
			t.Errorf("%s did not get its own key, once, under %s", name, c.variable)
		}
	}
	others := []string{"probe.env", "PLAIN.env", "gate.env"}
	for _, name := range []string{"ONE", "TWO", "LOOPED", "PLAIN"} {
		others = append(others, name+".argv", name+".stdin", name+".home")
	}
	for _, name := range others {
		if text := read(name); strings.Contains(text, "-fake-") || strings.Contains(text, c.variable+"=") {
			t.Errorf("%s holds a key", name)
		}
	}
	if strings.Contains(output+filesText(t, workspace), "-fake-") {
		t.Error("the CLI output or a workspace file holds a key")
	}
}

// A key that is unset or empty stops the run before any process of the CLI
// starts, also when the runner has a variable of the delivered name.
//
// roadmap: F3.8-AC4
func TestAMissingAgentKeyStartsNoCLI(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the CLI Agent adapters")
	for _, c := range loginCases() {
		for code, value := range map[string]*string{"secret_unresolved": nil, "secret_empty": new(string)} {
			t.Run(c.adapter+"/"+c.variable+"/"+code, func(t *testing.T) {
				t.Setenv(c.variable, "sk-ant-fake-runner-own")
				t.Setenv("TARMIND_TEST_SECOND", secondLogin)
				t.Setenv("TARMIND_TEST_FIRST", "")
				if value == nil {
					if err := os.Unsetenv("TARMIND_TEST_FIRST"); err != nil {
						t.Fatal(err)
					}
				}
				_, records, exit, output := runLogin(t, c)
				started, err := os.ReadDir(records)
				if exit == 0 || !strings.Contains(output, code) || err != nil || len(started) != 0 {
					t.Fatalf("exit=%d records=%d err=%v out=%s", exit, len(started), err, output)
				}
			})
		}
	}
}

// An agent that repeats its key in its progress text and its summary fails, and
// leaves no copy in the CLI output or the run store.
//
// roadmap: F3.8-AC7
func TestAnAgentThatRepeatsItsKeyIsMasked(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the Claude Code adapter")
	t.Setenv("TARMIND_TEST_FIRST", firstLogin)
	workspace, store := canonicalDir(t), t.TempDir()
	isolationGit(t, workspace, "init", "-q")
	isolationGit(t, workspace, "commit", "--allow-empty", "-qm", "base")
	binary := filepath.Join(t.TempDir(), "claude")
	script := "#!/bin/sh\ncase \"$*\" in\n *--version*) echo '2.1.332 (Claude Code)'; exit;;\n *--help*) echo '" + fakeClaudeHelp + "'; exit;;\nesac\ncat >/dev/null\n" +
		`printf '{"type":"assistant","message":{"id":"m","content":[{"type":"text","text":"key %s"}]}}\n' "$ANTHROPIC_API_KEY"` + "\n" +
		`printf '{"type":"result","subtype":"success","is_error":false,"structured_output":{"summary":"key %s","artifacts":[]}}\n' "$ANTHROPIC_API_KEY"` + "\n"
	graph := filepath.Join(t.TempDir(), "graph.yaml")
	text := fmt.Sprintf("schema_version: 0\nid: echo\ninputs: {}\nsecrets:\n  first: {secret_ref: env/TARMIND_TEST_FIRST}\nnodes:\n  one:\n    type: agent\n    config: {adapter: claude, workspace: %q, task: t, secret_env: {ANTHROPIC_API_KEY: first}}\n    outputs:\n      summary: {type: string, required: true}\nedges: []\noutputs:\n  said: {from: one.outputs.summary}\n", workspace)
	for path, content := range map[string]string{binary: script, graph: text} {
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	exit, out, errOut := cli(t, "run", graph, "--adapter", "claude", "--claude-bin", binary, "--json", "--record-values", "--store-dir", store)
	if exit == 0 || !strings.Contains(out, "key ") || !strings.Contains(out, "agent_output_holds_secret") {
		t.Fatalf("exit=%d out=%s err=%s", exit, out, errOut)
	}
	recorded := out + errOut
	err := filepath.WalkDir(store, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		recorded += string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, form := range secrets.Forms(firstLogin) {
		if strings.Contains(recorded, string(form)) {
			t.Fatalf("a form of the key was recorded (%d bytes)", len(form))
		}
	}
}
