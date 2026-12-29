//go:build linux || darwin

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// What a node, its agent CLI or a Git command of the runner does while a hangup
// stops it (ADR-0091 decisions 1, 3 and 4), over real processes and signals.

// complainingCLI is a fake agent CLI around binary, which still answers the
// probes: it runs work, is held and prints record on SIGTERM.
func complainingCLI(t *testing.T, binary, record, work string, held hold) string {
	t.Helper()
	script := "#!/bin/sh\ncase \"$*\" in *--version*|*--help*) exec '" + binary + "' \"$@\";; esac\n" +
		"cat >/dev/null\n" + work + "\ntrap \"printf '%s\\n' '" + strings.ReplaceAll(record, `"`, `\"`) + "'; exit 1\" TERM\n" + held.script() + "\n"
	path := filepath.Join(t.TempDir(), filepath.Base(binary))
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// codexFixture is claudeFixture for the Codex adapter.
func codexFixture(t *testing.T) (graphPath, binary string) {
	t.Helper()
	graphPath, _ = claudeFixture(t)
	text, err := os.ReadFile(graphPath)
	if err != nil {
		t.Fatal(err)
	}
	writeText(t, graphPath, strings.Replace(string(text), "adapter: claude", "adapter: codex", 1))
	binary = filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(binary, []byte(appendingCodex), 0o700); err != nil {
		t.Fatal(err)
	}
	return graphPath, binary
}

// complaint is an adapter and the error record that its CLI prints when it is
// stopped.
type complaint struct {
	fixture func(*testing.T) (graph, binary string)
	record  string
	flags   []string
}

// complaints has every adapter that hands out the shared Git guard.
func complaints() map[string]complaint {
	failedResult := `{"type":"result","subtype":"error","is_error":true}`
	return map[string]complaint{
		"codex":        {fixture: codexFixture, record: `{"type":"error"}`},
		"claude":       {fixture: claudeFixture, record: failedResult},
		"cursor-agent": {fixture: cursorFixture, record: failedResult},
		"grok":         {fixture: grokFixture, record: failedResult},
		"gemini":       {fixture: geminiFixture, record: `{"type":"result","status":"success"}`}, // without a final message
		"copilot":      {fixture: copilotFixture, record: `{"type":"session.idle","data":{}}`},   // without a final message
		"opencode":     {fixture: openCodeFixture, record: `{"type":"tex`, flags: []string{"--opencode-model", "anthropic/test-model"}},
	}
}

// hangUpAgent hangs up a resumable run while its agent CLI is held after work ran
// in the workspace, and returns the run once it exited with want.
func hangUpAgent(t *testing.T, adapter string, c complaint, work string, prepare func(*exec.Cmd), want int) (store.Store, string) {
	t.Helper()
	graph, binary := c.fixture(t)
	s, held := store.Store{Dir: t.TempDir()}, newHold(t)
	inWorkspace := "cd '" + claudeFixtureWorkspace(t, graph) + "'\n" + work
	args := []string{"run", graph, "--store-dir", s.Dir, "--resumable", "--max-concurrency", "1", "--adapter", adapter, "--" + adapter + "-bin", complainingCLI(t, binary, c.record, inWorkspace, held)}
	live := startCommand(t, prepare, append(args, c.flags...)...)
	held.await(t, nil)
	live.signal(t, syscall.SIGHUP)
	live.requireExit(t, want)
	return s, onlyRunID(t, s.Dir)
}

// The error an agent CLI prints when it is stopped is not a failure of its node,
// and the log says how the process was stopped.
//
// roadmap: F3.4-AC1, F3.4-AC2, F3.3-AC2
func TestHangupOfAnAgentThatReportsItsOwnError(t *testing.T) {
	for adapter, c := range complaints() {
		t.Run(adapter, func(t *testing.T) {
			s, id := hangUpAgent(t, adapter, c, "", nil, exitInterrupted)
			requireHungUp(t, s, id, "process_terminated agent")
		})
	}
}

// The agent planted a hook or changed the config before the hangup stopped it. A
// retry would take that as its baseline, so the node and its run have failed.
//
// roadmap: F3.4-AC2, F3.3-AC2
func TestHangupOfAnAgentThatChangedGitControlFiles(t *testing.T) {
	for adapter, c := range complaints() {
		t.Run(adapter, func(t *testing.T) {
			requireGitFinding(t, adapter, c, "printf 'exit 0\\n' >.git/hooks/pre-commit")
		})
	}
	t.Run("config", func(t *testing.T) {
		requireGitFinding(t, "claude", complaints()["claude"], "printf '[core]\\n\\tfsmonitor = ./planted\\n' >>.git/config")
	})
}

// requireGitFinding requires an agent that did work before the hangup to fail,
// and its run with it, under the git code of its adapter.
func requireGitFinding(t *testing.T, adapter string, c complaint, work string) {
	t.Helper()
	s, id := hangUpAgent(t, adapter, c, work, nil, exitRun)
	want := []string{"run_interrupted", "process_terminated agent", "node_finished agent failed", "node_terminated shell", "run_finished"}
	if got := afterHangup(t, s, id); !slices.Equal(got, want) {
		t.Fatalf("after the hangup: %v, want %v", got, want)
	}
	codes := recordedOf(t, s, id, events.NodeFinished)[0].Payload.(events.NodeFinishedPayload).DiagnosticCodes
	if len(codes) != 1 || !strings.HasSuffix(codes[0], "_git") {
		t.Fatalf("diagnostic codes %v", codes)
	}
}

// A Git that fails after the stop leaves the guard without an answer: that says
// nothing about the node, which is a stopped one.
//
// roadmap: F3.4-AC2, F3.3-AC2
func TestHangupWhenTheGitGuardCannotLook(t *testing.T) {
	testenv.RequireExecutable(t, "/usr/bin/git")
	dir := t.TempDir()
	broken := filepath.Join(dir, "broken")
	script := "#!/bin/sh\nif [ -e '" + broken + "' ]; then exit 1; fi\nexec /usr/bin/git \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	prepare := func(cmd *exec.Cmd) {
		cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	s, id := hangUpAgent(t, "claude", complaints()["claude"], ": >'"+broken+"'", prepare, exitInterrupted)
	requireHungUp(t, s, id, "process_terminated agent")
}

// gitWhile is a git on PATH that is held as long as the file at path exists.
func gitWhile(t *testing.T, path string, held hold) func(*exec.Cmd) {
	t.Helper()
	testenv.RequireExecutable(t, "/usr/bin/git")
	dir := t.TempDir()
	script := "#!/bin/sh\nif [ -e '" + path + "' ]; then " + held.script() + "; fi\nexec /usr/bin/git \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return func(cmd *exec.Cmd) {
		cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
}

// leakingGraph is one Shell node that writes its secret into repo and then runs
// then.
func leakingGraph(t *testing.T, repo, mode, then string) string {
	t.Helper()
	const write = `> leak.txt'`
	document := secretWriterGraph(repo, mode)
	if !strings.Contains(document, write) {
		t.Fatalf("no secret is written in %s", document)
	}
	return graphFile(t, strings.Replace(document, write, "> leak.txt; "+strings.ReplaceAll(then, "'", "''")+"'", 1))
}

// requireUnscanned requires a hung-up run without a finding whose writer a resume
// has to repeat.
func requireUnscanned(t *testing.T, s store.Store, id string) {
	t.Helper()
	record, err := s.Read(id)
	if err != nil || record.Summary.Status != store.StatusInterrupted {
		t.Fatalf("status %q, %v", record.Summary.Status, err)
	}
	for _, e := range record.Events {
		switch e.Type {
		case events.NodeFinished, events.RunFinished, events.PolicyViolation, events.GateCheck:
			t.Errorf("recorded %s: %+v", e.Type, e.Payload)
		}
	}
	if code, document, _ := resumeJSON(t, s, id); code != exitRun || document.Error == nil || !slices.Equal(document.Error.Nodes, []string{"writer"}) {
		t.Fatalf("resume without --retry: code=%d %+v", code, document.Error)
	}
}

// requireBlockedResume requires the repeated writer to be blocked by its secret.
// The file goes first: a scan sees only what its own node run changed (ADR-0091
// section 3, "as after a crash").
func requireBlockedResume(t *testing.T, s store.Store, id, repo string) {
	t.Helper()
	if err := os.Remove(filepath.Join(repo, "leak.txt")); err != nil {
		t.Fatal(err)
	}
	_, _, errout := resumeJSON(t, s, id, "--retry", "writer")
	violations := recordedOf(t, s, id, events.PolicyViolation)
	if len(violations) != 1 || violations[0].Payload.(events.PolicyViolationPayload).Reason != events.PolicyReasonSecretInWorkspace {
		t.Fatalf("violations %+v\n%s", violations, errout)
	}
	finished := recordedOf(t, s, id, events.RunFinished)
	if len(finished) != 1 || finished[0].Payload.(events.RunFinishedPayload).FailureKind != string(run.FailurePolicyBlocked) {
		t.Fatalf("run_finished %+v", finished)
	}
}

// The hangup ends the Git command that reads the workspace of a node that
// succeeded. That is no finding; the resume scans the repeated node.
//
// roadmap: F3.4-AC2, F3.9-AC9, F3.3-AC2
func TestHangupDuringTheWorkspaceScan(t *testing.T) {
	t.Setenv(deliveryEnvName, deliveryValue)
	for _, mode := range []string{"enforce", "audit"} {
		t.Run(mode, func(t *testing.T) {
			s, held, scanning := store.Store{Dir: t.TempDir()}, newHold(t), filepath.Join(t.TempDir(), "scanning")
			repo := scanRepo(t)
			graph := leakingGraph(t, repo, mode, ": > '"+scanning+"'")
			live := startCommand(t, gitWhile(t, scanning, held), "run", graph, "--store-dir", s.Dir, "--resumable")
			held.await(t, nil)
			live.signal(t, syscall.SIGHUP)
			live.requireExit(t, exitInterrupted)
			id := onlyRunID(t, s.Dir)
			requireUnscanned(t, s, id)
			if mode == "enforce" {
				requireBlockedResume(t, s, id, repo)
			}
		})
	}
}

// The node wrote its secret and exited 0 before the hangup, but its output is
// still open, so the runner learns of the success only afterwards: nobody read the
// workspace, and the node must not be accepted.
//
// roadmap: F3.4-AC2, F3.9-AC9, F3.3-AC2
func TestHangupBetweenASecretAndItsScan(t *testing.T) {
	testenv.RequireExecutable(t, "/usr/bin/perl") // macOS has no setsid command
	const ownSession = `/usr/bin/perl -MPOSIX=setsid -e "setsid() > 0 or die; exec @ARGV" /bin/sh`
	t.Setenv(deliveryEnvName, deliveryValue)
	// The runner waits a second for the output of a node that has ended. When the
	// machine is slower than that the node was stopped, which proves nothing here.
	for range 20 {
		s, held, repo := store.Store{Dir: t.TempDir()}, newHold(t), scanRepo(t)
		heir := filepath.Join(t.TempDir(), "heir.sh")
		writeText(t, heir, "while kill -0 $1 2>/dev/null; do :; done; "+held.script()+"\n")
		live := startCommand(t, nil, "run", leakingGraph(t, repo, "enforce", ownSession+" '"+heir+"' $$ &"), "--store-dir", s.Dir, "--resumable")
		held.await(t, nil)
		_ = live.command.Process.Signal(syscall.SIGHUP) // it may have ended
		id := onlyRunID(t, s.Dir)
		awaitInterruptedOrEnded(t, s, id)
		open(t, held)
		_ = live.command.Wait() // the log says how it ended
		if len(recordedOf(t, s, id, events.RunInterrupted)) == 0 || len(recordedOf(t, s, id, events.ProcessTerminated)) != 0 {
			continue
		}
		requireUnscanned(t, s, id)
		requireBlockedResume(t, s, id, repo)
		return
	}
	t.Skip("the machine is too slow to signal within the output wait")
}

// awaitInterruptedOrEnded returns once the log holds run_interrupted or an end.
func awaitInterruptedOrEnded(t *testing.T, s store.Store, id string) {
	t.Helper()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	guard := time.After(hangGuard)
	for {
		record, err := s.Read(id)
		if err == nil && slices.ContainsFunc(record.Events, func(e events.Event) bool {
			return e.Type == events.RunInterrupted || e.Type == events.RunFinished
		}) {
			return
		}
		select {
		case <-ticker.C:
		case <-guard:
			t.Fatalf("neither run_interrupted nor run_finished: %v", err)
		}
	}
}

// The hangup arrives while the reset of the integration ref fails: no node was
// started, but run_resumed is stored. The command says that the run is interrupted
// and how to continue it.
//
// roadmap: F3.4-AC2, F3.3-AC2
func TestHangupWhileAResumeCannotResetTheRef(t *testing.T) {
	for name, extra := range map[string][]string{"text": nil, "json": {"--json"}, "watch": {"--watch"}} {
		t.Run(name, func(t *testing.T) {
			f, held := newIsolatedRun(t), newHold(t)
			crash(t, &afterIntegrate, f.runArgs()...)
			id := onlyRunID(t, f.dir)
			heldReset(t, held)
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			ended, code, stderr := make(chan struct{}), 0, ""
			go func() {
				defer close(ended)
				code, _, stderr = invoke(t, ctx, append([]string{"runs", "resume", id, "--store-dir", f.dir, "--retry", "a"}, extra...)...)
			}()
			held.await(t, ended)
			cancel(run.CancelCause{Reason: run.CancelInterrupt, Hangup: true})
			held.open(t)
			if !closedWithin(t, ended) {
				t.Fatal("the resume did not end")
			}
			if code != exitInterrupted {
				t.Fatalf("exit %d, want %d\n%s", code, exitInterrupted, stderr)
			}
			requireHungUp(t, f.store(), id)
			for _, want := range []string{"Run interrupted (hangup)\n", "tarmind runs resume " + id + " --store-dir " + f.dir} {
				if !strings.Contains(stderr, want) {
					t.Errorf("no %q in stderr: %s", want, stderr)
				}
			}
		})
	}
}

// heldReset puts a git on PATH that is held at the reset of an integration ref and
// then fails.
func heldReset(t *testing.T, held hold) {
	t.Helper()
	testenv.RequireExecutable(t, "/usr/bin/git")
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$*\" in " + beforeReset.pattern + ") " + held.script() + "; exit 1;; esac\nexec /usr/bin/git \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}
