//go:build unix

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

func loginCaseFor(t *testing.T, adapter string) loginCase {
	t.Helper()
	for _, c := range loginCases() {
		if c.adapter == adapter {
			return c
		}
	}
	t.Fatalf("no login case for %s", adapter)
	return loginCase{}
}

// tieredKeysGraph is a loop of one Gemini and one OpenCode attempt that assigns
// both keys. Its Gate is red once, so both tiers run.
func tieredKeysGraph(t *testing.T, workspace, records string) string {
	t.Helper()
	marker := filepath.Join(records, "gate.ran")
	gate := fmt.Sprintf("test -e %q || { : >%q; exit 1; }", marker, marker)
	text := fmt.Sprintf(`schema_version: 0
id: tiered-keys
inputs: {}
secrets:
  first: {secret_ref: env/TARMIND_TEST_FIRST}
  second: {secret_ref: env/TARMIND_TEST_SECOND}
nodes:
  work:
    type: agent
    config:
      workspace: %q
      task: WORK
      allowed_paths: [out]
      secret_env: {GEMINI_API_KEY: first, OPENROUTER_API_KEY: second}
    outputs: {summary: {type: string, required: true}}
    loop:
      max_attempts: 2
      tiers:
        - {adapter: gemini, attempts: 1}
        - {adapter: opencode, attempts: 1}
      gate:
        inputs: {candidate: {type: string, required: true}}
        config: {check_id: env, kind: test_command, input: candidate, command: /bin/sh, args: ["-c", %q], cwd: %q, side_effects: none}
      bindings: [{from: candidate.outputs.summary, to: gate.inputs.candidate}]
edges: []
outputs: {}
`, workspace, gate, workspace)
	path := filepath.Join(t.TempDir(), "graph.yaml")
	writeFixtureFile(t, path, text, 0o600)
	return path
}

// Each attempt of a tiered loop gets only the key of its own program.
//
// roadmap: F3.8-AC5
func TestEachTierOfALoopGetsOnlyItsOwnKey(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the CLI Agent adapters")
	t.Setenv("TARMIND_TEST_FIRST", firstLogin)
	t.Setenv("TARMIND_TEST_SECOND", secondLogin)
	workspace := canonicalDir(t)
	isolationGit(t, workspace, "init", "-q")
	isolationGit(t, workspace, "commit", "--allow-empty", "-qm", "base")
	gemini, opencode := loginCaseFor(t, "gemini"), loginCaseFor(t, "opencode")
	geminiRecords, opencodeRecords := t.TempDir(), t.TempDir()
	args := []string{"run", tieredKeysGraph(t, workspace, t.TempDir()), "--json",
		"--adapter", "gemini", "--gemini-bin", recordingCLI(t, geminiRecords, gemini),
		"--adapter", "opencode", "--opencode-bin", recordingCLI(t, opencodeRecords, opencode)}
	exit, out, errOut := cli(t, append(args, opencode.flags...)...)
	if exit != 0 {
		t.Fatalf("exit=%d out=%s err=%s", exit, out, errOut)
	}
	requireOnlyKey(t, geminiRecords, "GEMINI_API_KEY="+firstLogin)
	requireOnlyKey(t, opencodeRecords, "OPENROUTER_API_KEY="+secondLogin)
}

func requireOnlyKey(t *testing.T, records, entry string) {
	t.Helper()
	env, err := os.ReadFile(filepath.Join(records, "WORK.env"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains("\n"+string(env), "\n"+entry+"\n") || strings.Count(string(env), "-fake-") != 1 {
		t.Errorf("the attempt did not get exactly the key %s", strings.SplitN(entry, "=", 2)[0])
	}
}
