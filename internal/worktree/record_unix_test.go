//go:build darwin || linux

package worktree

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Neuvelia/tarmind/internal/gitlocate"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// pids is a recorder that notes which processes it was told about.
type pids struct {
	mu      sync.Mutex
	started []int
	ended   []int
}

type pidEntry struct {
	of  *pids
	pid int
}

func (p *pids) Starting() proctree.RecordEntry { return &pidEntry{of: p} }

func (e *pidEntry) Started(identity proctree.Identity) {
	e.of.mu.Lock()
	defer e.of.mu.Unlock()
	e.pid = identity.PID
	e.of.started = append(e.of.started, identity.PID)
}

func (e *pidEntry) Ended() {
	e.of.mu.Lock()
	defer e.of.mu.Unlock()
	e.of.ended = append(e.of.ended, e.pid)
}

// loggedGit puts a git on PATH that writes "pid arguments" and then becomes the
// real one, so every command of the package is seen with its process id.
func loggedGit(t *testing.T) (log string) {
	t.Helper()
	testenv.RequireExecutable(t, "/bin/sh")
	real, err := gitlocate.ResolveGit()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	log = filepath.Join(dir, "log")
	script := "#!/bin/sh\necho \"$$ $*\" >>'" + log + "'\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

// commands lists every logged Git command in order, marked by whether the
// recorder was told about its process.
func commands(t *testing.T, log string, recorded []int) []string {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		fields := strings.Fields(line)
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			t.Fatalf("logged %q", line)
		}
		args := fields[1:]
		for len(args) > 1 && args[0] == "-c" {
			args = args[2:]
		}
		name := args[0]
		if name == "worktree" {
			name += " " + args[1]
		}
		if slices.Contains(recorded, pid) {
			name = "recorded: " + name
		}
		out = append(out, name)
	}
	return out
}

// lifeCycle runs one unit from Create to Remove with seen as its recorder.
func lifeCycle(t *testing.T, f fixture, seen proctree.Recorder) {
	t.Helper()
	ctx, src := context.Background(), f.pre
	src.Recorder = seen
	h, err := f.mgr.Create(ctx, src, "run", "node")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(h.Path(), "new.txt"), "new\n")
	unit, err := f.mgr.Snapshot(ctx, h, unitRef(t, "node"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.mgr.Integrate(ctx, src, tipRef(t), "", Unit{Commit: unit.Commit}); err != nil {
		t.Fatal(err)
	}
	if err := f.mgr.Remove(ctx, h); err != nil {
		t.Fatal(err)
	}
}

// Exactly the commands that change something are recorded, over the whole life
// cycle of a unit (ADR-0083 decision 1, Q5).
func TestOnlyTheMutatingGitCommandsOfAUnitAreRecorded(t *testing.T) {
	f := newFixture(t)
	log := loggedGit(t)
	var seen pids
	lifeCycle(t, f, &seen)
	want := []string{
		// Create
		"config", "recorded: worktree add", "config", "recorded: reset", "rev-parse", "rev-parse",
		// Snapshot
		"config", "recorded: add", "ls-files", "recorded: write-tree", "recorded: commit-tree", "symbolic-ref", "recorded: update-ref", "diff-tree",
		// Integrate
		"symbolic-ref", "rev-parse", "config", "config", "recorded: merge-tree", "recorded: commit-tree", "diff-tree", "recorded: update-ref",
		// Remove
		"recorded: worktree remove",
	}
	if got := commands(t, log, seen.started); !slices.Equal(got, want) {
		t.Fatalf("commands\n%q\nwant\n%q", got, want)
	}
	if !slices.Equal(seen.started, seen.ended) {
		t.Fatalf("started %v, ended %v", seen.started, seen.ended)
	}
}

func TestAConflictingMergeSettlesItsEntry(t *testing.T) {
	f := newFixture(t)
	ctx, tip := context.Background(), tipRef(t)
	var seen pids
	src := f.pre
	src.Recorder = &seen
	var units []string
	for _, node := range []string{"a", "b"} {
		h, err := f.mgr.Create(ctx, src, "run", node)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(h.Path(), "shared.txt"), node+"\n")
		unit, err := f.mgr.Snapshot(ctx, h, unitRef(t, node))
		if err != nil {
			t.Fatal(err)
		}
		units = append(units, unit.Commit)
	}
	first, err := f.mgr.Integrate(ctx, src, tip, "", Unit{Commit: units[0]})
	if err != nil {
		t.Fatal(err)
	}
	log := loggedGit(t)
	before := len(seen.started)
	result, err := f.mgr.Integrate(ctx, src, tip, first.TipCommit, Unit{Commit: units[1]})
	if err != nil || !result.Conflict {
		t.Fatalf("%+v %v", result, err)
	}
	if got := commands(t, log, seen.started[before:]); !slices.Equal(got, []string{"symbolic-ref", "rev-parse", "config", "config", "recorded: merge-tree"}) {
		t.Fatalf("commands %q", got)
	}
	if !slices.Equal(seen.started, seen.ended) {
		t.Fatalf("started %v, ended %v", seen.started, seen.ended)
	}
}

// The golden proof of a node records what changes something, the patch included.
func TestOnlyTheMutatingGitCommandsOfAGoldenProofAreRecorded(t *testing.T) {
	f := newFixture(t)
	log := loggedGit(t)
	var seen pids
	ctx, src := context.Background(), f.pre
	src.Recorder = &seen
	h, err := f.mgr.Create(ctx, src, "run", "node-golden")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.mgr.ApplyPatch(ctx, h, patchFile(t, addsDone)); err != nil {
		t.Fatal(err)
	}
	if err := f.mgr.Remove(ctx, h); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"config", "recorded: worktree add", "config", "recorded: reset", "rev-parse", "rev-parse",
		"config", "recorded: apply",
		"recorded: worktree remove",
	}
	if got := commands(t, log, seen.started); !slices.Equal(got, want) {
		t.Fatalf("commands\n%q\nwant\n%q", got, want)
	}
}
