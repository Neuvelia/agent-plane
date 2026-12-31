package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// requireReplacedDirectory asserts the CLI view of a replaced directory (#425):
// an ordinary run failure that names node a and key, an untouched source and a
// kept worktree.
func requireReplacedDirectory(t *testing.T, source, key string, doc isolationJSON, stdout string, exit int) {
	t.Helper()
	if status := isolationGit(t, source, "status", "--porcelain"); status != "?? untracked.txt" {
		t.Fatalf("source checkout or index changed: %s", status)
	}
	if exit != exitRun || !strings.Contains(stdout, "E_WORKSPACE_REPLACED") || !strings.Contains(stdout, key+" no longer leads to its directory in the isolated worktree") {
		t.Fatalf("exit=%d, want 4 and an error about %s: %s", exit, key, stdout)
	}
	if doc.Isolation == nil || len(doc.Isolation.Units) != 0 || len(doc.Isolation.Retained) != 1 || doc.Isolation.Retained[0].Reason != "error" {
		t.Fatalf("isolation %+v", doc.Isolation)
	}
}

// addUntracked puts a file into the source that no run may stage.
func addUntracked(t *testing.T, source string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(source, "untracked.txt"), []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCLIShellIsolationStopsAtAReplacedDirectory(t *testing.T) {
	t.Parallel()
	for name, script := range map[string]string{
		"directory": "mv ../dir ../moved && ln -s %[1]s/sub/dir ../dir",
		"parent":    "cd ../.. && mv sub moved && ln -s %[1]s/sub sub",
		"root":      `cd ../.. && root=$(pwd -P) && mv "$root" "$root.moved" && ln -s %[1]s "$root"`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newShellIsolationFixture(t)
			addUntracked(t, f.source)
			cwd := filepath.Join(f.source, "sub", "dir")
			// Attempt 2 deletes what it finds: the source's file, if it runs there.
			node := shellIsolationNode("a", cwd, `if [ "$TARMIND_ATTEMPT" = 2 ]; then rm -f keep.txt; else `+fmt.Sprintf(script, f.source)+"; fi")
			node = strings.Replace(node, "max_attempts: 1", "max_attempts: 2", 1)
			doc, stdout, exit := f.run(t, f.source, "units: [a]\n", node, cwd)
			requireReplacedDirectory(t, f.source, "config.cwd", doc, stdout, exit)
		})
	}
}

func TestCLIShellIsolationReportsAReplacementBesideTheExitStatus(t *testing.T) {
	t.Parallel()
	f := newShellIsolationFixture(t)
	addUntracked(t, f.source)
	cwd := filepath.Join(f.source, "sub", "dir")
	node := shellIsolationNode("a", cwd, fmt.Sprintf("mv ../dir ../moved && ln -s %s/sub/dir ../dir; exit 7", f.source))
	doc, stdout, exit := f.run(t, f.source, "units: [a]\n", node, cwd)
	requireReplacedDirectory(t, f.source, "config.cwd", doc, stdout, exit)
	if !strings.Contains(stdout, "exit status 7") {
		t.Fatalf("the exit status is lost: %s", stdout)
	}
}

// A replaced root would let the Gate pass in the source checkout and the
// snapshot stage untracked.txt there. After a replaced tracked subdirectory the
// Codex adapter's own evidence fails first; the user must still see the cause.
func TestCLIAgentIsolationStopsAtAReplacedDirectory(t *testing.T) {
	for name, tc := range map[string]struct{ swap, key, original string }{
		"directory": {`cd "$work/sub" && mv dir moved && ln -s 'SRC/sub/dir' dir`, "loop.gate.config.cwd", "codex_git"},
		"parent":    {`cd "$work" && mv sub moved && ln -s 'SRC/sub' sub`, "loop.gate.config.cwd", "codex_git"},
		"root":      {`mv "$work" "$work.moved" && ln -s 'SRC' "$work"`, "config.workspace", ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newShellIsolationFixture(t)
			addUntracked(t, f.source)
			doc, stdout, exit := f.runReplacingCodex(t, strings.ReplaceAll(tc.swap, "SRC", f.source))
			requireReplacedDirectory(t, f.source, tc.key, doc, stdout, exit)
			if !strings.Contains(stdout, tc.original) {
				t.Fatalf("the adapter's own error %s is lost: %s", tc.original, stdout)
			}
		})
	}
}

// runReplacingCodex runs one isolated Agent whose fake Codex executes swap, with
// the worktree in $work, and then reports success.
func (f shellIsolationFixture) runReplacingCodex(t *testing.T, swap string) (doc isolationJSON, stdout string, exit int) {
	t.Helper()
	codex := filepath.Join(t.TempDir(), "codex")
	script := `#!/bin/sh
case "$*" in
 *--version*) echo 'codex-cli 0.163.0-alpha.10.2';exit;;
 *--help*) echo '--no-daemon --ask-for-approval --sandbox --ignore-user-config --ephemeral --json --color --cd --output-schema --output-last-message';exit;;
esac
while [ $# -gt 0 ];do case "$1" in --cd) shift;work=$1;; --output-last-message) shift;result=$1;; esac;shift;done
cat >/dev/null
` + swap + ` || exit 1
printf '{"summary":"done","artifacts":[]}' >"$result"
`
	if err := os.WriteFile(codex, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	graph := fmt.Sprintf(`schema_version: 0
id: replaced
units: [a]
inputs: {}
nodes:
  a:
    type: agent
    config: {adapter: codex, workspace: %[1]q, task: t, allowed_paths: ["./"], isolation: worktree}
    outputs: {summary: {type: string, required: true}}
    loop:
      max_attempts: 2
      gate:
        inputs: {candidate: {type: string, required: true}}
        config: {check_id: tests, kind: test_command, input: candidate, command: /bin/sh, args: ["-c", "test -f keep.txt"], cwd: %[2]q, side_effects: none}
      bindings:
        - {from: candidate.outputs.summary, to: gate.inputs.candidate}
edges: []
outputs: {}
`, f.source, filepath.Join(f.source, "sub", "dir"))
	graphPath := filepath.Join(t.TempDir(), "graph.yaml")
	if err := os.WriteFile(graphPath, []byte(graph), 0o600); err != nil {
		t.Fatal(err)
	}
	out, stderr, exit := runGolden(t, f.binary, "run", graphPath, "--adapter", "codex", "--codex-bin", codex, "--worktree-root", f.root, "--json")
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("%v in %s (stderr %s)", err, out, stderr)
	}
	return doc, string(out), exit
}
