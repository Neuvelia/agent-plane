package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Use a directory outside Git so the platform check must win over the
// repository check on Windows. The same graph reaches Git on supported hosts.
//
// roadmap: F3.1c-AC10
func TestCLIShellIsolationRefusesUnsupportedPlatformBeforeRepositoryLookup(t *testing.T) {
	source := t.TempDir()
	root := filepath.Join(t.TempDir(), "wt")
	graph := writeGraph(t, fmt.Sprintf(isolationPlatformGraph, quote(source)))
	exit, stdout, stderr := cli(t, "run", graph, "--json", "--worktree-root", root)
	var doc isolationJSON
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil || exit != 3 || len(doc.Diagnostics) != 1 || strings.Contains(stdout, "run_started") {
		t.Fatalf("expected preflight refusal, exit %d: %s %s", exit, stdout, stderr)
	}
	diagnostic := doc.Diagnostics[0]
	want := "workspace isolation of Shell nodes requires Darwin or Linux, not " + runtime.GOOS
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		want = "not inside a non-bare Git worktree"
	}
	if diagnostic.Code != "E_ISOLATION_PREFLIGHT" || !strings.Contains(diagnostic.Message, `node "build"`) || !strings.Contains(diagnostic.Message, want) {
		t.Fatalf("expected %q for build, got %+v", want, diagnostic)
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatalf("root must stay absent: %v", err)
	}
	if entries, err := os.ReadDir(source); err != nil || len(entries) != 0 {
		t.Fatalf("source changed: %v %v", entries, err)
	}
}

const isolationPlatformGraph = `schema_version: 0
id: isolated-shell
units: [build]
inputs: {}
nodes:
  build:
    type: shell
    config: {command: cmd.exe, args: ["/d", "/c", "echo started>started.txt"], cwd: %[1]s, isolation: worktree}
    outputs: {stdout: {type: string, required: true}, exit_code: {type: number, required: true}}
    loop:
      max_attempts: 1
      gate:
        inputs: {candidate: {type: string, required: true}}
        config: {check_id: scope, kind: test_command, input: candidate, command: cmd.exe, args: ["/d", "/c", "exit 0"], cwd: %[1]s, side_effects: none}
      bindings:
        - {from: candidate.outputs.stdout, to: gate.inputs.candidate}
edges: []
outputs: {}
`
