package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// shellIsolationFixture is a clean source repository with a tracked sub/dir and
// the built CLI.
type shellIsolationFixture struct{ source, root, binary string }

func newShellIsolationFixture(t *testing.T) shellIsolationFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("isolation fixtures use POSIX Git and shell")
	}
	source, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(source, "sub", "dir")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "keep.txt"), []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	isolationGit(t, source, "init", "-q")
	isolationGit(t, source, "add", ".")
	isolationGit(t, source, "commit", "-qm", "base")
	// The CLI prints resolved paths (macOS: /var -> /private/var).
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return shellIsolationFixture{source: source, root: filepath.Join(base, "worktrees"), binary: buildGoldenBinary(t)}
}

// shellIsolationNode is a loop Shell that runs script in cwd (YAML text, empty
// for no key) and is accepted when it succeeds.
func shellIsolationNode(id, cwd, script string) string {
	if cwd != "" {
		cwd = "cwd: " + quote(cwd) + ", "
	}
	return fmt.Sprintf(`  %s:
    type: shell
    config: {command: /bin/sh, args: ["-c", %s], %sisolation: worktree}
    outputs: {stdout: {type: string, required: true}, exit_code: {type: number, required: true}}
    loop:
      max_attempts: 1
      gate:
        inputs: {candidate: {type: string, required: true}}
        config: {check_id: scope, kind: test_command, input: candidate, command: /bin/sh, args: ["-c", "test -f made.txt"], cwd: %s, side_effects: none}
      bindings:
        - {from: candidate.outputs.stdout, to: gate.inputs.candidate}
`, id, quote(script), cwd, "GATE_CWD")
}

// run executes a graph of nodes with the runner's working directory set to dir.
func (f shellIsolationFixture) run(t *testing.T, dir, units, nodes, gateCwd string) (doc isolationJSON, stdout string, exit int) {
	t.Helper()
	text := "schema_version: 0\nid: isolated-shell\n" + units + "inputs: {}\nnodes:\n" + strings.ReplaceAll(nodes, "GATE_CWD", quote(gateCwd)) + "edges: []\noutputs: {}\n"
	graphPath := filepath.Join(t.TempDir(), "graph.yaml")
	if err := os.WriteFile(graphPath, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(f.binary, "run", graphPath, "--worktree-root", f.root, "--json")
	command.Dir = dir
	var out, errOut bytes.Buffer
	command.Stdout, command.Stderr = &out, &errOut
	var exitErr *exec.ExitError
	if err := command.Run(); errors.As(err, &exitErr) {
		exit = exitErr.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("%v in %s (stderr %s)", err, &out, &errOut)
	}
	return doc, out.String(), exit
}

// A relative cwd is resolved against the repository root, not the runner's
// working directory, and an absent cwd is the root itself.
//
// roadmap: F3.1c-AC5
func TestCLIShellIsolationMapsARelativeCwdFromTheRepositoryRoot(t *testing.T) {
	t.Parallel()
	f := newShellIsolationFixture(t)
	for _, runner := range []string{f.source, filepath.Join(f.source, "sub")} {
		doc, stdout, exit := f.run(t, runner, "units: [a]\n", shellIsolationNode("a", "sub/dir", "pwd -P >made.txt"), filepath.Join(f.source, "sub", "dir"))
		if exit != 0 || doc.Isolation == nil {
			t.Fatalf("exit=%d %s", exit, stdout)
		}
		if got := isolationGit(t, f.source, "show", doc.Isolation.IntegratedRef+":sub/dir/made.txt"); !strings.HasPrefix(got, f.root) || !strings.HasSuffix(got, "/sub/dir") {
			t.Fatalf("the command ran in %q", got)
		}
	}
	doc, stdout, exit := f.run(t, filepath.Join(f.source, "sub"), "units: [a]\n", shellIsolationNode("a", "", "echo x >made.txt"), f.source)
	if exit != 0 || isolationGit(t, f.source, "show", doc.Isolation.IntegratedRef+":made.txt") != "x" {
		t.Fatalf("exit=%d %s", exit, stdout)
	}
	if status := isolationGit(t, f.source, "status", "--porcelain"); status != "" {
		t.Fatalf("source checkout changed: %s", status)
	}
}

// roadmap: F3.1c-AC3
func TestCLIShellIsolationConflictExitsFourAndRetainsTheWorktree(t *testing.T) {
	t.Parallel()
	f := newShellIsolationFixture(t)
	nodes := shellIsolationNode("a", f.source, "echo a >made.txt") + shellIsolationNode("b", f.source, "echo b >made.txt")
	doc, stdout, exit := f.run(t, f.source, "units: [a, b]\n", nodes, f.source)
	if exit != 4 || doc.Isolation == nil {
		t.Fatalf("exit=%d %s", exit, stdout)
	}
	if retained := doc.Isolation.Retained; len(retained) != 1 || retained[0].NodeID != "b" || retained[0].Reason != "conflict" {
		t.Fatalf("retained %+v", retained)
	}
	if got := isolationGit(t, f.source, "show", doc.Isolation.IntegratedRef+":made.txt"); got != "a" {
		t.Fatalf("the tip must keep the first unit, got %q", got)
	}
}

// roadmap: F3.1c-AC2, F3.1c-AC5
func TestCLIShellIsolationPreflightFailuresExitThree(t *testing.T) {
	t.Parallel()
	f := newShellIsolationFixture(t)
	outside := t.TempDir()
	for name, tc := range map[string]struct{ runner, units, cwd, mention string }{
		"not in units":          {f.source, "", f.source, "listed in units"},
		"parent traversal":      {f.source, "units: [a]\n", "sub/../..", "outside the source repository"},
		"outside a repository":  {f.source, "units: [a]\n", outside, "not inside a non-bare Git worktree"},
		"missing directory":     {f.source, "units: [a]\n", "sub/none", "does not exist"},
		"runner not in a clone": {outside, "units: [a]\n", "sub/dir", "the runner's working directory"},
	} {
		t.Run(name, func(t *testing.T) {
			doc, stdout, exit := f.run(t, tc.runner, tc.units, shellIsolationNode("a", tc.cwd, "true"), f.source)
			if exit != 3 || len(doc.Diagnostics) == 0 || strings.Contains(stdout, "run_started") {
				t.Fatalf("exit=%d %s", exit, stdout)
			}
			if message := doc.Diagnostics[0].Message; doc.Diagnostics[0].Code != "E_ISOLATION_PREFLIGHT" || !strings.Contains(message, `node "a"`) || !strings.Contains(message, tc.mention) {
				t.Fatalf("diagnostic %+v does not name node a and mention %q", doc.Diagnostics[0], tc.mention)
			}
		})
	}
}
