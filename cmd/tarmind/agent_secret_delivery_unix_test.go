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

// recordingClaude is a stand-in CLI. It records the environment of every probe,
// and the environment, argv, stdin and private HOME of every task, each under
// the first word of its task.
func recordingClaude(t *testing.T, records string) string {
	t.Helper()
	script := fmt.Sprintf(`#!/bin/sh
rec='%s'
case "$*" in
 *--version*) /usr/bin/env >>"$rec/probe.env"; echo '2.1.332 (Claude Code)'; exit;;
 *--help*) /usr/bin/env >>"$rec/probe.env"; echo '%s'; exit;;
esac
prompt=$(/bin/cat)
name=${prompt%%%%[!A-Z_]*}
/usr/bin/env >"$rec/$name.env"
printf '%%s\n' "$@" >"$rec/$name.argv"
printf '%%s' "$prompt" >"$rec/$name.stdin"
/usr/bin/find "$HOME" -type f -exec /bin/cat {} + >"$rec/$name.home"
printf '%%s\n' '{"type":"system","subtype":"init"}'
printf '%%s\n' '{"type":"result","subtype":"success","is_error":false,"structured_output":{"summary":"done","artifacts":[]}}'
`, records, fakeClaudeHelp)
	binary := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return binary
}

// deliveryGraph has two agents with their own key under the same variable, one
// without a key, and a loop whose test_command Gate records its environment.
func deliveryGraph(t *testing.T, workspace, records string) string {
	t.Helper()
	agentNode := func(id, task, extra string) string {
		return fmt.Sprintf("  %s:\n    type: agent\n    config:\n      adapter: claude\n      workspace: %q\n      task: %s\n%s", id, workspace, task, extra)
	}
	gate := fmt.Sprintf("/usr/bin/env >%q", filepath.Join(records, "gate.env"))
	text := "schema_version: 0\nid: delivery\ninputs: {}\nsecrets:\n  first: {secret_ref: env/TARMIND_TEST_FIRST}\n  second: {secret_ref: env/TARMIND_TEST_SECOND}\nnodes:\n" +
		agentNode("one", "ONE", "      secret_env: {ANTHROPIC_API_KEY: first}\n") +
		agentNode("two", "TWO", "      secret_env: {ANTHROPIC_API_KEY: second}\n") +
		agentNode("plain", "PLAIN", "") +
		agentNode("looped", "LOOPED", "      secret_env: {ANTHROPIC_API_KEY: first}\n      allowed_paths: [out]\n") +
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

// roadmap: F3.8-AC4
func TestOnlyTheAssignedAgentProcessGetsItsSecret(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the Claude Code adapter")
	t.Setenv("TARMIND_TEST_FIRST", firstLogin)
	t.Setenv("TARMIND_TEST_SECOND", secondLogin)
	workspace, records := canonicalDir(t), t.TempDir()
	isolationGit(t, workspace, "init", "-q")
	isolationGit(t, workspace, "commit", "--allow-empty", "-qm", "base")
	exit, out, errOut := cli(t, "run", deliveryGraph(t, workspace, records), "--adapter", "claude", "--claude-bin", recordingClaude(t, records), "--json")
	if exit != 0 {
		t.Fatalf("exit=%d out=%s err=%s", exit, out, errOut)
	}
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(records, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	for name, value := range map[string]string{"ONE": firstLogin, "TWO": secondLogin, "LOOPED": firstLogin} {
		if !strings.Contains(read(name+".env"), "\nANTHROPIC_API_KEY="+value+"\n") && !strings.HasPrefix(read(name+".env"), "ANTHROPIC_API_KEY="+value+"\n") {
			t.Errorf("%s did not get its own key", name)
		}
	}
	others := []string{"probe.env", "PLAIN.env", "gate.env"}
	for _, name := range []string{"ONE", "TWO", "LOOPED", "PLAIN"} {
		others = append(others, name+".argv", name+".stdin", name+".home")
	}
	for _, name := range others {
		if text := read(name); strings.Contains(text, "-fake-") || strings.Contains(text, "ANTHROPIC_API_KEY") {
			t.Errorf("%s holds a key", name)
		}
	}
	if strings.Contains(out+errOut, firstLogin) || strings.Contains(out+errOut, secondLogin) {
		t.Error("CLI output holds a key")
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
