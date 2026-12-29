//go:build linux || darwin

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F3.3 T6: `runs resume` of isolated units over real Git repositories. A crash
// is a runner killed with SIGKILL by a git on its PATH, or by a node's own
// command, at a chosen step of the isolated life.

// isolatedRun is a graph of two isolated units, b after a, and where it runs.
type isolatedRun struct {
	source, root, graph, dir, marks string
	base                            string
}

// newIsolatedRun writes the units. Each writes <unit>.txt; a unit kills its
// runner while it works when the mark "die-<unit>" exists.
func newIsolatedRun(t *testing.T) isolatedRun {
	t.Helper()
	testenv.RequireExecutable(t, "/usr/bin/git")
	f := isolatedRun{source: canonicalDir(t), root: filepath.Join(canonicalDir(t), "worktrees"), dir: t.TempDir(), marks: t.TempDir()}
	isolationGit(t, f.source, "init", "-q")
	writeText(t, filepath.Join(f.source, "base.txt"), "base\n")
	isolationGit(t, f.source, "add", "base.txt")
	isolationGit(t, f.source, "commit", "-qm", "base")
	f.base = isolationGit(t, f.source, "rev-parse", "HEAD")
	f.graph = filepath.Join(t.TempDir(), "graph.yaml")
	writeText(t, f.graph, "schema_version: 0\nid: isolated-resume\nunits: [a, b]\ninputs: {}\nnodes:\n"+f.node("a", "")+
		f.node("b", "    inputs: {seen: {type: string, required: true}}\n")+
		"edges:\n  - {from: a.outputs.stdout, to: b.inputs.seen}\noutputs: {}\n")
	return f
}

func (f isolatedRun) node(id, inputs string) string {
	mark := filepath.Join(f.marks, "die-"+id)
	script := fmt.Sprintf("printf %[1]s >%[1]s.txt; if [ -e %[2]s ]; then rm %[2]s; kill -9 $PPID $$; fi; printf done", id, mark)
	return fmt.Sprintf(`  %[1]s:
    type: shell
%[2]s    config: {command: /bin/sh, args: ["-c", %[3]s], cwd: %[4]s, isolation: worktree}
    outputs: {stdout: {type: string, required: true}, exit_code: {type: number, required: true}}
    loop:
      max_attempts: 1
      gate:
        inputs: {candidate: {type: string, required: true}}
        config: {check_id: made-%[1]s, kind: test_command, input: candidate, command: /bin/sh, args: ["-c", "test -f %[1]s.txt"], cwd: %[4]s, side_effects: none}
      bindings:
        - {from: candidate.outputs.stdout, to: gate.inputs.candidate}
`, id, inputs, strconv.Quote(script), strconv.Quote(f.source))
}

func canonicalDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeText(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// gitStep is a Git command of the runner: the nth whose arguments match the
// shell pattern. The runner is killed before or after it.
type gitStep struct {
	pattern string
	nth     int
	after   bool
	// fails makes the command fail instead of killing the runner.
	fails bool
}

var (
	beforeAdd       = gitStep{pattern: `*"worktree add"*`}
	afterAdd        = gitStep{pattern: `*"worktree add"*`, after: true}
	afterUnitRef    = gitStep{pattern: `*"update-ref --no-deref refs/tarmind/"*"/units/"*`, after: true}
	beforeIntegrate = gitStep{pattern: `*"update-ref --no-deref refs/tarmind/"*"/integrated "*`}
	afterIntegrate  = gitStep{pattern: `*"update-ref --no-deref refs/tarmind/"*"/integrated "*`, after: true}
	beforeReset     = gitStep{pattern: `*"update-ref --no-deref"*"/integrated "*`}
	afterReset      = gitStep{pattern: `*"update-ref --no-deref"*"/integrated "*`, after: true}
	beforeRemove    = gitStep{pattern: `*"worktree remove"*`}
	afterRemove     = gitStep{pattern: `*"worktree remove"*`, after: true}
)

func (s gitStep) at(nth int) gitStep { s.nth = nth; return s }

// killingGit is a directory whose git kills the runner at step.
func killingGit(t *testing.T, step gitStep) string {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	run := ""
	if step.after {
		run = real + ` "$@"`
	}
	stop := "kill -9 $PPID $$"
	if step.fails {
		stop = "exit 1"
	}
	script := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in\n%s)\n  printf x >>%[2]s\n  if [ \"$(wc -c <%[2]s)\" -eq %[3]d ]; then\n    %[4]s\n    %[6]s\n  fi ;;\nesac\nexec %[5]s \"$@\"\n",
		step.pattern, filepath.Join(dir, "count"), max(step.nth, 1), run, real, stop)
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// crash runs the command with args in its own process until it ends, with git
// killing it at step. It requires that the process did not end by itself.
func crash(t *testing.T, step *gitStep, args ...string) {
	t.Helper()
	path := os.Getenv("PATH")
	if step != nil {
		t.Setenv("PATH", killingGit(t, *step)+string(os.PathListSeparator)+path)
	}
	child := startCrashChild(t, "TestCrashHelperProcess", "cli", true, args...)
	t.Setenv("PATH", path)
	var said []string
	for line := range child.lines {
		said = append(said, line)
	}
	if err := child.cmd.Wait(); err == nil || child.cmd.ProcessState.Exited() {
		t.Fatalf("the runner was not killed: %v\n%s", err, strings.Join(said, "\n"))
	}
	awaitRecordedEnd(t, args[slices.Index(args, "--store-dir")+1])
}

// awaitRecordedEnd returns once no process that the runs in dir recorded exists.
// The process that kills its runner dies right after it, and a resume rightly
// refuses while it is there. It is not a child of this process, so there is
// nothing to block on: it is looked up again on a ticker.
func awaitRecordedEnd(t *testing.T, dir string) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	guard := time.After(hangGuard)
	for {
		alive := recordedAlive(t, dir)
		if len(alive) == 0 {
			return
		}
		select {
		case <-ticker.C:
		case <-guard:
			t.Fatalf("recorded processes are still there: %v", alive)
		}
	}
}

func recordedAlive(t *testing.T, dir string) []int {
	t.Helper()
	records, err := filepath.Glob(filepath.Join(dir, "*", "processes.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var alive []int
	for _, record := range records {
		segments, err := store.Store{Dir: dir}.ReadProcesses(filepath.Base(filepath.Dir(record)))
		if err != nil {
			t.Fatal(err)
		}
		for _, segment := range segments {
			for _, entry := range segment.Entries {
				if entry.Identity != nil && !entry.Ended && !errors.Is(syscall.Kill(entry.Identity.PID, 0), syscall.ESRCH) {
					alive = append(alive, entry.Identity.PID)
				}
			}
		}
	}
	return alive
}

func (f isolatedRun) runArgs(extra ...string) []string {
	return append([]string{"run", f.graph, "--resumable", "--store-dir", f.dir, "--worktree-root", f.root}, extra...)
}

func (f isolatedRun) store() store.Store { return store.Store{Dir: f.dir} }

// resumeToEnd resumes, giving --retry for what the refusal names, which must
// leave the run and the repository as they were.
func (f isolatedRun) resumeToEnd(t *testing.T) (string, resumeDocument) {
	t.Helper()
	id := onlyRunID(t, f.dir)
	before := f.state(t, id)
	code, document, errout := resumeJSON(t, f.store(), id)
	if document.Error != nil && document.Error.Code == resume.CodeUncertainNodes {
		if after := f.state(t, id); after != before {
			t.Fatalf("a refusal changed the run or the repository:\n%s\n%s", before, after)
		}
		var retry []string
		for _, node := range document.Error.Nodes {
			retry = append(retry, "--retry", node)
		}
		code, document, errout = resumeJSON(t, f.store(), id, retry...)
	}
	if code != exitOK {
		t.Fatalf("code=%d %+v %s", code, document.Error, errout)
	}
	return id, document
}

// state is the log, the refs of the runner and the registered worktrees.
func (f isolatedRun) state(t *testing.T, id string) string {
	t.Helper()
	return logBytes(t, f.store(), id) + isolationGit(t, f.source, "for-each-ref", "refs/tarmind") + "\n" +
		isolationGit(t, f.source, "worktree", "list", "--porcelain")
}

func (isolatedRun) ref(id string) string { return "refs/tarmind/" + id + "/integrated" }

// tree is the tree of the integrated result, which must merge each of the two
// units exactly once onto the base commit.
func (f isolatedRun) tree(t *testing.T, id string) string {
	t.Helper()
	merges := strings.Fields(isolationGit(t, f.source, "rev-list", "--first-parent", f.base+".."+f.ref(id)))
	if len(merges) != 2 {
		t.Fatalf("%d integrations on the ref, want one per unit", len(merges))
	}
	return isolationGit(t, f.source, "rev-parse", f.ref(id)+"^{tree}")
}

// worktrees are the directories left below the worktree root.
func (f isolatedRun) worktrees(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(f.root)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, filepath.Join(f.root, e.Name()))
	}
	return names
}

// uninterrupted is the tree of a run that nothing stopped.
func uninterrupted(t *testing.T) string {
	t.Helper()
	f := newIsolatedRun(t)
	if code, out, errout := cli(t, f.runArgs()...); code != exitOK {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}
	return f.tree(t, onlyRunID(t, f.dir))
}

func TestResumeAfterAKillAtEveryStepOfAnIsolatedRun(t *testing.T) {
	want := uninterrupted(t)
	steps := map[string]gitStep{
		"before the worktree": beforeAdd, "before the node starts": afterAdd, "after the snapshot": afterUnitRef,
		"before the ref update": beforeIntegrate, "after the ref update": afterIntegrate,
		"before the release": beforeRemove, "after the release": afterRemove,
	}
	for name, step := range steps {
		for unit, id := range []string{"a", "b"} {
			step := step.at(unit + 1)
			t.Run(name+" of "+id, func(t *testing.T) {
				f := newIsolatedRun(t)
				crash(t, &step, f.runArgs()...)
				f.requireResumedLike(t, want)
			})
		}
	}
	for _, id := range []string{"a", "b"} {
		t.Run("during the work of "+id, func(t *testing.T) {
			f := newIsolatedRun(t)
			writeText(t, filepath.Join(f.marks, "die-"+id), "")
			crash(t, nil, f.runArgs()...)
			f.requireResumedLike(t, want)
		})
	}
}

func (f isolatedRun) requireResumedLike(t *testing.T, want string) {
	t.Helper()
	id, document := f.resumeToEnd(t)
	record, err := f.store().Read(id)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(record.Events, func(e events.Event) bool { return e.Type == events.SourceWorkspaceChanged }) {
		t.Fatal("an untouched source was reported as changed")
	}
	if got := f.tree(t, id); got != want {
		t.Fatalf("tree %s, the uninterrupted run made %s (%+v)", got, want, document)
	}
}

// A crash after workspace_integrated and before the node's success leaves the
// same repository as one before the release, with a shorter log.
func TestResumeAfterACrashBeforeTheNodeSucceeded(t *testing.T) {
	want := uninterrupted(t)
	f := newIsolatedRun(t)
	crash(t, &beforeRemove, f.runArgs()...)
	id := onlyRunID(t, f.dir)
	cutLog(t, f.store(), id, events.WorkspaceIntegrated, "a")
	f.requireResumedLike(t, want)
}

// A second integration of the unit would show as a third merge on the ref.
func TestResumeResetsRefAheadOfKeptTip(t *testing.T) {
	want := uninterrupted(t)
	for unit, node := range []string{"a", "b"} {
		t.Run(node, func(t *testing.T) {
			f := newIsolatedRun(t)
			step := afterIntegrate.at(unit + 1)
			crash(t, &step, f.runArgs()...)
			f.requireResumedLike(t, want)
			requireRecordedGit(t, f.store(), onlyRunID(t, f.dir), node)
		})
	}
}

// requireRecordedGit requires the resume to have recorded Git helpers of node,
// as a live run does (ADR-0083), and all of them to be over.
func requireRecordedGit(t *testing.T, s store.Store, id, node string) {
	t.Helper()
	segments, err := s.ReadProcesses(id)
	if err != nil {
		t.Fatal(err)
	}
	resumed := segments[len(segments)-1]
	recorded := 0
	for _, entry := range resumed.Entries {
		if !entry.Settled() {
			t.Fatalf("a process of the resume is not over: %+v", entry)
		}
		if entry.Kind == store.ProcessGit && entry.NodeID == node {
			recorded++
		}
	}
	// The reset, then the removal of the abandoned worktree, then the new one.
	if recorded < 3 {
		t.Fatalf("%d recorded Git processes of node %s", recorded, node)
	}
}

// The result names the ref, tip and units also when earlier processes
// integrated all of them: here the resume has no node to run.
func TestResumeResultNamesTheIntegrationOfEarlierProcesses(t *testing.T) {
	f := newIsolatedRun(t)
	if code, out, errout := cli(t, f.runArgs()...); code != exitOK {
		t.Fatalf("code=%d %s %s", code, out, errout)
	}
	id := onlyRunID(t, f.dir)
	cutLog(t, f.store(), id, events.NodeFinished, "b")
	code, out, errout := resumeCLI(t, f.store(), id, "--json")
	var document isolationJSON
	if err := json.Unmarshal([]byte(out), &document); code != exitOK || err != nil || document.Isolation == nil {
		t.Fatalf("code=%d %v %s %s", code, err, out, errout)
	}
	got := document.Isolation
	if got.IntegratedRef != f.ref(id) || got.IntegratedCommit != isolationGit(t, f.source, "rev-parse", f.ref(id)) || len(got.Units) != 2 {
		t.Fatalf("got %+v", got)
	}
	for _, unit := range got.Units {
		if !unit.Integrated || unit.Commit != isolationGit(t, f.source, "rev-parse", unit.Ref) {
			t.Fatalf("unit %+v", unit)
		}
	}
}

func TestResumeTwoCrashesInARow(t *testing.T) {
	want := uninterrupted(t)
	cases := map[string]gitStep{
		"between run_resumed and the reset": beforeReset, "after the reset": afterReset,
		"before the discard": beforeRemove, "after the discard": afterRemove,
		"before the new worktree": beforeAdd, "after the new ref update": afterIntegrate,
	}
	for name, step := range cases {
		t.Run(name, func(t *testing.T) {
			f := newIsolatedRun(t)
			crash(t, &afterIntegrate, f.runArgs()...)
			id := onlyRunID(t, f.dir)
			crash(t, &step, "runs", "resume", id, "--store-dir", f.dir, "--retry", "a")
			f.requireResumedLike(t, want)
		})
	}
}

func TestResumeKeepsTheBaseCommitOfTheFirstProcess(t *testing.T) {
	f := newIsolatedRun(t)
	writeText(t, filepath.Join(f.marks, "die-b"), "")
	crash(t, nil, f.runArgs()...)
	writeText(t, filepath.Join(f.source, "later.txt"), "later\n")
	isolationGit(t, f.source, "add", "later.txt")
	isolationGit(t, f.source, "commit", "-qm", "later")
	id, _ := f.resumeToEnd(t)
	files := isolationGit(t, f.source, "ls-tree", "-r", "--name-only", f.ref(id))
	if files != "a.txt\nb.txt\nbase.txt" {
		t.Fatalf("the integrated files are %q", files)
	}
	record, err := f.store().Read(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range record.Events {
		if p, ok := e.Payload.(events.WorkspacePreparedPayload); ok && p.BaseSHA != f.base {
			t.Fatalf("a worktree was prepared at %s, not at the recorded base %s", p.BaseSHA, f.base)
		}
	}
}
