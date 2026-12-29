//go:build linux || darwin

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/app/orphans"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// hangGuard only ends a test that would otherwise hang; nothing is timed by it.
const hangGuard = 60 * time.Second

// hold keeps a node process running: the process writes its pid to one FIFO and
// then reads another until the test releases it.
//
// The test holds both FIFOs open for reading and writing, and the descriptors
// are close-on-exec (os.OpenFile), so the test binary is the only writer of
// release. However it ends, a timeout panic or a kill included, the process
// reads end-of-file and exits.
type hold struct {
	ready, release string
	announcements  *bufio.Reader
	releaser       *os.File
}

func newHold(t *testing.T) hold {
	t.Helper()
	testenv.RequireExecutable(t, "/bin/sh")
	dir := t.TempDir()
	return newHoldAt(t, filepath.Join(dir, "ready"), filepath.Join(dir, "release"))
}

func newHoldAt(t *testing.T, ready, release string) hold {
	t.Helper()
	h := hold{ready: ready, release: release}
	open := func(path string) *os.File {
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(path, os.O_RDWR, 0) // does not block on a FIFO
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	h.announcements, h.releaser = bufio.NewReader(open(ready)), open(release)
	t.Cleanup(h.releaseIfHeld) // runs before the files are closed
	return h
}

// blockOn is the shell code that waits for a line on the FIFO at path, or for
// the end of its last writer. Opening it read-write first never blocks, so this
// holds even if the test is already gone.
func blockOn(path string) string {
	return fmt.Sprintf("exec 8<>'%s' 9<'%s' 8>&-; read x <&9", path, path)
}

// announce is the shell code that writes the pid to the FIFO at path without
// ever blocking.
func announce(path string) string {
	return fmt.Sprintf("echo $$ 1<>'%s'", path)
}

func (h hold) script() string {
	return announce(h.ready) + "; " + blockOn(h.release)
}

// shell is the YAML config of a Shell node that is held.
func (h hold) shell() string {
	return "{command: /bin/sh, args: [-c, " + strconv.Quote(h.script()) + "]}"
}

// await returns the pid the held process announced. over ends the wait when the
// run finished without ever starting it.
func (h hold) await(t *testing.T, over <-chan struct{}) int {
	t.Helper()
	announced := make(chan string, 1)
	go func() {
		line, err := h.announcements.ReadString('\n')
		if err != nil {
			line = err.Error()
		}
		announced <- line
	}()
	select {
	case text := <-announced:
		pid, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil {
			t.Fatalf("announced %q", text)
		}
		return pid
	case <-over:
		t.Fatal("the run ended before its held process started")
	case <-time.After(hangGuard):
		t.Fatal("the held process did not start")
	}
	return 0
}

// open releases one held process. The line waits in the FIFO if the process has
// not reached its read yet.
func (h hold) open(t *testing.T) {
	t.Helper()
	if _, err := io.WriteString(h.releaser, "go\n"); err != nil {
		t.Fatal(err)
	}
}

// releaseIfHeld frees a process that a failed test left waiting. A process that
// has not opened the FIFO yet reads end-of-file instead, once it is closed.
func (h hold) releaseIfHeld() {
	_, _ = io.WriteString(h.releaser, "go\n")
}

// backgroundRun is a CLI run the test looks at while it executes.
type backgroundRun struct {
	done        chan struct{}
	cancel      context.CancelFunc
	code        int
	out, errOut string
}

func startRun(t *testing.T, args ...string) *backgroundRun {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := &backgroundRun{done: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(r.done)
		r.code, r.out, r.errOut = invoke(t, ctx, args...)
	}()
	t.Cleanup(func() { cancel(); r.wait(t) })
	return r
}

func (r *backgroundRun) wait(t *testing.T) {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(hangGuard):
		t.Error("the run did not end")
	}
}

// awaitRunning returns the entries once the one of pid has its started line,
// which the runner may write after the child already spoke. The record is a file
// another process writes, so there is nothing to block on: it is read again on a
// ticker. It gives up at once when no entry can still become that of pid: a
// starting line is written before its process starts, so it is there once the
// process has spoken.
func awaitRunning(t *testing.T, dir, id string, pid int) []store.ProcessEntry {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	guard := time.After(hangGuard)
	for {
		segments, err := store.Store{Dir: dir}.ReadProcesses(id)
		if err == nil && len(segments) == 1 && slices.ContainsFunc(segments[0].Entries, func(e store.ProcessEntry) bool {
			return e.Identity != nil && e.Identity.PID == pid
		}) {
			return segments[0].Entries
		}
		if err == nil && len(segments) == 1 && !slices.ContainsFunc(segments[0].Entries, func(e store.ProcessEntry) bool {
			return e.Identity == nil && !e.Ended
		}) {
			t.Fatalf("pid %d is not recorded: %q", pid, described(segments[0].Entries))
		}
		select {
		case <-ticker.C:
		case <-guard:
			data, readErr := os.ReadFile(filepath.Join(dir, id, "processes.jsonl"))
			t.Fatalf("no started line for pid %d: %v; file %q %v", pid, err, data, readErr)
		}
	}
}

// described renders what the record says about each entry.
func described(entries []store.ProcessEntry) []string {
	var out []string
	for _, e := range entries {
		state := "starting"
		switch {
		case e.Identity != nil && e.Ended:
			state = "ended"
		case e.Identity != nil:
			state = "running"
		case e.Ended:
			state = "not-started"
		}
		out = append(out, fmt.Sprintf("%s %s %s", e.Kind, e.NodeID, state))
	}
	return out
}

func requireEntries(t *testing.T, got []store.ProcessEntry, want ...string) {
	t.Helper()
	if !slices.Equal(described(got), want) {
		t.Fatalf("entries %q, want %q", described(got), want)
	}
}

func requireNoRecord(t *testing.T, dir, id string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(dir, id, "processes.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a record is left: %v", err)
	}
}

// recordedShellGraph is a bare Shell graph: `first` completes, then `held` waits.
func recordedShellGraph(h hold) string {
	return `schema_version: 0
id: record-shell
inputs: {}
nodes:
  first:
    type: shell
    config: {command: /bin/sh, args: [-c, "printf x"]}
    outputs: {stdout: {type: string}}
  held:
    type: shell
    inputs: {upstream: {type: string, required: true}}
    config: ` + h.shell() + `
edges:
  - {from: first.outputs.stdout, to: held.inputs.upstream}
outputs: {}
`
}

func TestRunRecordsShellNodesAndLeavesNoFileWhenClean(t *testing.T) {
	dir, h := t.TempDir(), newHold(t)
	run := startRun(t, "run", graphFile(t, recordedShellGraph(h)), "--store-dir", dir)
	pid := h.await(t, run.done)
	id := onlyRunID(t, dir)
	requireEntries(t, awaitRunning(t, dir, id, pid), "shell first ended", "shell held running")
	h.open(t)
	run.wait(t)
	if run.code != exitOK || strings.Contains(run.errOut, "process record") {
		t.Fatalf("code=%d %s", run.code, run.errOut)
	}
	requireNoRecord(t, dir, id)
}

func TestRunRecordsAStandaloneDiffGateBetweenShellNodes(t *testing.T) {
	testenv.RequireExecutable(t, "/usr/bin/diff")
	dir, h := t.TempDir(), newHold(t)
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, "a"), []byte("same"), 0o600); err != nil {
		t.Fatal(err)
	}
	graph := `schema_version: 0
id: record-diff
inputs: {}
nodes:
  names:
    type: shell
    config: {command: /bin/sh, args: [-c, "printf a"]}
    outputs: {stdout: {type: string}}
  check:
    type: gate
    inputs: {left: {type: string, required: true}, right: {type: string, required: true}}
    config: {check_id: same, kind: command, command: /usr/bin/diff, left_input: left, right_input: right, cwd: ` + strconv.Quote(cwd) + `}
    outputs: {verdict: {type: string}}
  held:
    type: shell
    inputs: {upstream: {type: string, required: true}}
    config: ` + h.shell() + `
edges:
  - {from: names.outputs.stdout, to: check.inputs.left}
  - {from: names.outputs.stdout, to: check.inputs.right}
  - {from: check.outputs.verdict, to: held.inputs.upstream}
outputs: {}
`
	run := startRun(t, "run", graphFile(t, graph), "--store-dir", dir)
	pid := h.await(t, run.done)
	id := onlyRunID(t, dir)
	requireEntries(t, awaitRunning(t, dir, id, pid), "shell names ended", "gate check ended", "shell held running")
	h.open(t)
	run.wait(t)
	requireNoRecord(t, dir, id)
}

func TestRunRecordsALoopTestCommandGate(t *testing.T) {
	dir, h := t.TempDir(), newHold(t)
	graph := `schema_version: 0
id: record-loop
inputs: {}
nodes:
  producer:
    type: shell
    config: {command: /bin/sh, args: [-c, "printf '{}'"], stdout_json: true}
    outputs: {json: {type: json, required: true}}
    loop:
      max_attempts: 2
      gate:
        inputs: {candidate: {type: json, required: true}}
        config: {check_id: tests, kind: test_command, command: /bin/sh, args: [-c, ` + strconv.Quote(h.script()) + `], cwd: ` + strconv.Quote(t.TempDir()) + `, side_effects: none, input: candidate}
      bindings: [{from: candidate.outputs.json, to: gate.inputs.candidate}]
edges: []
outputs: {}
`
	run := startRun(t, "run", graphFile(t, graph), "--store-dir", dir)
	pid := h.await(t, run.done)
	id := onlyRunID(t, dir)
	requireEntries(t, awaitRunning(t, dir, id, pid), "shell producer ended", "gate producer running")
	h.open(t)
	run.wait(t)
	if run.code != exitOK {
		t.Fatalf("code=%d %s", run.code, run.errOut)
	}
	requireNoRecord(t, dir, id)
}

// heldClaude is a fake Claude Code CLI whose execution announces itself in
// dir/ready.<workspace name> and waits for dir/release.<workspace name>.
func heldClaude(t *testing.T, dir string) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "claude")
	script := "#!/bin/sh\ncase \"$*\" in\n *--version*) echo '2.1.332 (Claude Code)'; exit;;\n *--help*) echo '" + fakeClaudeHelp + "'; exit;;\nesac\ncat >/dev/null\n" +
		`name=${PWD##*/}; ` + announce(dir+"/ready.'$name'") + "; " + blockOn(dir+"/release.'$name'") + "\n" +
		`printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"structured_output":{"summary":"done","artifacts":[]}}'` + "\n"
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return binary
}

// heldAgent is a Claude graph with one node in a workspace of its own, and the
// hold of that node's execution.
func heldAgent(t *testing.T, holds, node string) (graphPath, workspace string, h hold) {
	t.Helper()
	workspace = wsRepo(t, node)
	name := filepath.Base(workspace)
	h = newHoldAt(t, filepath.Join(holds, "ready."+name), filepath.Join(holds, "release."+name))
	text := "schema_version: 0\nid: record-agent\ninputs: {}\nnodes:\n  " + node + ":\n    type: agent\n    config: {adapter: claude, workspace: " + quote(workspace) + ", task: edit}\n    outputs:\n      summary: {type: string}\nedges: []\noutputs: {}\n"
	return graphFile(t, text), workspace, h
}

// The Detect probes of a node and its execution are all processes of the run.
func TestRunRecordsTheProbesAndTheExecutionOfAnAgent(t *testing.T) {
	dir, holds := t.TempDir(), t.TempDir()
	graphPath, _, h := heldAgent(t, holds, "work")
	run := startRun(t, "run", graphPath, "--adapter", "claude", "--claude-bin", heldClaude(t, holds), "--store-dir", dir)
	pid := h.await(t, run.done)
	id := onlyRunID(t, dir)
	requireEntries(t, awaitRunning(t, dir, id, pid), "agent work ended", "agent work ended", "agent work running")
	h.open(t)
	run.wait(t)
	if run.code != exitOK {
		t.Fatalf("code=%d %s %s", run.code, run.out, run.errOut)
	}
	requireNoRecord(t, dir, id)
}

func postRun(t *testing.T, s *servedAPI, graphPath string) string {
	t.Helper()
	code, body := s.call(t, "POST", "/runs", `{"graph_path":`+quote(graphPath)+`,"inputs":[]}`)
	var started struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal([]byte(body), &started); err != nil || started.RunID == "" {
		t.Fatalf("POST /runs: %d %s", code, body)
	}
	return started.RunID
}

func TestConcurrentServedRunsRecordOnlyTheirOwnProcesses(t *testing.T) {
	holds := t.TempDir()
	s := startServe(t, "--claude-bin", heldClaude(t, holds))
	nodes := []string{"alpha", "beta"}
	ids, releases := make([]string, 2), make([]hold, 2)
	pids := make([]int, 2)
	for i, node := range nodes {
		graphPath, workspace, h := heldAgent(t, holds, node)
		s.register(t, workspace)
		ids[i], releases[i] = postRun(t, s, graphPath), h
	}
	for i := range nodes { // both runs are now inside one shared adapter
		pids[i] = releases[i].await(t, nil)
	}
	for i, node := range nodes {
		want := "agent " + node
		requireEntries(t, awaitRunning(t, s.dir, ids[i], pids[i]), want+" ended", want+" ended", want+" running")
	}
	for i := range nodes {
		releases[i].open(t)
		s.call(t, "GET", "/runs/"+ids[i]+"/events", "") // returns when the run is over
	}
	s.closeStdin()
	<-s.exit
	for _, id := range ids {
		requireNoRecord(t, s.dir, id)
	}
}

func TestServedShellRunIsRecorded(t *testing.T) {
	h := newHold(t)
	s := startServe(t)
	id := postRun(t, s, graphFile(t, recordedShellGraph(h)))
	pid := h.await(t, nil)
	requireEntries(t, awaitRunning(t, s.dir, id, pid), "shell first ended", "shell held running")
	h.open(t)
	s.call(t, "GET", "/runs/"+id+"/events", "")
	s.closeStdin()
	<-s.exit
	requireNoRecord(t, s.dir, id)
}

func TestResumableRunHasItsManifestAndItsRecordWhileItRuns(t *testing.T) {
	dir, h := t.TempDir(), newHold(t)
	run := startRun(t, "run", graphFile(t, recordedShellGraph(h)), "--store-dir", dir, "--resumable")
	pid := h.await(t, run.done)
	id := onlyRunID(t, dir)
	requireEntries(t, awaitRunning(t, dir, id, pid), "shell first ended", "shell held running")
	if _, err := (store.Store{Dir: dir}).ReadManifest(id); err != nil {
		t.Fatal(err)
	}
	h.open(t)
	run.wait(t)
	requireNoRecord(t, dir, id)
}

func TestFailedNodesAndCommandsThatCannotStartLeaveNoRecord(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	garbage := filepath.Join(t.TempDir(), "garbage")
	if err := os.WriteFile(garbage, []byte{0, 1, 2}, 0o700); err != nil { // exec format error
		t.Fatal(err)
	}
	for name, command := range map[string]string{
		"failed node":  `{command: /bin/sh, args: [-c, "exit 3"]}`,
		"cannot start": `{command: ` + quote(garbage) + `}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			graph := "schema_version: 0\nid: record-failure\ninputs: {}\nnodes:\n  bad:\n    type: shell\n    config: " + command + "\nedges: []\noutputs: {}\n"
			code, _, errOut := cli(t, "run", graphFile(t, graph), "--store-dir", dir)
			if code != exitRun || strings.Contains(errOut, "process record") {
				t.Fatalf("code=%d %s", code, errOut)
			}
			requireNoRecord(t, dir, onlyRunID(t, dir))
		})
	}
}

func TestCancelledNodeLeavesNoRecord(t *testing.T) {
	dir, h := t.TempDir(), newHold(t)
	run := startRun(t, "run", graphFile(t, recordedShellGraph(h)), "--store-dir", dir)
	pid := h.await(t, run.done)
	id := onlyRunID(t, dir)
	requireEntries(t, awaitRunning(t, dir, id, pid), "shell first ended", "shell held running")
	run.cancel()
	run.wait(t)
	if run.code != exitInterrupted {
		t.Fatalf("code=%d %s", run.code, run.errOut)
	}
	requireNoRecord(t, dir, id)
}

// A deadline cannot be fired on demand and no flag shortens an authored second,
// so a limit that ran out before the node started proves nothing and is retried
// with a longer one.
func TestTimedOutNodeLeavesNoRecord(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	for limit := time.Second; limit <= hangGuard; limit *= 4 {
		dir, h := t.TempDir(), newHold(t)
		started := filepath.Join(t.TempDir(), "started")
		graph := "schema_version: 0\nid: record-timeout\ninputs: {}\nnodes:\n  held:\n    type: shell\n    config: {command: /bin/sh, args: [-c, " +
			strconv.Quote(fmt.Sprintf(": > '%s'; ", started)+blockOn(h.release)) + "]}\nedges: []\noutputs: {}\n"
		code, _, errOut := cli(t, "run", graphFile(t, graph), "--store-dir", dir, "--run-timeout", limit.String())
		if code != exitRunTimeout {
			t.Fatalf("code=%d %s", code, errOut)
		}
		if _, err := os.Stat(started); err != nil {
			continue
		}
		requireNoRecord(t, dir, onlyRunID(t, dir))
		return
	}
	t.Fatal("the node never started within the limit")
}

// entryStates is the one segment `runs orphans --json` reports.
func entryStates(t *testing.T, dir, id string) cliProcessSegment {
	t.Helper()
	code, out, errOut := cli(t, "runs", "orphans", id, "--store-dir", dir, "--json")
	var doc cliDocument
	if err := json.Unmarshal([]byte(out), &doc); code != exitOK || err != nil || doc.ProcessReports == nil {
		t.Fatalf("code=%d %v %s %s", code, err, out, errOut)
	}
	reports := *doc.ProcessReports
	if len(reports) != 1 || reports[0].State != processesRecorded || len(reports[0].Segments) != 1 {
		t.Fatalf("reports %+v", reports)
	}
	return reports[0].Segments[0]
}

// The successful node's leader is reaped, so ADR-0083 calls what it left
// behind leader_gone: reported, never stopped.
func TestBackgroundChildOfASucceededNodeKeepsItsEntry(t *testing.T) {
	dir, h := t.TempDir(), newHold(t)
	script := fmt.Sprintf("/bin/sh -c \"%s\" >/dev/null 2>&1 &", strings.ReplaceAll(blockOn(h.release), "$", "\\$"))
	graph := "schema_version: 0\nid: record-background\ninputs: {}\nnodes:\n  spawn:\n    type: shell\n    config: {command: /bin/sh, args: [-c, " + strconv.Quote(script) + "]}\nedges: []\noutputs: {}\n"
	code, _, errOut := cli(t, "run", graphFile(t, graph), "--store-dir", dir)
	if code != exitOK {
		t.Fatalf("code=%d %s", code, errOut)
	}
	id := onlyRunID(t, dir)
	segments, err := store.Store{Dir: dir}.ReadProcesses(id)
	if err != nil || len(segments) != 1 || !segments[0].Closed {
		t.Fatalf("segments %+v, err %v", segments, err)
	}
	requireEntries(t, segments[0].Entries, "shell spawn running")
	// A live member is what makes the group listed at all.
	got := entryStates(t, dir, id)
	if got.Runner != orphans.RunnerOver || len(got.Entries) != 1 || got.Entries[0].State != orphans.LeaderGone {
		t.Fatalf("%+v", got)
	}
	h.open(t) // the child is still there to read, and ends
}

func TestKillNineOfTheRunnerLeavesAConfirmedRecordedProcess(t *testing.T) {
	dir, h := t.TempDir(), newHold(t)
	child := startCrashChild(t, "TestCrashHelperProcess", "cli", false, "run", graphFile(t, recordedShellGraph(h)), "--store-dir", dir)
	over := make(chan struct{})
	pid := h.await(t, over)
	id := onlyRunID(t, dir)
	awaitRunning(t, dir, id, pid)
	child.kill()

	got := entryStates(t, dir, id)
	if got.Runner != orphans.RunnerOver || len(got.Entries) != 1 {
		t.Fatalf("%+v", got)
	}
	if e := got.Entries[0]; e.State != orphans.Confirmed || e.PID != pid || e.NodeID != "held" || e.Kind != orphans.Kind(store.ProcessShell) {
		t.Fatalf("%+v", e)
	}
	h.open(t) // the orphan is alive: it reads the release and ends
}

// failingLog makes the event log of a run fail at its first event of type at. closed,
// when set, is closed after the writer.
type failingLog struct {
	*store.Writer
	at events.Type
	// node, when set, limits the failure to events of that node.
	node   string
	closed chan struct{}
	// failed, when set, gets a value once the log has failed.
	failed chan struct{}
}

func (f failingLog) Close() error {
	err := f.Writer.Close()
	if f.closed != nil {
		close(f.closed)
	}
	return err
}

func (f failingLog) Append(e events.Event) error {
	if e.Type == f.at && (f.node == "" || e.NodeID == f.node) {
		err := f.Writer.Append(events.Event{}) // it cannot be encoded
		select {
		case f.failed <- struct{}{}:
		default:
		}
		return err
	}
	return f.Writer.Append(e)
}

// failLogAt makes the log of every run the test starts fail at an event of type at.
func failLogAt(t *testing.T, at events.Type, closed chan struct{}) {
	t.Helper()
	old := openPersister
	openPersister = func(s store.Store, graph []byte) persister {
		return failingLog{Writer: s.NewWriter(graph), at: at, closed: closed}
	}
	t.Cleanup(func() { openPersister = old })
}

// chainGraph is a -> b -> c; each node leaves a file named after it in dir.
func chainGraph(t *testing.T, dir string) string {
	t.Helper()
	testenv.RequireExecutable(t, "/bin/sh")
	mark := func(node string) string {
		return "{command: /bin/sh, args: [-c, " + strconv.Quote("printf x; : > '"+filepath.Join(dir, node)+"'") + "]}"
	}
	return graphFile(t, `schema_version: 0
id: record-chain
inputs: {}
nodes:
  a: {type: shell, config: `+mark("a")+`, outputs: {stdout: {type: string}}}
  b: {type: shell, inputs: {from: {type: string, required: true}}, config: `+mark("b")+`, outputs: {stdout: {type: string}}}
  c: {type: shell, inputs: {from: {type: string, required: true}}, config: `+mark("c")+`}
edges:
  - {from: a.outputs.stdout, to: b.inputs.from}
  - {from: b.outputs.stdout, to: c.inputs.from}
outputs: {}
`)
}

func requireAllRan(t *testing.T, dir string) {
	t.Helper()
	for _, node := range []string{"a", "b", "c"} {
		if _, err := os.Stat(filepath.Join(dir, node)); err != nil {
			t.Fatalf("node %s did not run: %v", node, err)
		}
	}
}

func TestRecordThatStopsPrintsOneLineAndEveryNodeStillRuns(t *testing.T) {
	failLogAt(t, events.NodeStarted, nil)
	dir := t.TempDir()
	code, _, errOut := cli(t, "run", chainGraph(t, dir), "--store-dir", t.TempDir())
	if code != exitInternal || strings.Count(errOut, "warning: the process record") != 1 || !strings.Contains(errOut, "log_failed") {
		t.Fatalf("code=%d %s", code, errOut)
	}
	requireAllRan(t, dir)
}

// stuckWriter is a stderr that nobody reads until release is closed.
type stuckWriter struct{ release chan struct{} }

func (w stuckWriter) Write(p []byte) (int, error) {
	<-w.release
	return len(p), nil
}

func TestBlockedStderrNeverHoldsARunWhoseRecordStops(t *testing.T) {
	failLogAt(t, events.NodeStarted, nil)
	dir, stderr := t.TempDir(), stuckWriter{release: make(chan struct{})}
	args := []string{"run", chainGraph(t, dir), "--store-dir", t.TempDir(), "--json"}
	done := make(chan int, 1)
	go func() { done <- runCommand(context.Background(), args, io.Discard, stderr) }()
	t.Cleanup(func() { close(stderr.release) })
	select {
	case code := <-done:
		if code != exitInternal {
			t.Fatalf("code=%d", code)
		}
	case <-time.After(hangGuard):
		t.Fatal("the run waits for its stderr")
	}
	requireAllRan(t, dir)
}

func TestServedRunWhoseRecordStopsSaysSoOnServeStderr(t *testing.T) {
	closed := make(chan struct{})
	failLogAt(t, events.NodeFinished, closed) // serve cancels a run whose log failed
	s := startServe(t)
	postRun(t, s, chainGraph(t, t.TempDir()))
	select {
	case <-closed: // the writer waited for its line
	case <-time.After(hangGuard):
		t.Fatal("the served run did not end")
	}
	s.closeStdin()
	<-s.exit
	if got := s.stderr.String(); strings.Count(got, "warning: the process record") != 1 || !strings.Contains(got, "log_failed") {
		t.Fatalf("stderr %q", got)
	}
}
