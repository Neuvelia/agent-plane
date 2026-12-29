//go:build darwin || linux

package gitstate

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// calls is a recorder that notes what it was told, in order.
type calls struct {
	mu   sync.Mutex
	list []string
	open func() bool // the question of an entry whose settle found no proof yet
}

func (c *calls) note(call string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.list = append(c.list, call)
}

func (c *calls) Starting() proctree.RecordEntry { c.note("starting"); return c }
func (c *calls) Started(proctree.Identity)      { c.note("started") }
func (c *calls) Ended()                         { c.note("ended") }

func (c *calls) Track(empty func() bool) func() {
	return func() {
		if empty() {
			c.note("settled")
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.open = empty
	}
}

// requireSettled requires the calls of a child that was started and settled. A
// killed descendant can stay a zombie for a while, and while other programs fork
// the group is then not proven empty when Run returns. An entry left open for
// that reason is asked again, as the store does at close.
func (c *calls) requireSettled(t *testing.T) {
	t.Helper()
	c.mu.Lock()
	open := c.open
	c.mu.Unlock()
	if open != nil {
		for deadline := time.Now().Add(10 * time.Second); !open(); {
			if time.Now().After(deadline) {
				t.Fatal("the group was never proven empty")
			}
		}
		c.note("settled")
	}
	c.require(t, "starting", "started", "ended", "settled")
}

func (c *calls) require(t *testing.T, want ...string) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !slices.Equal(c.list, want) {
		t.Fatalf("recorder was told %q, want %q", c.list, want)
	}
}

func requireClass(t *testing.T, err *RunError, want RunClass) {
	t.Helper()
	if err.Class != want {
		t.Fatalf("class %q, want %q", err.Class, want)
	}
}

// useGit substitutes the git executable for one test.
func useGit(t *testing.T, path string) {
	t.Helper()
	previous := resolveGit
	resolveGit = func() (string, error) { return path, nil }
	t.Cleanup(func() { resolveGit = previous })
}

func TestRecordedGitThatExitsNonZeroSettlesItsEntry(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	script := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 3\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	useGit(t, script)
	var c calls
	_, err := Run(context.Background(), t.TempDir(), RunOptions{Recorder: &c}, "merge-tree")
	var exit *RunError
	if !errors.As(err, &exit) || exit.Class != RunExit || exit.ExitCode != 3 {
		t.Fatalf("err %v", err)
	}
	c.requireSettled(t)
}

func TestRecordedGitThatTimesOutSettlesItsEntry(t *testing.T) {
	fifo := fakeGit(t)
	var c calls
	done := runFake(context.Background(), RunOptions{Timeout: 500 * time.Millisecond, Recorder: &c})
	readPID(t, fifo)
	requireClass(t, awaitRun(t, done), RunTimeout)
	c.requireSettled(t)
}

func TestRecordedGitThatIsCancelledSettlesItsEntry(t *testing.T) {
	fifo := fakeGit(t)
	ctx, cancel := context.WithCancel(context.Background())
	var c calls
	done := runFake(ctx, RunOptions{Recorder: &c})
	readPID(t, fifo)
	cancel()
	requireClass(t, awaitRun(t, done), RunCancelled)
	c.requireSettled(t)
}

func TestRecordedGitThatCannotStartEndsItsEntryWithoutAStart(t *testing.T) {
	garbage := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(garbage, []byte{0, 1, 2}, 0o700); err != nil {
		t.Fatal(err)
	}
	useGit(t, garbage)
	var c calls
	_, err := Run(context.Background(), t.TempDir(), RunOptions{Recorder: &c}, "write-tree")
	var start *RunError
	if !errors.As(err, &start) || start.Class != RunStart {
		t.Fatalf("err %v", err)
	}
	c.require(t, "starting", "ended")
}

func TestGitThatIsNeverStartedIsNotAnnounced(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	useGit(t, sh)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var c calls
	if _, err := Run(ctx, t.TempDir(), RunOptions{Recorder: &c}, "add"); err == nil {
		t.Fatal("a cancelled call ran")
	}
	c.require(t)
}

// shellGit substitutes a git that runs body.
func shellGit(t *testing.T, body string) {
	t.Helper()
	testenv.RequireExecutable(t, "/bin/sh")
	script := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	useGit(t, script)
}

func TestRecordedGitOverItsOutputLimitSettlesItsEntry(t *testing.T) {
	shellGit(t, "printf 'more than four bytes'")
	var c calls
	_, err := Run(context.Background(), t.TempDir(), RunOptions{StdoutLimit: 4, Recorder: &c}, "write-tree")
	var limit *RunError
	if !errors.As(err, &limit) || limit.Class != RunOutputLimit {
		t.Fatalf("err %v", err)
	}
	c.requireSettled(t)
}

// A helper that Git leaves in its group is swept before the entry ends.
func TestRecordedGitThatLeavesAHelperSettlesItsEntryOnceTheHelperIsGone(t *testing.T) {
	shellGit(t, "/bin/sleep 60 >/dev/null 2>&1 &\necho $!")
	var c calls
	result, err := Run(context.Background(), t.TempDir(), RunOptions{Recorder: &c}, "add")
	if err != nil {
		t.Fatal(err)
	}
	helper, err := strconv.Atoi(strings.TrimSpace(string(result.Stdout)))
	if err != nil {
		t.Fatalf("fake git reported %q", result.Stdout)
	}
	if alive(helper) {
		t.Cleanup(func() { _ = syscall.Kill(helper, syscall.SIGKILL) })
		t.Errorf("helper %d outlived Run", helper)
	}
	c.requireSettled(t)
}
