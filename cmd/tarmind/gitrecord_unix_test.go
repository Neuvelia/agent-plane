//go:build linux || darwin

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/Neuvelia/tarmind/internal/gitlocate"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// holdGit puts a git on PATH that passes everything to the real one, except the
// first command that holds match: that one ignores SIGTERM, announces itself on
// h and waits there. held, when set, stays open for as long as it runs.
func holdGit(t *testing.T, match, held string, h hold) {
	t.Helper()
	testenv.RequireExecutable(t, "/bin/sh")
	real, err := gitlocate.ResolveGit()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	open := ""
	if held != "" {
		open = "exec 3<>'" + held + "'; "
	}
	script := "#!/bin/sh\ncase \" $* \" in *' " + match + " '*)\n" +
		"  if mkdir '" + filepath.Join(dir, "once") + "' 2>/dev/null; then trap '' TERM; " + open + h.script() + "; fi ;;\n" +
		"esac\nexec '" + real + "' \"$@\"\n"
	writeScript(t, filepath.Join(dir, "git"), script)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// isolatedGraph is a graph of isolated loop Shell nodes, one for each script,
// that work on f's repository.
func isolatedGraph(t *testing.T, f shellIsolationFixture, units []string, scripts map[string]string) string {
	t.Helper()
	nodes := ""
	for _, id := range units {
		nodes += shellIsolationNode(id, f.source, scripts[id])
	}
	return graphFile(t, "schema_version: 0\nid: record-git\nunits: ["+strings.Join(units, ", ")+"]\ninputs: {}\nnodes:\n"+
		strings.ReplaceAll(nodes, "GATE_CWD", quote(f.source))+"edges: []\noutputs: {}\n")
}

// kindsOf renders the entries of one kind as their node ids, in record order.
func kindsOf(entries []store.ProcessEntry, kind store.ProcessKind) []string {
	var nodes []string
	for _, e := range entries {
		if e.Kind == kind {
			nodes = append(nodes, e.NodeID)
		}
	}
	return nodes
}

// A Git helper that outlives its killed runner is found and ended.
func TestKillNineLeavesTheGitHelperOfAnIsolatedNodeConfirmedUntilItIsTerminated(t *testing.T) {
	f := newShellIsolationFixture(t)
	dir, h := t.TempDir(), newHold(t)
	held := filepath.Join(t.TempDir(), "held")
	if err := syscall.Mkfifo(held, 0o600); err != nil {
		t.Fatal(err)
	}
	holdGit(t, "add --all", held, h)
	ended := endOfFile(t, held)
	graph := isolatedGraph(t, f, []string{"staged"}, map[string]string{"staged": "echo x >made.txt"})
	runner := startCrashChild(t, "TestCrashHelperProcess", "cli", false, "run", graph, "--store-dir", dir, "--worktree-root", f.root)
	pid := h.await(t, nil)
	gone := false
	killGroupUnless(t, identityOf(t, pid), pid, &gone)
	id := onlyRunID(t, dir)
	requireEntries(t, awaitRunning(t, dir, id, pid), "git staged ended", "git staged ended", "shell staged ended", "gate staged ended", "git staged running")
	runner.kill()

	want := fmt.Sprintf(`git node "staged" pid %d`, pid)
	if code, out, errOut := cli(t, "runs", "orphans", id, "--store-dir", dir); code != exitOK || !strings.Contains(out, want+": confirmed") {
		t.Fatalf("code=%d %q %q", code, out, errOut)
	}
	code, out, errOut := cli(t, "runs", "orphans", id, "--terminate", "--cancel-grace", "200ms", "--store-dir", dir)
	if code != exitOK || !strings.Contains(out, want+": forced") {
		t.Fatalf("code=%d %q %q", code, out, errOut)
	}
	await(t, ended, "the fake git still holds the FIFO")
	gone = true
}

// Two isolated nodes run at the same time: every Git process is recorded as the
// one of the node it works for.
func TestGitHelpersOfTwoIsolatedNodesCarryTheirOwnNodeID(t *testing.T) {
	t.Parallel()
	f := newShellIsolationFixture(t)
	dir, left, one, two := t.TempDir(), newHold(t), newHold(t), newHold(t)
	// The background child keeps the record of a finished run.
	script := func(h hold) string {
		return "/bin/sh -c " + strconv.Quote(strings.ReplaceAll(blockOn(left.release), "$", `\$`)) + " >/dev/null 2>&1 & echo x >made.txt; " + h.script()
	}
	graph := isolatedGraph(t, f, []string{"a", "b"}, map[string]string{"a": script(one), "b": script(two)})
	run := startRun(t, "run", graph, "--store-dir", dir, "--worktree-root", f.root)
	one.await(t, run.done)
	two.await(t, run.done) // both nodes are running now
	one.open(t)
	two.open(t)
	run.wait(t)
	id := onlyRunID(t, dir)
	segments, err := store.Store{Dir: dir}.ReadProcesses(id)
	if err != nil || len(segments) != 1 {
		t.Fatalf("code=%d %+v %v %s", run.code, segments, err, run.errOut)
	}
	// In record order: worktree add and checkout for a and b; then for a and b stage,
	// write-tree, commit-tree, update-ref, merge-tree, commit-tree, update-ref;
	// then worktree remove for each.
	want := slices.Concat([]string{"a", "a", "b", "b"}, slices.Repeat([]string{"a"}, 7), slices.Repeat([]string{"b"}, 7), []string{"a", "b"})
	if got := kindsOf(segments[0].Entries, store.ProcessGit); !slices.Equal(got, want) {
		t.Fatalf("git entries of %q, want %q\n%s", got, want, run.out)
	}
	for _, e := range segments[0].Entries {
		if e.Kind == store.ProcessGit && (!e.Ended || e.Identity == nil) {
			t.Fatalf("unsettled git entry %+v", e)
		}
	}
}

func TestCleanIsolatedRunLeavesNoRecord(t *testing.T) {
	t.Parallel()
	f := newShellIsolationFixture(t)
	graph := isolatedGraph(t, f, []string{"a"}, map[string]string{"a": "echo x >made.txt"})
	dir := t.TempDir()
	code, out, errOut := cli(t, "run", graph, "--store-dir", dir, "--worktree-root", f.root)
	if code != exitOK || strings.Contains(errOut, "process record") {
		t.Fatalf("code=%d %s %s", code, out, errOut)
	}
	requireNoRecord(t, dir, onlyRunID(t, dir))
}

func TestServedIsolatedRunRecordsItsGitHelpers(t *testing.T) {
	f := newShellIsolationFixture(t)
	h := newHold(t)
	holdGit(t, "merge-tree", "", h)
	graph := isolatedGraph(t, f, []string{"a"}, map[string]string{"a": "echo x >made.txt"})
	s := startServe(t, "--worktree-root", f.root)
	id := postRun(t, s, graph)
	pid := h.await(t, nil)
	entries := awaitRunning(t, s.dir, id, pid)
	// worktree add, reset, add, write-tree, commit-tree, update-ref, merge-tree
	if got := kindsOf(entries, store.ProcessGit); !slices.Equal(got, slices.Repeat([]string{"a"}, 7)) {
		t.Fatalf("git entries of %q", got)
	}
	h.open(t)
	s.call(t, "GET", "/runs/"+id+"/events", "")
	s.closeStdin()
	<-s.exit
	requireNoRecord(t, s.dir, id)
}

func TestResumableIsolatedRunRecordsItsGitHelpers(t *testing.T) {
	f := newShellIsolationFixture(t)
	dir, h := t.TempDir(), newHold(t)
	holdGit(t, "merge-tree", "", h)
	graph := isolatedGraph(t, f, []string{"a"}, map[string]string{"a": "echo x >made.txt"})
	run := startRun(t, "run", graph, "--store-dir", dir, "--worktree-root", f.root, "--resumable")
	pid := h.await(t, run.done)
	id := onlyRunID(t, dir)
	entries := awaitRunning(t, dir, id, pid)
	if got := kindsOf(entries, store.ProcessGit); !slices.Equal(got, slices.Repeat([]string{"a"}, 7)) {
		t.Fatalf("git entries of %q", got)
	}
	h.open(t)
	run.wait(t)
	if run.code != exitOK {
		t.Fatalf("code=%d %s", run.code, run.errOut)
	}
	requireNoRecord(t, dir, id)
}
