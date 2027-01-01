package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F3.5 T6: durability of kept Shell logs proven with the built binary, as a
// user runs it: kill -9 in the middle of a Shell node, and runs prune.

// heldShellGraph runs one Shell node that prints its pid on stderr and then
// blocks until it is killed (TestCLIHelperProcess "wait").
const heldShellGraph = `schema_version: 0
id: kept-log-kill
inputs: {}
nodes:
  hold:
    type: shell
    config:
      command: "@TEST_BIN@"
      args: ["-test.run=^TestCLIHelperProcess$", "--", "wait"]
      env: {TARMIND_CLI_HELPER: "1"}
edges: []
outputs: {}
`

// builtRun is the built binary running `run` with the given arguments; its
// stderr is read line by line.
type builtRun struct {
	cmd    *exec.Cmd
	stderr *bufio.Reader
}

func startBuiltRun(t *testing.T, binary string, args ...string) *builtRun {
	t.Helper()
	cmd := exec.Command(binary, append([]string{"run"}, args...)...)
	pipe, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	run := &builtRun{cmd: cmd, stderr: bufio.NewReader(pipe)}
	t.Cleanup(run.kill)
	return run
}

// kill ends the CLI like kill -9 and waits until the operating system has
// released everything it held, the run lock included.
func (r *builtRun) kill() {
	_ = r.cmd.Process.Kill()
	_ = r.cmd.Wait()
}

// awaitNodePID reads stderr until the node published that it started. The
// read is the barrier: the line is printed from the event that follows the
// stored log bytes, so no sleep is needed.
func (r *builtRun) awaitNodePID(t *testing.T) int {
	t.Helper()
	found := make(chan int, 1)
	go func() {
		defer close(found)
		for {
			line, err := r.stderr.ReadString('\n')
			if m := childReady.FindStringSubmatch(line); m != nil {
				pid, _ := strconv.Atoi(m[1])
				found <- pid
				_, _ = io.Copy(io.Discard, r.stderr) // keep draining so the CLI never blocks on a full pipe
				return
			}
			if err != nil {
				return
			}
		}
	}()
	select {
	case pid, ok := <-found:
		if !ok {
			t.Fatal("the run ended before its node started")
		}
		return pid
	case <-time.After(60 * time.Second): // a hang guard, not a synchronization
		t.Fatal("timed out waiting for the node")
		return 0
	}
}

func tempArtifacts(t *testing.T, dir, runID string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(dir, runID, "artifacts", ".tmp-*"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// servedRun is the part of GET /runs/{id} the durability tests read.
type servedRun struct {
	Run struct {
		Status string `json:"status"`
	} `json:"run"`
	Artifacts []json.RawMessage `json:"artifacts"`
}

func getServedRun(t *testing.T, base, token, runID string) servedRun {
	t.Helper()
	req, _ := http.NewRequest("GET", base+"/runs/"+runID, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var doc servedRun
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&doc) != nil {
		t.Fatalf("GET /runs/%s: %d", runID, resp.StatusCode)
	}
	return doc
}

// F3.5 criterion 13 (ADR-0074, ADR-0027): kill -9 of the built CLI while a
// Shell node is streaming into its kept log leaves an interrupted run whose
// orphan temp file is listed neither by a fresh serve nor by runs show.
func TestKillNineDuringAKeptShellLogLeavesAnUnlistedTempFile(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the kill and lock case is proven on Linux only (F3.5 spec, Platform; ADR-0027 Windows)")
	}
	dir := t.TempDir()
	binary := builtCLI(t)
	running := startBuiltRun(t, binary, graphFile(t, heldShellGraph), "--keep-shell-logs", "--store-dir", dir, "--watch")
	node := running.awaitNodePID(t)
	t.Cleanup(func() {
		if p, err := os.FindProcess(node); err == nil {
			_ = p.Kill()
		}
	})
	runID := onlyRunID(t, dir)
	if temps := tempArtifacts(t, dir, runID); len(temps) != 1 {
		t.Fatalf("the streaming log must be an open temp file before the kill, found %v", temps)
	}

	running.kill()

	if got := listedRun(t, dir); got.Status != store.StatusInterrupted {
		t.Fatalf("after kill -9 the run reads %q, want %q", got.Status, store.StatusInterrupted)
	}
	if temps := tempArtifacts(t, dir, runID); len(temps) != 1 {
		t.Fatalf("the orphan temp file is the case under test, found %v", temps)
	}
	base, token := startBuiltServe(t, binary, dir)
	if served := getServedRun(t, base, token, runID); served.Run.Status != string(store.StatusInterrupted) || len(served.Artifacts) != 0 {
		t.Fatalf("a fresh serve lists %+v", served)
	}
	code, out, errout := cli(t, "runs", "show", runID, "--store-dir", dir, "--json")
	var shown shownArtifacts
	if code != exitOK || json.Unmarshal([]byte(out), &shown) != nil || len(shown.Artifacts) != 0 {
		t.Fatalf("runs show: %d %q %q", code, out, errout)
	}
	if code, out, _ = cli(t, "runs", "show", runID, "--store-dir", dir); code != exitOK || strings.Contains(out, "Artifacts:") || strings.Contains(out, ".tmp-") {
		t.Fatalf("runs show human: %d %q", code, out)
	}
}

// F3.5 criterion 14 end to end: the built runs prune removes a run that holds a
// stored Shell log together with its artifacts/ directory.
func TestBuiltRunsPruneRemovesARunWithItsStoredLog(t *testing.T) {
	t.Parallel()
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	dir := t.TempDir()
	binary := builtCLI(t)
	graph := shellGraph(t, shNode("talk", "printf 'kept log line'", ""))
	for range 2 {
		if out, err := exec.Command(binary, "run", graph, "--keep-shell-logs", "--store-dir", dir).CombinedOutput(); err != nil {
			t.Fatalf("run: %v %s", err, out)
		}
	}
	runs, err := store.Store{Dir: dir}.List()
	if err != nil || len(runs) != 2 {
		t.Fatalf("stored runs %+v: %v", runs, err)
	}
	oldest, newest := runs[1].RunID, runs[0].RunID
	if runs[1].StartedAt.After(runs[0].StartedAt) {
		oldest, newest = newest, oldest
	}
	for _, id := range []string{oldest, newest} {
		if files, _ := os.ReadDir(filepath.Join(dir, id, "artifacts")); len(files) != 1 {
			t.Fatalf("run %s keeps %d log files, want 1", id, len(files))
		}
	}
	configureRetention(t, dir, store.Retention{MaxRuns: 1})

	out, err := exec.Command(binary, "runs", "prune", "--store-dir", dir).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "Removed 1 run(s)") || !strings.Contains(string(out), oldest) {
		t.Fatalf("prune: %v %s", err, out)
	}
	if _, err := os.Lstat(filepath.Join(dir, oldest)); !os.IsNotExist(err) {
		t.Fatalf("the pruned run directory (with artifacts/) is still there: %v", err)
	}
	if files, _ := os.ReadDir(filepath.Join(dir, newest, "artifacts")); len(files) != 1 {
		t.Fatalf("the kept run lost its log: %v", files)
	}
}
