//go:build linux || darwin

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/store"
)

// oneHeld is a resumable run of a single node with this script, once the node
// has announced itself on held.
func oneHeld(t *testing.T, held hold, script string, flags ...string) (liveCommand, store.Store, string) {
	t.Helper()
	s, work := store.Store{Dir: t.TempDir()}, t.TempDir()
	doc := "schema_version: 0\nid: hangup-one\ninputs: {}\nnodes:\n" + shellNode(work, "held", script) + "edges: []\noutputs: {}\n"
	live := startCommand(t, nil, append([]string{"run", graphFile(t, doc), "--store-dir", s.Dir, "--resumable"}, flags...)...)
	held.await(t, nil)
	return live, s, onlyRunID(t, s.Dir)
}

// Validation 4 of ADR-0091: the first signal decides what becomes of the run, and
// only SIGINT and SIGTERM shorten the grace. The node ignores SIGTERM, so the
// recorded time until the forced kill tells whether the grace was cut.
//
// roadmap: F3.4-AC1, F3.4-AC2
func TestSignalOrderDecidesTheRunAndItsGrace(t *testing.T) {
	cases := map[string]struct {
		first, second syscall.Signal
		grace         string
		cut           bool
	}{
		"hangup then SIGTERM": {syscall.SIGHUP, syscall.SIGTERM, "50s", true},
		"hangup then SIGINT":  {syscall.SIGHUP, syscall.SIGINT, "50s", true},
		"hangup twice":        {syscall.SIGHUP, syscall.SIGHUP, "1s", false},
		"SIGTERM then hangup": {syscall.SIGTERM, syscall.SIGHUP, "1s", false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			held := newHold(t)
			live, s, id := oneHeld(t, held, "trap '' TERM; "+held.script(), "--cancel-grace", tc.grace)
			begun := events.RunInterrupted
			if tc.first != syscall.SIGHUP {
				begun = events.CancelRequested
			}
			live.signal(t, tc.first)
			awaitEvents(t, s, id, begun, 1) // the first signal was taken
			live.signal(t, tc.second)
			live.requireExit(t, exitInterrupted)
			if tc.first == syscall.SIGHUP {
				requireHungUp(t, s, id, "process_terminated held")
			} else {
				requireCancelled(t, s, id)
			}
			stopped := recordedOf(t, s, id, events.ProcessTerminated)[0].Payload.(events.ProcessTerminatedPayload)
			if stopped.Method != "forced" || (stopped.ElapsedMS < stopped.GraceMS) != tc.cut {
				t.Errorf("cut %t: %+v", tc.cut, stopped)
			}
		})
	}
}

// Validation 6 of ADR-0091: exit 0 after our SIGTERM proves nothing.
//
// roadmap: F3.3-AC2
func TestNodeThatExitsZeroOnOurSIGTERMIsUncertain(t *testing.T) {
	held := newHold(t)
	live, s, id := oneHeld(t, held, "trap 'exit 0' TERM; "+announce(held.ready)+"; sleep 600 & wait")
	live.signal(t, syscall.SIGHUP)
	live.requireExit(t, exitInterrupted)
	requireHungUp(t, s, id, "process_terminated held")
	if code, document, _ := resumeJSON(t, s, id); code != exitRun || document.Error == nil || !slices.Equal(document.Error.Nodes, []string{"held"}) {
		t.Fatalf("code=%d %+v", code, document.Error)
	}
}

// Validation 6 of ADR-0091: a node that had failed by itself ends the run.
//
// roadmap: F3.4-AC2
func TestHangupBesideAFailedNodeEndsTheRunAsFailed(t *testing.T) {
	held, work, s := newHold(t), t.TempDir(), store.Store{Dir: t.TempDir()}
	doc := "schema_version: 0\nid: hangup-failed\ninputs: {}\nnodes:\n" + shellNode(work, "broken", "exit 3") +
		shellNode(work, "held", held.script()) + "edges: []\noutputs: {}\n"
	live := startCommand(t, nil, "run", graphFile(t, doc), "--store-dir", s.Dir, "--resumable")
	held.await(t, nil)
	id := onlyRunID(t, s.Dir)
	awaitEnded(t, s, id, "broken")
	live.signal(t, syscall.SIGHUP)
	live.requireExit(t, exitRun)
	want := []string{"run_interrupted", "process_terminated held", "node_finished broken failed", "node_finished held cancelled", "run_finished"}
	if got := afterHangup(t, s, id); !slices.Equal(got, want) {
		t.Fatalf("after the hangup: %v, want %v", got, want)
	}
}

// blockingGit changes the PATH of a command to a git that is held.
func blockingGit(t *testing.T, held hold) func(*exec.Cmd) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\n"+held.script()+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return func(cmd *exec.Cmd) {
		cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
}

// Validation 7 of ADR-0091: a hangup during the checks records nothing, neither
// for a run nor for a resume.
//
// roadmap: F3.4-AC2, F3.3-AC2
func TestHangupDuringTheChecksRecordsNothing(t *testing.T) {
	t.Run("run", func(t *testing.T) {
		f, held := newIsolatedRun(t), newHold(t)
		live := startCommand(t, blockingGit(t, held), f.runArgs()...)
		held.await(t, nil)
		live.signal(t, syscall.SIGHUP)
		live.requireExit(t, exitInterrupted)
		if runs, err := f.store().List(); err != nil || len(runs) != 0 {
			t.Fatalf("stored %v, %v", runs, err)
		}
	})
	t.Run("resume", func(t *testing.T) {
		f, held := newIsolatedRun(t), newHold(t)
		writeText(t, filepath.Join(f.marks, "die-b"), "")
		crash(t, nil, f.runArgs()...)
		id := onlyRunID(t, f.dir)
		before := f.state(t, id)
		live := startCommand(t, blockingGit(t, held), "runs", "resume", id, "--store-dir", f.dir, "--retry", "b")
		held.await(t, nil)
		live.signal(t, syscall.SIGHUP)
		live.requireExit(t, exitInterrupted)
		if after := f.state(t, id); after != before {
			t.Fatalf("the hangup changed the run:\n%s\n%s", before, after)
		}
	})
}

// Validation 5 of ADR-0091: the hangup stops the second isolated unit. Its
// worktree and the refs stay although the run asks to keep no worktree, and the
// resume integrates it on top of the first unit.
//
// roadmap: F3.3-AC1, F3.3-AC2
func TestHangupKeepsTheWorktreeAndRefsOfAStoppedUnit(t *testing.T) {
	want := uninterrupted(t)
	f, held := newIsolatedRun(t), newHold(t)
	doc := strings.ReplaceAll(fileText(t, f.graph), "kill -9 $PPID $$", held.script())
	writeText(t, f.graph, doc)
	writeText(t, filepath.Join(f.marks, "die-b"), "") // b is held once
	live := startCommand(t, nil, f.runArgs("--retain-worktrees", "never")...)
	held.await(t, nil)
	live.signal(t, syscall.SIGHUP)
	live.requireExit(t, exitInterrupted)
	id := onlyRunID(t, f.dir)
	facts := afterHangup(t, f.store(), id)
	if slices.ContainsFunc(facts, func(fact string) bool {
		return strings.HasPrefix(fact, "node_") || strings.HasPrefix(fact, "workspace_") || strings.HasPrefix(fact, "run_finished")
	}) || !slices.Contains(facts, "attempt_finished b") {
		t.Fatalf("after the hangup: %v", facts)
	}
	if left := f.worktrees(t); len(left) != 1 || fileText(t, filepath.Join(left[0], "b.txt")) != "b" {
		t.Fatalf("worktrees left: %v", left)
	}
	if refs := isolationGit(t, f.source, "for-each-ref", "--format=%(refname)", "refs/tarmind"); !strings.Contains(refs, f.ref(id)) || !strings.Contains(refs, "/units/a") {
		t.Fatalf("refs %s", refs)
	}
	f.requireResumedLike(t, want)
}
