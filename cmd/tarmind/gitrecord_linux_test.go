package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// breakRecord makes every later write of this process to path fail, by putting
// /dev/full in the place of the open file.
func breakRecord(t *testing.T, path string) {
	t.Helper()
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skipf("no /dev/full: %v", err)
	}
	t.Cleanup(func() { _ = full.Close() })
	fds, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skipf("no /proc/self/fd: %v", err)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range fds {
		fd, err := strconv.Atoi(entry.Name())
		if target, linkErr := os.Readlink("/proc/self/fd/" + entry.Name()); err != nil || linkErr != nil || target != real {
			continue
		}
		if err := syscall.Dup3(int(full.Fd()), fd, syscall.O_CLOEXEC); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatalf("no open descriptor of %s", path)
}

// A record that cannot be written changes nothing in what isolation does.
func TestGitHelpersRunAsBeforeWhenTheRecordCannotBeWritten(t *testing.T) {
	t.Parallel()
	f := newShellIsolationFixture(t)
	dir, h := t.TempDir(), newHold(t)
	graph := isolatedGraph(t, f, []string{"a"}, map[string]string{"a": "echo x >made.txt; " + h.script()})
	run := startRun(t, "run", graph, "--store-dir", dir, "--worktree-root", f.root)
	pid := h.await(t, run.done)
	id := onlyRunID(t, dir)
	awaitRunning(t, dir, id, pid)
	breakRecord(t, filepath.Join(dir, id, "processes.jsonl"))
	h.open(t)
	run.wait(t)
	if run.code != exitOK || strings.Count(run.errOut, "warning: the process record") != 1 || !strings.Contains(run.errOut, "write_failed") {
		t.Fatalf("code=%d %s %s", run.code, run.out, run.errOut)
	}
	ref := isolationGit(t, f.source, "for-each-ref", "--format=%(refname)", "refs/tarmind/"+id+"/integrated")
	if ref == "" || isolationGit(t, f.source, "show", ref+":made.txt") != "x" {
		t.Fatalf("the unit was not integrated: %q", ref)
	}
	if left, err := os.ReadDir(f.root); err != nil || len(left) != 0 {
		t.Fatalf("worktrees left: %v %v", left, err)
	}
}
