//go:build linux || darwin

package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// The launch settings of the manifest take effect in the resumed run (F3.3
// FR4). Every effect is read from what the second process appended.

// resumedEvents are the events from run_resumed on.
func resumedEvents(t *testing.T, s store.Store, id string) []events.Event {
	t.Helper()
	record, err := s.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(record.Events, func(e events.Event) bool { return e.Type == events.RunResumed })
	if at < 0 {
		t.Fatal("the run was not resumed")
	}
	return record.Events[at:]
}

func position(recorded []events.Event, kind events.Type, node string) int {
	return slices.IndexFunc(recorded, func(e events.Event) bool { return e.Type == kind && e.NodeID == node })
}

// settingsRun runs graph with --resumable and the flags of extra.
func settingsRun(t *testing.T, graph string, wantCode int, extra ...string) (store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	args := append([]string{"run", graphFile(t, graph), "--store-dir", dir, "--resumable"}, extra...)
	if code, _, errout := cli(t, args...); code != wantCode {
		t.Fatalf("code=%d %s", code, errout)
	}
	id, _ := onlyRun(t, dir)
	return store.Store{Dir: dir}, id
}

func requireResumed(t *testing.T, s store.Store, id string, wantCode int, extra ...string) string {
	t.Helper()
	code, out, errout := resumeCLI(t, s, id, extra...)
	if code != wantCode {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}
	return errout
}

func TestRunsResumeRestoresConcurrencyValuesAndShellLogs(t *testing.T) {
	s, id := settingsRun(t, `schema_version: 0
id: settings
inputs: {}
nodes:
  x:
    type: shell
    config: {command: /bin/sh, args: [-c, "printf x"]}
    outputs: {stdout: {type: string}}
  y:
    type: shell
    config: {command: /bin/sh, args: [-c, "printf y"]}
    outputs: {stdout: {type: string}}
edges: []
outputs: {}
`, exitOK, "--max-concurrency", "1", "--record-values", "--keep-shell-logs")
	cutLog(t, s, id, events.NodeStarted, "x")
	requireResumed(t, s, id, exitOK, "--retry", "x")
	recorded := resumedEvents(t, s, id)
	if done, next := position(recorded, events.NodeFinished, "x"), position(recorded, events.NodeStarted, "y"); done < 0 || next < done {
		t.Fatalf("y started at %d, x finished at %d: not one at a time", next, done)
	}
	for _, kind := range []events.Type{events.ValueRecorded, events.ArtifactRecorded} {
		if position(recorded, kind, "y") < 0 {
			t.Fatalf("no %s after the resume", kind)
		}
	}
}

const resumeCodexPrologue = `#!/bin/sh
case "$*" in
 *--version*) echo 'codex-cli 0.163.0-alpha.10.2';exit;;
 *--help*) echo '--no-daemon --ask-for-approval --sandbox --ignore-user-config --ephemeral --json --color --cd --output-schema --output-last-message';exit;;
esac
while [ $# -gt 0 ];do case "$1" in --cd) shift;work=$1;; --output-last-message) shift;result=$1;; esac;shift;done
`

const appendingCodex = resumeCodexPrologue + `cat >/dev/null
printf 'line\n' >>"$work/notes.txt"
printf '{"summary":"done","artifacts":[]}' >"$result"
`

// codexRun is a finished resumable run of one looping Agent node on script.
func codexRun(t *testing.T, script string, extra ...string) (store.Store, string) {
	t.Helper()
	workspace := t.TempDir()
	isolationGit(t, workspace, "init", "-q")
	isolationGit(t, workspace, "commit", "--allow-empty", "-qm", "base")
	binary := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	graph := "schema_version: 0\nid: agent-settings\nunits: [agent]\ninputs: {}\nnodes:\n  agent:\n    type: agent\n" +
		"    config: {adapter: codex, workspace: " + workspace + ", task: edit, allowed_paths: [\"./\"]}\n" +
		"    outputs: {summary: {type: string, required: true}}\n" +
		"    loop:\n      max_attempts: 1\n      gate:\n        inputs: {candidate: {type: string, required: true}}\n" +
		"        config: {check_id: scope, kind: changed_files_scope, input: candidate, mode: warn, workspace: " + workspace + ", allowed_paths: [\"./\"]}\n" +
		"      bindings:\n        - {from: candidate.outputs.summary, to: gate.inputs.candidate}\n" +
		"edges: []\noutputs: {}\n"
	return settingsRun(t, graph, exitOK, append([]string{"--adapter", "codex", "--codex-bin", binary}, extra...)...)
}

func TestRunsResumeRecordsDiffsAsTheRunDid(t *testing.T) {
	s, id := codexRun(t, appendingCodex, "--record-diffs")
	cutLog(t, s, id, events.NodeStarted, "agent")
	requireResumed(t, s, id, exitOK, append(recordedFlags(t, s, id), "--retry", "agent")...)
	if position(resumedEvents(t, s, id), events.AttemptDiff, "agent") < 0 {
		t.Fatal("no attempt_diff after the resume")
	}
}

// stubborn is a shell script part that, once the first run has passed, ignores
// SIGTERM, says so on a pipe and stays.
func stubborn(t *testing.T) (script, pipe string) {
	t.Helper()
	dir := t.TempDir()
	pipe = filepath.Join(dir, "started")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	passed := filepath.Join(dir, "passed")
	return "if [ -e " + passed + " ]; then trap '' TERM; echo >" + pipe + "; exec sleep 120; fi; : >" + passed, pipe
}

// killedAfter resumes the run, interrupts it with signals once its process
// ignores SIGTERM, and returns how long that process took to be killed.
func killedAfter(t *testing.T, s store.Store, id, node, pipe string, signals int) int64 {
	t.Helper()
	interrupts := make(chan os.Signal, signals)
	ctx, cancel := interruptContext(interrupts, func() {})
	defer cancel(context.Canceled)
	go func() {
		_, _ = os.ReadFile(pipe)
		for range signals {
			interrupts <- os.Interrupt
		}
	}()
	code, out, errout := invoke(t, ctx, append([]string{"runs", "resume", id, "--store-dir", s.Dir, "--retry", node}, recordedFlags(t, s, id)...)...)
	if code != exitInterrupted {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}
	for _, e := range resumedEvents(t, s, id) {
		if p, ok := e.Payload.(events.ProcessTerminatedPayload); ok {
			return p.ElapsedMS
		}
	}
	t.Fatal("no process_terminated after the resume")
	return 0
}

// Both bounds are far below the default grace of five seconds, which a lost
// setting would give; the second signal skips a grace of a minute.
func TestRunsResumeRestoresTheCancelGraceAndTheSecondInterrupt(t *testing.T) {
	const promptly = 4000
	for _, c := range []struct {
		grace   string
		signals int
	}{{"100ms", 1}, {"1m", 2}} {
		script, pipe := stubborn(t)
		s, id := settingsRun(t, "schema_version: 0\nid: graceful\ninputs: {}\nnodes:\n  w:\n    type: shell\n    config: {command: /bin/sh, args: [-c, "+
			quote(script)+"]}\nedges: []\noutputs: {}\n", exitOK, "--cancel-grace", c.grace)
		cutLog(t, s, id, events.NodeStarted, "w")
		if took := killedAfter(t, s, id, "w", pipe, c.signals); took >= promptly {
			t.Fatalf("shell, grace %s: killed after %d ms", c.grace, took)
		}

		script, pipe = stubborn(t)
		codex := strings.Replace(appendingCodex, "cat >/dev/null\n", "cat >/dev/null\n"+script+"\n", 1)
		s, id = codexRun(t, codex, "--cancel-grace", c.grace)
		cutLog(t, s, id, events.NodeStarted, "agent")
		if took := killedAfter(t, s, id, "agent", pipe, c.signals); took >= promptly {
			t.Fatalf("agent, grace %s: killed after %d ms", c.grace, took)
		}
	}
}

func TestRunsResumeSaysWhenAValueIsNotStored(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a directory without write permission")
	}
	s, id := settingsRun(t, "schema_version: 0\nid: unstored\ninputs: {}\nnodes:\n  w:\n    type: shell\n"+
		"    config: {command: /bin/sh, args: [-c, \"echo $$\"]}\n    outputs: {stdout: {type: string}}\nedges: []\noutputs: {}\n", exitOK)
	cutLog(t, s, id, events.NodeStarted, "w")
	values := filepath.Join(s.Dir, id, "values")
	if err := os.Chmod(values, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(values, 0o700) })
	if errout := requireResumed(t, s, id, exitOK, "--retry", "w"); !strings.Contains(errout, "an accepted value was not stored") {
		t.Fatalf("%q", errout)
	}
}

// A secret that now has a value which the graph holds is refused as by `run`:
// the stored material of the run would hold it.
func TestRunsResumeChecksTheStoredMaterialAgainstSecrets(t *testing.T) {
	t.Setenv("AP_MATERIAL", "first-value-of-the-secret")
	s, id := settingsRun(t, `schema_version: 0
id: stored-material-graph
secrets:
  token: {secret_ref: env/AP_MATERIAL}
inputs: {}
nodes:
  w:
    type: shell
    config: {command: /bin/sh, args: [-c, "true"], secret_env: {TOKEN: token}}
edges: []
outputs: {}
`, exitOK)
	cutLog(t, s, id, events.NodeStarted, "w")
	t.Setenv("AP_MATERIAL", "stored-material-graph")
	before := logBytes(t, s, id)
	code, out, errout := resumeCLI(t, s, id, "--retry", "w")
	if code != exitGraph || logBytes(t, s, id) != before || strings.Contains(out+errout, "stored-material-graph") {
		t.Fatalf("code=%d %q %q", code, out, errout)
	}
}

// The graph is validated as by `run`: a bad node configuration fails its node
// and does not refuse the run.
func TestRunsResumeValidatesTheGraphAsRunDoes(t *testing.T) {
	s, id := settingsRun(t, `schema_version: 0
id: bad-config
inputs: {}
nodes:
  w:
    type: shell
    config: {command: /bin/sh, args: [-c, "printf w"]}
    outputs: {stdout: {type: string}}
  v:
    type: shell
    inputs: {in: {type: string, required: true}}
    config: {command: /bin/sh, args: not-a-list, input_env: {in: IN}}
edges: [{from: w.outputs.stdout, to: v.inputs.in}]
outputs: {}
`, exitRun)
	cutLog(t, s, id, events.NodeStarted, "v")
	requireResumed(t, s, id, exitRun, "--retry", "v")
	if position(resumedEvents(t, s, id), events.NodeFinished, "v") < 0 {
		t.Fatal("v did not run and fail")
	}
}

// A kept loop Agent node needs no adapter: nothing of it runs again, so no
// binary is asked for and the recorded one is not started.
func TestResumeThatStartsNoAgentNodeNeedsNoBinary(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the Codex adapter")
	workspace := t.TempDir()
	isolationGit(t, workspace, "init", "-q")
	isolationGit(t, workspace, "commit", "--allow-empty", "-qm", "base")
	binary := filepath.Join(t.TempDir(), "codex")
	writeExecutable(t, binary, fakeCodex)
	graph := "schema_version: 0\nid: kept-agent\ninputs: {}\nnodes:\n  agent:\n    type: agent\n" +
		"    config: {adapter: codex, workspace: " + quote(workspace) + ", task: edit, allowed_paths: [\"./\"]}\n" +
		"    outputs: {summary: {type: string, required: true}}\n" +
		"    loop:\n      max_attempts: 1\n      gate:\n        inputs: {candidate: {type: string, required: true}}\n" +
		"        config: {check_id: scope, kind: changed_files_scope, input: candidate, mode: warn, workspace: " + quote(workspace) + ", allowed_paths: [\"./\"]}\n" +
		"      bindings:\n        - {from: candidate.outputs.summary, to: gate.inputs.candidate}\n" +
		"  w:\n    type: shell\n    inputs: {summary: {type: string, required: true}}\n    config: {command: /bin/sh, args: [-c, \"true\"]}\n" +
		"edges:\n  - {from: agent.outputs.summary, to: w.inputs.summary}\noutputs: {}\n"
	s, id := settingsRun(t, graph, exitOK, "--adapter", "codex", "--codex-bin", binary)
	cutLog(t, s, id, events.NodeStarted, "w")
	marker := filepath.Join(t.TempDir(), "started")
	recorded := markerBinary(t, marker)
	editManifest(t, s, id, func(m map[string]any) { m["adapters"] = []any{map[string]any{"id": "codex", "binary": recorded}} })
	requireResumed(t, s, id, exitOK, "--retry", "w")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("the recorded binary was started: %v", err)
	}
}

// roadmap: F3.5a-AC8
func TestRunsResumeRestoresKeepCheckOutput(t *testing.T) {
	work := t.TempDir()
	graph, err := os.ReadFile(checkGraph(t, "echo checked in "+work, ""))
	if err != nil {
		t.Fatal(err)
	}
	s, id := settingsRun(t, string(graph), exitOK, "--keep-check-output")
	manifest, err := s.ReadManifest(id)
	if err != nil || !manifest.KeepCheckOutput || manifest.FormatVersion != 2 {
		t.Fatalf("manifest %+v: %v", manifest, err)
	}
	cutLog(t, s, id, events.NodeStarted, "fix")
	errout := requireResumed(t, s, id, exitOK, "--retry", "fix")
	if strings.Count(errout, keepCheckOutputNotice) != 1 {
		t.Fatalf("stderr = %s", errout)
	}
	if position(resumedEvents(t, s, id), events.ArtifactRecorded, "fix") < 0 {
		t.Fatal("no check output after the resume")
	}
}
