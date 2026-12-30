//go:build unix

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/confine"
	"github.com/Neuvelia/tarmind/internal/gate"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F3.9f: what the command wires to the confinement of a machine, with a stand-in
// for that machine, so that it is proven where no check can be confined.

// standIn is a machine with the whole profile and no localhost. Its starts run
// the command as it is.
type standIn struct {
	probed   []string // the directory of each profile probe
	roots    []string // the write root of each start
	deadline []bool   // whether each start's context had a time limit
}

func useStandIn(t *testing.T) *standIn {
	t.Helper()
	testenv.RequireExecutable(t, "/bin/sh")
	m, old := &standIn{}, checkHost
	// Independent nodes can record observations concurrently. Tests read them after the run.
	var observations sync.Mutex
	t.Cleanup(func() { checkHost = old })
	checkHost = checkMachine{
		profile: func(_ context.Context, _, directory string) error {
			observations.Lock()
			defer observations.Unlock()
			m.probed = append(m.probed, directory)
			return nil
		},
		writes:    func() error { return nil },
		network:   func(context.Context) error { return nil },
		localhost: func(context.Context) error { return errors.New("none") },
		start: func(ctx context.Context, _ *exec.Cmd, limits confine.Limits) (gate.ConfinedStart, error) {
			_, limited := ctx.Deadline()
			observations.Lock()
			defer observations.Unlock()
			m.roots, m.deadline = append(m.roots, limits.Writes.Root), append(m.deadline, limited)
			return unheld{}, nil
		},
	}
	return m
}

type unheld struct{}

func (unheld) Await() (bool, error) { return true, nil }
func (unheld) Localhost() bool      { return false }
func (unheld) Close() error         { return nil }

// confinedNodeYAML is a loop whose check is confined. Its producer fails while
// producer says so.
func confinedNodeYAML(id, cwd, producer string) string {
	return fmt.Sprintf(`  %s:
    type: shell
    config: {command: /bin/sh, args: ["-c", %q], cwd: %q}
    outputs: {stdout: {type: string, required: true}}
    loop:
      max_attempts: 1
      gate:
        inputs: {candidate: {type: string, required: true}}
        config: {check_id: check-%[1]s, kind: test_command, input: candidate, command: /bin/sh, args: ["-c", "true"], cwd: %[3]q, side_effects: none, confinement: required}
      bindings:
        - {from: candidate.outputs.stdout, to: gate.inputs.candidate}
`, id, producer, cwd)
}

func confinedGraph(t *testing.T, nodes ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "graph.yaml")
	writeText(t, path, "schema_version: 0\nid: confined-wiring\ninputs: {}\nnodes:\n"+strings.Join(nodes, "")+"edges: []\noutputs: {}\n")
	return path
}

func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

const noLocalhostCode = "W_CONFINEMENT_LOCALHOST"

// roadmap: F3.9f-AC9
func TestRunSaysThatItsCheckHasNoLocalhost(t *testing.T) {
	for name, flags := range map[string][]string{"text": nil, "json": {"--json"}} {
		t.Run(name, func(t *testing.T) {
			machine := useStandIn(t)
			graph := confinedGraph(t, confinedNodeYAML("a", canonicalDir(t), "printf done"))
			code, stdout, stderr := cli(t, append([]string{"run", graph, "--store-dir", t.TempDir()}, flags...)...)
			said := stderr
			if flags != nil {
				said, _, _ = strings.Cut(stdout[strings.Index(stdout, `"diagnostics"`)+1:], `"events"`)
			}
			if code != exitOK || !strings.Contains(said, noLocalhostCode) {
				t.Fatalf("exit %d: %s\n%s", code, stdout, stderr)
			}
			if !slices.Equal(machine.deadline, []bool{true}) {
				t.Errorf("start contexts with a time limit: %v", machine.deadline)
			}
		})
	}
}

// roadmap: F3.9f-AC9
func TestServeSaysThatItsCheckHasNoLocalhost(t *testing.T) {
	useStandIn(t)
	graph := confinedGraph(t, confinedNodeYAML("a", canonicalDir(t), "printf done"))
	s := startServe(t)
	if code, body := s.call(t, "POST", "/runs", `{"graph_path":`+quote(graph)+`}`); code != http.StatusAccepted {
		t.Fatalf("%d %s", code, body)
	}
	s.closeStdin()
	<-s.exit
	if !strings.Contains(s.stderr.String(), noLocalhostCode) {
		t.Fatalf("stderr: %s", s.stderr)
	}
}

// TestStandInCrashHelperProcess is a runner on the stand-in that a node of its
// graph kills, so that the run is left interrupted.
func TestStandInCrashHelperProcess(t *testing.T) {
	if os.Getenv(crashHelperEnv) != "stand-in" {
		return
	}
	useStandIn(t)
	os.Exit(runCommand(context.Background(), helperArgs(), os.Stdout, os.Stderr))
}

// A resume probes only what will execute, and warns of it.
//
// roadmap: F3.9f-AC9, F3.9f-AC10
func TestResumeAsksOnlyForTheCheckThatWillRunAndWarns(t *testing.T) {
	machine := useStandIn(t)
	kept, again, store := canonicalDir(t), canonicalDir(t), t.TempDir()
	die := filepath.Join(t.TempDir(), "die")
	writeText(t, die, "")
	produce := fmt.Sprintf(`if [ -e %[1]s ]; then rm %[1]s; kill -9 $PPID $$; fi; printf done`, die)
	// b reads a's output, so a has finished when b kills the runner.
	b := strings.Replace(confinedNodeYAML("b", again, produce), "    outputs:", "    inputs: {seen: {type: string, required: true}}\n    outputs:", 1)
	graph := confinedGraph(t, confinedNodeYAML("a", kept, "printf done"), b)
	text := strings.Replace(readText(t, graph), "edges: []", "edges:\n  - {from: a.outputs.stdout, to: b.inputs.seen}", 1)
	writeText(t, graph, text)
	child := startCrashChild(t, "TestStandInCrashHelperProcess", "stand-in", true, "run", graph, "--resumable", "--store-dir", store)
	for range child.lines { // ends with the runner
	}
	if err := child.cmd.Wait(); err == nil {
		t.Fatal("the runner was not killed")
	}
	awaitRecordedEnd(t, store)

	code, stdout, stderr := cli(t, "runs", "resume", onlyRunID(t, store), "--store-dir", store, "--retry", "b")
	if code != exitOK {
		t.Fatalf("exit %d: %s %s", code, stdout, stderr)
	}
	if !slices.Equal(machine.probed, []string{again}) {
		t.Errorf("probed %v, want only %s", machine.probed, again)
	}
	if !strings.Contains(stderr, noLocalhostCode) || !strings.Contains(stderr, `node "b"`) || strings.Contains(stderr, `node "a"`) {
		t.Errorf("stderr: %s", stderr)
	}
}

// A cwd reached through a link is held where it leads.
//
// roadmap: F3.9f-AC2
func TestCheckWithALinkedDirectoryIsHeldWhereItLeads(t *testing.T) {
	machine := useStandIn(t)
	real, linked := canonicalDir(t), filepath.Join(canonicalDir(t), "linked")
	if err := os.Symlink(real, linked); err != nil {
		t.Fatal(err)
	}
	graph := confinedGraph(t, confinedNodeYAML("a", linked, "printf done"))
	if code, stdout, stderr := cli(t, "run", graph, "--store-dir", t.TempDir()); code != exitOK {
		t.Fatalf("exit %d: %s %s", code, stdout, stderr)
	}
	if !slices.Equal(machine.probed, []string{real}) || !slices.Equal(machine.roots, []string{real}) {
		t.Fatalf("probed %v, started in %v, want %s", machine.probed, machine.roots, real)
	}
}
