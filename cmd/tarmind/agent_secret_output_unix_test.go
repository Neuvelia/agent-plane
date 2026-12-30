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

const outputLogin = "sk-ant-fake-output-check-login"

// answeringClaude is a stand-in CLI. The first word of a task picks its answer:
// ECHO returns the key, ENCODE its Base64 form, WRITE writes a file and returns
// the key, BOTH writes the key into a file and returns it, KEEP writes the key into a file and, as anything else, returns
// "NEXT plan". It records each task it got under that word.
func answeringClaude(t *testing.T, records string) string {
	t.Helper()
	script := fmt.Sprintf(`#!/bin/sh
rec='%s'
case "$*" in
 *--version*) echo '2.1.332 (Claude Code)'; exit;;
 *--help*) echo '%s'; exit;;
esac
prompt=$(/bin/cat)
name=${prompt%%%%[!A-Z]*}
printf '%%s' "$prompt" >"$rec/$name"
case "$name" in
 ECHO) said="key $ANTHROPIC_API_KEY";;
 ENCODE) said="key $(printf 'k=%%s' "$ANTHROPIC_API_KEY" | /usr/bin/base64)";;
 WRITE) /bin/mkdir -p out; echo clean >out/file; said="key $ANTHROPIC_API_KEY";;
 BOTH) /bin/mkdir -p out; printf '%%s' "$ANTHROPIC_API_KEY" >out/file; said="key $ANTHROPIC_API_KEY";;
 KEEP) /bin/mkdir -p out; printf '%%s' "$ANTHROPIC_API_KEY" >out/file; said="NEXT plan";;
 *) said="NEXT plan";;
esac
printf '%%s\n' '{"type":"system","subtype":"init"}'
printf '{"type":"result","subtype":"success","is_error":false,"structured_output":{"summary":"%%s","artifacts":[]}}\n' "$said"
`, records, fakeClaudeHelp)
	binary := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return binary
}

// planChain is an agent that holds a key and gets the task first, whose summary
// is the task of a second agent. loop is appended to the first node.
func planChain(t *testing.T, workspace, first, config, loop string) string {
	t.Helper()
	units := ""
	if loop != "" {
		units = "units: [plan]\n"
	}
	text := "schema_version: 0\nid: chain\n" + units + "inputs: {}\nsecrets:\n  login: {secret_ref: env/TARMIND_TEST_LOGIN}\nnodes:\n" +
		fmt.Sprintf("  plan:\n    type: agent\n    config:\n      adapter: claude\n      workspace: %q\n      task: %s\n      secret_env: {ANTHROPIC_API_KEY: login}\n%s", workspace, first, config) +
		"    outputs:\n      summary: {type: string, required: true}\n" + loop +
		fmt.Sprintf("  build:\n    type: agent\n    config: {adapter: claude, workspace: %q}\n    inputs:\n      task: {type: string, required: true}\n", workspace) +
		"edges:\n  - {from: plan.outputs.summary, to: build.inputs.task}\noutputs: {}\n"
	path := filepath.Join(t.TempDir(), "graph.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// summaryLoop checks planChain's first node with a command Gate in workspace.
func summaryLoop(workspace string) string {
	return "    loop:\n      max_attempts: 3\n      gate:\n        inputs:\n          candidate: {type: string, required: true}\n" +
		fmt.Sprintf("        config: {check_id: said, kind: test_command, input: candidate, command: /bin/sh, args: [\"-c\", \"exit 0\"], cwd: %q, side_effects: none}\n", workspace) +
		"      bindings:\n        - {from: candidate.outputs.summary, to: gate.inputs.candidate}\n"
}

func chainRun(t *testing.T, first, config string, looped bool, flags ...string) (exit int, shown, records string) {
	t.Helper()
	exit, shown, records, _ = chainRunStored(t, first, config, looped, flags...)
	return exit, shown, records
}

// chainRunStored is chainRun that also returns the run store.
func chainRunStored(t *testing.T, first, config string, looped bool, flags ...string) (exit int, shown, records, store string) {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the Claude Code adapter")
	t.Setenv("TARMIND_TEST_LOGIN", outputLogin)
	workspace := canonicalDir(t)
	store = t.TempDir()
	records = t.TempDir()
	isolationGit(t, workspace, "init", "-q")
	isolationGit(t, workspace, "commit", "--allow-empty", "-qm", "base")
	loop := ""
	if looped {
		loop = summaryLoop(workspace)
		config += "      allowed_paths: [out]\n"
	}
	args := []string{"run", planChain(t, workspace, first, config, loop), "--adapter", "claude",
		"--claude-bin", answeringClaude(t, records), "--json", "--record-values", "--record-diffs", "--resumable", "--store-dir", store,
		"--worktree-root", filepath.Join(t.TempDir(), "worktrees")}
	exit, out, errOut := cli(t, append(args, flags...)...)
	return exit, out + errOut + storeText(t, store), records, store
}

func storeText(t *testing.T, store string) string {
	t.Helper()
	var text strings.Builder
	err := filepath.WalkDir(store, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		text.Write(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return text.String()
}

func requireNoLogin(t *testing.T, where, shown string) {
	t.Helper()
	for _, form := range secrets.Forms(outputLogin) {
		if strings.Contains(shown, string(form)) {
			t.Fatalf("%s holds a form of the key (%d bytes)", where, len(form))
		}
	}
}

func requireStoppedChain(t *testing.T, exit int, shown, records string) {
	t.Helper()
	if exit == 0 || !strings.Contains(shown, `"diagnostic_codes":["agent_output_holds_secret"]`) {
		t.Fatalf("exit=%d, output: %s", exit, shown)
	}
	if _, err := os.Stat(filepath.Join(records, "NEXT")); !os.IsNotExist(err) {
		t.Errorf("the second agent was started (%v)", err)
	}
	requireNoLogin(t, "the CLI output or the store", shown)
}

// roadmap: F3.8-AC9
func TestAnAgentOutputWithItsKeyDoesNotReachTheNextAgent(t *testing.T) {
	for name, c := range map[string]struct {
		task   string
		looped bool
	}{"raw": {"ECHO", false}, "encoded": {"ENCODE", false}, "in a loop": {"ECHO", true}} {
		t.Run(name, func(t *testing.T) {
			exit, shown, records := chainRun(t, c.task, "", c.looped)
			requireStoppedChain(t, exit, shown, records)
			if strings.Count(shown, `"type":"attempt_started"`) > 2 { // the CLI output and the store
				t.Error("the loop tried again")
			}
		})
	}
}

// roadmap: F3.8-AC9
func TestAnIsolatedAgentWithItsKeyInItsOutputIsNotIntegrated(t *testing.T) {
	exit, shown, records := chainRun(t, "WRITE", "      isolation: worktree\n", true)
	requireStoppedChain(t, exit, shown, records)
	if !strings.Contains(shown, `"type":"workspace_prepared"`) || strings.Contains(shown, `"type":"workspace_integrated"`) {
		t.Errorf("want a worktree and no integration: %s", shown)
	}
}

// A stored run has only the code, so `runs show` says in words what happened
// and what to do, without any value.
//
// roadmap: F3.8-AC9
func TestRunsShowExplainsARefusedAgentOutput(t *testing.T) {
	_, output, _, store := chainRunStored(t, "ECHO", "", false)
	_, after, found := strings.Cut(output, `"run_id":"`)
	runID, _, closed := strings.Cut(after, `"`)
	if !found || !closed {
		t.Fatalf("no run ID in %s", output)
	}
	exit, out, errOut := cli(t, "runs", "show", runID, "--store-dir", store)
	shown := out + errOut
	for _, want := range []string{"agent_output_holds_secret: the agent's output holds a secret", "tell the agent not to repeat its key"} {
		if !strings.Contains(shown, want) {
			t.Errorf("exit=%d, runs show does not say %q: %s", exit, want, shown)
		}
	}
	requireNoLogin(t, "runs show", shown)
}

// Enforce mode blocks a node whose changed files hold its key. When its output
// holds the key too, the block is the recorded reason and the node has no
// diagnostic code; the output is not accepted either way.
//
// roadmap: F3.8-AC9
func TestEnforceAgentWithItsKeyInAnOutputAndAFileIsBlocked(t *testing.T) {
	exit, shown, records := chainRun(t, "BOTH", "      policy: {network: on}\n", false, "--policy-mode", "enforce")
	if exit != exitRun || !strings.Contains(shown, `"failure_kind":"policy_blocked"`) || strings.Contains(shown, `"diagnostic_codes":["agent_output_holds_secret"]`) {
		t.Fatalf("exit=%d, output: %s", exit, shown)
	}
	if _, err := os.Stat(filepath.Join(records, "NEXT")); !os.IsNotExist(err) {
		t.Errorf("the second agent was started (%v)", err)
	}
	requireNoLogin(t, "the CLI output or the store", shown)
}

// roadmap: F3.8-AC9
func TestACleanAgentOutputFeedsTheNextAgent(t *testing.T) {
	exit, shown, records := chainRun(t, "PLAN", "", false)
	if exit != 0 {
		t.Fatalf("exit=%d, output: %s", exit, shown)
	}
	got, err := os.ReadFile(filepath.Join(records, "NEXT"))
	if err != nil || !strings.HasPrefix(string(got), "NEXT plan") {
		t.Fatalf("the second agent got %q (%v)", got, err)
	}
	requireNoLogin(t, "the second agent's prompt", string(got))
}

// roadmap: F3.8-AC9
func TestServeReturnsNoKeyOfARefusedAgentOutput(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the Claude Code adapter")
	t.Setenv("TARMIND_TEST_LOGIN", outputLogin)
	workspace, records := canonicalDir(t), t.TempDir()
	isolationGit(t, workspace, "init", "-q")
	isolationGit(t, workspace, "commit", "--allow-empty", "-qm", "base")
	s := startServe(t, "--claude-bin", answeringClaude(t, records), "--record-values")
	s.register(t, workspace)
	_, bodies := startSecretRun(t, s, planChain(t, workspace, "ECHO", "", ""))
	all := strings.Join(bodies, "\n")
	if !strings.Contains(all, "agent_output_holds_secret") {
		t.Fatalf("responses: %s", all)
	}
	requireNoLogin(t, "an API response", all)
	s.closeStdin()
	<-s.exit
	requireNoLogin(t, "the store", storeText(t, s.dir))
}
